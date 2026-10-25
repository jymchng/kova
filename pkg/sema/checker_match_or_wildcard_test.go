package sema

import (
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// TestOrPatternWildcardAlternativesBindNothing pins PRD p2-09 section 7's own
// example:
//
//	None | Some(_) => fallback()
//
// An or-pattern requires every alternative to bind the *same* names, and the
// wildcard binds none. The pattern `_` used to reach this check as an ordinary
// binding named `_` (the parser left IsWild unset), so the alternatives "bound"
// different name sets and the example was rejected:
//
//	error[E-PAT-OR]: or-pattern alternative 2 binds _: i32, but alternative 1
//	binds no names
//
// The alternatives below are all legal, and the test also asserts that no
// variable is recorded for the wildcard: a `patternBindings` entry is what the
// emitter would allocate a slot for.
func TestOrPatternWildcardAlternativesBindNothing(t *testing.T) {
	prog, bag := analyze(t, `enum Shape {
    Dot,
    Circle(i32),
}

fn from_option(o: Option<i32>) -> i32 {
    return match o {
        None | Some(_) => 1,
    }
}

fn zero_first(o: Option<i32>) -> i32 {
    return match o {
        Some(0) | Some(_) => 2,
        None => 3,
    }
}

fn corners(p: (i32, i32)) -> i32 {
    return match p {
        (0, _) | (_, 0) => 4,
        (x, y) => x + y,
    }
}

fn shapes(s: Shape) -> i32 {
    return match s {
        Shape::Circle(_) | Shape::Dot => 5,
    }
}

fn main() {
    println(from_option(Some(3)))
    println(zero_first(None[i32]))
    println(corners((0, 9)))
    println(shapes(Shape::Circle(7)))
}
`)
	requireNoErrors(t, bag)
	for _, name := range []string{"from_option", "zero_first", "corners", "shapes"} {
		fn := findFunction(t, prog, name)
		if fn == nil || fn.Body == nil || len(fn.Body.Stmts) == 0 {
			t.Fatalf("%s was not lowered", name)
		}
		ret, ok := fn.Body.Stmts[0].(*ReturnStmt)
		if !ok {
			t.Fatalf("%s: expected a return statement, got %T", name, fn.Body.Stmts[0])
		}
		m, ok := ret.Value.(*MatchExpr)
		if !ok {
			t.Fatalf("%s: expected a match expression, got %T", name, ret.Value)
		}
		or, ok := m.Arms[0].Pattern.(*OrPat)
		if !ok {
			t.Fatalf("%s: first arm pattern is %T, want an or-pattern", name, m.Arms[0].Pattern)
		}
		if len(or.Alts) < 2 {
			t.Fatalf("%s: or-pattern has %d alternatives, want at least 2", name, len(or.Alts))
		}
		for i, alt := range or.Alts {
			if got := patternBindings(alt); len(got) != 0 {
				t.Errorf("%s: alternative %d binds %v, want no bindings (the wildcard binds nothing)", name, i+1, got)
			}
		}
	}
}

// TestOrPatternWildcardDoesNotHideRealDivergence is the negative counterpart:
// replacing a wildcard with a *name* on one side only is still E-PAT-OR, and
// the diagnostic must still name the name that side binds.
func TestOrPatternWildcardDoesNotHideRealDivergence(t *testing.T) {
	_, bag := analyze(t, `fn main() {
    let o = Some(3)
    let v = match o {
        None | Some(x) => 1,
    }
    println(v)
}
`)
	errs := bag.Errors()
	if len(errs) != 1 {
		t.Fatalf("expected exactly one diagnostic, got %d: %v", len(errs), errs)
	}
	if errs[0].Code != diagnostics.EPatOr {
		t.Fatalf("code = %s, want %s", errs[0].Code, diagnostics.EPatOr)
	}
	if !containsAll(errs[0].Message, "alternative 2 binds", "`x`") {
		t.Fatalf("message does not name the extra binding: %q", errs[0].Message)
	}
}

// containsAll reports whether s contains every needle, so a message assertion
// reads as the list of facts it must state rather than as one brittle string.
func containsAll(s string, needles ...string) bool {
	for _, n := range needles {
		if !strings.Contains(s, n) {
			return false
		}
	}
	return true
}
