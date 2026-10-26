package parser

import (
	"testing"

	"github.com/kova/kova-compiler/pkg/ast"
)

// Tests for the two `await` spellings.
//
// PRD p4-01 section 7 writes the postfix form (`let a = fetch("a").await`);
// section 10 lists `async`/`await` as parser surface. Kova also accepts the
// prefix form, and both have to produce the same *ast.AwaitExpr so that one
// set of sema checks and one emitter path cover them.
//
// The postfix form used to be broken: `await` is a keyword that
// isKeywordUsableAsField accepts (so `input.type`-style field names keep
// working), and that branch ran first, so `.await` became a field access and
// the program was rejected with `E-CALL-109: type Future<i32> has no field
// await`. These tests pin that `.await` is an operator, not a field.

func TestParsePostfixAwait(t *testing.T) {
	f, bag := parse(t, `fn main() {
    let x = foo().await
}`)
	requireNoErrors(t, bag)
	fn := f.Items[0].(*ast.FnDecl)
	letStmt := fn.Body.Stmts[0].(*ast.LetStmt)
	aw, ok := letStmt.Init.(*ast.AwaitExpr)
	if !ok {
		t.Fatalf("expected *ast.AwaitExpr for `foo().await`, got %T", letStmt.Init)
	}
	if _, ok := aw.Inner.(*ast.CallExpr); !ok {
		t.Fatalf("expected the awaited expression to be the call, got %T", aw.Inner)
	}
}

func TestParsePrefixAwait(t *testing.T) {
	f, bag := parse(t, `fn main() {
    let x = await foo()
}`)
	requireNoErrors(t, bag)
	fn := f.Items[0].(*ast.FnDecl)
	letStmt := fn.Body.Stmts[0].(*ast.LetStmt)
	aw, ok := letStmt.Init.(*ast.AwaitExpr)
	if !ok {
		t.Fatalf("expected *ast.AwaitExpr for `await foo()`, got %T", letStmt.Init)
	}
	if _, ok := aw.Inner.(*ast.CallExpr); !ok {
		t.Fatalf("expected the awaited expression to be the call, got %T", aw.Inner)
	}
}

// TestParsePostfixAwaitThenField: the postfix operator does not swallow what
// follows it. `foo().await.field` is a field access on the awaited value, the
// same shape the prefix spelling gives.
func TestParsePostfixAwaitThenField(t *testing.T) {
	f, bag := parse(t, `fn main() {
    let x = foo().await.value
}`)
	requireNoErrors(t, bag)
	fn := f.Items[0].(*ast.FnDecl)
	letStmt := fn.Body.Stmts[0].(*ast.LetStmt)
	fe, ok := letStmt.Init.(*ast.FieldExpr)
	if !ok {
		t.Fatalf("expected *ast.FieldExpr, got %T", letStmt.Init)
	}
	if fe.Field != "value" {
		t.Fatalf("field = %q, want value", fe.Field)
	}
	if _, ok := fe.Recv.(*ast.AwaitExpr); !ok {
		t.Fatalf("expected the receiver to be the *ast.AwaitExpr, got %T", fe.Recv)
	}
}

// TestParseKeywordFieldStillWorks guards the branch the postfix form was added
// in front of: a keyword used as a field name must keep parsing as a field.
func TestParseKeywordFieldStillWorks(t *testing.T) {
	f, bag := parse(t, `fn main() {
    let x = input.type
}`)
	requireNoErrors(t, bag)
	fn := f.Items[0].(*ast.FnDecl)
	letStmt := fn.Body.Stmts[0].(*ast.LetStmt)
	fe, ok := letStmt.Init.(*ast.FieldExpr)
	if !ok {
		t.Fatalf("expected *ast.FieldExpr, got %T", letStmt.Init)
	}
	if fe.Field != "type" {
		t.Fatalf("field = %q, want type", fe.Field)
	}
}
