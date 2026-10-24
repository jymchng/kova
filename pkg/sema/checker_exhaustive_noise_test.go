package sema

import (
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// Tests for the diagnostic cascade that used to follow a rejected pattern.
//
// checkPattern lowers an invalid enum/builtin/struct pattern (arity mismatch,
// unknown variant, wrong scrutinee type) to an irrefutable `WildPat` so that
// the rest of the arm can still be checked. The exhaustiveness pass used to
// read that placeholder as a catch-all, which produced one bogus
// `unreachable match arm: an earlier arm already matches every value` warning
// per following arm - and, because the rejected pattern contributed no
// variant, a bogus `non-exhaustive match ... missing variant ...` error even
// when every variant was spelled out. Only the diagnostic that explains the
// rejection is reported now.

// assertNoDerivedDiagnostics fails when the bag contains a diagnostic derived
// from a rejected-pattern placeholder: the bogus dead-arm warnings, or the
// bogus "missing variant" error the placeholder used to cause.
func assertNoDerivedDiagnostics(t *testing.T, bag *diagnostics.Bag) {
	t.Helper()
	for _, d := range bag.Warnings() {
		if strings.Contains(d.Message, "unreachable match arm") {
			t.Errorf("rejected pattern produced a bogus dead-arm warning: %q", d.Message)
		}
	}
	for _, d := range bag.All() {
		if strings.Contains(d.Message, "non-exhaustive match") {
			t.Errorf("rejected pattern produced a bogus missing-variant error: %q", d.Message)
		}
	}
}

// TestMatchArityErrorEmitsNoDerivedDiagnostics is the direct regression test:
// the first arm binds two fields for a one-field variant, and no further
// diagnostic may be derived from the rejected pattern.
func TestMatchArityErrorEmitsNoDerivedDiagnostics(t *testing.T) {
	src := `enum Shape { Circle(i32), Rect(i32, i32), Point }

fn f(s: Shape) -> i32 {
    match s {
        Shape::Circle(r, q) => 1,
        Shape::Rect(w, h) => 2,
        Shape::Point => 0,
    }
}
`
	_, bag := analyze(t, src)
	errs := bag.Errors()
	if len(errs) != 1 {
		t.Fatalf("expected exactly the arity error, got %d error(s): %v", len(errs), bag.All())
	}
	if !strings.Contains(errs[0].Message, "binds 1 field(s), but the pattern has 2") {
		t.Fatalf("expected the arity diagnostic, got: %v", errs)
	}
	assertNoDerivedDiagnostics(t, bag)
}

// TestMatchUnknownVariantEmitsNoDerivedDiagnostics covers the unknown-variant
// rejection, which produced the same cascade.
func TestMatchUnknownVariantEmitsNoDerivedDiagnostics(t *testing.T) {
	src := `enum Shape { Circle(i32), Rect(i32, i32), Point }

fn f(s: Shape) -> i32 {
    match s {
        Shape::Blob(r) => 1,
        Shape::Rect(w, h) => 2,
        Shape::Point => 0,
    }
}
`
	_, bag := analyze(t, src)
	errs := bag.Errors()
	if len(errs) != 1 || !strings.Contains(errs[0].Message, "has no variant Blob") {
		t.Fatalf("expected exactly the unknown-variant error, got: %v", bag.All())
	}
	assertNoDerivedDiagnostics(t, bag)
}

// TestMatchRejectedSubPatternEmitsNoDerivedDiagnostics checks the recursive
// case: the rejected pattern is a *sub*-pattern of a well-formed outer
// pattern, so the placeholder is nested inside the arm's pattern.
func TestMatchRejectedSubPatternEmitsNoDerivedDiagnostics(t *testing.T) {
	src := `enum Inner { One(i32), Zero }
enum Outer { Wrap(Inner), Plain(i32) }

fn f(o: Outer) -> i32 {
    match o {
        Outer::Wrap(Inner::One(a, b)) => 1,
        Outer::Wrap(Inner::Zero) => 2,
        Outer::Plain(n) => 3,
    }
}
`
	_, bag := analyze(t, src)
	errs := bag.Errors()
	if len(errs) != 1 || !strings.Contains(errs[0].Message, "binds 1 field(s), but the pattern has 2") {
		t.Fatalf("expected exactly the nested arity error, got: %v", bag.All())
	}
	assertNoDerivedDiagnostics(t, bag)
}

// TestMatchWrongScrutineePatternEmitsNoDerivedDiagnostics: every arm is
// rejected, and each arm reports its own error - but nothing is derived from
// the placeholders.
func TestMatchWrongScrutineePatternEmitsNoDerivedDiagnostics(t *testing.T) {
	src := `enum Shape { Circle(i32), Point }

fn f(n: i32) -> i32 {
    match n {
        Shape::Circle(r) => 1,
        Shape::Point => 0,
    }
}
`
	_, bag := analyze(t, src)
	if len(bag.Errors()) != 2 {
		t.Fatalf("expected one error per rejected arm, got: %v", bag.All())
	}
	assertNoDerivedDiagnostics(t, bag)
}

// TestGenuineUnreachableArmStillWarns is the control: a match that really does
// have an arm after a catch-all must keep warning, so the cascade fix does not
// silence legitimate dead-arm diagnostics.
func TestGenuineUnreachableArmStillWarns(t *testing.T) {
	src := `enum Shape { Circle(i32), Point }

fn f(s: Shape) -> i32 {
    match s {
        _ => 7,
        Shape::Circle(r) => r,
    }
}
`
	_, bag := analyze(t, src)
	requireNoErrors(t, bag)
	warns := bag.Warnings()
	if len(warns) != 1 || !strings.Contains(warns[0].Message, "unreachable match arm") {
		t.Fatalf("expected exactly one unreachable-arm warning, got: %v", bag.All())
	}
}

// TestGenuineMissingVariantStillReported is the other control: a match that
// silently omits a variant must still be rejected, and the arm diagnostics
// must stay clean.
func TestGenuineMissingVariantStillReported(t *testing.T) {
	src := `enum Shape { Circle(i32), Rect(i32, i32), Point }

fn f(s: Shape) -> i32 {
    match s {
        Shape::Circle(r) => r,
        Shape::Rect(w, h) => w * h,
    }
}
`
	_, bag := analyze(t, src)
	errs := bag.Errors()
	if len(errs) != 1 || !strings.Contains(errs[0].Message, "missing variant `Point`") {
		t.Fatalf("expected exactly the missing-variant error, got: %v", bag.All())
	}
	if warns := bag.Warnings(); len(warns) != 0 {
		t.Fatalf("a match that only omits a variant must not warn, got: %v", warns)
	}
}
