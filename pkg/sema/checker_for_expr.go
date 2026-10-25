package sema

import (
	"fmt"

	"github.com/kova/kova-compiler/pkg/ast"
	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// `for` as a value.
//
// A control-flow construct whose value is consumed is an expression (PRD
// p2-06). `if`/`else`, `match` and a bare block already were: their branches
// and arms are unified at the declared type and each one is delivered to a phi.
// A `for` loop was the one form left out: its body values were always
// discarded, so building a collection from a computed element needed a
// mutable vector, a loop and a `push` written out by hand:
//
//	let mut doubled: Vec<i32> = Vec::new[i32]()
//	for x in scores {
//	    doubled.push(x * 2)
//	}
//
// The collecting spelling says that once:
//
//	let doubled = for x in scores { x * 2 }
//
// It is lowered by *reusing the loop*, not by adding a second one. The checker
// builds an ordinary ForStmt for the body exactly as it does for a statement
// `for` - same pattern binding, same scope, same iterable rules - and hands it
// a hidden Collect binding. The emitter's existing `for` lowering pushes the
// body's value into that binding's vector each iteration, so an array, a slice,
// a `Vec`, a string and a numeric range all collect with the iteration and
// bounds rules they already had (including the checked element reads of PRD
// p2-04). The value of the expression is the vector.
//
// Two consequences are worth stating because they are the semantics:
//
//   - A loop that runs zero times collects zero elements. That is the answer to
//     PRD section 19's "what is the type of a loop that may run zero times?" for
//     a `for`: the value is a `Vec<T>` that may be empty, so there is no default
//     to invent and no value to lose. A `while` or a `loop`, which has no
//     iteration to collect from, has no expression spelling at all - the parser
//     reports E-EXPR-EMPTY for it rather than handing the reader a unit.
//   - `continue` skips the push for that iteration and `break` stops
//     collecting, because the value is pushed from the body's own value; no
//     second traversal of the body is needed and the body runs exactly once per
//     element (PRD section 16: "avoid double evaluation of conditions and
//     bodies").
func (c *checker) checkForExpr(v *ast.ForExpr) Expr {
	val, stmt := c.checkForValue(v)
	if val != nil {
		return val
	}
	// The loop cannot produce a value - it was rejected, or its body yields
	// nothing to collect - and both were reported by checkForValue. Keep the
	// loop as a statement so the rest of the enclosing block is still checked,
	// and yield a unit so one mistake is not reported twice.
	if stmt != nil {
		c.pendingStmts = append(c.pendingStmts, stmt)
	}
	return &UnitLit{SpanV: v.S}
}

// checkForValue checks a `for` whose body values are consumed and returns
// either the collecting expression or, when it cannot produce a value, the
// ordinary statement loop for the caller to keep (with the diagnostics already
// reported). It is the shared half of the two spellings that consume a loop's
// value: a `for` parsed in expression position (checkForExpr) and a trailing
// `for` promoted to its block's value (see checkBlockExpecting).
func (c *checker) checkForValue(v *ast.ForExpr) (Expr, Stmt) {
	// The body's value is consumed (it is what the loop collects), so a
	// trailing `if` or `match` in the body delivers a value: its branches and
	// arms are unified and a value is produced at the end of the iteration.
	oldConsumed := c.blockValueConsumed
	c.blockValueConsumed = true
	stmt := c.checkStmt(&ast.ForStmt{Base: v.Base, Pattern: v.Pattern, Iter: v.Iter, Body: v.Body})
	c.blockValueConsumed = oldConsumed

	loop, ok := stmt.(*ForStmt)
	if !ok || loop == nil {
		// The loop itself was rejected (a range whose bounds are not integers,
		// for instance) and has already been reported.
		return nil, stmt
	}

	if loop.Range == nil {
		// A range is iterable by construction; any other domain has to be a
		// sequence or a string, or there is nothing to walk. A statement `for`
		// over a non-iterable silently runs zero times, which is a separate
		// defect; a *value*-producing loop cannot be left to say nothing,
		// because the reader would then get an empty vector with no
		// explanation.
		if !isForIterable(loop.Iter.Type()) {
			c.bag.Error(diagnostics.ECall079, forIterSpan(v),
				"a `for` expression needs an iterable type (an array, a slice, a `Vec` or a string), but this is %s", loop.Iter.Type())
			return nil, loop
		}
	}

	// The element type is the body's own value type: one element per iteration.
	var elem *Type
	if loop.Body != nil && loop.Body.Expr != nil {
		elem = loop.Body.Expr.Type()
	}
	if elem == nil || elem.Kind == TypeUnit || elem.Kind == TypeNever {
		// Section 12: "An empty value-producing loop requires an explicit
		// default or is rejected." A `for` cannot take a default - its length
		// is its iteration count - so a body with no value is rejected, naming
		// the two spellings that do have a meaning.
		c.bag.Error(diagnostics.EExprEmpty, forBodySpan(v, loop),
			"a `for` expression collects one value per iteration, but this body yields none; end the body with the value to collect, or write the loop as a statement")
		return nil, loop
	}

	c.forTemps++
	collect := &LocalVar{
		Name:  fmt.Sprintf("__for%d", c.forTemps),
		Type:  c.prog.Types.makeVec(elem),
		Index: c.scope.NewSlot(),
		Span:  v.S,
	}
	loop.Collect = collect
	loop.CollectTy = collect.Type
	loop.CollectElem = elem
	return &ForExpr{SpanV: v.S, Loop: loop, Ty: collect.Type}, loop
}

// forValueFits reports whether a block whose value is the given declared type
// can take a trailing `for` as that value. A collecting loop's value is a
// `Vec<T>`, so only a `Vec` declaration - or none at all, inside a block whose
// value is already consumed - leaves room for it. Anything else (a `()` body, an
// `i32` return type, ...) keeps the loop a statement, which is what it was
// before this PRD.
func forValueFits(expected *Type) bool {
	if expected == nil {
		return true
	}
	return expected.Kind == TypeVec
}

// isForIterable reports whether a `for` loop can walk a type. It mirrors the
// element-type decision the statement form makes: an array, a slice, a `Vec`,
// `&str` and `String` all have elements to iterate.
func isForIterable(t *Type) bool {
	if t == nil {
		return false
	}
	switch t.Kind {
	case TypeArray, TypeSlice, TypeVec, TypeStrRef, TypeString:
		return true
	}
	return false
}

// forElemType is the element type a loop binds for an iterable type: the element
// for a sequence, the Unicode scalar value (a `char`) for a string. It is the
// counterpart of isForIterable and answers nil for a type that cannot be walked.
func (c *checker) forElemType(t *Type) *Type {
	if t == nil {
		return nil
	}
	switch t.Kind {
	case TypeArray, TypeSlice, TypeVec:
		return t.Elem
	case TypeStrRef, TypeString:
		return c.prog.Types.Char
	}
	return nil
}

// forIterSpan is the span to report an unusable domain at: the iterable itself
// when the parser recorded one, the whole loop otherwise.
func forIterSpan(v *ast.ForExpr) diagnostics.Span {
	if v.Iter != nil {
		if s := v.Iter.Span(); s.Start.Line != 0 {
			return s
		}
	}
	return v.S
}

// forBodySpan is the span to report a value-less body at: the body's closing
// position is not recorded, so the body's own span is used, falling back to the
// loop.
func forBodySpan(v *ast.ForExpr, loop *ForStmt) diagnostics.Span {
	if v.Body != nil && v.Body.S.Start.Line != 0 {
		return v.Body.S
	}
	if loop != nil && loop.Body != nil && loop.Body.Span.Start.Line != 0 {
		return loop.Body.Span
	}
	return v.S
}
