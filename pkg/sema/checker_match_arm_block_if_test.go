package sema

import (
	"strings"
	"testing"
)

// Tests for a block-bodied match arm whose block ends in an `if`/`else`.
//
// A match arm body is a block, and a block delivers its value through a
// trailing `match` (converted to a MatchExpr unconditionally) or a trailing
// `if`/`else` (converted only when the block's value has a declared type). An
// unannotated match (`let m = match c { .. }`) declares no type, so the trailing
// if stayed a statement, its branch values were discarded, and a perfectly valid
// arm was rejected with:
//
//	match arm yields no value, but the other arms yield i32
//
// even though every arm yields one. The spellings that already worked were the
// brace-less `true => if c { 5 } else { 6 }` (an `*ast.IfExpr` from the parser),
// the parenthesised form, and the block form *with* a declared type.
//
// checkMatchArms now marks the arm body as value-consuming when the match's
// value is used, so the block lowers its trailing if as a value (and buildIf
// marks its own branches, which is what lets an `else if` chain or a nested if
// inside the arm deliver a value). Pinned executably by
// tests/integration/test_match_arm_block_if.kova and
// test_match_arm_block_if_no_value.kova.

// matchExprOf returns the *MatchExpr initialiser of the n-th `let` of fnName.
func matchExprOf(t *testing.T, prog *Program, fnName string, n int) *MatchExpr {
	t.Helper()
	init, _ := letExpr(t, prog, fnName, n)
	me, ok := init.(*MatchExpr)
	if !ok {
		t.Fatalf("initialiser is %T, want *MatchExpr", init)
	}
	return me
}

// TestMatchArmBlockTrailingIfYieldsValue is the reported reproduction: the block
// spelling of an if/else in an unannotated match arm must yield the arm's value
// instead of being rejected as value-less.
func TestMatchArmBlockTrailingIfYieldsValue(t *testing.T) {
	src := `fn unannot(c: bool) -> i32 {
    let m = match c { true => { if c { 5 } else { 6 } }, false => 7 }
    return m
}
`
	prog, bag := analyze(t, src)
	requireNoErrors(t, bag)
	me := matchExprOf(t, prog, "unannot", 0)
	if me.Ty == nil || me.Ty.Kind != TypeI32 {
		t.Fatalf("match type = %s, want i32", me.Ty)
	}
	body := me.Arms[0].Body
	if body == nil || body.Expr == nil {
		t.Fatalf("arm 1 body has no value expression (Expr=%v)", body)
	}
	if _, ok := body.Expr.(*IfExpr); !ok {
		t.Fatalf("arm 1 body value is %T, want *IfExpr", body.Expr)
	}
	if got := body.Expr.Type(); got == nil || got.Kind != TypeI32 {
		t.Fatalf("arm 1 value type = %s, want i32", got)
	}
}

// TestMatchArmBlockTrailingIfElseIfChain: an `else if` chain inside a
// block-bodied arm is one value, not a chain of statements whose values are
// discarded.
func TestMatchArmBlockTrailingIfElseIfChain(t *testing.T) {
	src := `fn chain(a: bool, b: bool) -> i32 {
    let m = match a {
        true => { if b { 10 } else if a { 20 } else { 30 } },
        false => 40,
    }
    return m
}
`
	prog, bag := analyze(t, src)
	requireNoErrors(t, bag)
	me := matchExprOf(t, prog, "chain", 0)
	if me.Ty == nil || me.Ty.Kind != TypeI32 {
		t.Fatalf("match type = %s, want i32", me.Ty)
	}
	body := me.Arms[0].Body
	if body == nil || body.Expr == nil {
		t.Fatalf("arm 1 body has no value expression")
	}
	ie, ok := body.Expr.(*IfExpr)
	if !ok {
		t.Fatalf("arm 1 body value is %T, want *IfExpr", body.Expr)
	}
	// The else link of the chain must itself deliver a value.
	if ie.Else == nil || ie.Else.Expr == nil {
		t.Fatalf("else-if chain link has no value expression")
	}
}

// TestMatchArmBlockTrailingIfNested: an `if` nested inside the arm block's
// trailing if must also deliver a value (the branch's value is consumed).
func TestMatchArmBlockTrailingIfNested(t *testing.T) {
	src := `fn nested(a: bool, b: bool) -> i32 {
    let m = match a {
        true => { if b { if a { 1 } else { 2 } } else { 3 } },
        false => 4,
    }
    return m
}
`
	prog, bag := analyze(t, src)
	requireNoErrors(t, bag)
	me := matchExprOf(t, prog, "nested", 0)
	if me.Ty == nil || me.Ty.Kind != TypeI32 {
		t.Fatalf("match type = %s, want i32", me.Ty)
	}
	body := me.Arms[0].Body
	if body == nil || body.Expr == nil {
		t.Fatalf("arm 1 body has no value expression")
	}
	ie, ok := body.Expr.(*IfExpr)
	if !ok {
		t.Fatalf("arm 1 body value is %T, want *IfExpr", body.Expr)
	}
	if ie.Then == nil || ie.Then.Expr == nil {
		t.Fatalf("then branch has no value expression")
	}
	inner, ok := ie.Then.Expr.(*IfExpr)
	if !ok {
		t.Fatalf("nested branch value is %T, want *IfExpr", ie.Then.Expr)
	}
	if inner.Ty == nil || inner.Ty.Kind != TypeI32 {
		t.Fatalf("nested if type = %s, want i32", inner.Ty)
	}
}

// TestMatchArmBlockTrailingIfMismatchedBranches: now that the arm's trailing if
// really is a value, a branch that cannot be represented as its type is reported
// with a real diagnostic rather than being silently discarded.
func TestMatchArmBlockTrailingIfMismatchedBranches(t *testing.T) {
	src := `fn f(c: bool) -> i32 {
    let m = match c { true => { if c { 5 } else { "x" } }, false => 7 }
    return m
}
`
	_, bag := analyze(t, src)
	requireErrorContaining(t, bag, "if/else branches have mismatched types")
}

// TestMatchArmBlockTrailingIfWithoutElseStillReported: the fix must not invent a
// value. An arm block ending in `if c { 5 }` with no else yields nothing, so the
// original diagnostic is still correct (and now names the value-less arm, not a
// discarded branch).
func TestMatchArmBlockTrailingIfWithoutElseStillReported(t *testing.T) {
	src := `fn f(c: bool) -> i32 {
    let m = match c { true => { if c { 5 } }, false => 7 }
    return m
}
`
	_, bag := analyze(t, src)
	requireErrorContaining(t, bag, "match arm yields no value")
}

// TestMatchArmBlockTrailingIfStatementMatchUnchanged: when the match's value is
// discarded (statement position) an arm's trailing if stays a statement, so no
// value-less-arm error is invented for it.
func TestMatchArmBlockTrailingIfStatementMatchUnchanged(t *testing.T) {
	src := `fn f(c: bool) {
    match c { true => { if c { 1 } else { 2 } }, false => { println(0) } }
}
`
	_, bag := analyze(t, src)
	for _, e := range bag.Errors() {
		if strings.Contains(e.Message, "match arm yields no value") {
			t.Fatalf("statement-position match reported a value-less arm: %s", e.Message)
		}
	}
}
