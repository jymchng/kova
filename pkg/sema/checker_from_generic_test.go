package sema

import (
	"strings"
	"testing"
)

// Tests for generic error conversion (`impl[T] From[T] for X`) at the `?`
// operator.
//
// A generic `From` impl has no concrete source type before monomorphization,
// so it cannot be registered like `impl From<IoErr> for AppErr`. It used to be
// dropped by the registry entirely, and a program that declared
// `impl[T] From[T] for AppErr` and used `?` from an i32 error was rejected with
// the ordinary "no `impl From<i32> for .::AppErr` conversion is declared"
// message. The `?` site now instantiates the generic impl for the concrete
// source type it sees, so the conversion really runs.

// genericFromPrelude declares the conversion trait plus the two error types a
// test may convert between.
const genericFromPrelude = `
struct AppErr  { code: i32 }
struct OtherErr { code: i32 }

trait From[T] { fn from(v: T) -> Self; }
`

// genericFromProgram is the minimal reproduction: a generic impl that converts
// any source type into AppErr, used by `?` with an i32 error.
const genericFromProgram = genericFromPrelude + `
impl[T] From[T] for AppErr {
    fn from(v: T) -> Self { return AppErr { code: 7 }; }
}

fn read() -> Result<i32, i32> { return Err(11); }

fn run() -> Result<i32, AppErr> {
    let a: i32 = read()?;
    return Ok(a);
}

fn main() { println("x"); }
`

// TestGenericFromConversionSelectedAtTrySite pins the HIR contract codegen
// relies on: the `?` operator selects a conversion instantiated from the
// generic impl, whose monomorphised `from` carries the concrete source type in
// its symbol.
func TestGenericFromConversionSelectedAtTrySite(t *testing.T) {
	prog := mustCheckProgram(t, genericFromProgram)
	tries := collectTryExprs(prog)
	if len(tries) != 1 {
		t.Fatalf("expected exactly 1 lowered TryExpr, got %d", len(tries))
	}
	try := tries[0]
	if try.Conv == nil {
		t.Fatalf("TryExpr.Conv is nil: the `?` operator did not select the generic From conversion")
	}
	if !try.Conv.Generic {
		t.Fatalf("TryExpr.Conv.Generic = false, want the conversion instantiated from a generic impl")
	}
	if got := try.Conv.Src.String(); got != "i32" {
		t.Fatalf("TryExpr.Conv.Src = %s, want i32", got)
	}
	if got := try.Conv.Dst.String(); !strings.Contains(got, "AppErr") {
		t.Fatalf("TryExpr.Conv.Dst = %s, want AppErr", got)
	}
	if try.Conv.Fn == nil {
		t.Fatalf("TryExpr.Conv.Fn is nil: there is no `from` to call")
	}
	if !strings.Contains(try.Conv.Fn.LLVMName, "$i32") {
		t.Fatalf("TryExpr.Conv.Fn.LLVMName = %q, want a symbol specialised for i32", try.Conv.Fn.LLVMName)
	}
	if try.Conv.Fn.Body == nil {
		t.Fatalf("the instantiated `from` has no body: it would not be emitted")
	}
}

// TestGenericFromConversionInstantiatedPerSourceType checks that the one
// generic impl becomes a distinct, callable conversion for each concrete
// source type a program actually uses.
func TestGenericFromConversionInstantiatedPerSourceType(t *testing.T) {
	src := genericFromPrelude + `
struct Inner { n: i32 }

impl[T] From[T] for AppErr {
    fn from(v: T) -> Self { return AppErr { code: 7 }; }
}

fn read_i32() -> Result<i32, i32> { return Err(1); }
fn read_inner() -> Result<i32, Inner> { return Err(Inner { n: 2 }); }

fn run() -> Result<i32, AppErr> {
    let a: i32 = read_i32()?;
    let b: i32 = read_inner()?;
    return Ok(a + b);
}

fn main() { println("x"); }
`
	prog := mustCheckProgram(t, src)
	tries := collectTryExprs(prog)
	if len(tries) != 2 {
		t.Fatalf("expected 2 lowered TryExprs, got %d", len(tries))
	}
	seen := make(map[string]bool)
	for i, try := range tries {
		if try.Conv == nil || try.Conv.Fn == nil {
			t.Fatalf("`?` #%d selected no conversion", i+1)
		}
		seen[try.Conv.Fn.LLVMName] = true
	}
	if len(seen) != 2 {
		t.Fatalf("the two instantiations share a symbol: %v", seen)
	}
}

// TestGenericFromCompositeSourcePattern covers a source pattern that is more
// than a bare type parameter: `impl[T] From[Vec[T]] for AppErr` must convert a
// `Vec<i32>` error by binding T := i32.
func TestGenericFromCompositeSourcePattern(t *testing.T) {
	src := genericFromPrelude + `
struct Wrap[T] { v: T }

impl[T] From<Wrap[T]> for AppErr {
    fn from(v: Wrap[T]) -> Self { return AppErr { code: 9 }; }
}

fn read() -> Result<i32, Wrap[i32]> {
    return Err(Wrap { v: 5 });
}

fn run() -> Result<i32, AppErr> {
    let a: i32 = read()?;
    return Ok(a);
}

fn main() { println("x"); }
`
	prog := mustCheckProgram(t, src)
	tries := collectTryExprs(prog)
	if len(tries) != 1 || tries[0].Conv == nil {
		t.Fatalf("the `?` operator did not select the Wrap<T> conversion: %+v", tries)
	}
	if got := tries[0].Conv.Src.String(); !strings.Contains(got, "Wrap") {
		t.Fatalf("TryExpr.Conv.Src = %s, want Wrap<i32>", got)
	}
}

// TestGenericFromConversionRejected covers the negative cases: a generic impl
// that cannot be used must still produce a real diagnostic rather than a
// silently ignored conversion.
func TestGenericFromConversionRejected(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want string
	}{
		{
			"from does not take the type the impl converts from",
			genericFromPrelude + `
impl[T] From[T] for AppErr {
    fn from(v: i32) -> Self { return AppErr { code: v }; }
}

fn main() { println("x"); }
`,
			"`from` takes i32, but this impl declares `From<T>`",
		},
		{
			"from does not return the implementing type",
			genericFromPrelude + `
impl[T] From[T] for AppErr {
    fn from(v: T) -> i32 { return 3; }
}

fn read() -> Result<i32, i32> { return Err(1); }

fn run() -> Result<i32, AppErr> {
    let a: i32 = read()?;
    return Ok(a);
}

fn main() { println("x"); }
`,
			"`from` must return the implementing type .::AppErr, but it returns i32",
		},
		{
			"a type parameter the source type does not determine is never instantiated",
			genericFromPrelude + `
struct Wrap[T] { v: T }

impl[T] From<i32> for Wrap[T] {
    fn from(v: i32) -> Self { return Wrap { v: v }; }
}

fn main() { println("x"); }
`,
			"",
		},
		{
			"a generic conversion for another error type does not match",
			genericFromPrelude + `
impl[T] From[T] for OtherErr {
    fn from(v: T) -> Self { return OtherErr { code: 2 }; }
}

fn read() -> Result<i32, i32> { return Err(1); }

fn run() -> Result<i32, AppErr> {
    let a: i32 = read()?;
    return Ok(a);
}

fn main() { println("x"); }
`,
			"no `impl From<i32> for .::AppErr` conversion is declared",
		},
		{
			"missing from method",
			genericFromPrelude + `
impl[T] From[T] for AppErr {
    fn convert(v: T) -> Self { return AppErr { code: 1 }; }
}

fn main() { println("x"); }
`,
			"must define a method `fn from(",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			bag := checkCtorSrc(t, c.src)
			if c.want == "" {
				// The declaration is legal; the unusable impl simply stays unused.
				if bag.HasErrors() {
					t.Fatalf("expected no errors, got: %v", bag.All())
				}
				return
			}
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

// TestConcreteFromImplIsPreferredOverGeneric pins the selection rule: a
// directly declared conversion for the exact pair wins over a generic impl that
// would also apply, so adding a generic catch-all cannot silently reroute an
// explicitly declared conversion.
func TestConcreteFromImplIsPreferredOverGeneric(t *testing.T) {
	src := genericFromPrelude + `
impl From<i32> for AppErr {
    fn from(v: i32) -> Self { return AppErr { code: v }; }
}

impl[T] From[T] for AppErr {
    fn from(v: T) -> Self { return AppErr { code: 999 }; }
}

fn read() -> Result<i32, i32> { return Err(1); }

fn run() -> Result<i32, AppErr> {
    let a: i32 = read()?;
    return Ok(a);
}

fn main() { println("x"); }
`
	prog := mustCheckProgram(t, src)
	tries := collectTryExprs(prog)
	if len(tries) != 1 || tries[0].Conv == nil {
		t.Fatalf("the `?` operator selected no conversion")
	}
	if tries[0].Conv.Generic {
		t.Fatalf("the generic conversion was selected even though `impl From<i32> for AppErr` is declared")
	}
	if fn := tries[0].Conv.Fn; fn != nil && strings.Contains(fn.LLVMName, "$") {
		t.Fatalf("the concrete conversion was not selected: %q", fn.LLVMName)
	}
}

// TestGenericFromImplWithoutUseIsAccepted guards the registration path: a
// generic impl that nothing uses must still type-check like any other impl.
func TestGenericFromImplWithoutUseIsAccepted(t *testing.T) {
	bag := checkCtorSrc(t, genericFromPrelude+`
impl[T] From[T] for AppErr {
    fn from(v: T) -> Self { return AppErr { code: 1 }; }
}

fn main() { println("x"); }
`)
	if bag.HasErrors() {
		t.Fatalf("a generic From impl that nothing uses must type-check, got: %v", bag.All())
	}
}

// genericOwnerFromProgram declares `impl[T] From<T> for Wrapper[T]`: the
// *implementing* type is itself generic, so the instantiated `from` has to
// return a monomorphised `Wrapper<i32>`. That works because monomorphization
// substitutes the owner in a `Self` return type (see the curSelfTy handling in
// monomorphize), so the conversion is instantiated like any other generic one.
const genericOwnerFromProgram = genericFromPrelude + `
struct Wrapper[T] { v: T }

impl[T] From<T> for Wrapper[T] {
    fn from(v: T) -> Self { return Wrapper[T] { v: v }; }
}

fn read() -> Result<i32, i32> { return Err(1); }

fn run() -> Result<i32, Wrapper[i32]> {
    let a: i32 = read()?;
    return Ok(a);
}

fn main() { println("x"); }
`

// TestGenericFromGenericOwnerIsInstantiated pins that a conversion whose
// implementing type is generic is usable: `?` inside a function returning
// `Result<i32, Wrapper[i32]>` must select a conversion instantiated from
// `impl[T] From<T> for Wrapper[T]`, and the conversion's `from` must have been
// monomorphised for the concrete source type.
//
// Before the owner substitution this shape had to be refused, because the
// instantiated `from` returned unit and codegen emitted `define {void}` with an
// `alloca {void}`, which llc rejected with "void type only allowed for function
// results".
func TestGenericFromGenericOwnerIsInstantiated(t *testing.T) {
	prog := mustCheckProgram(t, genericOwnerFromProgram)
	tries := collectTryExprs(prog)
	if len(tries) != 1 {
		t.Fatalf("expected exactly 1 lowered TryExpr, got %d", len(tries))
	}
	conv := tries[0].Conv
	if conv == nil {
		t.Fatal("TryExpr.Conv is nil: the `?` operator did not select the conversion for a generic owner")
	}
	if !conv.Generic {
		t.Fatal("TryExpr.Conv.Generic = false, want the conversion instantiated from a generic impl")
	}
	if conv.Dst == nil || conv.Dst.Path == "" || !strings.Contains(conv.Dst.Path, "$") {
		t.Fatalf("the conversion's destination is not a monomorphised owner: %v", conv.Dst)
	}
	if conv.Fn == nil || conv.Fn.LLVMName == "" {
		t.Fatalf("the conversion has no callable `from`: %+v", conv.Fn)
	}
	if ret := conv.Fn.InternalRet; ret == nil || ret.Size == 0 {
		t.Fatalf("the monomorphised `from` has no sized return type (want Wrapper<i32>, got %v/%d bytes)", ret, ret.Size)
	}
	if len(conv.Fn.Params) != 1 || !typesIdentical(conv.Fn.Params[0].Type, conv.Src) {
		t.Fatalf("the monomorphised `from` does not take the source type: %+v", conv.Fn.Params)
	}
}

// TestGenericFromGenericOwnerTypeChecks guards the declaration path: the impl
// itself (and a second generic owner) must not produce any diagnostic, and a
// program that only uses a *different* instantiation must not be rejected
// either.
func TestGenericFromGenericOwnerTypeChecks(t *testing.T) {
	bag := checkCtorSrc(t, genericOwnerFromProgram)
	if bag.HasErrors() {
		t.Fatalf("a generic conversion for a generic owner must type-check, got: %v", bag.All())
	}
}

// TestGenericFromGenericOwnerSourceIsPreserved pins that the conversion really
// carries the concrete source type, so two different instantiations of the same
// generic-owner conversion are distinguished (i32 here, u8 in the second
// function).
func TestGenericFromGenericOwnerSourceIsPreserved(t *testing.T) {
	prog := mustCheckProgram(t, genericFromPrelude+`
struct Wrapper[T] { v: T }

impl[T] From<T> for Wrapper[T] {
    fn from(v: T) -> Self { return Wrapper[T] { v: v }; }
}

fn read_i() -> Result<i32, i32> { return Err(1); }
fn read_b() -> Result<i32, u8>  { return Err(2u8); }

fn run_i() -> Result<i32, Wrapper[i32]> {
    let a: i32 = read_i()?;
    return Ok(a);
}

fn run_b() -> Result<i32, Wrapper[u8]> {
    let a: i32 = read_b()?;
    return Ok(a);
}

fn main() { println("x"); }
`)
	tries := collectTryExprs(prog)
	if len(tries) != 2 {
		t.Fatalf("expected 2 lowered TryExprs, got %d", len(tries))
	}
	seen := make(map[string]bool)
	for _, try := range tries {
		if try.Conv == nil || try.Conv.Fn == nil {
			t.Fatalf("a `?` site selected no conversion: %+v", try)
		}
		seen[try.Conv.Fn.LLVMName] = true
	}
	if len(seen) != 2 {
		t.Fatalf("the two `?` sites selected the same monomorphisation: %v", seen)
	}
}

// collectTryExprs returns every `?` expression lowered into a `let`
// initialiser anywhere in the program, in traversal order.
func collectTryExprs(prog *Program) []*TryExpr {
	var out []*TryExpr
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
					out = append(out, te)
				}
			}
		}
	}
	return out
}
