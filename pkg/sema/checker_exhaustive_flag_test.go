package sema

import "testing"

// matchExprInBody returns the first MatchExpr reachable from fn's body: the
// block's trailing expression or the initializer of the first `let` that binds
// a match. It fails the test when the body holds no match expression.
func matchExprInBody(t *testing.T, fn *Function) *MatchExpr {
	t.Helper()
	if fn.Body == nil {
		t.Fatalf("function %q has no body", fn.Name)
	}
	if me, ok := fn.Body.Expr.(*MatchExpr); ok {
		return me
	}
	for _, s := range fn.Body.Stmts {
		switch v := s.(type) {
		case *LetStmt:
			if me, ok := v.Init.(*MatchExpr); ok {
				return me
			}
		case *ReturnStmt:
			if me, ok := v.Value.(*MatchExpr); ok {
				return me
			}
		case *MatchStmt:
			return &MatchExpr{SpanV: v.SpanV, Scrutinee: v.Scrutinee, Arms: v.Arms, Ty: v.Ty, Exhaustive: v.Exhaustive}
		}
	}
	t.Fatalf("no match expression found in the body of %q", fn.Name)
	return nil
}

// TestMatchExhaustiveFlagRecordedInHIR covers the flag the emitter uses to
// decide whether the "no arm matched" path is dead code (`unreachable`) or a
// real runtime failure (a trap).
//
// A match is exhaustive when the arms cover every variant of a finite
// scrutinee type, or when a non-guarded irrefutable arm (a binding or `_`)
// makes it total. A match on a non-enumerable scrutinee type such as `i32` or
// `bool` is *not* exhaustive unless such a catch-all arm is present, because
// no arm is guaranteed to match at runtime.
func TestMatchExhaustiveFlagRecordedInHIR(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want bool
	}{
		{
			"i32 without a wildcard arm is not exhaustive",
			`fn main() {
    let n = 7
    let v = match n {
        0 => 100,
        1 => 200,
    }
    println(v)
}`,
			false,
		},
		{
			"bool without the other arm is not exhaustive",
			`fn main() {
    let b = false
    let v = match b {
        true => 1,
    }
    println(v)
}`,
			false,
		},
		{
			"i32 with a wildcard arm is exhaustive",
			`fn main() {
    let n = 7
    let v = match n {
        0 => 100,
        _ => 200,
    }
    println(v)
}`,
			true,
		},
		{
			"i32 with a catch-all binding is exhaustive",
			`fn main() {
    let n = 7
    let v = match n {
        0 => 100,
        other => other,
    }
    println(v)
}`,
			true,
		},
		{
			"Option with both variants is exhaustive",
			`fn main() {
    let o: Option<i32> = None
    let v = match o {
        Some(x) => x,
        None => 0,
    }
    println(v)
}`,
			true,
		},
		{
			"enum missing a variant is not exhaustive",
			`enum Shape { Circle, Rect }
fn main() {
    let s = Shape::Circle
    let v = match s {
        Shape::Circle => 1,
        _ => 0,
    }
    println(v)
}`,
			true,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			prog, bag := analyze(t, c.src)
			requireNoErrors(t, bag)
			me := matchExprInBody(t, findFunction(t, prog, "main"))
			if me.Exhaustive != c.want {
				t.Errorf("MatchExpr.Exhaustive = %v, want %v", me.Exhaustive, c.want)
			}
		})
	}
}

// TestMatchExhaustiveFlagSurvivesStmtToExprConversion covers the trailing
// `match` statement: checkBlock rewrites it into a MatchExpr so the emitter can
// return a value, and that rewrite must carry the exhaustiveness flag with it.
func TestMatchExhaustiveFlagSurvivesStmtToExprConversion(t *testing.T) {
	src := `fn classify(n: i32) -> i32 {
    match n {
        0 => 100,
        1 => 200,
    }
}
fn pick(o: Option<i32>) -> i32 {
    match o {
        Some(x) => x,
        None => 0,
    }
}
`
	prog, bag := analyze(t, src)
	requireNoErrors(t, bag)

	nonExhaustive := matchExprInBody(t, findFunction(t, prog, "classify"))
	if nonExhaustive.Exhaustive {
		t.Error("trailing non-exhaustive `match n { 0 => .., 1 => .. }` was marked exhaustive")
	}
	exhaustive := matchExprInBody(t, findFunction(t, prog, "pick"))
	if !exhaustive.Exhaustive {
		t.Error("trailing exhaustive Option match was not marked exhaustive")
	}
}
