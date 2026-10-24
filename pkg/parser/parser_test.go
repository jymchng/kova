package parser

import (
	"testing"

	"github.com/kova/kova-compiler/pkg/ast"
	"github.com/kova/kova-compiler/pkg/diagnostics"
	"github.com/kova/kova-compiler/pkg/source"
)

// parse is the shared test helper. It builds a fresh Parser over the supplied
// source text and returns the parsed File root. Any lexer / parser errors
// flow into the diagnostics bag, which callers can inspect via the returned
// bag (or simply by asserting on the AST shape).
func parse(t *testing.T, src string) (*ast.File, *diagnostics.Bag) {
	t.Helper()
	bag := diagnostics.NewBag()
	sf := source.New("<test>", src)
	p := New(sf, bag)
	return p.ParseFile(), bag
}

// requireNoErrors fails the test immediately if the bag contains any error
// diagnostics. Useful for tests that are checking AST shape rather than
// reporting recovery behavior.
func requireNoErrors(t *testing.T, bag *diagnostics.Bag) {
	t.Helper()
	if bag.HasErrors() {
		t.Fatalf("expected no errors, got: %v", bag.All())
	}
}

// firstItem returns the first top-level item of a parsed file, failing the
// test if the file is empty.
func firstItem(t *testing.T, f *ast.File) ast.Item {
	t.Helper()
	if len(f.Items) == 0 {
		t.Fatalf("expected at least one top-level item, got 0")
	}
	return f.Items[0]
}

// TestParser_FnDecl verifies that `fn main() { ... }` parses into an FnDecl
// with the expected name, zero parameters, and a non-nil body.
func TestParser_FnDecl(t *testing.T) {
	f, bag := parse(t, `fn main() { println("hi"); }`)
	requireNoErrors(t, bag)
	fn, ok := firstItem(t, f).(*ast.FnDecl)
	if !ok {
		t.Fatalf("first item is %T, want *ast.FnDecl", f.Items[0])
	}
	if fn.Name != "main" {
		t.Fatalf("fn name = %q, want %q", fn.Name, "main")
	}
	if len(fn.Params) != 0 {
		t.Fatalf("expected 0 params, got %d", len(fn.Params))
	}
	if fn.Body == nil {
		t.Fatalf("fn body is nil")
	}
	if len(fn.Body.Stmts) != 1 {
		t.Fatalf("expected 1 stmt in body, got %d", len(fn.Body.Stmts))
	}
}

// TestParser_StructDecl verifies that `struct Point { x: i32, y: i32 }`
// parses into a StructDecl with two fields named `x` and `y`.
func TestParser_StructDecl(t *testing.T) {
	f, bag := parse(t, `struct Point { x: i32, y: i32 }`)
	requireNoErrors(t, bag)
	sd, ok := firstItem(t, f).(*ast.StructDecl)
	if !ok {
		t.Fatalf("first item is %T, want *ast.StructDecl", f.Items[0])
	}
	if sd.Name != "Point" {
		t.Fatalf("struct name = %q, want %q", sd.Name, "Point")
	}
	if len(sd.Fields) != 2 {
		t.Fatalf("expected 2 fields, got %d", len(sd.Fields))
	}
	wantFields := []string{"x", "y"}
	for i, want := range wantFields {
		if sd.Fields[i].Name != want {
			t.Fatalf("field %d name = %q, want %q", i, sd.Fields[i].Name, want)
		}
	}
}

// TestParser_EnumDecl verifies that `enum Color { Red, Green, Blue }`
// parses into an EnumDecl with three variants.
func TestParser_EnumDecl(t *testing.T) {
	f, bag := parse(t, `enum Color { Red, Green, Blue }`)
	requireNoErrors(t, bag)
	ed, ok := firstItem(t, f).(*ast.EnumDecl)
	if !ok {
		t.Fatalf("first item is %T, want *ast.EnumDecl", f.Items[0])
	}
	if ed.Name != "Color" {
		t.Fatalf("enum name = %q, want %q", ed.Name, "Color")
	}
	if len(ed.Variants) != 3 {
		t.Fatalf("expected 3 variants, got %d", len(ed.Variants))
	}
	wantVariants := []string{"Red", "Green", "Blue"}
	for i, want := range wantVariants {
		if ed.Variants[i].Name != want {
			t.Fatalf("variant %d name = %q, want %q", i, ed.Variants[i].Name, want)
		}
	}
}

// TestParser_LetStmtWithType verifies that `let x: i32 = 10;` parses into a
// LetStmt carrying both an explicit type annotation and an initializer.
func TestParser_LetStmtWithType(t *testing.T) {
	f, bag := parse(t, `fn f() { let x: i32 = 10; }`)
	requireNoErrors(t, bag)
	fn := firstItem(t, f).(*ast.FnDecl)
	if len(fn.Body.Stmts) != 1 {
		t.Fatalf("expected 1 stmt in body, got %d", len(fn.Body.Stmts))
	}
	ls, ok := fn.Body.Stmts[0].(*ast.LetStmt)
	if !ok {
		t.Fatalf("stmt is %T, want *ast.LetStmt", fn.Body.Stmts[0])
	}
	if ls.Type == nil {
		t.Fatalf("let stmt type annotation is nil")
	}
	if pt, ok := ls.Type.(*ast.PrimitiveType); !ok || pt.Name != "i32" {
		t.Fatalf("let stmt type = %#v, want PrimitiveType{i32}", ls.Type)
	}
	if ls.Init == nil {
		t.Fatalf("let stmt init is nil")
	}
	if il, ok := ls.Init.(*ast.IntLit); !ok {
		t.Fatalf("init is %T, want *ast.IntLit", ls.Init)
	} else if il.Value != 10 {
		t.Fatalf("init value = %d, want 10", il.Value)
	}
}

// TestParser_MatchExpr verifies that a match expression parses into a
// MatchExpr with the correct scrutinee and the expected number of arms.
func TestParser_MatchExpr(t *testing.T) {
	src := `fn f(n: i32) { let r = match n { 0 => "zero", _ => "many" }; }`
	f, bag := parse(t, src)
	requireNoErrors(t, bag)
	fn := firstItem(t, f).(*ast.FnDecl)
	if len(fn.Body.Stmts) != 1 {
		t.Fatalf("expected 1 stmt in body, got %d", len(fn.Body.Stmts))
	}
	ls, ok := fn.Body.Stmts[0].(*ast.LetStmt)
	if !ok {
		t.Fatalf("stmt is %T, want *ast.LetStmt", fn.Body.Stmts[0])
	}
	me, ok := ls.Init.(*ast.MatchExpr)
	if !ok {
		t.Fatalf("let init is %T, want *ast.MatchExpr", ls.Init)
	}
	if me.Scrutinee == nil {
		t.Fatalf("match scrutinee is nil")
	}
	if len(me.Arms) != 2 {
		t.Fatalf("expected 2 match arms, got %d", len(me.Arms))
	}
}

// TestParser_InterpString verifies that an f"Hello {name}!" literal parses
// into an InterpString with exactly three parts: literal "Hello ", an
// embedded expression for `name`, and literal "!".
func TestParser_InterpString(t *testing.T) {
	src := `fn f() { let s = f"Hello {name}!"; }`
	f, bag := parse(t, src)
	requireNoErrors(t, bag)
	fn := firstItem(t, f).(*ast.FnDecl)
	ls := fn.Body.Stmts[0].(*ast.LetStmt)
	is, ok := ls.Init.(*ast.InterpString)
	if !ok {
		t.Fatalf("let init is %T, want *ast.InterpString", ls.Init)
	}
	if len(is.Parts) != 3 {
		t.Fatalf("expected 3 interp parts, got %d", len(is.Parts))
	}
	// Part 0: literal "Hello "
	if is.Parts[0].IsExpr {
		t.Fatalf("part 0 should be a literal, got expression")
	}
	if want := "Hello "; is.Parts[0].Text != want {
		t.Fatalf("part 0 text = %q, want %q", is.Parts[0].Text, want)
	}
	// Part 1: embedded expression
	if !is.Parts[1].IsExpr {
		t.Fatalf("part 1 should be an expression, got literal %q", is.Parts[1].Text)
	}
	if is.Parts[1].Expr == nil {
		t.Fatalf("part 1 expression is nil")
	}
	// Part 2: literal "!"
	if is.Parts[2].IsExpr {
		t.Fatalf("part 2 should be a literal, got expression")
	}
	if want := "!"; is.Parts[2].Text != want {
		t.Fatalf("part 2 text = %q, want %q", is.Parts[2].Text, want)
	}
}

// TestParser_AttributeStruct verifies that `@attribute struct Foo {}`
// parses into a StructDecl with IsAttribute set to true.
func TestParser_AttributeStruct(t *testing.T) {
	f, bag := parse(t, `@attribute struct Foo {}`)
	requireNoErrors(t, bag)
	sd, ok := firstItem(t, f).(*ast.StructDecl)
	if !ok {
		t.Fatalf("first item is %T, want *ast.StructDecl", f.Items[0])
	}
	if !sd.IsAttribute {
		t.Fatalf("expected IsAttribute=true, got false")
	}
	if sd.Name != "Foo" {
		t.Fatalf("struct name = %q, want %q", sd.Name, "Foo")
	}
	if len(sd.Fields) != 0 {
		t.Fatalf("expected 0 fields, got %d", len(sd.Fields))
	}
}

// TestParser_ImplDecl verifies that `impl Point { fn new(...) {...} }`
// parses into an ImplDecl with exactly one method.
func TestParser_ImplDecl(t *testing.T) {
	src := `impl Point { fn new(x: i32, y: i32) -> Point { return Point { x: x, y: y }; } }`
	f, bag := parse(t, src)
	requireNoErrors(t, bag)
	id, ok := firstItem(t, f).(*ast.ImplDecl)
	if !ok {
		t.Fatalf("first item is %T, want *ast.ImplDecl", f.Items[0])
	}
	if id.Type == nil {
		t.Fatalf("impl type is nil")
	}
	if len(id.Methods) != 1 {
		t.Fatalf("expected 1 method, got %d", len(id.Methods))
	}
	m := id.Methods[0]
	if m.Name != "new" {
		t.Fatalf("method name = %q, want %q", m.Name, "new")
	}
	if len(m.Params) != 2 {
		t.Fatalf("expected 2 params, got %d", len(m.Params))
	}
	if m.Body == nil {
		t.Fatalf("method body is nil")
	}
}

// TestParser_LetStmtNoType verifies that `let x = 10;` (without a type
// annotation) still parses into a LetStmt whose Type field is nil and whose
// Init is set.
func TestParser_LetStmtNoType(t *testing.T) {
	f, bag := parse(t, `fn f() { let x = 10; }`)
	requireNoErrors(t, bag)
	fn := firstItem(t, f).(*ast.FnDecl)
	ls, ok := fn.Body.Stmts[0].(*ast.LetStmt)
	if !ok {
		t.Fatalf("stmt is %T, want *ast.LetStmt", fn.Body.Stmts[0])
	}
	if ls.Type != nil {
		t.Fatalf("expected nil type, got %#v", ls.Type)
	}
	if ls.Init == nil {
		t.Fatalf("init is nil")
	}
}

// TestParser_AsyncFn verifies that `async fn` parses with IsAsync=true.
func TestParser_AsyncFn(t *testing.T) {
	f, bag := parse(t, `async fn greet(name: &str) { println(name); }`)
	requireNoErrors(t, bag)
	fn, ok := firstItem(t, f).(*ast.FnDecl)
	if !ok {
		t.Fatalf("first item is %T, want *ast.FnDecl", f.Items[0])
	}
	if !fn.IsAsync {
		t.Fatalf("expected IsAsync=true, got false")
	}
	if fn.Name != "greet" {
		t.Fatalf("fn name = %q, want %q", fn.Name, "greet")
	}
}

// TestParser_EnumTupleVariant verifies that tuple-style enum variants
// `Color::RGB(u8, u8, u8)` parse with IsTuple set and three field types.
func TestParser_EnumTupleVariant(t *testing.T) {
	f, bag := parse(t, `enum Color { RGB(u8, u8, u8), CMYK(u8, u8, u8, u8) }`)
	requireNoErrors(t, bag)
	ed, ok := firstItem(t, f).(*ast.EnumDecl)
	if !ok {
		t.Fatalf("first item is %T, want *ast.EnumDecl", f.Items[0])
	}
	if len(ed.Variants) != 2 {
		t.Fatalf("expected 2 variants, got %d", len(ed.Variants))
	}
	for i, v := range ed.Variants {
		if !v.IsTuple {
			t.Fatalf("variant %d should be tuple, got non-tuple", i)
		}
	}
	// First variant RGB has 3 fields, second CMYK has 4.
	if n := len(ed.Variants[0].Fields); n != 3 {
		t.Fatalf("RGB: expected 3 fields, got %d", n)
	}
	if n := len(ed.Variants[1].Fields); n != 4 {
		t.Fatalf("CMYK: expected 4 fields, got %d", n)
	}
}

// TestParser_TopLevelError verifies that an unexpected token at the top level
// produces an error diagnostic rather than crashing the parser.
func TestParser_TopLevelError(t *testing.T) {
	// `42` is not a valid top-level item.
	_, bag := parse(t, `42`)
	if !bag.HasErrors() {
		t.Fatalf("expected an error for invalid top-level token, got none")
	}
}
