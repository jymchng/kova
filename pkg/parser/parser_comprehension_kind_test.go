package parser

import (
	"testing"

	"github.com/kova/kova-compiler/pkg/ast"
)

// The four comprehension spellings, and the two token shapes that must keep
// meaning what they meant. The bracket decides the collection, so the parser has
// to record which bracket opened the form: a `{` is a block far more often than
// it is a comprehension, and getting the decision wrong is silent in both
// directions - a block read as a comprehension fails to type-check, and a
// comprehension read as a block is `expected expression, found for`.
//
// The runtime half is tests/integration/test_comprehension_{set,map,tuple}.kova;
// the types are pkg/sema/checker_comprehension_kinds_test.go and the lowering is
// pkg/e2e/e2e_comprehension_kinds_test.go.

// mainFnIn returns the file's first declaration, which every test here writes as
// `fn main`.
func mainFnIn(t *testing.T, f *ast.File) *ast.FnDecl {
	t.Helper()
	if len(f.Items) == 0 {
		t.Fatal("the file has no items")
	}
	fn, ok := f.Items[0].(*ast.FnDecl)
	if !ok {
		t.Fatalf("the first item is %T, want *ast.FnDecl", f.Items[0])
	}
	if fn.Body == nil {
		t.Fatalf("%s has no body", fn.Name)
	}
	return fn
}

// comprehensionIn returns the ComprehensionExpr the i-th `let` in `fn main`
// initializes.
func comprehensionIn(t *testing.T, f *ast.File, i int) *ast.ComprehensionExpr {
	t.Helper()
	fn := mainFnIn(t, f)
	if i >= len(fn.Body.Stmts) {
		t.Fatalf("main has %d statements, want at least %d", len(fn.Body.Stmts), i+1)
	}
	ls, ok := fn.Body.Stmts[i].(*ast.LetStmt)
	if !ok {
		t.Fatalf("statement %d is %T, want *ast.LetStmt", i, fn.Body.Stmts[i])
	}
	ce, ok := ls.Init.(*ast.ComprehensionExpr)
	if !ok {
		t.Fatalf("statement %d initializes to %T, want *ast.ComprehensionExpr", i, ls.Init)
	}
	return ce
}

// TestComprehensionBracketDecidesTheKind pins all four spellings to their kind,
// which is the one decision every later stage reads instead of re-deriving the
// collection from the result type.
func TestComprehensionBracketDecidesTheKind(t *testing.T) {
	f, bag := parse(t, `fn main() {
    let a = [x for x in xs]
    let b = {x for x in xs}
    let c = {x: x * 2 for x in xs}
    let d = (x for x in xs)
}
`)
	requireNoErrors(t, bag)
	want := []ast.ComprehensionKind{ast.CompList, ast.CompSet, ast.CompMap, ast.CompTuple}
	for i, k := range want {
		if got := comprehensionIn(t, f, i).Kind; got != k {
			t.Errorf("statement %d's comprehension has kind %v (%s), want %v",
				i, got, got, k)
		}
	}
	// Only the map form carries a key expression; a paragraph of code that read
	// it unconditionally would key a set by an expression nobody wrote.
	if k := comprehensionIn(t, f, 2).Key; k == nil {
		t.Error("the map form has no key expression")
	}
	for _, i := range []int{0, 1, 3} {
		if k := comprehensionIn(t, f, i).Key; k != nil {
			t.Errorf("statement %d's %v comprehension has a key expression",
				i, comprehensionIn(t, f, i).Kind)
		}
	}
	// The clause list is what the kind does not change: every spelling parses the
	// same `for .. if` shape.
	for i := 0; i < 4; i++ {
		if n := len(comprehensionIn(t, f, i).Clauses); n != 1 {
			t.Errorf("statement %d's comprehension has %d clauses, want 1", i, n)
		}
	}
}

// TestBraceFormsKeepTheBlockMeaning pins the other side of the brace decision:
// a `{` whose first token is `for` opens a block holding a loop, and a `{` with a
// statement separator before any `for` is a block too. Both must parse as
// *ast.Block, not as a comprehension.
func TestBraceFormsKeepTheBlockMeaning(t *testing.T) {
	f, bag := parse(t, `fn main() {
    let a = { for x in xs { y } }
    let b = { g(); for x in xs { y } }
}
`)
	if bag.HasErrors() {
		t.Fatalf("a block holding a loop no longer parses: %v", bag.All())
	}
	for i := 0; i < 2; i++ {
		fn := mainFnIn(t, f)
		ls := fn.Body.Stmts[i].(*ast.LetStmt)
		if _, isComp := ls.Init.(*ast.ComprehensionExpr); isComp {
			t.Errorf("statement %d's brace was read as a comprehension, but its "+
				"first statement is not a value expression", i)
		}
	}
}

// TestParenthesisedExpressionIsNotATupleComprehension pins that grouping parens
// still group: only `( expr for` is the tuple form, because `for` is not an
// infix operator and nothing else in the language has that shape.
func TestParenthesisedExpressionIsNotATupleComprehension(t *testing.T) {
	f, bag := parse(t, `fn main() {
    let a = (1 + 2) * 3
    let b = (x)
}
`)
	requireNoErrors(t, bag)
	fn := mainFnIn(t, f)
	for i := 0; i < 2; i++ {
		ls := fn.Body.Stmts[i].(*ast.LetStmt)
		if _, isComp := ls.Init.(*ast.ComprehensionExpr); isComp {
			t.Errorf("statement %d's grouping paren was read as a tuple comprehension", i)
		}
	}
}
