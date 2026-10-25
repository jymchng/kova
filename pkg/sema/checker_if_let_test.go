package sema

import (
	"testing"

	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// `if let` and `while let` as the checker sees them (PRD p2-08).
//
// The parser resolves both spellings into the match and the loop they stand for
// (see pkg/parser/parser_if_let_test.go), so what the checker has to get right is
// what the desugaring *means*:
//
//   - the pattern's bindings are in scope in the success block only,
//   - the guard sees them and must be a `bool`,
//   - the scrutinee is matched with the ordinary pattern rules, so a pattern of
//     the wrong shape is the matcher's diagnostic, not a new one,
//   - an `else` an irrefutable pattern makes unreachable is reported at the
//     `else` with W-LET-EXHAUST, while the total arm the compiler contributed
//     when no `else` was written is never reported at all,
//   - the loop repeats until the pattern fails.
//
// The executable behaviour is pinned by tests/integration/test_if_let.kova,
// test_while_let.kova and their negative siblings.

// TestIfLetBindsInsideTheSuccessBlockOnly: the binding lives in the arm's block,
// so using it after the statement is an undefined name.
func TestIfLetBindsInsideTheSuccessBlockOnly(t *testing.T) {
	prog, bag := analyze(t, `fn main() {
    let o: Option<i32> = Some(1)
    if let Some(v) = o {
        println(v)
    }
    println(v)
}
`)
	if prog == nil {
		t.Fatalf("the program did not analyse at all")
	}
	d := requireCode(t, bag, diagnostics.EType035)
	if d.Message == "" {
		t.Fatalf("the diagnostic has no message")
	}
}

// TestIfLetGuardMustBeBool: a guard is a run-time condition, so it is checked
// like a match guard's - the sugar adds no second rule.
func TestIfLetGuardMustBeBool(t *testing.T) {
	_, bag := analyze(t, `fn main() {
    let o: Option<i32> = Some(1)
    if let Some(v) = o if v {
        println(v)
    }
}
`)
	requireCode(t, bag, diagnostics.EMatch004)
}

// TestIfLetPatternUsesTheMatchersDiagnostic: a `Some` pattern against an `i32`
// is rejected by the pattern checker the sugar reuses, so the message names the
// Option requirement instead of an if-let-specific one.
func TestIfLetPatternUsesTheMatchersDiagnostic(t *testing.T) {
	_, bag := analyze(t, `fn main() {
    if let Some(v) = 5 {
        println(1)
    }
}
`)
	requireCode(t, bag, diagnostics.ECall053)
}

// TestIfLetIrrefutablePatternWithElseWarns is the W-LET-EXHAUST condition: the
// pattern cannot fail, so the `else` the user wrote can never run.
func TestIfLetIrrefutablePatternWithElseWarns(t *testing.T) {
	_, bag := analyze(t, `fn main() {
    let o: Option<i32> = Some(3)
    if let x = o {
        println(x)
    } else {
        println(0)
    }
}
`)
	requireNoErrors(t, bag)
	w := requireWarning(t, bag, diagnostics.WLetExhaust)
	if w.Span.Start.Line != 5 {
		t.Fatalf("the warning is at line %d, want line 5 (the `else`)", w.Span.Start.Line)
	}
	if msg := w.Message; msg == "" {
		t.Fatalf("the warning has no message")
	}
}

// TestIfLetIrrefutablePatternWithoutElseIsQuiet: with no `else`, the only arm an
// earlier arm makes dead is the compiler's own total arm. Reporting it would
// warn about code no one wrote, at a span no one can point at.
func TestIfLetIrrefutablePatternWithoutElseIsQuiet(t *testing.T) {
	_, bag := analyze(t, `fn main() {
    let o: Option<i32> = Some(3)
    if let x = o {
        println(x)
    }
}
`)
	requireNoErrors(t, bag)
	if ws := bag.Warnings(); len(ws) != 0 {
		t.Fatalf("expected no warnings, got: %v", ws)
	}
}

// TestWhileLetTotalsTheMatchSilently: the `break` arm of a `while let` is the
// compiler's as well, so an irrefutable pattern (an infinite loop) produces no
// unreachable-arm warning either.
func TestWhileLetTotalsTheMatchSilently(t *testing.T) {
	_, bag := analyze(t, `fn next(i: i32) -> Option<i32> {
    if i < 3 {
        return Some(i)
    }
    return None
}

fn main() {
    let mut i = 0
    if let v = 5 {
        println(v)
    }
    while let Some(x) = next(i) {
        println(x)
        i = i + 1
    }
}
`)
	requireNoErrors(t, bag)
	for _, w := range bag.Warnings() {
		if w.Code == diagnostics.WMatch001 || w.Code == diagnostics.WLetExhaust {
			t.Fatalf("unexpected unreachable-arm warning: %v", w)
		}
	}
}

// TestIfLetInValuePositionNeedsBothBranches: an `if let` whose value is consumed
// has to produce one from the failure path too, exactly as an `if` without an
// `else` does.
func TestIfLetInValuePositionNeedsBothBranches(t *testing.T) {
	_, bag := analyze(t, `fn main() {
    let o: Option<i32> = Some(2)
    let v: i32 = if let Some(x) = o { x }
    println(v)
}
`)
	if !bag.HasErrors() {
		t.Fatalf("expected the value-less `if let` to be rejected, got: %v", bag.All())
	}
}

// TestIfLetValuePositionBranchesUnify: with both branches the value is the
// match's value, and each branch is delivered at the declared type.
func TestIfLetValuePositionBranchesUnify(t *testing.T) {
	prog, bag := analyze(t, `fn pick(o: Option<i32>) -> i32 {
    return if let Some(x) = o { x } else { 0 }
}

fn main() {
    println(pick(Some(1)))
}
`)
	requireNoErrors(t, bag)
	fn := findFunction(t, prog, "pick")
	if fn == nil {
		t.Fatalf("function pick is missing")
	}
	if fn.RetType == nil || fn.RetType.Kind != TypeI32 {
		t.Fatalf("pick's return type is %v, want i32", fn.RetType)
	}
}

// requireWarning fails the test unless the bag holds a warning with the code.
func requireWarning(t *testing.T, bag *diagnostics.Bag, code diagnostics.Code) diagnostics.Diagnostic {
	t.Helper()
	for _, d := range bag.Warnings() {
		if d.Code == code {
			return d
		}
	}
	t.Fatalf("expected a warning with code %s, got: %v", code, bag.All())
	return diagnostics.Diagnostic{}
}
