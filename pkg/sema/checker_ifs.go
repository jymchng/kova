package sema

import (
	"github.com/kova/kova-compiler/pkg/ast"
	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// `if`/`else` as a value.
//
// An `if` used where a value is consumed (`let v: dyn Shape = if c { .. } else
// { .. }`, `return if ..`, an argument, a function body's trailing expression)
// must produce one value of one type, and that type is usually already declared
// by the surrounding context. Before this, the parser lowered such an `if` to a
// statement inside a synthetic block, so the if had no value at all and the
// user got a diagnostic about a type that named no type:
//
//	let v: dyn Shape = if n == 0 { Circle { r: 2 } } else { Circle { r: 3 } }
//	-> error: cannot assign () to <unknown>       (before goal #47's Type.String fix)
//
// The fix mirrors the expected-type-aware arm unification added for `match`
// (checker_match_arms.go):
//
//  1. the declared type is threaded into both branches, so a `match` or another
//     `if` in a branch unifies at it as well;
//  2. the branch result types are joined; when every branch that yields a value
//     can be delivered at the declared type (concrete -> dyn Trait, `&str` <->
//     String, closure -> fn, integer widening, Result/Option slot rebuilds), the
//     declared type wins and each branch is coerced to it *before* the phi, so
//     the emitter stores two fat pointers rather than one `{ i32 }` struct into
//     a `{ i8*, i8* }` slot;
//  3. a branch that cannot be represented as the join is reported at its own
//     source span ("if/else branches have mismatched types: X vs Y"), and a
//     branch that yields no value while the other one does is reported too.
//
// Both spellings reach the same lowering: `*ast.IfExpr` (an `if` in expression
// position, built by the parser) and a *trailing* `*ast.IfStmt` of a block whose
// value has a declared non-unit type (a function body ending in `if ... { .. }
// else { .. }`). An `if` used as an ordinary statement keeps its old behaviour:
// it stays a statement and its branch values, if any, are discarded.

// checkIfExpr lowers `if cond { .. } else { .. }` in expression position.
func (c *checker) checkIfExpr(v *ast.IfExpr, expected *Type) *IfExpr {
	var els ast.Stmt
	if v.Else != nil {
		els = v.Else
	}
	return c.buildIf(v.S, v.Cond, v.Then, els, expected)
}

// checkIfValue lowers a trailing `if` statement whose value is the value of the
// block that contains it. It returns the value form when the if yields a value,
// and otherwise the statement form - the branches are lowered either way, so
// the caller never pays for a second pass over them.
func (c *checker) checkIfValue(is *ast.IfStmt, expected *Type) (*IfExpr, *IfStmt) {
	val := c.buildIf(is.S, is.Cond, is.Then, is.Else, expected)
	// A unit-typed if (or one whose every branch diverges) has no value to
	// deliver: keep the statement form so a body ending in
	// `if c { return 1; } else { return 2; }` is emitted exactly as before.
	if val.Ty == nil || val.Ty.Kind == TypeUnit || val.Ty.Kind == TypeNever {
		return nil, &IfStmt{SpanV: is.S, Cond: val.Cond, Then: val.Then, Else: val.Else}
	}
	return val, nil
}

// ifValueExpected reports whether a trailing `if` in a block should be lowered
// as the block's value: only a block with a declared, non-unit value type
// consumes one (a function returning `dyn Shape`, a match arm whose value is
// used, ...). A `()`-returning body keeps treating its trailing `if` as a
// statement, so `fn f() { if c { 1 } else { 2 } }` stays accepted.
func ifValueExpected(expected *Type) bool {
	return expected != nil && expected.Kind != TypeUnit && expected.Kind != TypeNever
}

// buildIf lowers an if/else chain at the declared type expected. `elseS` is the
// parsed else part: a *ast.Block, a nested *ast.IfStmt (`else if`) or nil.
func (c *checker) buildIf(span diagnostics.Span, cond ast.Expr, thenB *ast.Block, elseS ast.Stmt, expected *Type) *IfExpr {
	condH := c.checkExpr(cond)
	if ct := condH.Type(); ct != nil && !ct.IsBool() {
		c.bag.Error(diagnostics.EType021, condSpan(cond, span), "if condition must be bool, got %s", ct)
	}
	// The if is itself a value (buildIf is only reached when it is: an
	// `*ast.IfExpr` in expression position, a trailing if that delivers its
	// block's value, or the `else if` of one), so each branch's value is
	// consumed even when nothing declares the if's type. Mark the branch blocks
	// accordingly, which is what lets a nested `if` inside a branch deliver a
	// value (see checkBlockExpecting).
	oldConsumed := c.blockValueConsumed
	c.blockValueConsumed = true
	thenH := c.checkBlockExpecting(thenB, expected)
	elsH := c.checkElseBranch(elseS, expected)
	c.blockValueConsumed = oldConsumed
	ie := &IfExpr{SpanV: span, Cond: condH, Then: thenH, Else: elsH}

	results := make([]armResult, 0, 2)
	results = append(results, armResultOf(thenH))
	if elsH != nil {
		results = append(results, armResultOf(elsH))
	}
	ty := c.joinArmResults(results)
	if elsH == nil {
		// `if c { 1 }` with no else has no value of its own, exactly as in a
		// statement position: the then-branch's value is discarded.
		ty = c.prog.Types.Unit
	} else if expected != nil && c.armsFitExpected(results, expected) {
		// Every branch that yields a value can be delivered at the declared
		// type, so that is the type of the whole if and of its phi.
		ty = expected
	}
	ie.Ty = ty

	c.coerceIfBranch(thenH, results[0], ty, span, "if")
	if elsH != nil {
		c.coerceIfBranch(elsH, results[1], ty, span, "else")
	}
	return ie
}

// checkElseBranch lowers the else part of an if. An `else if` chain becomes a
// nested if expression in the else block's trailing position, which is how a
// block has always delivered a value.
func (c *checker) checkElseBranch(elseS ast.Stmt, expected *Type) *Block {
	switch e := elseS.(type) {
	case nil:
		return nil
	case *ast.Block:
		return c.checkBlockExpecting(e, expected)
	case *ast.IfStmt:
		nested := c.buildIf(e.S, e.Cond, e.Then, e.Else, expected)
		return &Block{Span: e.S, Expr: nested, Type: nested.Ty}
	case *ast.MatchStmt:
		// `else if let ...`: the destructuring spelling is the match it stands
		// for (see the parser's let-sugar section), so the else block's only
		// statement is that match. A trailing match statement already delivers
		// its block's value (checkBlock promotes it), which is what makes the
		// chain produce the value of the branch that ran.
		return c.checkBlockExpecting(&ast.Block{Base: ast.Base{S: e.S}, Stmts: []ast.Stmt{e}}, expected)
	}
	return nil
}

// coerceIfBranch coerces one branch of an if to the if's result type and
// reports a branch that cannot be represented as it.
func (c *checker) coerceIfBranch(b *Block, res armResult, ty *Type, span diagnostics.Span, which string) {
	if b == nil || res.diverges {
		return
	}
	if b.Expr == nil || res.valueType == nil {
		// The branch falls through with `()` while the other one yields a
		// value: only an error in value position, where the missing value is
		// observable.
		if res.valueType == nil && ty.Kind != TypeUnit && ty.Kind != TypeNever {
			c.bag.Error(diagnostics.EType022, branchSpan(b, span),
				"if/else %s branch yields no value, but the other branch yields %s", which, ty)
		}
		return
	}
	b.Expr = c.tryCoerce(b.Expr, ty)
	src := b.Expr.Type()
	if !c.matchArmTypeOK(src, ty) {
		c.bag.Error(diagnostics.EType023, branchSpan(b, span), "if/else branches have mismatched types: %s vs %s", src, ty)
		return
	}
	// The branch now has the if's result type. A branch whose value differs only
	// in integer width carries no CoerceExpr (the emitter widens at the store),
	// so record the unified type for the HIR while the expression keeps its own.
	b.Type = ty
}

// branchSpan is the span to report a branch-level diagnostic at: the branch's
// own span when it has one, the whole if otherwise.
func branchSpan(b *Block, fallback diagnostics.Span) diagnostics.Span {
	if b != nil && b.Span.Start.Line != 0 {
		return b.Span
	}
	return fallback
}

// condSpan is the span of an if's condition, falling back to the if itself.
func condSpan(cond ast.Expr, fallback diagnostics.Span) diagnostics.Span {
	if cond != nil {
		if s := cond.Span(); s.Start.Line != 0 {
			return s
		}
	}
	return fallback
}
