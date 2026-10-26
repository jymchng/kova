package parser

import (
	"testing"

	"github.com/kova/kova-compiler/pkg/ast"
	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// Tests for parsing `with` (PRD p3-09).
//
// The grammar is one shape - `with [mut] name = expr (, [mut] name = expr)*
// { body }` - so these pin the shape and the two structural mistakes worth
// catching before the checker ever sees the node: a binding that is not
// `name = expr`, and a `with` that binds nothing.

// parseWithStmt parses src as a single statement inside main and returns it.
func parseWithStmt(t *testing.T, src string) (*ast.WithStmt, *diagnostics.Bag) {
	t.Helper()
	f, bag := parse(t, "fn main() {\n"+src+"\n}\n")
	for _, item := range f.Items {
		fn, ok := item.(*ast.FnDecl)
		if !ok || fn.Body == nil || len(fn.Body.Stmts) == 0 {
			continue
		}
		if ws, ok := fn.Body.Stmts[0].(*ast.WithStmt); ok {
			return ws, bag
		}
	}
	t.Fatalf("no *ast.WithStmt parsed from %q; diagnostics: %v", src, bag.All())
	return nil, bag
}

// hasDiag reports whether the bag holds a diagnostic with the given code.
func hasDiag(bag *diagnostics.Bag, code diagnostics.Code) bool {
	for _, d := range bag.All() {
		if d.Code == code {
			return true
		}
	}
	return false
}

// TestParseWithSingleBinding is the base form from PRD section 7.
func TestParseWithSingleBinding(t *testing.T) {
	ws, bag := parseWithStmt(t, `with f = open("data.txt") {
    println("body")
}`)
	if bag.HasErrors() {
		t.Fatalf("unexpected diagnostics: %v", bag.All())
	}
	if len(ws.Bindings) != 1 {
		t.Fatalf("got %d binding(s), want 1", len(ws.Bindings))
	}
	if ws.Bindings[0].Name != "f" {
		t.Errorf("binding name = %q, want %q", ws.Bindings[0].Name, "f")
	}
	if ws.Bindings[0].Value == nil {
		t.Error("binding has no acquire expression")
	}
	if ws.Body == nil {
		t.Fatal("with has no body")
	}
}

// TestParseWithMultipleBindings is PRD section 10's "comma-separated bindings".
func TestParseWithMultipleBindings(t *testing.T) {
	ws, bag := parseWithStmt(t, `with a = first(), b = second(), c = third() {
    println("body")
}`)
	if bag.HasErrors() {
		t.Fatalf("unexpected diagnostics: %v", bag.All())
	}
	if len(ws.Bindings) != 3 {
		t.Fatalf("got %d bindings, want 3", len(ws.Bindings))
	}
	for i, want := range []string{"a", "b", "c"} {
		if ws.Bindings[i].Name != want {
			t.Errorf("binding %d = %q, want %q (source order is what makes release order meaningful)", i, ws.Bindings[i].Name, want)
		}
	}
}

// TestParseWithMutBinding: PRD section 8 allows `mut` on the binding.
func TestParseWithMutBinding(t *testing.T) {
	ws, bag := parseWithStmt(t, `with mut f = open("data.txt") {
    println("body")
}`)
	if bag.HasErrors() {
		t.Fatalf("unexpected diagnostics: %v", bag.All())
	}
	if len(ws.Bindings) != 1 {
		t.Fatalf("got %d bindings, want 1", len(ws.Bindings))
	}
	if !ws.Bindings[0].IsMut {
		t.Error("`with mut f = ..` did not record the binding as mutable")
	}
	if ws.Bindings[0].Name != "f" {
		t.Errorf("binding name = %q, want %q", ws.Bindings[0].Name, "f")
	}
}

// TestParseWithDiscardBindingIsRejected: `_` cannot name a resource, because
// cleanup calls `close` on the binding. The opposite of `catch _: E`, where
// discarding the value is exactly the point.
func TestParseWithDiscardBindingIsRejected(t *testing.T) {
	_, bag := parseWithStmt(t, `with _ = res() {
    println("body")
}`)
	if !hasDiag(bag, diagnostics.EWithParse) {
		t.Fatalf("`with _ = ..` was accepted: %v", bag.All())
	}
}

// TestParseWithNoBindingIsRejected: a `with` with no bindings would be a bare
// block wearing a keyword, and would have nothing to release.
func TestParseWithNoBindingIsRejected(t *testing.T) {
	_, bag := parseWithStmt(t, `with {
    println("body")
}`)
	if !hasDiag(bag, diagnostics.EWithParse) {
		t.Fatalf("`with { .. }` was accepted: %v", bag.All())
	}
}

// TestParseWithMissingEqualIsRejected: a binding is `name = expr`, so a missing
// `=` must be reported rather than parsed as something else.
func TestParseWithMissingEqualIsRejected(t *testing.T) {
	_, bag := parseWithStmt(t, `with f open("x") {
    println("body")
}`)
	if !bag.HasErrors() {
		t.Fatal("`with f open(\"x\")` was accepted, want an error")
	}
}

// TestParseAsyncWithIsRejectedByCode is PRD section 12's E-WITH-ASYNC: `async
// with` is named as unsupported instead of being reported as a stray `with`.
func TestParseAsyncWithIsRejectedByCode(t *testing.T) {
	_, bag := parseWithStmt(t, `async with f = open("x") {
    println("body")
}`)
	if !hasDiag(bag, diagnostics.EWithAsync) {
		t.Fatalf("`async with` did not report E-WITH-ASYNC: %v", bag.All())
	}
}

// TestParseWithBodyIsABlock: the body is a real block, so a `with` nested in a
// `with` nests as a statement inside it.
func TestParseWithBodyIsABlock(t *testing.T) {
	ws, bag := parseWithStmt(t, `with outer = first() {
    with inner = second() {
        println("deep")
    }
}`)
	if bag.HasErrors() {
		t.Fatalf("unexpected diagnostics: %v", bag.All())
	}
	if ws.Body == nil || len(ws.Body.Stmts) == 0 {
		t.Fatal("outer with has no body statements")
	}
	if _, ok := ws.Body.Stmts[0].(*ast.WithStmt); !ok {
		t.Fatalf("nested statement parsed as %T, want *ast.WithStmt", ws.Body.Stmts[0])
	}
}

// TestParseWithInValuePositionIsRejected: `with` is a statement, not the
// `WithExpr` PRD section 9 names (recorded as deviation 14), so a `with` where a
// value is required is a syntax error rather than a block that silently yields
// unit. This is the test behind that deviation, so the record cannot go stale.
func TestParseWithInValuePositionIsRejected(t *testing.T) {
	_, bag := parse(t, `fn main() {
    let x = with r = res() {
        println("body")
    }
    println(x)
}`)
	if !hasDiag(bag, diagnostics.EParse016) {
		t.Fatalf("`let x = with .. { .. }` was accepted as a value: %v", bag.All())
	}
}
