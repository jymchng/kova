package parser

import (
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/ast"
)

// Tests for the `const` item's surface syntax.
//
// The type annotation is optional, like `let`'s: `const N = 3` infers the type
// from the initializer. Requiring the annotation used to reject the natural
// spelling with "expected ':', found =" at the `=`, for no reason - the two
// forms disagreed with `let` and nothing in the language needed the annotation
// to be mandatory.
//
// A `const` written inside a block is an item in a position that has no item
// list, so it is reported at the declaration (naming `let` as the fix) and
// consumed for recovery, instead of being parsed as an expression and failing
// with "expected expression, found const".

// TestParseConstAnnotated pins the annotated spelling and that both the type and
// the value are kept.
func TestParseConstAnnotated(t *testing.T) {
	f, bag := parse(t, `const MAX: i32 = 100;`)
	requireNoErrors(t, bag)
	if len(f.Items) != 1 {
		t.Fatalf("expected 1 item, got %d", len(f.Items))
	}
	cd, ok := f.Items[0].(*ast.ConstDecl)
	if !ok {
		t.Fatalf("item is %T, want *ast.ConstDecl", f.Items[0])
	}
	if cd.Name != "MAX" {
		t.Errorf("const name = %q, want %q", cd.Name, "MAX")
	}
	if cd.Type == nil {
		t.Error("annotated const has no type")
	}
	if cd.Value == nil {
		t.Error("const has no initializer")
	}
	if cd.IsComptime {
		t.Error("a plain const must not be marked comptime")
	}
}

// TestParseConstWithoutAnnotation pins that the annotation is optional.
func TestParseConstWithoutAnnotation(t *testing.T) {
	f, bag := parse(t, `const MAX = 100;`)
	requireNoErrors(t, bag)
	cd, ok := f.Items[0].(*ast.ConstDecl)
	if !ok {
		t.Fatalf("item is %T, want *ast.ConstDecl", f.Items[0])
	}
	if cd.Type != nil {
		t.Errorf("unannotated const has type %v, want none", cd.Type)
	}
	if cd.Value == nil {
		t.Error("unannotated const has no initializer")
	}
}

// TestParseConstStatementPositionRejected pins the diagnostic at the declaration
// and that the rest of the block still parses (recovery).
func TestParseConstStatementPositionRejected(t *testing.T) {
	f, bag := parse(t, `fn main() { const N: i32 = 3; println(N) }`)
	if !bag.HasErrors() {
		t.Fatal("expected an error for a statement-position const")
	}
	var found bool
	for _, d := range bag.Errors() {
		if strings.Contains(d.Message, "only allowed at item level; use `let`") {
			found = true
		}
	}
	if !found {
		t.Fatalf("missing the item-level diagnostic, got: %v", bag.Errors())
	}
	// Recovery: the following statement must still be parsed, so the block has
	// one statement (the println) and no cascade of unrelated errors.
	fn, ok := f.Items[0].(*ast.FnDecl)
	if !ok {
		t.Fatalf("item is %T, want *ast.FnDecl", f.Items[0])
	}
	if fn.Body == nil || len(fn.Body.Stmts) != 1 {
		t.Fatalf("body has %d statements, want 1 (the println)", len(fn.Body.Stmts))
	}
	for _, d := range bag.Errors() {
		if strings.Contains(d.Message, "expected expression") {
			t.Errorf("cascading parse error: %s", d.Message)
		}
	}
}

// TestParseComptimeConstStillParses pins that `comptime const` keeps its
// spelling (the comptime machinery consumes it; the const pre-pass leaves it
// alone).
func TestParseComptimeConstStillParses(t *testing.T) {
	f, bag := parse(t, `comptime const N: i32 = 3;`)
	requireNoErrors(t, bag)
	cd, ok := f.Items[0].(*ast.ConstDecl)
	if !ok {
		t.Fatalf("item is %T, want *ast.ConstDecl", f.Items[0])
	}
	if !cd.IsComptime {
		t.Error("comptime const is not marked IsComptime")
	}
}
