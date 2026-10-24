package sema

import (
	"testing"
)

// TestArrayRepeatRejectsOwningElement pins the rule for `[value; count]` when
// the element owns heap storage.
//
// The repeat form lowers `value` once and stores that one representation into
// every slot, so `let a: [String; 3] = ["hi"; 3]` used to make all three slots
// share a single heap buffer (the emitted IR had one `@kova_str_concat` result
// stored into the array three times). A Copy element - a primitive, a
// reference, or a composite of those - is copied correctly by that lowering, so
// only an owning element is rejected, and only when the count is greater than
// one. The language already moves a non-Copy value on assignment
// (`let t = s` reports `use of moved value: s`), so duplicating an owned value
// `n` times is inconsistent with the rest of the language.
//
// Each negative case asserts the diagnostic text; each positive case asserts
// that the form is still accepted, because the existing behaviour of
// tests/integration/test_array_repeat.kova (scalars-only struct, `&str`,
// nested repeats, count 0) has to be preserved.
func TestArrayRepeatRejectsOwningElement(t *testing.T) {
	negatives := []struct {
		name string
		src  string
		want string
	}{
		{
			"annotated String element",
			"fn main() { let a: [String; 3] = [\"hi\"; 3]; println(a[0]) }",
			"cannot repeat a non-Copy element 3 times: the element type String owns heap storage",
		},
		{
			"inferred String element from a local",
			"fn main() { let s: String = \"hi\"; let a = [s; 3]; println(a[0]) }",
			"cannot repeat a non-Copy element 3 times: the element type String owns heap storage",
		},
		{
			"String element from a local in a String slot",
			"fn main() { let s: String = \"hi\"; let a: [String; 2] = [s; 2]; println(a[0]) }",
			"cannot repeat a non-Copy element 2 times: the element type String owns heap storage",
		},
		{
			"Vec element",
			"fn main() { let v: Vec[i32] = Vec[i32]::new(); let a = [v; 2]; println(a.len()) }",
			"cannot repeat a non-Copy element 2 times: the element type Vec<i32> owns heap storage",
		},
		{
			"struct whose field owns heap storage",
			"struct Holder { name: String }\nfn main() { let a = [Holder { name: \"x\" }; 4]; println(a[0].name) }",
			"cannot repeat a non-Copy element 4 times: the element type .::Holder owns heap storage",
		},
		{
			"nested struct that owns heap storage transitively",
			"struct Inner { name: String }\nstruct Outer { inner: Inner }\nfn main() { let o = Outer { inner: Inner { name: \"x\" } }; let a = [o; 2]; println(a[0].inner.name) }",
			"cannot repeat a non-Copy element 2 times: the element type .::Outer owns heap storage",
		},
		{
			"tuple that owns heap storage",
			"fn main() { let s: String = \"hi\"; let t = (s, 1); let a = [t; 2]; println(a[0].1) }",
			"cannot repeat a non-Copy element 2 times: the element type (String, i32) owns heap storage",
		},
	}

	for _, tc := range negatives {
		t.Run("negative/"+tc.name, func(t *testing.T) {
			_, bag := analyze(t, tc.src)
			requireErrorContaining(t, bag, tc.want)
			// The rejection is reported once, at the repeated value, and must
			// not cascade into a second diagnostic at the enclosing `let`
			// (the array still gets its declared type).
			if got := len(bag.Errors()); got != 1 {
				t.Errorf("expected exactly 1 error, got %d: %v", got, bag.All())
			}
		})
	}

	positives := []struct {
		name string
		src  string
	}{
		{
			"count 1 keeps an owning element",
			"fn main() { let s: String = \"hi\"; let a = [s; 1]; println(a[0]) }",
		},
		{
			"count 0 keeps an owning element",
			"fn main() { let s: String = \"hi\"; let a = [s; 0]; println(a.len()) }",
		},
		{
			"primitive element",
			"fn main() { let a = [7; 3]; println(a[2]) }",
		},
		{
			"&str element",
			"fn main() { let a = [\"x\"; 2]; println(a[1]) }",
		},
		{
			"scalars-only struct element",
			"struct P { v: i32 }\nfn main() { let a = [P { v: 4 }; 3]; println(a[2].v) }",
		},
		{
			"scalars-only tuple element",
			"fn main() { let t = (1, 2); let a = [t; 3]; println(a[0].0) }",
		},
		{
			"nested repeat of an array of primitives",
			"fn main() { let g = [[1; 3]; 2]; println(g[1][0]) }",
		},
		{
			"enum with no owning payload",
			"enum E { A, B }\nfn main() { let e = E::A; let a = [e; 3]; println(a.len()) }",
		},
		{
			"reference element",
			"fn main() { let x = 5; let r = &x; let a = [r; 2]; println(*a[0]) }",
		},
		{
			"repeat behind a reference is still fine",
			"fn first(a: &[i32; 3]) -> i32 { let b = *a; return b[0] }\nfn main() { println(first(&[7; 3])) }",
		},
	}

	for _, tc := range positives {
		t.Run("positive/"+tc.name, func(t *testing.T) {
			_, bag := analyze(t, tc.src)
			requireNoErrors(t, bag)
		})
	}
}

// TestRepeatElementOwnsHeap pins the predicate itself over the type shapes the
// repeat rule distinguishes, including the transitive cases a composite element
// reaches through its value fields.
func TestRepeatElementOwnsHeap(t *testing.T) {
	tt := NewTypeTable()
	i32 := tt.I32
	str := tt.String

	holder := &Type{Kind: TypeStruct, Name: "Holder", Fields: []Field{{Name: "name", Type: str}}}
	scalars := &Type{Kind: TypeStruct, Name: "P", Fields: []Field{{Name: "v", Type: i32}}}
	inner := &Type{Kind: TypeStruct, Name: "Inner", Fields: []Field{{Name: "name", Type: str}}}
	outer := &Type{Kind: TypeStruct, Name: "Outer", Fields: []Field{{Name: "inner", Type: inner}}}

	cases := []struct {
		name string
		ty   *Type
		want bool
	}{
		{"nil", nil, false},
		{"i32", i32, false},
		{"String", str, true},
		{"&str", tt.Str, false},
		{"reference to String", &Type{Kind: TypeRef, Elem: str}, false},
		{"pointer to String", &Type{Kind: TypePtr, Elem: str}, false},
		{"Vec<i32>", &Type{Kind: TypeVec, Elem: i32}, true},
		{"array of i32", &Type{Kind: TypeArray, Elem: i32, Len: 3}, false},
		{"array of String", &Type{Kind: TypeArray, Elem: str, Len: 3}, true},
		{"tuple of scalars", &Type{Kind: TypeTuple, Fields: []Field{{Type: i32}, {Type: i32}}}, false},
		{"tuple with a String", &Type{Kind: TypeTuple, Fields: []Field{{Type: str}, {Type: i32}}}, true},
		{"struct of scalars", scalars, false},
		{"struct with a String field", holder, true},
		{"struct with a String two levels down", outer, true},
		{"Option<i32>", &Type{Kind: TypeOption, Elem: i32}, false},
		{"Option<String>", &Type{Kind: TypeOption, Elem: str}, true},
		{"enum with no owning payload", &Type{Kind: TypeEnum, Variants: []Variant{{Name: "A", IsUnit: true}}}, false},
		{"enum with an owning payload", &Type{Kind: TypeEnum, Variants: []Variant{{Name: "B", Fields: []Field{{Type: str}}}}}, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := repeatElementOwnsHeap(tc.ty); got != tc.want {
				t.Errorf("repeatElementOwnsHeap(%v) = %v, want %v", tc.ty, got, tc.want)
			}
		})
	}
}

// TestRepeatElementOwnsHeapIsCycleSafe makes sure the walk terminates on a
// self-referential type. The inline-recursion pass rejects such a type
// elsewhere, but the predicate must not depend on that.
func TestRepeatElementOwnsHeapIsCycleSafe(t *testing.T) {
	self := &Type{Kind: TypeStruct, Name: "Node"}
	self.Fields = []Field{{Name: "next", Type: self}}
	if repeatElementOwnsHeap(self) {
		t.Error("a struct with no owning field must not be reported as owning heap storage")
	}

	// A cycle that does own heap storage still has to be found.
	owning := &Type{Kind: TypeStruct, Name: "Owning"}
	owning.Fields = []Field{{Name: "next", Type: owning}, {Name: "s", Type: NewTypeTable().String}}
	if !repeatElementOwnsHeap(owning) {
		t.Error("a self-referential struct with an owning field must be reported")
	}
}
