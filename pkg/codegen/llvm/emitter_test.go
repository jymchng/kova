package llvm

import (
	"testing"

	"github.com/kova/kova-compiler/pkg/sema"
)

func TestIsPrimitive(t *testing.T) {
	primitives := []string{"bool", "i8", "i16", "i32", "i64", "isize",
		"u8", "u16", "u32", "u64", "usize",
		"f16", "f32", "f64", "char", "str", "String"}
	for _, p := range primitives {
		if !isPrimitive(p) {
			t.Errorf("isPrimitive(%q) should be true", p)
		}
	}
	nonPrimitives := []string{"Vec", "HashMap", "Point", "MyStruct", "Animal", "Fn"}
	for _, p := range nonPrimitives {
		if isPrimitive(p) {
			t.Errorf("isPrimitive(%q) should be false", p)
		}
	}
}

func TestSanitize(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"abc", "abc"},
		{"ABC123", "ABC123"},
		{"foo::bar", "foo__bar"},
		{"foo.bar", "foo_bar"},
		{"foo-bar", "foo_bar"},
		{"foo+bar", "foo_bar"},
		{"", ""},
		{"a_b_c", "a_b_c"},
	}
	for _, c := range cases {
		if got := sanitize(c.in); got != c.want {
			t.Errorf("sanitize(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestLLVMTypeSizeAlign(t *testing.T) {
	cases := []struct {
		ty        string
		wantSize  int64
		wantAlign int64
	}{
		{"i1", 1, 1},
		{"i8", 1, 1},
		{"i16", 2, 2},
		{"i32", 4, 4},
		{"i64", 8, 8},
	}
	for _, c := range cases {
		size, align := llvmTypeSizeAlign(c.ty)
		if size != c.wantSize || align != c.wantAlign {
			t.Errorf("llvmTypeSizeAlign(%q) = (%d, %d), want (%d, %d)",
				c.ty, size, align, c.wantSize, c.wantAlign)
		}
	}
}

func TestSizeOfStruct(t *testing.T) {
	// Empty struct returns 1 (LLVM requires non-zero size for allocation).
	if size := sizeOfStruct(nil); size != 1 {
		t.Errorf("sizeOfStruct(nil) = %d, want 1 (LLVM minimum)", size)
	}
	// Struct with one i32 field
	fields := []asyncField{{Name: "x", Ty: "i32"}}
	if size := sizeOfStruct(fields); size < 4 {
		t.Errorf("sizeOfStruct(i32) = %d, want >= 4", size)
	}
	// Struct with multiple fields
	fields = []asyncField{
		{Name: "a", Ty: "i32"},
		{Name: "b", Ty: "i32"},
		{Name: "c", Ty: "i64"},
	}
	if size := sizeOfStruct(fields); size < 16 {
		t.Errorf("sizeOfStruct(i32, i32, i64) = %d, want >= 16", size)
	}
}

func TestVtableMethodCount(t *testing.T) {
	// nil trait
	if n := vtableMethodCount(nil); n != 0 {
		t.Errorf("vtableMethodCount(nil) = %d, want 0", n)
	}
	// Trait with methods
	trait := &sema.NamedType{
		Kind: sema.NamedTrait,
		Name: "Foo",
		Methods: []*sema.Function{
			{Name: "a"},
			{Name: "b"},
			{Name: "c"},
		},
	}
	if n := vtableMethodCount(trait); n != 3 {
		t.Errorf("vtableMethodCount(3 methods) = %d, want 3", n)
	}
}

func TestNewEmitter(t *testing.T) {
	// New should return a non-nil Emitter with initialized maps
	e := New(&sema.Program{})
	if e == nil {
		t.Fatal("New returned nil")
	}
	if e.emittedClosures == nil {
		t.Error("emittedClosures not initialized")
	}
	if e.fnTraitVtables == nil {
		t.Error("fnTraitVtables not initialized")
	}
	if e.closureToFnSites == nil {
		t.Error("closureToFnSites not initialized")
	}
}

func TestFresh(t *testing.T) {
	e := New(&sema.Program{})
	e.cur = &funcCtx{}
	e.newBB("entry")
	r1 := e.fresh("test")
	r2 := e.fresh("test")
	if r1 == r2 {
		t.Errorf("fresh should return unique names, got %s twice", r1)
	}
}
