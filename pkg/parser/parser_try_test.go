package parser

import (
	"testing"

	"github.com/kova/kova-compiler/pkg/ast"
	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// Parser tests for `try`/`catch`/`finally` (PRD p3-08 section 14: "Parser tests
// for catch/finally forms").
//
// The grammar is small and rigid -- a `try` block, then a run of
// `catch <binding>: <Type> { }` clauses, then an optional `finally { }` -- and
// what is pinned below is exactly its shape, because the two mistakes worth
// catching at parse time are structural: a `catch`/`finally` with no `{`, and a
// `try` with neither a `catch` nor a `finally`, which could only ever discard
// its errors rather than handle them.
//
// The binding is a name *or* `_`. The type is mandatory: it is what the clause
// dispatches on, and PRD section 13's second acceptance criterion is that
// multiple clauses select by type, which an untyped "catch everything" clause
// would make meaningless.

// tryCatchOf parses src and returns the first `try` statement of its first
// function body.
func tryCatchOf(t *testing.T, src string) (*ast.TryCatch, *diagnostics.Bag) {
	t.Helper()
	f, bag := parse(t, src)
	for _, item := range f.Items {
		fd, ok := item.(*ast.FnDecl)
		if !ok || fd.Body == nil {
			continue
		}
		for _, s := range fd.Body.Stmts {
			if tc, ok := s.(*ast.TryCatch); ok {
				return tc, bag
			}
		}
	}
	t.Fatalf("no `try` statement among the parsed statements")
	return nil, bag
}

// namedTypeOf returns the last segment a parsed named type spells, or "" when it
// is not a named type. It is how the tests read a clause's error type without
// depending on the rest of the ast.Type struct.
func namedTypeOf(ty ast.Type) string {
	nt, ok := ty.(*ast.NamedType)
	if !ok || len(nt.Path) == 0 {
		return ""
	}
	return nt.Path[len(nt.Path)-1]
}

// TestParseTryWithFinallyOnly: `finally` without a `catch` is legal -- it is how
// a program guarantees cleanup while still letting the error propagate.
func TestParseTryWithFinallyOnly(t *testing.T) {
	tc, bag := tryCatchOf(t, `
fn main() {
    try {
        println(1)
    } finally {
        println(2)
    }
}
`)
	if bag.HasErrors() {
		t.Fatalf("`try`/`finally` must parse cleanly, got: %v", bag.All())
	}
	if len(tc.Catches) != 0 {
		t.Errorf("expected no catch clauses, got %d", len(tc.Catches))
	}
	if tc.Finally == nil {
		t.Fatal("expected the `finally` block to be recorded")
	}
	if len(tc.Finally.Stmts) != 1 {
		t.Errorf("expected the finally block to hold 1 statement, got %d", len(tc.Finally.Stmts))
	}
}

// TestParseTryWithOneCatch records the binding and the type of a clause, which
// are the two things the checker dispatches on.
func TestParseTryWithOneCatch(t *testing.T) {
	tc, bag := tryCatchOf(t, `
fn main() {
    try {
        println(1)
    } catch e: ParseError {
        println(2)
    }
}
`)
	if bag.HasErrors() {
		t.Fatalf("`try`/`catch` must parse cleanly, got: %v", bag.All())
	}
	if len(tc.Catches) != 1 {
		t.Fatalf("expected 1 catch clause, got %d", len(tc.Catches))
	}
	cc := tc.Catches[0]
	if cc.Binding != "e" {
		t.Errorf("expected the clause to bind `e`, got %q", cc.Binding)
	}
	if got := namedTypeOf(cc.ErrType); got != "ParseError" {
		t.Errorf("expected the clause type to be `ParseError`, got %q", got)
	}
	if cc.Body == nil || len(cc.Body.Stmts) != 1 {
		t.Errorf("expected the clause body to hold 1 statement")
	}
	if cc.BindSpan == (diagnostics.Span{}) {
		t.Error("expected the binding to carry a span, so the checker can point at it")
	}
}

// TestParseCatchWildcardBinding: `_` catches without naming the error, so the
// clause records no binding.
func TestParseCatchWildcardBinding(t *testing.T) {
	tc, bag := tryCatchOf(t, `
fn main() {
    try {
        println(1)
    } catch _: ParseError {
        println(2)
    }
}
`)
	if bag.HasErrors() {
		t.Fatalf("`catch _: T` must parse cleanly, got: %v", bag.All())
	}
	if cc := tc.Catches[0]; cc.Binding != "" {
		t.Errorf("`catch _` must record no binding, got %q", cc.Binding)
	}
}

// TestParseTryWithSeveralCatchesAndFinally: the full form, and the order of the
// clauses is the order they were written -- the checker dispatches in that
// order, so a reordering parser would silently change which clause wins.
func TestParseTryWithSeveralCatchesAndFinally(t *testing.T) {
	tc, bag := tryCatchOf(t, `
fn main() {
    try {
        println(1)
    } catch a: First {
        println(2)
    } catch b: Second {
        println(3)
    } finally {
        println(4)
    }
}
`)
	if bag.HasErrors() {
		t.Fatalf("the full form must parse cleanly, got: %v", bag.All())
	}
	if len(tc.Catches) != 2 {
		t.Fatalf("expected 2 catch clauses, got %d", len(tc.Catches))
	}
	if tc.Catches[0].Binding != "a" || namedTypeOf(tc.Catches[0].ErrType) != "First" {
		t.Errorf("clause 1 should be `a: First`, got %q: %q", tc.Catches[0].Binding, namedTypeOf(tc.Catches[0].ErrType))
	}
	if tc.Catches[1].Binding != "b" || namedTypeOf(tc.Catches[1].ErrType) != "Second" {
		t.Errorf("clause 2 should be `b: Second`, got %q: %q", tc.Catches[1].Binding, namedTypeOf(tc.Catches[1].ErrType))
	}
	if tc.Finally == nil {
		t.Fatal("expected the `finally` block to be recorded")
	}
}

// TestParseTryWithoutCatchOrFinallyIsRejected pins the one structural rule the
// parser owns: a `try` that handles nothing and cleans up nothing would discard
// its errors, which the PRD does not define. The error is reported at the body,
// because that is the construct whose errors have nowhere to go.
func TestParseTryWithoutCatchOrFinallyIsRejected(t *testing.T) {
	_, bag := tryCatchOf(t, `
fn main() {
    try {
        println(1)
    }
}
`)
	if !bag.HasErrors() {
		t.Fatal("a `try` with neither a `catch` nor a `finally` must be rejected")
	}
	found := false
	for _, d := range bag.Errors() {
		if d.Code == diagnostics.EParse006 {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected E-PARSE-006, got: %v", bag.All())
	}
}

// TestParseCatchWithoutTypeIsRejected: the type is what the clause dispatches
// on, so it is mandatory. The parser must not silently accept `catch e { }` and
// leave the checker to invent a meaning for it.
func TestParseCatchWithoutTypeIsRejected(t *testing.T) {
	_, bag := parse(t, `
fn main() {
    try {
        println(1)
    } catch e {
        println(2)
    }
}
`)
	if !bag.HasErrors() {
		t.Fatal("a `catch` clause with no type must be rejected")
	}
}

// TestParseTryInExpressionPosition: the same node serves statement and
// expression position, so the expression dispatcher has to reach the same
// grammar. A `try` bound with `let` is the shape every later test relies on.
func TestParseTryInExpressionPosition(t *testing.T) {
	f, bag := parse(t, `
fn main() {
    let v = try {
        1
    } catch e: E {
        2
    }
    println(v)
}
`)
	if bag.HasErrors() {
		t.Fatalf("a `try` in expression position must parse cleanly, got: %v", bag.All())
	}
	if len(f.Items) == 0 {
		t.Fatal("expected the function to parse")
	}
}
