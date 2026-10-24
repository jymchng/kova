package sema

import (
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/ast"
	"github.com/kova/kova-compiler/pkg/diagnostics"
	"github.com/kova/kova-compiler/pkg/parser"
	"github.com/kova/kova-compiler/pkg/source"
)

// Tests for user-defined error conversion (`From`).
//
// These run the real front end (lex -> parse -> resolve -> check) over a
// snippet, so they pin the behaviour of the whole `?`-operator conversion
// path rather than a single helper.

// fromPrelude declares two distinct user error types and the conversion
// trait. Each test appends its own `impl From<...>` blocks and functions.
const fromPrelude = `
struct AppErr { code: i32 }
struct IoErr  { code: i32 }

trait From[T] { fn from(v: T) -> Self; }
`

// TestFromReturnsNamedErrorType is the regression test for the payload-slot
// comparison used when a Result value is rebuilt. `Err(IoErr { .. })` has type
// `Result<(), IoErr>` (the Ok slot is an unresolved placeholder) and must be
// rebuildable into the declared `Result<i32, IoErr>`. It used to be rejected
// with "cannot return Result<(), .::IoErr> from a function declared to return
// Result<i32, .::IoErr>" because the slot comparison used pointer identity and
// every named type resolution returns a fresh *Type wrapper.
func TestFromReturnsNamedErrorType(t *testing.T) {
	bag := checkCtorSrc(t, `
struct IoErr { code: i32 }

fn read() -> Result<i32, IoErr> {
    return Err(IoErr { code: 5 });
}

fn main() { println("x"); }
`)
	if bag.HasErrors() {
		t.Fatalf("returning Err(<named type>) must type-check, got: %v", bag.All())
	}
}

// TestFromConversionAccepted covers the positive cases: a declared
// `impl From<X> for Y` makes the `?` operator convertible from X to Y, and the
// pre-existing behaviours (identical error types, the built-in &str -> String
// conversion) keep working.
func TestFromConversionAccepted(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{
			"declared From conversion is accepted at ?",
			fromPrelude + `
impl From<IoErr> for AppErr {
    fn from(v: IoErr) -> Self { return AppErr { code: v.code + 100 }; }
}

fn read() -> Result<i32, IoErr> { return Err(IoErr { code: 5 }); }

fn run() -> Result<i32, AppErr> {
    let x: i32 = read()?;
    return Ok(x);
}

fn main() { println("x"); }
`,
		},
		{
			"From conversion to a named type from a primitive error",
			fromPrelude + `
impl From<i32> for AppErr {
    fn from(v: i32) -> Self { return AppErr { code: v }; }
}

fn read() -> Result<i32, i32> { return Err(5); }

fn run() -> Result<i32, AppErr> {
    let x: i32 = read()?;
    return Ok(x);
}

fn main() { println("x"); }
`,
		},
		{
			"identical error types need no conversion",
			fromPrelude + `
fn read() -> Result<i32, IoErr> { return Err(IoErr { code: 5 }); }

fn run() -> Result<i32, IoErr> {
    let x: i32 = read()?;
    return Ok(x);
}

fn main() { println("x"); }
`,
		},
		{
			"built-in &str -> String conversion still applies",
			fromPrelude + `
fn read() -> Result<i32, &str> { return Err("bad"); }

fn run() -> Result<i32, String> {
    let x: i32 = read()?;
    return Ok(x);
}

fn main() { println("x"); }
`,
		},
		{
			"a From impl alone is legal without any ? operator",
			fromPrelude + `
impl From<IoErr> for AppErr {
    fn from(v: IoErr) -> Self { return AppErr { code: v.code }; }
}

fn main() { println("x"); }
`,
		},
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

// TestFromConversionRejected covers the negative cases: an undeclared,
// ambiguous or malformed conversion must be a compile-time error instead of
// being silently accepted or silently miscompiled.
func TestFromConversionRejected(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want string
	}{
		{
			"no declared conversion",
			fromPrelude + `
fn read() -> Result<i32, IoErr> { return Err(IoErr { code: 5 }); }

fn run() -> Result<i32, AppErr> {
    let x: i32 = read()?;
    return Ok(x);
}

fn main() { println("x"); }
`,
			"and no `impl From<.::IoErr> for .::AppErr` conversion is declared",
		},
		{
			// Two identical `impl From<IoErr> for AppErr` blocks used to be
			// both registered, and the problem only surfaced later as a
			// `?`-site ambiguity error. The duplicate declaration itself is
			// now rejected (see resolver.resolveImpl), so the conflict is
			// named where it is written.
			"duplicate From impl is rejected at its declaration",
			fromPrelude + `
impl From<IoErr> for AppErr {
    fn from(v: IoErr) -> Self { return AppErr { code: v.code }; }
}
impl From<IoErr> for AppErr {
    fn from(v: IoErr) -> Self { return AppErr { code: v.code * 2 }; }
}

fn read() -> Result<i32, IoErr> { return Err(IoErr { code: 5 }); }

fn run() -> Result<i32, AppErr> {
    let x: i32 = read()?;
    return Ok(x);
}

fn main() { println("x"); }
`,
			"conflicting implementations of trait `From<IoErr>` for type `AppErr`",
		},
		{
			"wrong parameter count",
			fromPrelude + `
impl From<IoErr> for AppErr {
    fn from(a: IoErr, b: IoErr) -> Self { return AppErr { code: a.code + b.code }; }
}

fn main() { println("x"); }
`,
			"`from` must take exactly one parameter",
		},
		{
			"wrong parameter type",
			fromPrelude + `
impl From<IoErr> for AppErr {
    fn from(v: i32) -> Self { return AppErr { code: v }; }
}

fn main() { println("x"); }
`,
			"`from` takes i32, but this impl declares `From<.::IoErr>`",
		},
		{
			"missing from method",
			fromPrelude + `
impl From<IoErr> for AppErr {
    fn convert(v: IoErr) -> Self { return AppErr { code: v.code }; }
}

fn main() { println("x"); }
`,
			"must define a method `fn from(",
		},
		{
			"wrong number of trait type arguments",
			fromPrelude + `
impl From<IoErr, i32> for AppErr {
    fn from(v: IoErr) -> Self { return AppErr { code: v.code }; }
}

fn main() { println("x"); }
`,
			"the `From` trait takes exactly 1 type argument",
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

// TestFromConversionRegisteredOnTryExpr pins the HIR contract the code
// generator relies on: when the `?` operator needs a user conversion, the
// lowered TryExpr carries the FromImpl whose Fn is the declared `from`
// function. Without it codegen would fall back to a built-in field coercion
// and silently drop the user's conversion.
func TestFromConversionRegisteredOnTryExpr(t *testing.T) {
	const src = `
struct AppErr { code: i32 }
struct IoErr  { code: i32 }

trait From[T] { fn from(v: T) -> Self; }

impl From<IoErr> for AppErr {
    fn from(v: IoErr) -> Self { return AppErr { code: v.code + 100 }; }
}

fn read() -> Result<i32, IoErr> { return Err(IoErr { code: 5 }); }

fn run() -> Result<i32, AppErr> {
    let x: i32 = read()?;
    return Ok(x);
}

fn main() { println("x"); }
`
	prog := mustCheckProgram(t, src)
	try := findTryExpr(prog)
	if try == nil {
		t.Fatalf("no TryExpr in the lowered program")
	}
	if try.Conv == nil {
		t.Fatalf("TryExpr.Conv is nil: the `?` operator did not select the declared From conversion")
	}
	if try.Conv.Fn == nil || try.Conv.Fn.Name != "from" {
		t.Fatalf("TryExpr.Conv.Fn = %v, want the declared `from` method", try.Conv.Fn)
	}
	if try.Conv.Dst == nil || try.Conv.Dst.Name != "AppErr" {
		t.Fatalf("TryExpr.Conv.Dst = %v, want AppErr", try.Conv.Dst)
	}
	if try.Conv.Src == nil || try.Conv.Src.Name != "IoErr" {
		t.Fatalf("TryExpr.Conv.Src = %v, want IoErr", try.Conv.Src)
	}
}

// mustCheckProgram runs the real front end over a snippet and returns the
// lowered Program, failing the test if any diagnostic was produced.
func mustCheckProgram(t *testing.T, src string) *Program {
	t.Helper()
	bag := diagnostics.NewBag()
	sf := source.New("<from-test>", src)
	p := parser.New(sf, bag)
	f := p.ParseFile()
	prog := AnalyzeModules([]*ast.File{f}, []string{""}, bag)
	if bag.HasErrors() {
		t.Fatalf("expected no errors, got: %v", bag.All())
	}
	return prog
}

// findTryExpr returns the first `?` expression lowered into a `let`
// initialiser anywhere in the program, or nil.
func findTryExpr(prog *Program) *TryExpr {
	for _, m := range prog.Modules {
		if m == nil {
			continue
		}
		for _, f := range m.Functions {
			if f == nil || f.Body == nil {
				continue
			}
			for _, s := range f.Body.Stmts {
				ls, ok := s.(*LetStmt)
				if !ok || ls.Init == nil {
					continue
				}
				if te, ok := ls.Init.(*TryExpr); ok {
					return te
				}
			}
		}
	}
	return nil
}

// TestFromConversionNotSelectedForIdenticalTypes pins PRD p1-06 section 8's
// "if inner and outer error types match, no conversion is needed" and the
// matching acceptance criterion, at the HIR level rather than by "it compiles".
//
// A program in which the two error types are the same type is not enough on its
// own: the same `?` site would also accept a conversion and still type-check, so
// "no errors" cannot tell the two behaviours apart. The program below therefore
// declares a conversion that *would* apply if the types differed
// (`impl From<IoErr> for IoErr`) and the test asserts the lowered TryExpr carries
// no conversion at all. If the checker ever started calling a self-conversion,
// the error value would take an extra trip through a user function for a
// same-type propagation - observable behaviour change, silent - and this test
// fails with "Conv is not nil" instead of passing on "it compiled".
func TestFromConversionNotSelectedForIdenticalTypes(t *testing.T) {
	const src = `
struct IoErr { code: i32 }

trait From[T] { fn from(v: T) -> Self; }

impl From[IoErr] for IoErr {
    fn from(v: IoErr) -> Self { return IoErr { code: v.code + 100 }; }
}

fn read() -> Result<i32, IoErr> { return Err(IoErr { code: 5 }); }

fn run() -> Result<i32, IoErr> {
    let x: i32 = read()?;
    return Ok(x);
}

fn main() { println("x"); }
`
	prog := mustCheckProgram(t, src)
	try := findTryExpr(prog)
	if try == nil {
		t.Fatalf("no TryExpr in the lowered program")
	}
	if try.Conv != nil {
		t.Fatalf("TryExpr.Conv = %+v, want nil: identical error types need no conversion", try.Conv)
	}
	if try.ErrType == nil || try.ErrType.Name != "IoErr" {
		t.Errorf("TryExpr.ErrType = %v, want IoErr", try.ErrType)
	}
}
