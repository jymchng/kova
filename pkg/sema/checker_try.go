package sema

import (
	"strings"

	"github.com/kova/kova-compiler/pkg/ast"
	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// This file checks `try`/`catch`/`finally` (PRD p3-08).
//
// The one decision that shapes everything here is that catch dispatch is
// *static*. Kova errors are ordinary values - a struct, an enum, a `String` -
// with no run-time type tag, so there is nothing to compare against at run
// time. There is also no need to: a `?` site's error type is known at compile
// time, which is what lets the checker pick the clause it transfers to and
// reject a clause that can never run. That is why the form needs no exception
// table and no unwinding, exactly as PRD section 8 asks.
//
// The error union of a try body is the set of error types its own `?` sites can
// produce. A `?` handled by a *nested* try never reaches this one, so it is not
// in this union; a `?` that no inner try handles is, and so is one this try
// catches.

// tryScope is one `try` region currently being checked, innermost last.
type tryScope struct {
	node *TryCatch
}

// catchFor records errTy in the error unions the error escapes through and
// returns the clause that catches it, or nil when nothing does.
//
// Walking outwards is what makes a nested try behave: an inner try that does
// not name errTy lets it pass to the next enclosing try, and only the innermost
// try actually handles it. Recording on every scope on the way out is the same
// statement in the other direction - the error is in the union of each body it
// escapes, and only stops escaping at the scope that catches it.
func (c *checker) catchFor(errTy *Type) *CatchClause {
	for i := len(c.tryStack) - 1; i >= 0; i-- {
		sc := c.tryStack[i]
		sc.node.ErrTypes = append(sc.node.ErrTypes, errTy)
		for _, cc := range sc.node.Catches {
			if cc.Unreachable {
				continue
			}
			if c.typesCompatible(errTy, cc.ErrType) {
				return cc
			}
		}
	}
	return nil
}

// checkTryCatch lowers a `try`/`catch`/`finally`.
func (c *checker) checkTryCatch(v *ast.TryCatch) *TryCatch {
	tc := &TryCatch{SpanV: v.S}

	// 1. Resolve the clause types and find clauses an earlier clause shadows.
	//    This is type-level only, so it has to happen before the body is
	//    checked: an unreachable clause must not be the one a `?` selects.
	seen := make([]*Type, 0, len(v.Catches))
	for _, ac := range v.Catches {
		cc := &CatchClause{SpanV: ac.S, ErrType: c.resolveType(ac.ErrType)}
		for _, prev := range seen {
			if c.typesCompatible(prev, cc.ErrType) {
				cc.Unreachable = true
				c.bag.Error(diagnostics.ETryUnreach, ac.S,
					"unreachable `catch` clause: an earlier clause already catches %s", typeLabel(cc.ErrType))
				break
			}
		}
		seen = append(seen, cc.ErrType)
		tc.Catches = append(tc.Catches, cc)
	}

	// 2. Check the body with this try region visible to `?`.
	c.tryStack = append(c.tryStack, &tryScope{node: tc})
	tc.Body = c.checkBlock(v.Body)
	c.tryStack = c.tryStack[:len(c.tryStack)-1]

	// 3. A clause whose type the body cannot fail with is dead. Spelling out
	//    the union in the message is what makes the report actionable: the
	//    reader can see which type they should have written.
	for _, cc := range tc.Catches {
		if cc.Unreachable {
			continue
		}
		if !errUnionContains(tc.ErrTypes, cc.ErrType, c) {
			c.bag.Error(diagnostics.ETryType, cc.SpanV,
				"`catch` clause binds %s, which `try` cannot fail with; its errors are %s",
				typeLabel(cc.ErrType), errUnionLabel(tc.ErrTypes))
		}
	}
	// A body with no `?` at all cannot fail, so every clause is dead. Reported
	// as a warning rather than an error: the code still does what it says, and
	// the clause becomes live the moment a fallible call is added.
	if len(tc.ErrTypes) == 0 && len(tc.Catches) > 0 {
		c.bag.Warning(diagnostics.WTryNoErr, v.Body.Span(),
			"`try` block cannot fail: it contains no `?`, so no `catch` clause can ever run")
	}

	// 4. Catch bodies are outside the try region: an error raised while
	//    handling one propagates outwards rather than to a sibling clause.
	for i, ac := range v.Catches {
		cc := tc.Catches[i]
		old := c.scope
		c.scope = NewScope(old)
		if ac.Binding != "" {
			lv := &LocalVar{Name: ac.Binding, Type: cc.ErrType, Index: c.scope.NewSlot(), Span: ac.BindSpan}
			c.scope.Define(ac.Binding, &Symbol{Kind: SymLocal, Name: ac.Binding, Typ: cc.ErrType, Var: lv, Span: ac.BindSpan})
			cc.Binding = lv
		}
		cc.Body = c.checkBlock(ac.Body)
		c.scope = old
	}

	// 5. `finally` runs on every exit edge, so it may not take an exit of its
	//    own: a `return` there would replace the result the try was delivering,
	//    and a `break`/`continue` would leave the loop the try sits in.
	if v.Finally != nil {
		tc.Finally = c.checkBlock(v.Finally)
		if j := firstJumpIn(tc.Finally); j != "" {
			c.bag.Error(diagnostics.ETryFinally, tc.Finally.Span,
				"a `finally` block cannot complete normally: this one contains a `%s`, which would replace the result the `try` was delivering", j)
		}
		if tc.Finally.Expr != nil {
			// A block's trailing expression without a semicolon is its value, so
			// `finally { println(x) }` technically has one - of type `()`. Only
			// a value that could actually be mistaken for the try's result is a
			// mistake, so a unit-valued trailing expression stays legal.
			if ft := tc.Finally.Expr.Type(); ft != nil && ft.Kind != TypeUnit {
				c.bag.Error(diagnostics.ETryFinally, tc.Finally.Expr.Span(),
					"a `finally` block yields no value, but this one yields %s: the value of the `try` is the body's or a `catch` block's, and `finally` never changes it",
					typeLabel(ft))
			}
		}
	}

	// 6. The value of the try: the body's, or a catch block's when the body
	//    yields nothing. They are unified here so the emitter has one type.
	tc.Ty = joinTryValue(c, tc, v.S)
	return tc
}

// joinTryValue computes the value type of a try/catch: the body's value type
// when it has one, otherwise the first catch block that does. Every value that
// reaches the join must have that type, so a conflicting catch block is
// reported rather than silently converted.
func joinTryValue(c *checker, tc *TryCatch, span diagnostics.Span) *Type {
	unit := c.prog.Types.Unit
	ty := unit
	if tc.Body != nil && tc.Body.Type != nil && tc.Body.Type.Kind != TypeUnit {
		ty = tc.Body.Type
	}
	for _, cc := range tc.Catches {
		ct := cc.Body.Type
		if ct == nil || ct.Kind == TypeUnit {
			continue
		}
		if ty.Kind == TypeUnit {
			ty = ct
			continue
		}
		if !c.typesCompatible(ty, ct) {
			c.bag.Error(diagnostics.EType002, span,
				"the value of this `try` is inconsistent: the body yields %s but `catch` yields %s; give them the same type or discard both values",
				typeLabel(ty), typeLabel(ct))
		}
	}
	return ty
}

// errUnionContains reports whether ty is one of the body's error types.
func errUnionContains(union []*Type, ty *Type, c *checker) bool {
	for _, u := range union {
		if c.typesCompatible(u, ty) {
			return true
		}
	}
	return false
}

// errUnionLabel renders the body's error union for a diagnostic.
func errUnionLabel(union []*Type) string {
	if len(union) == 0 {
		return "none: nothing in the `try` block can fail"
	}
	parts := make([]string, 0, len(union))
	seen := make(map[string]bool, len(union))
	for _, u := range union {
		l := typeLabel(u)
		if seen[l] {
			continue
		}
		seen[l] = true
		parts = append(parts, l)
	}
	if len(parts) == 1 {
		return parts[0]
	}
	return strings.Join(parts[:len(parts)-1], ", ") + " and " + parts[len(parts)-1]
}

// typeLabel names a type in a diagnostic. A nil type is the unit type here: a
// `?` whose inner error slot was unset still has to be reportable.
func typeLabel(t *Type) string {
	if t == nil {
		return "()"
	}
	return t.String()
}

// firstJumpIn returns the keyword of the first `return`, `break` or
// `continue` reachable in b, or "" when the block cannot jump out of itself.
// It is what makes "a `finally` block cannot complete normally" decidable
// without running the block.
func firstJumpIn(b *Block) string {
	if b == nil {
		return ""
	}
	for _, s := range b.Stmts {
		if j := firstJumpInStmt(s); j != "" {
			return j
		}
	}
	return ""
}

func firstJumpInStmt(s Stmt) string {
	switch v := s.(type) {
	case *ReturnStmt:
		return "return"
	case *BreakStmt:
		return "break"
	case *ContinueStmt:
		return "continue"
	case *IfStmt:
		if j := firstJumpIn(v.Then); j != "" {
			return j
		}
		return firstJumpIn(v.Else)
	case *WhileStmt:
		return firstJumpIn(v.Body)
	case *LoopStmt:
		return firstJumpIn(v.Body)
	case *ForStmt:
		return firstJumpIn(v.Body)
	case *MatchStmt:
		for _, arm := range v.Arms {
			if j := firstJumpIn(arm.Body); j != "" {
				return j
			}
		}
		return ""
	case *TryCatch:
		if j := firstJumpIn(v.Body); j != "" {
			return j
		}
		for _, cc := range v.Catches {
			if j := firstJumpIn(cc.Body); j != "" {
				return j
			}
		}
		return ""
	}
	return ""
}
