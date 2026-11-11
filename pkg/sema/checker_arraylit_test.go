package sema

import (
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// TestArrayLitElementMismatch pins that the elements of an array literal are
// compared with one another, not only with the widest integer element.
//
// An element's type comes from the element itself, so before this check the
// array's element type was simply the first element's type and every later
// element of a different type was lowered into a slot of the wrong LLVM type:
// `let a = [1, "x"]` passed `kova check` (rc=0) and then failed in the backend
// with "'%sval2.6' defined with type '{ ptr, i64 }' but expected 'i32'",
// `[1, 2.5]` silently printed the i32 element as the second value, and
// `[A { x: 1 }, B { y: 2 }]` - two same-size structs - built and read a field of
// the wrong variant. Each case is a negative one below.
func TestArrayLitElementMismatch(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want string
	}{
		{
			"integer and string element",
			"fn main() { let a = [1, \"x\"]; println(a[0]) }",
			"type mismatch in array literal: element 2 has type &str, but the array's element type is i32",
		},
		{
			"integer and string element under an annotation",
			"fn main() { let a: [i32; 2] = [1, \"x\"]; println(a[0]) }",
			"type mismatch in array literal: element 2 has type &str, but the array's element type is i32",
		},
		{
			"integer and float element",
			"fn main() { let a = [1, 2.5]; println(a[0]) }",
			"type mismatch in array literal: element 2 has type f64, but the array's element type is i32",
		},
		{
			"float element first, integer second",
			"fn main() { let a = [2.5, 1]; println(a[0]) }",
			"type mismatch in array literal: element 2 has type i32, but the array's element type is f64",
		},
		{
			"bool and integer element",
			"fn main() { let a = [true, 1]; println(a[0]) }",
			"type mismatch in array literal: element 2 has type i32, but the array's element type is bool",
		},
		{
			"two different struct elements",
			"struct A { x: i32 }\nstruct B { y: i32 }\nfn main() { let a = [A { x: 1 }, B { y: 2 }]; println(a[0].x) }",
			"type mismatch in array literal: element 2 has type B, but the array's element type is A",
		},
		{
			"mismatch in the middle of a longer array",
			"fn main() { let a = [1, 2, \"x\"]; println(a[0]) }",
			"type mismatch in array literal: element 3 has type &str, but the array's element type is i32",
		},
		{
			"string element first, integer second",
			"fn main() { let a = [\"x\", 1]; println(a[0]) }",
			"type mismatch in array literal: element 2 has type i32, but the array's element type is &str",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			bag := checkCtorSrc(t, c.src)
			if !bag.HasErrors() {
				t.Fatalf("expected the error %q, got none", c.want)
			}
			var found bool
			for _, d := range bag.Errors() {
				if strings.Contains(d.Message, c.want) {
					found = true
				}
			}
			if !found {
				t.Fatalf("expected an error containing %q, got: %v", c.want, bag.Errors())
			}
		})
	}
}

// TestArrayLitMixedIntegerElements pins that an integer element of a different
// width *or signedness* than the array's element type stays accepted - in both
// orders.
//
// Two integer-like operands always have a common meaning in this language: the
// operation is typed as one operand and the other is converted, which is what
// makes `u32 + i64` and `usize - 1` legal, and the backend coerces an integer
// width when a value is stored into a typed slot (Emitter.coerce). The
// element-agreement check must therefore not report an integer width or
// signedness mix as a "type mismatch in array literal": an earlier revision of
// it did, and rejected programs that the pre-fix compiler built and ran
// correctly (each of these prints 2).
func TestArrayLitMixedIntegerElements(t *testing.T) {
	srcs := []struct {
		name string
		src  string
	}{
		{
			"narrow unsigned element after an i32 element",
			"fn main() { let a = [1, 2u8]; println(a[1]) }",
		},
		{
			"i32 element after a narrow unsigned element",
			"fn main() { let a = [1u8, 2]; println(a[1]) }",
		},
		{
			"i32 element after an unsigned element whose value is first",
			"fn main() { let a = [2u8, 1]; println(a[0]) }",
		},
		{
			"u32 element beside an i32 element",
			"fn main() { let a = [1, 2u32]; println(a[1]) }",
		},
		{
			"usize element beside an i32 element",
			"fn main() { let a = [1, 2usize]; println(a[1]) }",
		},
		{
			"i64 element beside an i32 element still widens the array",
			"fn main() { let a = [1, 2i64]; println(a[1]) }",
		},
		{
			"mixed integer elements under an annotation",
			"fn main() { let a: [i32; 2] = [1, 2u8]; println(a[1]) }",
		},
		{
			"annotated unsigned array whose elements carry the suffix",
			"fn main() { let a: [u8; 2] = [1u8, 2u8]; println(a[1]) }",
		},
	}
	for _, c := range srcs {
		t.Run(c.name, func(t *testing.T) {
			bag := checkCtorSrc(t, c.src)
			if bag.HasErrors() {
				t.Fatalf("expected no errors, got: %v", bag.Errors())
			}
		})
	}
}

// TestArrayLitFloatElementWidening pins the unification rule for a float
// element pair: an array literal's element type is the *lossless numeric join*
// of its elements, and f32 widens to f64 through CommonNumericType in exactly
// the way `1.5f32 + 2.5` promotes, so `[1.5f32, 2.5]` is a [f64; 2] whose
// narrower element is converted at the store (Emitter.coerce emits `fpext`).
//
// The element type used to be read off the first element that had one, so the
// mixed pair was "type mismatch in array literal: element 2 has type f64, but
// the array's element type is f32" - while the arithmetic spelling of the same
// two values was accepted and promoted. An integer beside a float is still
// rejected: int and float have no common numeric type, the same answer
// `n * 1.0` gets (TestArrayLitElementMismatch pins `[1, 2.5]`, and its
// float-first case pins `[2.5, 1]`).
func TestArrayLitFloatElementWidening(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want string // the element type the literal must take
	}{
		{"f32 element beside an f64 element", "fn main() { let a = [1.5f32, 2.5]; println(a[1]) }", "[f64; 2]"},
		{"the join is independent of the element order", "fn main() { let a = [2.5, 1.5f32]; println(a[0]) }", "[f64; 2]"},
		{"two f32 elements keep the narrow element type", "fn main() { let a = [1.5f32, 2.5f32]; println(a[1]) }", "[f32; 2]"},
		{"two unsuffixed float literals are already f64", "fn main() { let a = [1.5, 2.5]; println(a[1]) }", "[f64; 2]"},
		{"a mixed pair inside a longer array", "fn main() { let a = [1.5f32, 2.5, 0.5f32]; println(a[2]) }", "[f64; 3]"},
		{"an f32 *value* widens beside an f64 element", "fn main() { let x: f32 = 1.5f32; let a = [x, 2.5]; println(a[0]) }", "[f64; 2]"},
		{"an f64 element type accepts the f32 value", "fn main() { let a: [f64; 2] = [1.5f32, 2.5]; println(a[0]) }", "[f64; 2]"},
		{"a nested mixed pair widens at every level", "fn main() { let a = [[1.5f32, 2.5], [0.5, 1.5f32]]; println(a[1][0]) }", "[[f64; 2]; 2]"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			prog, bag := analyze(t, c.src)
			requireNoErrors(t, bag)
			al, ok := letInitInMain(t, prog, "a").(*ArrayLit)
			if !ok {
				t.Fatalf("initialiser is %T, want *ArrayLit", letInitInMain(t, prog, "a"))
			}
			if got := al.Ty.String(); got != c.want {
				t.Fatalf("array type = %s, want %s", got, c.want)
			}
		})
	}
}

// TestArrayLitNarrowFloatAnnotation pins the consequence of the float join at a
// *declared* element type: the literal's element type is the join of its
// elements (f64 for `[1.5f32, 2.5]`), so the annotation is what has to accept
// it, and `let a: [f32; 2] = [1.5f32, 2.5]` is "cannot assign [f64; 2] to
// [f32; 2]". An unsuffixed *integer* literal re-types from its annotation
// (TestArrayLitAnnotatedElementRetype), but a float literal does not: the
// declared-boundary rule for floats is the strict one (`let x: f32 = 2.5`
// reports the same disagreement), which is where the widening of a float pair
// differs from an integer pair.
func TestArrayLitNarrowFloatAnnotation(t *testing.T) {
	bag := checkCtorSrc(t, "fn main() { let a: [f32; 2] = [1.5f32, 2.5]; println(a[0]) }")
	if !bag.HasErrors() {
		t.Fatal("expected the narrow annotation to reject the joined [f64; 2], got no errors")
	}
	for _, d := range bag.Errors() {
		if strings.Contains(d.Message, "cannot assign [f64; 2] to [f32; 2]") {
			return
		}
	}
	t.Fatalf("expected `cannot assign [f64; 2] to [f32; 2]`, got: %v", bag.Errors())
}

// TestArrayLitElementCoercion is the positive companion: an array whose
// elements are usable at a common element type stays legal, including the
// elements that need the ordinary coercions and the integer widening the literal
// inference already performed.
func TestArrayLitElementCoercion(t *testing.T) {
	srcs := []struct {
		name string
		src  string
	}{
		{
			"uniform integers",
			"fn main() { let a = [1, 2, 3]; println(a[2]) }",
		},
		{
			"widest integer element wins",
			"fn main() { let a = [1, 9000000000]; println(a[1]) }",
		},
		{
			"widest integer element wins when spelled first",
			"fn main() { let a = [9000000000, 1]; println(a[0]) }",
		},
		{
			"unsigned widening",
			"fn main() { let a = [1u8, 2u32]; println(a[1]) }",
		},
		{
			"uniform strings",
			"fn main() { let a = [\"a\", \"b\"]; println(a[1]) }",
		},
		{
			"&str element coerces into a String element slot",
			"fn main() { let s: String = \"a\"; let a = [s, \"b\"]; println(a[1]) }",
		},
		{
			"annotated String array allocates its elements",
			"fn main() { let a: [String; 2] = [\"a\", \"b\"]; println(a[0]); println(a[1]) }",
		},
		{
			"repeat form is unaffected",
			"fn main() { let a = [7; 3]; println(a[2]) }",
		},
		{
			"nested arrays",
			"fn main() { let a = [[1, 2], [3, 4]]; println(a[1][0]) }",
		},
		{
			"array element that is a literal which does not fit keeps the precise diagnostic",
			"fn main() { let a: [u8; 2] = [1, 300]; println(a[0]) }",
		},
	}
	for _, c := range srcs {
		t.Run(c.name, func(t *testing.T) {
			bag := checkCtorSrc(t, c.src)
			if strings.Contains(c.name, "precise diagnostic") {
				// The last case is a negative one: the literal-fit diagnostic,
				// not the element mismatch, must be the one reported.
				if !bag.HasErrors() {
					t.Fatal("expected the literal-fit error, got none")
				}
				for _, d := range bag.Errors() {
					if strings.Contains(d.Message, "integer literal 300 does not fit in u8") {
						return
					}
				}
				t.Fatalf("expected `integer literal 300 does not fit in u8`, got: %v", bag.Errors())
			}
			if bag.HasErrors() {
				t.Fatalf("expected no errors, got: %v", bag.Errors())
			}
		})
	}
}

// letInitInMain returns the initialiser of the first `let <name>` in main.
func letInitInMain(t *testing.T, prog *Program, name string) Expr {
	t.Helper()
	for _, m := range prog.Modules {
		for _, fn := range m.Functions {
			if fn.Name != "main" || fn.Body == nil {
				continue
			}
			for _, st := range fn.Body.Stmts {
				if l, ok := st.(*LetStmt); ok && l.Name == name {
					return l.Init
				}
			}
		}
	}
	t.Fatalf("no `let %s` found in main", name)
	return nil
}

// TestArrayLitAnnotatedElementRetype pins that an unsuffixed integer literal
// element of an annotated array literal takes the *declared* element type,
// including unsigned and usize targets.
//
// The literal defaulted to i32 and the array's element type was inferred from
// those i32 expressions, so the annotation was then compared with an `[i32; N]`
// and rejected: `let a: [u8; 2] = [1, 2]` failed with "cannot assign [i32; 2] to
// [u8; 2]" although both values fit a u8 exactly, and only the suffixed
// `[1u8, 2u8]` spelling worked. Each element is now typed at the declared
// element type before the array's element type is inferred - the same rule
// `let u: u8 = 42` uses, reached through the `[T; N]` annotation - so the array
// really is `[u8; 2]` (what the emitter needs to store i8s) rather than an i32
// array the annotation merely tolerates.
func TestArrayLitAnnotatedElementRetype(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want string // the array type the annotation must produce
	}{
		{"u8 element", "fn main() { let a: [u8; 2] = [1, 2]; println(a[0]) }", "[u8; 2]"},
		{"u32 element", "fn main() { let a: [u32; 2] = [1, 2]; println(a[0]) }", "[u32; 2]"},
		{"usize element", "fn main() { let a: [usize; 2] = [1, 2]; println(a[0]) }", "[usize; 2]"},
		{"u64 element at the type maximum", "fn main() { let a: [u64; 1] = [18446744073709551615]; println(a[0]) }", "[u64; 1]"},
		{"u16 element above a u8 range", "fn main() { let a: [u16; 2] = [1, 65535]; println(a[1]) }", "[u16; 2]"},
		{"narrowed signed element", "fn main() { let a: [i8; 2] = [-5, 127]; println(a[0]) }", "[i8; 2]"},
		{"nested annotated arrays", "fn main() { let a: [[u8; 2]; 2] = [[1, 2], [3, 4]]; println(a[0][0]) }", "[[u8; 2]; 2]"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			prog, bag := analyze(t, c.src)
			requireNoErrors(t, bag)
			al, ok := letInitInMain(t, prog, "a").(*ArrayLit)
			if !ok {
				t.Fatalf("initialiser is %T, want *ArrayLit", letInitInMain(t, prog, "a"))
			}
			if got := al.Ty.String(); got != c.want {
				t.Fatalf("array type = %s, want %s", got, c.want)
			}
		})
	}
}

// TestArrayLitAnnotatedElementOutOfRange pins that retyping an annotated
// element from the declaration does not license narrowing it: a literal the
// element type cannot represent keeps the precise range diagnostic, reported at
// the element, instead of degrading to the "cannot assign [i32; N] to [uN; N]"
// element-mismatch message the retyping replaces.
func TestArrayLitAnnotatedElementOutOfRange(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want string
	}{
		{"above u8", "fn main() { let a: [u8; 2] = [256, 1]; println(a[0]) }", "integer literal 256 does not fit in u8"},
		{"negative into u8", "fn main() { let a: [u8; 2] = [-1, 1]; println(a[0]) }", "integer literal -1 does not fit in u8"},
		{"above u32", "fn main() { let a: [u32; 2] = [5000000000, 1]; println(a[0]) }", "integer literal 5000000000 does not fit in u32"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, bag := analyze(t, c.src)
			if !bag.HasErrors() {
				t.Fatal("expected a literal-fit error, got none")
			}
			for _, d := range bag.Errors() {
				if strings.Contains(d.Message, c.want) {
					return
				}
			}
			t.Fatalf("expected %q, got: %v", c.want, bag.Errors())
		})
	}
}

// TestArrayRepeatLiteralType pins the type of the repeat form `[val; count]`.
//
// The count is part of the array's type (`[T; count]`), so the checker has to
// read it from the literal itself. Every count but an integer literal has no
// length to give the array; the checker used to fall back to a length of zero,
// which typed `[7; k]` as `[i32; 0]` - an array no element is inside of - and
// left the annotated spelling `let r: [i32; 3] = [7; 2 + 1]` to fail in the
// backend with "'%arrval.3' defined with type '[0 x i32]' but expected
// '[3 x i32]'". The rejected counts are pinned by
// TestArrayRepeatCountMustBeConstant.
func TestArrayRepeatLiteralType(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want string // the array type the repeat form must produce
	}{
		{
			"unannotated count",
			"fn main() { let r = [7; 3]; println(r[0]) }",
			"[i32; 3]",
		},
		{
			"annotated element type",
			"fn main() { let r: [u8; 2] = [7; 2]; println(r[0]) }",
			"[u8; 2]",
		},
		{
			"zero count",
			"fn main() { let r = [9; 0]; println(r.len()) }",
			"[i32; 0]",
		},
		{
			"count written as a suffixed literal",
			"fn main() { let r = [7; 3u8]; println(r[0]) }",
			"[i32; 3]",
		},
		{
			// A count written as arithmetic over literals is a compile-time
			// integer exactly as a named `const` is: the same folder a `const`
			// initializer uses reduces it, so `[7; 2 + 1]` is an `[i32; 3]`.
			// It used to be E-CALL-071 while `const N: i32 = 3; [7; N]` worked,
			// which made two spellings of one count disagree.
			"count written as arithmetic",
			"fn main() { let r = [7; 2 + 1]; println(r[0]) }",
			"[i32; 3]",
		},
		{
			"count written as a shift",
			"fn main() { let r = [7; 1 << 2]; println(r[0]) }",
			"[i32; 4]",
		},
		{
			"annotated count written as arithmetic",
			"fn main() { let r: [i32; 3] = [7; 2 + 1]; println(r[2]) }",
			"[i32; 3]",
		},
		{
			"non-integer element",
			"fn main() { let r = [\"x\"; 2]; println(r[0]) }",
			"[&str; 2]",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			prog, bag := analyze(t, c.src)
			requireNoErrors(t, bag)
			al, ok := letInitInMain(t, prog, "r").(*ArrayLit)
			if !ok {
				t.Fatalf("initialiser is %T, want *ArrayLit", letInitInMain(t, prog, "r"))
			}
			if got := al.Ty.String(); got != c.want {
				t.Fatalf("array type = %s, want %s", got, c.want)
			}
			if al.RepeatVal == nil {
				t.Fatalf("RepeatVal is nil: the HIR lost the repeated value")
			}
		})
	}
}

// TestArrayRepeatCountMustBeConstant pins the rejection of every count the
// checker cannot evaluate, and that the annotated spelling reports only the
// count once instead of cascading into an assignability error as well.
func TestArrayRepeatCountMustBeConstant(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want string
		errs int
	}{
		{
			"variable count",
			"fn main() { let k = 3; let r = [7; k]; println(r[0]) }",
			"array repeat count must be an integer literal constant",
			1,
		},
		{
			"call count",
			"fn n() -> i32 { return 3 }\nfn main() { let r = [7; n()]; println(r[0]) }",
			"array repeat count must be an integer literal constant",
			1,
		},
		{
			// A comparison is not a count: it folds to a bool, and a length
			// cannot be a bool.
			"comparison count",
			"fn main() { let r = [7; 2 < 3]; println(r[0]) }",
			"array repeat count must be an integer literal constant",
			1,
		},
		{
			"negative count",
			"fn main() { let r = [7; -1]; println(r[0]) }",
			"array repeat count must not be negative",
			1,
		},
		{
			"count above the limit",
			"fn main() { let r = [1; 1048577]; println(r[0]) }",
			"array repeat count 1048577 is too large (maximum 1048576)",
			1,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, bag := analyze(t, c.src)
			requireErrorContaining(t, bag, c.want)
			if got := len(bag.Errors()); got != c.errs {
				t.Fatalf("got %d error(s), want %d: %v", got, c.errs, bag.Errors())
			}
		})
	}
}

// TestArrayLitJaggedNestedRejected pins the length half of the array-literal
// rule: a nested literal's elements must agree on their length as well as their
// element type, because an array's length is part of its type (chapter 03
// section 4.2).
//
// The element type of a comma-separated literal is inferred from the first
// element that has one and `assignable` compared only the element type, so
// `let a = [[1, 2], [3]]` type-checked cleanly (rc=0) and then died in the
// backend with
//
//	'%arrval.10' defined with type '[1 x i32]' but expected '[2 x i32]'
//
// The diagnostic names the rule and both elements rather than only the two
// rendered types, because the difference between `[i32; 1]` and `[i32; 2]` is
// exactly the sentence the reader needs.
func TestArrayLitJaggedNestedRejected(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want string
	}{
		{
			"two-element jagged literal",
			"fn main() { let a = [[1, 2], [3]]; println(a[0][0]) }",
			"an array literal's elements must all have the same type and, for a nested array, the same length: element 2 has type [i32; 1], but element 1 has type [i32; 2]",
		},
		{
			"jagged literal under a matching annotation",
			"fn main() { let a: [[i32; 2]; 2] = [[1, 2], [3]]; println(a[0][0]) }",
			"an array literal's elements must all have the same type and, for a nested array, the same length: element 2 has type [i32; 1], but element 1 has type [i32; 2]",
		},
		{
			"first element shorter than the second",
			"fn main() { let a = [[1, 2], [3, 4, 5]]; println(a[0][0]) }",
			"an array literal's elements must all have the same type and, for a nested array, the same length: element 2 has type [i32; 3], but element 1 has type [i32; 2]",
		},
		{
			"jagged element later in the literal",
			"fn main() { let a = [[1, 2], [3, 4], [5]]; println(a[0][0]) }",
			"an array literal's elements must all have the same type and, for a nested array, the same length: element 3 has type [i32; 1], but element 1 has type [i32; 2]",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			bag := checkCtorSrc(t, c.src)
			if !bag.HasErrors() {
				t.Fatalf("expected the error %q, got none", c.want)
			}
			var found bool
			for _, d := range bag.Errors() {
				if strings.Contains(d.Message, c.want) {
					found = true
				}
			}
			if !found {
				t.Fatalf("expected an error containing %q, got: %v", c.want, bag.Errors())
			}
			if code := bag.Errors()[0].Code; code != diagnostics.ECall121 {
				t.Fatalf("Code = %s, want %s (a length disagreement is not the generic element-type mismatch)", code, diagnostics.ECall121)
			}
		})
	}
}

// TestArrayLitNestedDifferentTypesKeepsTheElementMismatch pins that a nested
// literal whose elements differ in *type* keeps the element-type diagnostic:
// reporting the length rule there would name the wrong rule.
func TestArrayLitNestedDifferentTypesKeepsTheElementMismatch(t *testing.T) {
	bag := checkCtorSrc(t, "fn main() { let a = [[\"a\"], [1]]; println(a[0][0]) }")
	requireErrorContaining(t, bag, "type mismatch in array literal: element 2 has type [i32; 1], but the array's element type is [&str; 1]")
	for _, d := range bag.Errors() {
		if d.Code == diagnostics.ECall121 {
			t.Fatalf("a nested type mismatch was reported as a length disagreement: %v", d)
		}
	}
}

// TestArrayLitNestedSameLengthAccepted is the positive companion: a nested
// literal whose elements agree on both the element type and the length stays
// legal, annotated or not, and its elements keep the expected type.
func TestArrayLitNestedSameLengthAccepted(t *testing.T) {
	srcs := []struct {
		name string
		src  string
	}{
		{
			"inferred",
			"fn main() { let a = [[1, 2], [3, 4]]; println(a[1][0]) }",
		},
		{
			"annotated",
			"fn main() { let a: [[i32; 2]; 2] = [[1, 2], [3, 4]]; println(a[0][1]) }",
		},
		{
			"three levels",
			"fn main() { let a = [[[1], [2]], [[3], [4]]]; println(a[1][0][0]) }",
		},
	}
	for _, c := range srcs {
		t.Run(c.name, func(t *testing.T) {
			_, bag := analyze(t, c.src)
			requireNoErrors(t, bag)
		})
	}
}

// TestArrayLengthIsPartOfTheTypeOutsideALiteral pins the same rule at the
// positions that are not array literals: an array of a different length is not
// assignable to a declared array type, whether it is named directly or reached
// through a Vec's element type.
//
// `assignable` compared array element types only, so these programs passed the
// checker and then failed in llc on a value of the wrong LLVM type
// ("'%ld.11' defined with type '[1 x [3 x i32]]' but expected '[1 x [2 x i32]]'").
func TestArrayLengthIsPartOfTheTypeOutsideALiteral(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want string
	}{
		{
			"declared array from a longer one",
			"fn main() { let three: [i32; 3] = [1, 2, 3]; let two: [i32; 2] = three; println(two[0]) }",
			"cannot assign [i32; 3] to [i32; 2]",
		},
		{
			"nested array through an outer array",
			"fn main() { let v3: [[i32; 3]; 1] = [[1, 2, 3]]; let v2: [[i32; 2]; 1] = v3; println(v2[0][0]) }",
			"cannot assign [[i32; 3]; 1] to [[i32; 2]; 1]",
		},
		{
			"array element of a Vec",
			"fn main() { let v3: Vec<[i32; 3]> = Vec::new(); let v2: Vec<[i32; 2]> = v3; println(len(v2)) }",
			"cannot assign Vec<[i32; 3]> to Vec<[i32; 2]>",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, bag := analyze(t, c.src)
			requireErrorContaining(t, bag, c.want)
		})
	}
}
