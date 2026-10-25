package sema

import (
	"github.com/kova/kova-compiler/pkg/ast"
	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// Match arm result-type unification.
//
// A match has a single result type: every arm that yields a value must yield
// a value of that type. Previously each match simply adopted the *first*
// arm's body type and never checked or coerced the remaining arms, so an arm
// of a different type silently produced ill-typed LLVM IR:
//
//	match n { 0 => 1, 1 => "one", _ => 3 }   -> phi i32 [ 1 ], [ {ptr,i64} ]
//	match n { 0 => panic("x"), _ => 5 }      -> phi void  [ undef ], [ 5 ]
//	match n { 0 => Ok(1), _ => Err("bad") }  -> phi { i8, i32, {} } vs
//	                                                 { i8, {}, {ptr,i64} }
//
// (llc rejects all three with a confusing "type mismatch" error.) The last
// case is the interesting one: the Ok/Err constructors each leave the generic
// argument they cannot infer from the payload at the `()` placeholder, so
// neither arm alone names the result type — the arms have to be *joined*.
//
// This pass therefore:
//
//  1. lowers every arm (pattern, guard, body);
//  2. joins the result types of the arms that yield a value, where the join
//     models the conversions the rest of the compiler already performs:
//     integer widening, `&str`/`String`, and the payload slots of
//     `Result`/`Option`/`Vec`/... (`()` acts as the unresolved-generic
//     placeholder, as in innerCoercible);
//  3. coerces each arm body to the joined type with tryCoerce — which knows
//     how to rebuild a `Result`/`Option` whose slot type changed — and
//     reports `match arm result type X does not match the other arms' type Y`
//     for an arm that cannot be represented as the join.
//
// Arms that yield no value do not constrain the join: a body that diverges
// (`return`, `break`, `continue`, `panic(...)`, or a branch that always does
// one of those) is skipped, and a body that falls through with `()` is only
// an error in expression position, where its missing value would be
// observable.

// armResult describes what a single match-arm body yields.
type armResult struct {
	// valueType is the type of the value the arm yields, or nil when the arm
	// yields no value at all (it falls through with `()`).
	valueType *Type
	// diverges is true when the arm cannot fall through to the end of the
	// match: it returns, breaks, continues or panics.
	diverges bool
}

// armResultOf classifies an arm body.
func armResultOf(b *Block) armResult {
	if b == nil {
		return armResult{diverges: true}
	}
	if b.Expr != nil {
		if b.Expr.Type().IsNever() {
			return armResult{diverges: true}
		}
		return armResult{valueType: b.Expr.Type()}
	}
	if len(b.Stmts) > 0 && stmtDiverges(b.Stmts[len(b.Stmts)-1]) {
		return armResult{diverges: true}
	}
	return armResult{}
}

// stmtDiverges reports whether a statement always transfers control out of
// the enclosing match arm.
func stmtDiverges(s Stmt) bool {
	switch v := s.(type) {
	case *ReturnStmt, *BreakStmt, *ContinueStmt:
		return true
	case *IfStmt:
		// An if/else leaves no fall-through only when both branches do.
		return v.Else != nil && blockDiverges(v.Then) && blockDiverges(v.Else)
	case *MatchStmt:
		if len(v.Arms) == 0 {
			return false
		}
		for i := range v.Arms {
			if !armResultOf(v.Arms[i].Body).diverges {
				return false
			}
		}
		return true
	}
	return false
}

// blockDiverges reports whether every path through the block leaves it.
func blockDiverges(b *Block) bool {
	if b == nil {
		return false
	}
	if b.Expr != nil {
		return b.Expr.Type().IsNever()
	}
	if len(b.Stmts) == 0 {
		return false
	}
	return stmtDiverges(b.Stmts[len(b.Stmts)-1])
}

// joinMatchArmType returns a type that can represent both a and b, or nil when
// no such type exists. A nil argument is the identity element, `Never` (the
// type of `panic(...)`) joins with everything, and `()` joins with any type as
// that type so that a value-less arm never forces the whole match to be unit.
func (c *checker) joinMatchArmType(a, b *Type) *Type {
	if a == nil {
		return b
	}
	if b == nil {
		return a
	}
	if a == b {
		return a
	}
	if a.Kind == TypeNever {
		return b
	}
	if b.Kind == TypeNever {
		return a
	}
	if a.Kind == TypeUnit {
		return b
	}
	if b.Kind == TypeUnit {
		return a
	}
	if a.Kind == b.Kind {
		switch a.Kind {
		case TypeResult:
			ok, okOK := c.joinMatchSlot(a.Elem, b.Elem)
			errTy, errOK := c.joinMatchSlot(a.Output, b.Output)
			if okOK && errOK {
				return c.prog.Types.makeResult(ok, errTy)
			}
		case TypeOption:
			if elem, ok := c.joinMatchSlot(a.Elem, b.Elem); ok {
				return c.prog.Types.makeOption(elem)
			}
		case TypeVec, TypeSlice, TypeArray:
			if elem, ok := c.joinMatchSlot(a.Elem, b.Elem); ok {
				return c.prog.Types.makeVec(elem)
			}
		case TypeHashMap:
			k, okK := c.joinMatchSlot(a.Elem, b.Elem)
			v, okV := c.joinMatchSlot(a.Output, b.Output)
			if okK && okV {
				return c.prog.Types.makeHashMap(k, v)
			}
		case TypeSet:
			if elem, ok := c.joinMatchSlot(a.Elem, b.Elem); ok {
				return c.prog.Types.makeSet(elem)
			}
		}
	}
	// Integer widening: the code generator coerces integer widths when a
	// value is stored into a typed slot (see Emitter.coerce), so arms of
	// different widths unify at the wider type of the same signedness.
	if a.IsInteger() && b.IsInteger() && a.IsSigned() == b.IsSigned() {
		if a.Size >= b.Size {
			return a
		}
		return b
	}
	// String / &str: prefer the owned String so that no arm yields a borrowed
	// view of a temporary.
	if a.Kind == TypeString && b.Kind == TypeStrRef {
		return a
	}
	if a.Kind == TypeStrRef && b.Kind == TypeString {
		return b
	}
	// Two arms of the same trait object type (e.g. both `dyn Show`).
	if a.Kind == TypeTraitObj && b.Kind == TypeTraitObj && a.Trait == b.Trait {
		return a
	}
	if c.typesCompatible(a, b) {
		return a
	}
	return nil
}

// joinMatchSlot joins one payload slot of a structured type (Result::Elem,
// Option::Elem, ...). `()` is the placeholder an unresolved generic argument
// carries, so it joins with the concrete type another arm supplies — the case
// that makes `Ok(1)` / `Err("bad")` arms type as Result<i32, String>.
func (c *checker) joinMatchSlot(a, b *Type) (*Type, bool) {
	if a == nil {
		return b, true
	}
	if b == nil {
		return a, true
	}
	if a == b {
		return a, true
	}
	if a.Kind == TypeUnit {
		return b, true
	}
	if b.Kind == TypeUnit {
		return a, true
	}
	if j := c.joinMatchArmType(a, b); j != nil {
		return j, true
	}
	return nil, false
}

// joinArmResults joins the result types of a set of alternatives that yield a
// value - the arms of a match or the branches of an if/else. Alternatives that
// yield nothing do not constrain the join (an arm whose body is `()` only
// matters in value position, where the caller reports it), `Never` joins with
// everything, and a join that does not exist leaves the accumulator as it was so
// the caller can still compare each alternative with it.
//
// It returns `()` when no alternative yields a value at all, and `Never` when
// every alternative diverges (returns, breaks, continues, panics), because such
// a match/if never completes and its value stays assignable to any declared
// type.
func (c *checker) joinArmResults(results []armResult) *Type {
	var unified *Type
	sawValue := false
	for i := range results {
		t := results[i].valueType
		if t == nil {
			continue
		}
		if !sawValue {
			unified, sawValue = t, true
			continue
		}
		if j := c.joinMatchArmType(unified, t); j != nil {
			unified = j
		}
	}
	if !sawValue {
		unified = c.prog.Types.Unit
		allDiverging := len(results) > 0
		for i := range results {
			if !results[i].diverges {
				allDiverging = false
				break
			}
		}
		if allDiverging {
			unified = c.prog.Types.Never
		}
	}
	return unified
}

// matchArmTypeOK reports whether an arm's result type can be represented as
// the joined type of the match.
func (c *checker) matchArmTypeOK(src, unified *Type) bool {
	if src == nil || unified == nil || src == unified {
		return true
	}
	if src.Kind == TypeNever {
		return true
	}
	if c.joinMatchArmType(src, unified) != nil {
		return true
	}
	// tryCoerce models a few conversions the join does not, such as
	// concrete -> dyn Trait and closure -> fn.
	return c.assignable(src, unified)
}

// matchArmFits reports whether an arm whose value has type src can be delivered
// where the declared result type expected is required.
//
// This is deliberately a small, explicit allowlist of the conversions the rest
// of the compiler really performs at a coercion site (`tryCoerce` for the arm
// body, `Emitter.coerce` for the phi): a concrete value into a `dyn Trait` fat
// pointer, a callable into `fn`, an integer widening of the same signedness,
// `&str` <-> String, and a structured payload join for
// Result/Option/Vec/.../HashMap/Set. Anything else - including two different
// pointer or function types, which the general assignability predicate is too
// lax about - is not enough to adopt the declared type, so the ordinary arm
// join keeps reporting its own mismatch.
func (c *checker) matchArmFits(src, expected *Type) bool {
	if src == nil || expected == nil {
		return false
	}
	if src == expected || src.Kind == TypeNever {
		return true
	}
	// Concrete value (including a closure) into a trait object, or a trait
	// object into one of its supertraits.
	if expected.Kind == TypeTraitObj || src.Kind == TypeTraitObj {
		return c.assignable(src, expected)
	}
	if src.IsInteger() && expected.IsInteger() {
		return c.assignable(src, expected)
	}
	if (src.Kind == TypeString && expected.Kind == TypeStrRef) ||
		(src.Kind == TypeStrRef && expected.Kind == TypeString) {
		return true
	}
	if src.Kind == TypeClosure && expected.Kind == TypeFn {
		return c.fnSignaturesMatch(src, expected)
	}
	if src.Kind == expected.Kind {
		switch src.Kind {
		case TypeResult, TypeOption, TypeVec, TypeSlice, TypeArray, TypeHashMap, TypeSet:
			return c.joinMatchArmType(src, expected) != nil
		}
	}
	return false
}

// armsRepresentable reports whether every arm that yields a value can be
// represented as the joined type unified.
func (c *checker) armsRepresentable(results []armResult, unified *Type) bool {
	for i := range results {
		r := results[i]
		if r.diverges || r.valueType == nil {
			continue
		}
		if !c.matchArmTypeOK(r.valueType, unified) {
			return false
		}
	}
	return true
}

// armsFitExpected reports whether every arm that yields a value is deliverable
// at the declared result type expected - for example when the arms are two
// different concrete structs and the function is declared to return the trait
// object that both of them implement.
func (c *checker) armsFitExpected(results []armResult, expected *Type) bool {
	saw := false
	for i := range results {
		r := results[i]
		if r.diverges {
			continue
		}
		if r.valueType == nil {
			// A value-less arm is reported separately (it is only an error when
			// the match's value is consumed); it must not stop the other arms
			// from unifying at the declared type.
			continue
		}
		if !c.matchArmFits(r.valueType, expected) {
			return false
		}
		saw = true
	}
	return saw
}

// armLocation returns the span to report an arm-level diagnostic at.
func armLocation(arm MatchArm, fallback diagnostics.Span) diagnostics.Span {
	if arm.Span.Start.Line != 0 {
		return arm.Span
	}
	return fallback
}

// checkMatchArms lowers the arms of a match and unifies their result types,
// returning the arms and the match's result type. valueUsed reports whether
// the match's value is consumed (expression position) or discarded (statement
// position). expected is the type the surrounding context requires the match to
// produce (a declared return type, a `let` annotation, a parameter type, an
// assignment target, or nil when nothing constrains it); see the unification
// step below for how it is used.
func (c *checker) checkMatchArms(span diagnostics.Span, scrutTy *Type, aarms []ast.MatchArm, valueUsed bool, expected *Type) ([]MatchArm, *Type) {
	arms := make([]MatchArm, 0, len(aarms))
	results := make([]armResult, 0, len(aarms))
	for _, a := range aarms {
		// Create a new scope for each arm so pattern variables don't leak
		// across arms or across multiple matches.
		oldScope := c.scope
		c.scope = NewScope(oldScope)
		c.scope.Func = oldScope.Func
		pat := c.checkPattern(a.Pattern, scrutTy)
		// One name, one element: `(x, x)` read as an equality test but tested
		// nothing, and bound whichever element it reached last.
		c.checkPatternBindings(pat, a.Span)
		var guard Expr
		if a.Guard != nil {
			guard = c.checkExpr(a.Guard)
			// A guard is a run-time condition, so it must be a `bool` like an
			// `if` condition. This was unchecked: `n if 42 => ..` was accepted
			// and the backend then truncated or mis-typed the value, so a
			// string or float guard reached `llc` and failed there with a raw
			// backend error (`'%sval' defined with type '{ ptr, i64 }' but
			// expected 'i1'`, `br i1 1.5`) instead of a type diagnostic. An
			// integer guard was worse: `x if 42` compiled and silently
			// evaluated as false, so the arm was skipped. Reported here because
			// both the expression and the statement form of `match` lower their
			// arms through this function.
			if gt := guard.Type(); gt != nil && !gt.IsBool() {
				c.bag.Error(diagnostics.EMatch004, a.Guard.Span(), "match guard must be bool, got %s", gt)
			}
		}
		// The arm's body value must be usable at the match's declared type
		// too, so a nested match (or a match in trailing position of the arm's
		// block) unifies at it as well. When the match's value is used, the
		// body's value is consumed even when nothing declares the match's type,
		// so mark the body block: a trailing `if`/`else` is then lowered as the
		// body's value exactly like a trailing `match` already is. Without the
		// mark the trailing if stayed a statement, its branch values were
		// discarded, and a valid block-bodied arm was rejected with "match arm
		// yields no value, but the other arms yield i32".
		oldConsumed := c.blockValueConsumed
		c.blockValueConsumed = valueUsed
		body := c.checkBlockExpecting(a.Body, expected)
		c.blockValueConsumed = oldConsumed
		c.scope = oldScope
		arms = append(arms, MatchArm{Span: a.Span, Pattern: pat, Guard: guard, Body: body, Origin: a.Origin})
		results = append(results, armResultOf(body))
	}

	// Join the result types of the arms that yield a value.
	unified := c.joinArmResults(results)
	// The arms can also be joined at the *declared* result type. `Circle` and
	// `Square` have no common type of their own, but a function declared to
	// return `dyn Shape` accepts either, so the match's result type is the
	// declared type and each arm is coerced to it before the phi (without this,
	// every arm but the first was reported as a mismatch, and before arm
	// unification existed the backend built a phi out of a Circle and a
	// Square). Arms that the declared type cannot represent keep the ordinary
	// join, so the mismatch diagnostics below are unchanged for them.
	if expected != nil && !c.armsRepresentable(results, unified) && c.armsFitExpected(results, expected) {
		unified = expected
	}

	// Coerce every value-producing arm to the joined type and report the arms
	// that cannot be represented as it.
	for i := range arms {
		body := arms[i].Body
		if body == nil {
			continue
		}
		res := results[i]
		if res.diverges {
			continue
		}
		if res.valueType == nil {
			// The arm falls through with `()`. Only an error in expression
			// position, where the missing value would be observed.
			if valueUsed && unified.Kind != TypeUnit && unified.Kind != TypeNever {
				c.bag.Error(diagnostics.EMatch002, armLocation(arms[i], span),
					"match arm yields no value, but the other arms yield %s", unified)
			}
			continue
		}
		body.Expr = c.tryCoerce(body.Expr, unified)
		src := body.Expr.Type()
		if src == nil {
			src = res.valueType
		}
		if !c.matchArmTypeOK(src, unified) {
			c.bag.Error(diagnostics.EMatch001, armLocation(arms[i], span),
				"match arm result type %s does not match the other arms' type %s", src, unified)
			continue
		}
		// The block now has the match's result type. Arms whose value differs
		// only in integer width carry no CoerceExpr (the code generator
		// widens at the phi, see Emitter.coerce), so record the unified type
		// for the HIR while the arm's own expression keeps its type.
		body.Type = unified
	}
	return arms, unified
}
