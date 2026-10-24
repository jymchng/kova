package sema

import (
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// Tests for the two ways several `From` conversions can apply to one `?` site.
//
// PRD p1-06 says two things about this. Section 12 names E-FROM-AMBIG
// ("multiple applicable conversions"), and section 16 requires that "ambiguity
// must never pick an arbitrary impl". The behaviour was already correct, but
// nothing proved it: before these tests no Go test and no fixture mentioned
// E-CONV-001 at all, so the one code that guards the "never pick arbitrarily"
// property was the only reachable E-CONV code with no coverage.
//
// The two situations are different and are tested separately:
//
//   - Two impls that both apply and are equally specific: genuinely ambiguous,
//     rejected with E-CONV-001.
//   - A concrete impl and a generic impl that both apply: not ambiguous, because
//     `selectFromConversion` tries the directly declared impl first and only
//     falls back to the generic ones. The rule is deterministic, so it is
//     pinned rather than left to whatever the loop order happens to produce.

// ambiguitySrc declares one `impl From<IoErr> for AppErr` in each of two inline
// modules. Both impls target the same trait argument and the same owner type,
// and they are in *different* modules, so resolver.resolveImpl's same-module
// conflict check (which compares against m.Impls only) does not see them: both
// reach the conversion registry and the `?` site matches two conversions.
//
// This is why the ambiguity diagnostic is reachable at all -- a same-module
// duplicate is rejected earlier, at its declaration, as E-NAME-002.
const ambiguitySrc = `
struct AppErr { code: i32 }
struct IoErr  { code: i32 }

trait From[T] { fn from(v: T) -> Self; }

mod a {
    impl From<IoErr> for AppErr {
        fn from(v: IoErr) -> Self { return AppErr { code: v.code + 100 }; }
    }
}

mod b {
    impl From<IoErr> for AppErr {
        fn from(v: IoErr) -> Self { return AppErr { code: v.code + 200 }; }
    }
}

fn read() -> Result<i32, IoErr> { return Err(IoErr { code: 5 }); }

fn run() -> Result<i32, AppErr> {
    let x: i32 = read()?;
    return Ok(x);
}

fn main() { println("x"); }
`

// TestFromConversionAmbiguousRejected pins PRD p1-06 section 12's E-FROM-AMBIG:
// when two equally specific conversions apply to one `?` site the program is
// rejected, naming both types and how many impls matched. It must not pick one
// of them.
func TestFromConversionAmbiguousRejected(t *testing.T) {
	bag := checkCtorSrc(t, ambiguitySrc)
	if !bag.HasErrors() {
		t.Fatalf("expected an ambiguity error, got none: %v", bag.All())
	}
	d, ok := findDiagnostic(bag, diagnostics.SeverityError, "is ambiguous")
	if !ok {
		t.Fatalf("expected an error containing %q, got: %v", "is ambiguous", bag.All())
	}
	// The code is the contract: assertion on the message alone would pass even
	// if this were reported under a code that means something else.
	if d.Code != diagnostics.EConv001 {
		t.Errorf("diagnostic code = %s, want %s", d.Code, diagnostics.EConv001)
	}
	// Section 9 / section 12: the message must name both types, so the user can
	// see which pair is ambiguous, and the count of matching impls.
	for _, want := range []string{".::IoErr", ".::AppErr", "2"} {
		if !strings.Contains(d.Message, want) {
			t.Errorf("ambiguity message %q does not contain %q", d.Message, want)
		}
	}
	// The diagnostic must point at the `?` operator, not at an impl block.
	assertLocatedOnLine(t, ambiguitySrc, d, "read()?")
}

// TestFromConversionConcreteImplWinsOverGeneric pins the precedence rule that
// keeps a concrete impl and a generic impl from being "ambiguous": the directly
// declared `impl From<IoErr> for AppErr` is selected, and the generic
// `impl[T] From[T] for AppErr` is not consulted. Without a pinned rule the
// choice would depend on registry iteration order, which is exactly the
// arbitrary selection section 16 rules out.
func TestFromConversionConcreteImplWinsOverGeneric(t *testing.T) {
	const src = `
struct AppErr { code: i32 }
struct IoErr  { code: i32 }

trait From[T] { fn from(v: T) -> Self; }

impl From<IoErr> for AppErr {
    fn from(v: IoErr) -> Self { return AppErr { code: v.code + 100 }; }
}

impl[T] From[T] for AppErr {
    fn from(v: T) -> Self { return AppErr { code: 999 }; }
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
		t.Fatalf("TryExpr.Conv is nil: neither impl was selected")
	}
	// The concrete impl must be the one chosen. `Generic` distinguishes a
	// directly registered impl from one monomorphised at the `?` site, so this
	// fails if the generic `impl[T] From[T]` is ever preferred.
	if try.Conv.Generic {
		t.Errorf("selected the generic impl; the concrete `impl From<IoErr> for AppErr` must win")
	}
	if try.Conv.Src == nil || try.Conv.Src.Name != "IoErr" {
		t.Errorf("TryExpr.Conv.Src = %v, want IoErr", try.Conv.Src)
	}
	if try.Conv.Dst == nil || try.Conv.Dst.Name != "AppErr" {
		t.Errorf("TryExpr.Conv.Dst = %v, want AppErr", try.Conv.Dst)
	}
}
