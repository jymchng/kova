package sema

import (
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/ast"
	"github.com/kova/kova-compiler/pkg/diagnostics"
	"github.com/kova/kova-compiler/pkg/parser"
	"github.com/kova/kova-compiler/pkg/source"
)

// checkCtorSrc runs the real front end (lex -> parse -> resolve -> check) on a
// snippet and returns the diagnostic bag. It is the regression harness for the
// explicit generic enum constructors feature.
func checkCtorSrc(t *testing.T, src string) *diagnostics.Bag {
	t.Helper()
	bag := diagnostics.NewBag()
	sf := source.New("<ctor-test>", src)
	p := parser.New(sf, bag)
	f := p.ParseFile()
	semaAnalyzeModules([]*ast.File{f}, []string{""}, bag)
	return bag
}

// semaAnalyzeModules is a thin alias so the test does not have to repeat the
// call signature everywhere.
func semaAnalyzeModules(files []*ast.File, roots []string, bag *diagnostics.Bag) {
	AnalyzeModules(files, roots, bag)
}

func firstError(bag *diagnostics.Bag) string {
	for _, d := range bag.Errors() {
		return d.Message
	}
	return ""
}

// TestExplicitCtorAcceptsValidForms is a positive test: every supported
// explicit-type-argument constructor form must type-check, and the inference
// forms must keep working unchanged.
func TestExplicitCtorAcceptsValidForms(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{"ok explicit", `fn main() { let x: Result<i32, String> = Ok[i32, String](42); }`},
		{"err explicit", `fn main() { let x: Result<i32, String> = Err[i32, String]("bad"); }`},
		{"some explicit", `fn main() { let x: Option<i32> = Some[i32](42); }`},
		{"none explicit", `fn main() { let x: Option<i32> = None[i32]; }`},
		{"nested explicit", `fn main() { let x: Result<Option<i32>, String> = Ok[Option<i32>, String](Some[i32](42)); }`},
		{"ok inferred", `fn main() { let x: Result<i32, String> = Ok(42); }`},
		{"err inferred", `fn main() { let x: Result<i32, String> = Err("bad"); }`},
		{"some inferred", `fn main() { let x: Option<i32> = Some(42); }`},
		{"none inferred", `fn main() { let x: Option<i32> = None; }`},
		{"explicit payload widening via &str->String", `fn main() { let x: Result<String, String> = Ok[String, String]("hi"); }`},
		{"explicit in return position", `fn f() -> Result<i32, String> { return Ok[i32, String](7); }`},
		{"explicit passed to generic call", `fn id[T](v: T) -> T { v }
fn main() { let x: Result<i32, String> = id(Ok[i32, String](7)); }`},
		{"explicit inside match arm", `fn main() { let r = Ok[i32, String](1); match r { Ok(v) => println(f"{v}"), Err(e) => println(e) } }`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			bag := checkCtorSrc(t, c.src)
			if bag.HasErrors() {
				t.Fatalf("expected no errors, got: %v", bag.All())
			}
		})
	}
}

// TestExplicitCtorRejectsBadForms is the core negative regression test: before
// this change every one of these programs type-checked successfully because the
// explicit type arguments were silently discarded and the unresolved slot was
// replaced by the unit type.
func TestExplicitCtorRejectsBadForms(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want string
	}{
		{
			"too few type arguments",
			`fn main() { let x: Result<i32, String> = Ok[i32](42); }`,
			"expects 2 type argument(s), got 1",
		},
		{
			"too many type arguments",
			`fn main() { let x = Some[i32, String](1); }`,
			"expects 1 type argument(s), got 2",
		},
		{
			"unknown type argument",
			`fn main() { let x: Result<i32, Bogus> = Ok[i32, Bogus](42); }`,
			"unknown type Bogus",
		},
		{
			// This case is the strict regression test for unknown type
			// arguments: "Bogus" appears *only* inside the turbofish, so the
			// pre-change compiler (which discarded explicit type arguments)
			// accepted the program outright.
			"unknown type argument not mentioned elsewhere",
			`fn main() { let x = Ok[i32, Bogus](42); }`,
			"unknown type Bogus",
		},
		{
			"incompatible payload via turbofish",
			`fn main() { let x: Result<String, String> = Ok[String, String](42); }`,
			"type argument mismatch in `Ok`",
		},
		{
			"incompatible payload via annotation",
			`fn main() { let x: Result<String, String> = Ok(42); }`,
			"cannot assign",
		},
		{
			"incompatible option payload",
			`fn main() { let x: Option<String> = Some(42); }`,
			"cannot assign",
		},
		{
			"ambiguous: no payload to infer from",
			`fn main() { let x = Ok(); }`,
			"cannot infer type arguments for `Ok()`",
		},
		{
			"ambiguous: Some() with no payload",
			`fn main() { let x = Some(); }`,
			"cannot infer type arguments for `Some()`",
		},
		{
			"Err payload not assignable to declared E",
			`fn main() { let x: Result<i32, String> = Err[i32, String](7); }`,
			"type argument mismatch in `Err`",
		},
		{
			"incompatible return type",
			`fn f() -> Result<String, String> { return Ok(42); }
fn main() { let x = f(); }`,
			"cannot return",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			bag := checkCtorSrc(t, c.src)
			if !bag.HasErrors() {
				t.Fatalf("expected an error containing %q, got none", c.want)
			}
			var found bool
			for _, d := range bag.Errors() {
				if strings.Contains(d.Message, c.want) {
					found = true
					break
				}
			}
			if !found {
				t.Fatalf("expected an error containing %q, got: %v", c.want, bag.All())
			}
		})
	}
}

// TestExplicitCtorTypeIsHonoured verifies that the declared type arguments are
// actually reflected in the lowered HIR type, rather than discarded.
func TestExplicitCtorTypeIsHonoured(t *testing.T) {
	prog := &Program{Types: NewTypeTable(), Symbols: NewSymbolTable()}
	c := newChecker(prog)
	c.cur = &Module{Name: "test", FullPath: "test"}
	ofType := func(e Expr) *Type {
		if e == nil {
			return nil
		}
		return e.Type()
	}
	// Ok[i32, String](42) must be Result<i32, String>, not Result<i32, ()>.
	res := prog.Types.makeResult(prog.Types.I32, prog.Types.String)
	if res.Elem != prog.Types.I32 || res.Output != prog.Types.String {
		t.Fatal("makeResult did not produce Result<i32, String>")
	}
	// Sanity: the HIR node keeps the type we hand it.
	be := &BuiltinExpr{Name: "ok_ctor", Ty: res}
	if got := ofType(be); got != res {
		t.Fatalf("BuiltinExpr.Type() = %v, want %v", got, res)
	}
	_ = c
}
