package parser

// Tests for `Self { field: value }`, the struct-literal spelling of an impl's
// owner type. The `Self` keyword used to be parsed as a plain identifier in
// expression position, so the `{` that follows it was never recognised as a
// literal and `return Self { v: self.v }` was rejected with
// "expected expression, found :" at the first field name.

import (
	"testing"

	"github.com/kova/kova-compiler/pkg/ast"
)

// firstImpl returns the first impl declaration of a parsed file.
func firstImpl(t *testing.T, f *ast.File) *ast.ImplDecl {
	t.Helper()
	for _, item := range f.Items {
		if im, ok := item.(*ast.ImplDecl); ok {
			return im
		}
	}
	t.Fatalf("no impl declaration in %d items", len(f.Items))
	return nil
}

// selfLitOf returns the struct literal in the first statement of the first
// method of the first impl in src.
func selfLitOf(t *testing.T, src string) *ast.StructLit {
	t.Helper()
	f, bag := parse(t, src)
	requireNoErrors(t, bag)
	fn := firstImpl(t, f).Methods[0]
	ret, ok := fn.Body.Stmts[0].(*ast.ReturnStmt)
	if !ok {
		t.Fatalf("expected *ast.ReturnStmt, got %T", fn.Body.Stmts[0])
	}
	sl, ok := ret.Value.(*ast.StructLit)
	if !ok {
		t.Fatalf("expected *ast.StructLit, got %T", ret.Value)
	}
	return sl
}

func TestParseSelfStructLiteral(t *testing.T) {
	sl := selfLitOf(t, `struct Wrapper[T] { v: T }
impl[T] Wrapper[T] {
    fn dup(self) -> Self {
        return Self { v: self.v };
    }
}`)
	if len(sl.Path) != 1 || sl.Path[0] != "Self" {
		t.Errorf("literal path = %v, want [Self]", sl.Path)
	}
	if len(sl.Fields) != 1 || sl.Fields[0].Name != "v" {
		t.Errorf("fields = %+v, want exactly one field named v", sl.Fields)
	}
}

func TestParseSelfStructLiteralMultipleFields(t *testing.T) {
	sl := selfLitOf(t, `struct Pair[T] { a: T, b: T }
impl[T] Pair[T] {
    fn swap(self) -> Self {
        return Self { a: self.b, b: self.a };
    }
}`)
	if len(sl.Fields) != 2 || sl.Fields[0].Name != "a" || sl.Fields[1].Name != "b" {
		t.Errorf("fields = %+v, want a then b", sl.Fields)
	}
}

func TestParseSelfStructLiteralEmpty(t *testing.T) {
	sl := selfLitOf(t, `struct Empty { }
impl Empty {
    fn make(self) -> Self {
        return Self { };
    }
}`)
	if len(sl.Path) != 1 || sl.Path[0] != "Self" {
		t.Errorf("literal path = %v, want [Self]", sl.Path)
	}
	if len(sl.Fields) != 0 {
		t.Errorf("fields = %+v, want none", sl.Fields)
	}
}

// A `Self` that is not followed by a struct-literal brace must keep parsing as
// an identifier, exactly as it did before this change.
func TestParseBareSelfStaysIdentifier(t *testing.T) {
	f, bag := parse(t, `fn main() {
    let a = Self;
    let b = self;
}`)
	requireNoErrors(t, bag)
	fn := f.Items[0].(*ast.FnDecl)
	for i, want := range []string{"Self", "self"} {
		init := fn.Body.Stmts[i].(*ast.LetStmt).Init
		id, ok := init.(*ast.Ident)
		if !ok {
			t.Fatalf("statement %d: expected *ast.Ident, got %T", i, init)
		}
		if len(id.Path) != 1 || id.Path[0] != want {
			t.Errorf("statement %d: path = %v, want [%s]", i, id.Path, want)
		}
	}
}

// A `Self {` whose brace does not look like a literal (`ident :` or `}`) must
// not be swallowed: `Self` stays an identifier so the enclosing construct still
// parses. This is what keeps `if x { .. }`-style blocks safe.
func TestParseSelfFollowedByNonLiteralBrace(t *testing.T) {
	f, bag := parse(t, `fn main() {
    if Self { println(1) }
}`)
	requireNoErrors(t, bag)
	fn := f.Items[0].(*ast.FnDecl)
	ifStmt, ok := fn.Body.Stmts[0].(*ast.IfStmt)
	if !ok {
		t.Fatalf("expected *ast.IfStmt, got %T", fn.Body.Stmts[0])
	}
	if _, ok := ifStmt.Cond.(*ast.Ident); !ok {
		t.Errorf("condition should be *ast.Ident, got %T", ifStmt.Cond)
	}
}
