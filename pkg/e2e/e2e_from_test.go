package e2e

import (
	"strings"
	"testing"
)

// Tests for user-defined error conversion (`From`) driving the `?` operator.
//
// These check the emitted LLVM IR rather than only the diagnostics: the whole
// point of the feature is that the *declared* conversion function is called
// and its result is what the caller receives, which is only visible in the IR.

const fromSrc = `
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

fn main() {
    match run() {
        Ok(v) => println(v),
        Err(e) => println(e.code),
    }
}
`

// TestFromConversionCallIsEmitted pins that codegen calls the user's `from`
// function in the Err path of the `?` operator and stores the *converted*
// value into the early-return Result, instead of falling back to a built-in
// field coercion (which would leave the error type unconverted).
func TestFromConversionCallIsEmitted(t *testing.T) {
	r := CompileOK(t, fromSrc, true)
	if !r.HasIR {
		t.Fatalf("no LLVM IR emitted")
	}
	ir := r.LLVMIR
	// The declared conversion must be defined...
	if !strings.Contains(ir, "define {i32} @kova___AppErr_from_From_IoErr_(") {
		t.Fatalf("the declared `from` function was not emitted:\n%s", excerpt(ir, "AppErr_from"))
	}
	// ...and called from the `?` operator's Err block.
	if !strings.Contains(ir, "call {i32} @kova___AppErr_from_From_IoErr_(") {
		t.Fatalf("the `?` operator did not call the declared `from`:\n%s", excerpt(ir, "try.err"))
	}
	// The conventional `?` lowering names its blocks try_ok*/try_err*; make
	// sure the conversion really happens inside the error path.
	if !strings.Contains(ir, "try_err") {
		t.Fatalf("no `?` operator error block in the IR:\n%s", excerpt(ir, "try"))
	}
}

// TestFromConversionMissingIsRejected covers the unsupported conversion: with
// no `impl From<IoErr> for AppErr` the `?` operator must not be accepted (it
// used to be a silent mismatch, and before that an untyped early return).
func TestFromConversionMissingIsRejected(t *testing.T) {
	r := CompileFail(t, `
struct AppErr { code: i32 }
struct IoErr  { code: i32 }

fn read() -> Result<i32, IoErr> { return Err(IoErr { code: 5 }); }

fn run() -> Result<i32, AppErr> {
    let x: i32 = read()?;
    return Ok(x);
}

fn main() { println(1); }
`)
	if !HasErrorContaining(r.Bag, "and no `impl From<.::IoErr> for .::AppErr` conversion is declared") {
		t.Fatalf("expected a missing-conversion error, got: %v", r.Bag.All())
	}
}

// TestFromDuplicateImplIsRejectedAtDeclaration covers the duplicate impl case:
// two matching `From` impls for the same source and target type used to both be
// registered (the second silently overwriting the first), and the conflict only
// surfaced later as a `?`-site ambiguity error. The duplicate declaration itself
// is now rejected, naming the trait and the owner type, with a note pointing at
// the first implementation.
func TestFromDuplicateImplIsRejectedAtDeclaration(t *testing.T) {
	r := CompileFail(t, `
struct AppErr { code: i32 }
struct IoErr  { code: i32 }

trait From[T] { fn from(v: T) -> Self; }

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

fn main() { println(1); }
`)
	if !HasErrorContaining(r.Bag, "conflicting implementations of trait `From<IoErr>` for type `AppErr`") {
		t.Fatalf("expected a duplicate-impl error, got: %v", r.Bag.All())
	}
	noteFound := false
	for _, d := range r.Bag.All() {
		if strings.Contains(d.Message, "first implementation of trait `From<IoErr>` for type `AppErr` is here") {
			noteFound = true
			break
		}
	}
	if !noteFound {
		t.Fatalf("expected a note pointing at the first implementation, got: %v", r.Bag.All())
	}
}

// TestFromConversionTwoSourcesHaveDistinctSymbols covers the duplicate-symbol
// bug that made the whole program un-buildable: two `From` impls targeting the
// same error type from different source types both mangled their `from` method
// (and its vtable wrapper) to the same LLVM symbol, so llc rejected the module
// with "invalid redefinition of function 'kova___AppErr_from$vtwrap'". Each
// impl's method symbol now includes the implemented trait's type argument, so
// the two conversions coexist and each `?` site calls the matching one.
func TestFromConversionTwoSourcesHaveDistinctSymbols(t *testing.T) {
	r := CompileOK(t, `
struct AppErr   { code: i32 }
struct IoErr    { code: i32 }
struct ParseErr { code: i32 }

trait From[T] { fn from(v: T) -> Self; }

impl From<IoErr> for AppErr {
    fn from(v: IoErr) -> Self { return AppErr { code: v.code + 100 }; }
}
impl From<ParseErr> for AppErr {
    fn from(v: ParseErr) -> Self { return AppErr { code: v.code + 200 }; }
}

fn read() -> Result<i32, IoErr> { return Err(IoErr { code: 1 }); }
fn parse() -> Result<i32, ParseErr> { return Err(ParseErr { code: 2 }); }

fn run_io() -> Result<i32, AppErr> { let a: i32 = read()?; return Ok(a); }
fn run_parse() -> Result<i32, AppErr> { let b: i32 = parse()?; return Ok(b); }

fn main() { println(1); }
`, true)
	if !r.HasIR {
		t.Fatalf("no LLVM IR emitted")
	}
	ir := r.LLVMIR
	// Both conversions must be defined under distinct symbols...
	if !strings.Contains(ir, "define {i32} @kova___AppErr_from_From_IoErr_(") {
		t.Fatalf("missing the IoErr conversion definition:\n%s", excerpt(ir, "AppErr_from"))
	}
	if !strings.Contains(ir, "define {i32} @kova___AppErr_from_From_ParseErr_(") {
		t.Fatalf("missing the ParseErr conversion definition:\n%s", excerpt(ir, "AppErr_from"))
	}
	// No function may be defined twice: a duplicate definition is exactly what
	// made llc reject the module before the fix ("invalid redefinition of
	// function 'kova___AppErr_from$vtwrap'").
	defs := map[string]int{}
	for _, line := range strings.Split(ir, "\n") {
		if !strings.HasPrefix(line, "define ") {
			continue
		}
		at := strings.Index(line, "@")
		if at < 0 {
			continue
		}
		name := line[at+1:]
		if i := strings.Index(name, "("); i >= 0 {
			name = name[:i]
		}
		defs[name]++
	}
	for name, n := range defs {
		if n > 1 {
			t.Fatalf("function %s is defined %d times in the module", name, n)
		}
	}
	// The (trait, concrete type) vtable is emitted exactly once.
	if n := strings.Count(ir, "@vtable_From_AppErr ="); n != 1 {
		t.Fatalf("expected exactly one @vtable_From_AppErr global, got %d", n)
	}
	// Each `?` site calls the conversion matching its inner error type.
	if !strings.Contains(ir, "call {i32} @kova___AppErr_from_From_IoErr_(") {
		t.Fatalf("run_io did not call the IoErr conversion:\n%s", excerpt(ir, "try.conv"))
	}
	if !strings.Contains(ir, "call {i32} @kova___AppErr_from_From_ParseErr_(") {
		t.Fatalf("run_parse did not call the ParseErr conversion:\n%s", excerpt(ir, "try.conv"))
	}
}

// TestGenericFromConversionIsEmittedInIR is the IR-level counterpart of the
// sema test with the same name: `impl[T] From[T] for AppErr` must produce a
// monomorphised `from` whose symbol carries the concrete source type, and the
// `?` operator's error path must call it. A generic impl has no monomorphic
// method body, so codegen must synthesise this one on demand - and must not
// leave a vtable wrapper pointing at the never-emitted template (which used to
// make llc fail with "use of undefined value
// '@kova___AppErr_from_From_T_'").
func TestGenericFromConversionIsEmittedInIR(t *testing.T) {
	r := CompileOK(t, `
struct AppErr { code: i32 }

trait From[T] { fn from(v: T) -> Self; }

impl[T] From[T] for AppErr {
    fn from(v: T) -> Self { return AppErr { code: 1 }; }
}

fn read() -> Result<i32, i32> { return Err(7); }

fn run() -> Result<i32, AppErr> {
    let a: i32 = read()?;
    return Ok(a);
}

fn main() { println(1); }
`, true)
	if !r.HasIR {
		t.Fatalf("no LLVM IR emitted")
	}
	ir := r.LLVMIR
	if !strings.Contains(ir, "define {i32} @kova___AppErr_from_From_T_$i32(") {
		t.Fatalf("the generic `from` was not monomorphised for i32:\n%s", excerpt(ir, "AppErr_from"))
	}
	if !strings.Contains(ir, "call {i32} @kova___AppErr_from_From_T_$i32(") {
		t.Fatalf("the `?` operator did not call the monomorphised generic `from`:\n%s", excerpt(ir, "try.conv"))
	}
	// The generic template itself has no body, so nothing may reference it: a
	// call to the bare template symbol is exactly the undefined-value error
	// llc reported before the vtable wrapper was skipped for generic impls.
	if strings.Contains(ir, "@kova___AppErr_from_From_T_(") {
		t.Fatalf("the uninstantiated generic template is referenced:\n%s", excerpt(ir, "From_T_("))
	}
}

// TestGenericFromGenericOwnerIsEmittedInIR covers the shape that used to be
// refused: `impl[T] From<T> for Wrapper[T]`, whose implementing type is itself
// generic. Instantiating it used to emit a `define {void}` function (the
// monomorphization gap for a `Self`-returning method of a generic owner), which
// the type checker accepted and llc then rejected with "void type only allowed
// for function results".
//
// With the owner substituted in the declared return type, the instantiated
// `from` returns the monomorphised `Wrapper$i32`, the `?` operator's error path
// calls it, and the module is valid LLVM IR.
func TestGenericFromGenericOwnerIsEmittedInIR(t *testing.T) {
	r := CompileOK(t, `
struct Wrapper[T] { v: T }

trait From[T] { fn from(v: T) -> Self; }

impl[T] From<T> for Wrapper[T] {
    fn from(v: T) -> Self { return Wrapper[T] { v: v }; }
}

fn read() -> Result<i32, i32> { return Err(5); }

fn run() -> Result<i32, Wrapper[i32]> {
    let a: i32 = read()?;
    return Ok(a);
}

fn main() { println(1); }
`, true)
	if !r.HasIR {
		t.Fatal("no LLVM IR emitted")
	}
	ir := r.LLVMIR
	// The instantiated `from` returns the monomorphised owner, never unit.
	if !strings.Contains(ir, "define {i32} @kova___Wrapper_from_From_T_$i32(") {
		t.Fatalf("the generic `from` was not monomorphised for the generic owner:\n%s", excerpt(ir, "Wrapper_from"))
	}
	if strings.Contains(ir, "{void}") {
		t.Fatalf("the module still contains a unit-typed value (the pre-fix symptom):\n%s", excerpt(ir, "{void}"))
	}
	if !strings.Contains(ir, "call {i32} @kova___Wrapper_from_From_T_$i32(") {
		t.Fatalf("the `?` operator did not call the instantiated conversion:\n%s", excerpt(ir, "try.conv"))
	}
}

// excerpt returns a few IR lines around the first occurrence of needle, for
// readable failure output.
func excerpt(ir, needle string) string {
	i := strings.Index(ir, needle)
	if i < 0 {
		return "(needle not found)"
	}
	start := strings.LastIndex(ir[:i], "\n")
	if start < 0 {
		start = 0
	}
	end := i + 400
	if end > len(ir) {
		end = len(ir)
	}
	return ir[start:end]
}
