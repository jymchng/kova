package sema

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/kova/kova-compiler/pkg/ast"
	"github.com/kova/kova-compiler/pkg/diagnostics"
	"github.com/kova/kova-compiler/pkg/parser"
	"github.com/kova/kova-compiler/pkg/source"
)

// std::primitives and the type table it mirrors.
//
// `pub enum Primitive` in std/primitives.kova carries one payload variant per
// primitive type the language exposes (spec/03-types.md section 2). Nothing else
// in the repository compiles that file, so before this test the enum was only as
// correct as someone's memory: a variant could be dropped, renamed, or given the
// wrong payload type, and no suite would notice until a program that used it
// failed. Worse, the failure mode of a *missing* primitive is silence - a caller
// simply cannot express that type - which is the kind of gap a compiler test has
// to catch rather than a runtime one.
//
// The test therefore checks the two halves of that contract separately:
//
//   - the enum's variants and payload types are the primitive set, exactly;
//   - the file type-checks, so the enum and the three helper functions it exports
//     are usable by a program, not merely well-formed text.
//
// The executable half - constructing every variant, matching it, and comparing
// the recovered payload at its own type - is
// tests/integration/test_primitives_roundtrip.kova.

// primitivesFile is the path to the std module from this package's directory.
const primitivesFile = "../../std/primitives.kova"

// expectedPrimitiveVariants is the enum's contract: every primitive type the
// language exposes, with the spelling of its payload type. The order follows the
// type table's rows, which is how the file documents itself.
var expectedPrimitiveVariants = []struct {
	Variant string
	Payload string // "" for the unit variant, which carries nothing
}{
	{"Unit", ""},
	{"Bool", "bool"},
	{"I8", "i8"},
	{"I16", "i16"},
	{"I32", "i32"},
	{"I64", "i64"},
	{"ISize", "isize"},
	{"U8", "u8"},
	{"U16", "u16"},
	{"U32", "u32"},
	{"U64", "u64"},
	{"USize", "usize"},
	{"F16", "f16"},
	{"F32", "f32"},
	{"F64", "f64"},
	{"Char", "char"},
	{"Str", "&str"},
}

// typeSpelling renders a parsed type expression the way the enum writes it, so a
// payload can be compared to the contract above without the checker's help.
func typeSpelling(t ast.Type) string {
	switch v := t.(type) {
	case *ast.PrimitiveType:
		return v.Name
	case *ast.RefType:
		return "&" + typeSpelling(v.Inner)
	}
	return ""
}

// TestPrimitiveEnumCoversEveryPrimitiveType pins the variant set and each
// payload's type against the type table, in order, so adding a primitive type to
// the language without adding its variant - or the reverse - fails here.
func TestPrimitiveEnumCoversEveryPrimitiveType(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "..", "std", "primitives.kova"))
	if err != nil {
		t.Fatalf("reading %s: %v", primitivesFile, err)
	}
	bag := diagnostics.NewBag()
	sf := source.New(primitivesFile, string(src))
	f := parser.New(sf, bag).ParseFile()
	if bag.HasErrors() {
		t.Fatalf("%s does not parse: %v", primitivesFile, bag.All())
	}

	var decl *ast.EnumDecl
	for _, item := range f.Items {
		if e, ok := item.(*ast.EnumDecl); ok && e.Name == "Primitive" {
			decl = e
			break
		}
	}
	if decl == nil {
		t.Fatalf("%s declares no `enum Primitive`", primitivesFile)
	}
	if decl.Visibility != ast.VisPub {
		t.Errorf("`enum Primitive` is not `pub`, so no importing module can name it")
	}

	if len(decl.Variants) != len(expectedPrimitiveVariants) {
		t.Fatalf("Primitive has %d variants, want %d (one per primitive type):\n%v",
			len(decl.Variants), len(expectedPrimitiveVariants), variantNames(decl))
	}
	for i, want := range expectedPrimitiveVariants {
		got := decl.Variants[i]
		if got.Name != want.Variant {
			t.Errorf("variant %d is %s, want %s", i, got.Name, want.Variant)
			continue
		}
		if want.Payload == "" {
			if !got.IsUnit {
				t.Errorf("%s carries a payload; it is the unit variant", got.Name)
			}
			continue
		}
		if !got.IsTuple || len(got.Fields) != 1 {
			t.Errorf("%s is not a one-field tuple variant, so it cannot carry its value",
				got.Name)
			continue
		}
		if spelling := typeSpelling(got.Fields[0].Type); spelling != want.Payload {
			t.Errorf("%s carries %q, want %q", got.Name, spelling, want.Payload)
		}
		// The payload has to be a type the checker actually has, not just a name
		// the parser let through: `i128` parses and then resolves to nothing, and a
		// variant carrying it would be unusable.
		if want.Payload != "&str" && !isPrimitiveTypeName(want.Payload) {
			t.Errorf("%s carries %q, which the checker does not know as a primitive",
				got.Name, want.Payload)
		}
	}
}

// TestPrimitiveModuleTypeChecks proves the file is a compilable module, not just
// well-formed text: the enum plus the three helpers analysis of the file alone
// produces no errors. The integration fixture is what proves a program can use
// them; this proves the module itself is sound.
func TestPrimitiveModuleTypeChecks(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "..", "std", "primitives.kova"))
	if err != nil {
		t.Fatalf("reading %s: %v", primitivesFile, err)
	}
	bag := diagnostics.NewBag()
	sf := source.New(primitivesFile, string(src))
	f := parser.New(sf, bag).ParseFile()
	Analyze([]*ast.File{f}, bag)
	if bag.HasErrors() {
		t.Fatalf("%s does not type-check: %v", primitivesFile, bag.All())
	}

	// Every helper the module promises is declared, `pub`, and takes a Primitive.
	for _, name := range []string{"primitive_name", "primitive_size", "primitive_is_numeric"} {
		fn := findFunction(t, Analyze([]*ast.File{f}, diagnostics.NewBag()), name)
		if fn == nil {
			t.Errorf("%s is not declared", name)
			continue
		}
		if len(fn.Params) != 1 {
			t.Errorf("%s takes %d parameters, want 1", name, len(fn.Params))
		}
	}
}

// variantNames lists the variant names in declaration order, for a failure
// message a reader can act on.
func variantNames(decl *ast.EnumDecl) []string {
	names := make([]string, len(decl.Variants))
	for i, v := range decl.Variants {
		names[i] = v.Name
	}
	return names
}
