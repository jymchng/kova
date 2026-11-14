package sema

import (
	"fmt"
	"strings"

	"github.com/kova/kova-compiler/pkg/ast"
	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// checkBlock lowers an AST block to a HIR block, returning the block's type.
func (c *checker) checkBlock(b *ast.Block) *Block {
	return c.checkBlockExpecting(b, nil)
}

// checkBlockExpecting is checkBlock for a block whose value has a declared
// type. Only the trailing statement can be the block's value, so the
// expectation is installed around that one statement (see checkStmt for which
// statement forms consume it). A function body uses this with its declared
// return type, which is what lets a trailing
// `match n { 0 => Circle { r: 2 }, _ => Square { s: 3 } }` be unified at
// `dyn Shape`.
func (c *checker) checkBlockExpecting(b *ast.Block, expected *Type) *Block {
	if b == nil {
		return &Block{Type: c.prog.Types.Unit}
	}
	// A trailing `if` delivers the block's value when the block's value is
	// consumed: either the surrounding context declares a non-unit type for it
	// (ifValueExpected), or the caller marked the block as value-consuming
	// without a declared type (blockValueConsumed - the body of an arm of a
	// match whose value is used, or an if/else branch of such a value). The
	// mark applies to exactly one block, so it is cleared here and restored on
	// the way out; a construct that really consumes a nested block's value
	// re-marks before lowering it (buildIf, checkMatchArms).
	consumeIf := ifValueExpected(expected) || c.blockValueConsumed
	oldConsumed := c.blockValueConsumed
	c.blockValueConsumed = false
	defer func() { c.blockValueConsumed = oldConsumed }()
	old := c.scope
	c.scope = NewScope(old)
	defer func() { c.scope = old }()
	hb := &Block{Span: b.S}
	for i, st := range b.Stmts {
		var hs Stmt
		if i == len(b.Stmts)-1 && consumeIf {
			// A block with a declared value type consumes the value of a
			// trailing `if`, exactly like a trailing `match`: the bodies end in
			// `if c { Circle { r: 2 } } else { Square { s: 3 } }` and the
			// branches have to be unified and coerced at the declared type
			// before the phi. An if that yields no value stays a statement.
			if is, ok := st.(*ast.IfStmt); ok {
				val, hstmt := c.checkIfValue(is, expected)
				if val != nil {
					hb.Expr = val
					continue
				}
				hb.Stmts = append(hb.Stmts, hstmt)
				continue
			}
			// The same for a trailing `for`: a value-producing loop yields a
			// `Vec<T>`, so it is only promoted when the block's value can be
			// one - a declared `Vec<T>` type, or no declared type at all inside
			// an already value-consuming block (the body of a `for` expression,
			// a match arm whose value is used, ...). The narrow gate matters:
			// `fn f() -> i32 { for i in 0..3 { println(i) } }` must keep
			// reporting the return-type mismatch it reported before, not turn
			// into "this body yields nothing to collect".
			if fs, ok := st.(*ast.ForStmt); ok && forValueFits(expected) {
				val, hstmt := c.checkForValue(&ast.ForExpr{
					Base:    fs.Base,
					Pattern: fs.Pattern,
					Iter:    fs.Iter,
					Body:    fs.Body,
				})
				if val != nil {
					hb.Expr = val
					continue
				}
				if hstmt != nil {
					hb.Stmts = append(hb.Stmts, hstmt)
				}
				continue
			}
		}
		if expected != nil && i == len(b.Stmts)-1 {
			oldExp := c.expectedType
			c.expectedType = expected
			hs = c.checkStmt(st)
			c.expectedType = oldExp
		} else {
			hs = c.checkStmt(st)
		}
		if hs != nil {
			hb.Stmts = append(hb.Stmts, hs)
		}
		// A lowering may have produced more than one statement (destructuring
		// desugars into a temporary plus one binding per name). They belong
		// after the statement that produced them, in this same block, so the
		// names it introduces stay visible to the statements that follow.
		if len(c.pendingStmts) > 0 {
			hb.Stmts = append(hb.Stmts, c.pendingStmts...)
			c.pendingStmts = nil
		}
	}
	// If the last statement was an expression without semicolon, it's the block's value.
	if len(b.Stmts) > 0 {
		if es, ok := b.Stmts[len(b.Stmts)-1].(*ast.ExprStmt); ok && !es.Semi {
			// Already appended to Stmts; pop and use as trailing expr.
			if len(hb.Stmts) > 0 {
				if es2, ok := hb.Stmts[len(hb.Stmts)-1].(*ExprStmt); ok {
					hb.Stmts = hb.Stmts[:len(hb.Stmts)-1]
					hb.Expr = es2.X
				}
			}
		} else if _, ok := b.Stmts[len(b.Stmts)-1].(*ast.TryCatch); ok {
			// A trailing `try` delivers the block's value the same way a
			// trailing match does: it already is an Expr, so the value only
			// has to move from the statement list to the block's expression
			// slot. A try whose value is unit stays a plain statement.
			if len(hb.Stmts) > 0 {
				if tcs, ok := hb.Stmts[len(hb.Stmts)-1].(*TryCatch); ok && tcs.Ty != nil && tcs.Ty.Kind != TypeUnit {
					hb.Stmts = hb.Stmts[:len(hb.Stmts)-1]
					hb.Expr = tcs
					hb.Type = tcs.Ty
				}
			}
		} else if ms, ok := b.Stmts[len(b.Stmts)-1].(*ast.MatchStmt); ok {
			// Match statement as trailing expression. Convert to a
			// MatchExpr so the emitter can return a value.
			if len(hb.Stmts) > 0 {
				// Pop the MatchStmt from the HIR statements.
				if ms2, ok := hb.Stmts[len(hb.Stmts)-1].(*MatchStmt); ok {
					hb.Stmts = hb.Stmts[:len(hb.Stmts)-1]
					// Build a MatchExpr from the MatchStmt's fields.
					hb.Expr = &MatchExpr{
						SpanV:      ms.S,
						Scrutinee:  ms2.Scrutinee,
						Arms:       ms2.Arms,
						Ty:         ms2.Ty,
						Exhaustive: ms2.Exhaustive,
					}
					if hb.Expr.Type() != nil {
						hb.Type = hb.Expr.Type()
					}
				}
			}
		} else if _, ok := b.Stmts[len(b.Stmts)-1].(*ast.Block); ok {
			// A trailing bare block statement delivers its own value, exactly
			// like a trailing expression statement: checkStmt checked it into
			// an ExprStmt wrapping the block's BlockExpr, so promote that to
			// the enclosing block's value instead of discarding it. This is
			// the same treatment a trailing match statement gets above, and it
			// is what a macro body already relied on (the proc interpreter
			// returns a bare block statement's value).
			if len(hb.Stmts) > 0 {
				if es, ok := hb.Stmts[len(hb.Stmts)-1].(*ExprStmt); ok {
					if be, ok := es.X.(*BlockExpr); ok {
						hb.Stmts = hb.Stmts[:len(hb.Stmts)-1]
						hb.Expr = be
						if hb.Expr.Type() != nil {
							hb.Type = hb.Expr.Type()
						}
					}
				}
			}
		}
	}
	if hb.Expr != nil {
		hb.Type = hb.Expr.Type()
	} else {
		hb.Type = c.prog.Types.Unit
	}
	return hb
}

// stmtCarriesBlockValue reports whether a statement's expression can be the
// value of the enclosing block and therefore consumes the block-value
// expectation installed by checkBlockExpecting. Every other statement form
// drops it, so that (for example) an `if` condition is never typed by the
// function's declared return type.
func stmtCarriesBlockValue(s ast.Stmt) bool {
	switch s.(type) {
	case *ast.ExprStmt, *ast.MatchStmt, *ast.ReturnStmt, *ast.AssignStmt, *ast.Block:
		return true
	}
	return false
}

// expectExpr lowers e knowing that the expression must produce `expected`
// (nil for "no declared type"), and restores the previous expectation.
func (c *checker) expectExpr(e ast.Expr, expected *Type) Expr {
	old := c.expectedType
	c.expectedType = expected
	x := c.checkExpr(e)
	c.expectedType = old
	return x
}

// checkExprAs is expectExpr for a call argument: the argument must be usable at
// the parameter type `expected`, and expectedParamTypes additionally propagates
// contextual closure-parameter types (see checkExprWithExpected).
func (c *checker) checkExprAs(e ast.Expr, expected *Type, expectedParamTypes []*Type) Expr {
	old := c.expectedType
	c.expectedType = expected
	x := c.checkExprWithExpected(e, expectedParamTypes)
	c.expectedType = old
	return x
}

// takeExpectedType returns the declared type of the expression that is about to
// be lowered and clears it, so that it applies to exactly that expression.
func (c *checker) takeExpectedType() *Type {
	t := c.expectedType
	c.expectedType = nil
	return t
}

func (c *checker) checkStmt(s ast.Stmt) Stmt {
	if !stmtCarriesBlockValue(s) {
		c.expectedType = nil
	}
	switch v := s.(type) {
	case *ast.LetStmt:
		return c.checkLet(v)
	case *ast.ExprStmt:
		x := c.checkExpr(v.X)
		return &ExprStmt{SpanV: v.S, X: x}
	case *ast.TryCatch:
		// The same node is the statement form (value discarded) and the
		// expression form (value used); see checkTryCatch.
		return c.checkTryCatch(v)
	case *ast.WithStmt:
		// `with` is checked and lowered in one pass, onto the try/finally nodes
		// the emitter already runs (see checker_with.go).
		return c.checkWith(v)
	case *ast.ReturnStmt:
		var val Expr
		if v.Value != nil {
			if cr := c.closureReturn; cr != nil {
				// A `return` inside a closure body returns from the *closure*,
				// so the value is checked against the closure's own return type
				// (see checkClosureReturnValue) - not the enclosing function's,
				// which is what used to reject `|n: i32| -> i32 { return n }`
				// inside a unit-returning `main`.
				val = c.checkClosureReturnValue(cr, v)
			} else {
				// The returned expression must produce the function's declared
				// return type (`InternalRet` for async fns), so a match in return
				// position unifies its arms at it.
				retTy := c.prog.Types.Unit
				if c.curFn != nil {
					retTy = c.curFn.InternalRet
					if retTy == nil {
						retTy = c.curFn.RetType
					}
				}
				val = c.expectExpr(v.Value, retTy)
				// Apply coercion to the function's declared return type
				// so that capturing closures can be returned from functions
				// declared with fn(...) -> ... return types.
				if c.curFn != nil && c.curFn.RetType != nil && val != nil {
					val = c.tryCoerce(val, c.curFn.RetType)
					// Verify the (possibly coerced) value really is assignable to the
					// declared return type, so a constructor with an unresolved slot
					// cannot be silently returned as a different Result/Option type.
					// Async functions are declared with the inner type (`async fn f() -> i32`)
					// even though RetType is Future<i32>, so the check does
					// not apply to them.
					if rt := c.curFn.RetType; !c.curFn.IsAsync {
						// A literal the declared type cannot represent is reported
						// here rather than truncated; a plain integer width or
						// signedness difference is left to the backend (zext/sext/
						// bitcast), so `return len(s)` from a function declared
						// `-> i32` stays legal even though usize and i32 are not
						// strictly "assignable". checkDeclaredReturn keeps the whole
						// decision in one place so `return`, a trailing expression
						// and a closure body agree.
						c.checkDeclaredReturn(val, rt, v.S, "function")
					}
				}
			}
		}
		return &ReturnStmt{SpanV: v.S, Value: val}
	case *ast.BreakStmt:
		var val Expr
		if v.Value != nil {
			// A `break` leaves the loop and has no channel to deliver a value
			// through: the value of a `for` expression is the vector its body
			// yields (PRD p2-06), and a statement loop produces nothing at all.
			// The value used to be checked and then dropped, so `break 99` read
			// like a break-with-value and silently meant a plain `break`.
			// Reported instead of discarded, at the value that has nowhere to
			// go; the expression is still checked so a mistake inside it is
			// reported too.
			val = c.checkExpr(v.Value)
			c.bag.Error(diagnostics.EExprBreak, v.Value.Span(),
				"`break` carries no value: a `for` expression's value is what its body yields, so this value would be discarded")
			val = nil
		}
		return &BreakStmt{SpanV: v.S, Value: val}
	case *ast.ContinueStmt:
		return &ContinueStmt{SpanV: v.S}
	case *ast.AssignStmt:
		// A tuple or array of places on the left is a simultaneous assignment:
		// every target is written from one evaluation of the right-hand side
		// (see checkUnpackAssign).
		if tl, ok := v.Target.(*ast.TupleLit); ok {
			return c.checkUnpackAssign(v, tl.Elems)
		}
		if al, ok := v.Target.(*ast.ArrayLit); ok {
			return c.checkUnpackAssign(v, al.Elems)
		}
		target := c.checkExpr(v.Target)
		var targetTy *Type
		if target != nil {
			targetTy = target.Type()
		}
		// The target must be a place a store can write through. Nothing checked
		// this before: only the destructuring form below validated its targets,
		// so `*p + 1 = v` type-checked, the store went to a temporary that was
		// never read again, and the program ran as if the statement were not
		// there. A dereference *is* such a place - `*p = v` writes the storage
		// the pointer names - which is why the raw-pointer escape hatch needs no
		// parentheses on the left of `=`.
		if target != nil && !isAssignablePlace(target) {
			c.bag.Error(diagnostics.EType001, v.Target.Span(),
				"cannot assign to this expression: an assignment target must be a local, a field, an element or a dereference (`*p`), and `%s` is none of them",
				exprText(target))
			return nil
		}
		// An assignment target is a declared type, exactly like a `let`
		// annotation, so the value gets the same treatment: it is checked
		// against the target (a match on the right-hand side unifies its arms
		// there), the conversions the target promises are inserted (concrete ->
		// dyn Trait, &str <-> String, closure -> fn, Result/Option slot
		// rebuilds) and a literal that does not fit is reported instead of
		// truncated. Before this, only checkIntLitFits ran here, so
		// `v = Square { s: 3 }` on a `let mut v: dyn Shape` left a bare
		// struct value in a fat-pointer slot and llc rejected the module
		// ("'%sval.15' defined with type '{ i32 }' but expected '{ ptr, ptr }'").
		// A compound assignment applies an operator to the value the place
		// already holds, so it is only meaningful when that operator has an
		// instruction for the place's type. Nothing checked this before:
		// `f %= 0.5` on an f64 and `p += q` on a struct both type-checked
		// (the value is assignable to the target either way) and then had no
		// arithmetic to perform.
		if targetTy != nil {
			c.checkCompoundAssign(v.Op, targetTy, v.S)
		}
		var val Expr
		if targetTy != nil {
			val = c.expectExpr(v.Value, targetTy)
			val = c.checkDeclaredValue(val, targetTy, v.S)
		} else {
			val = c.checkExpr(v.Value)
		}
		return &AssignStmt{SpanV: v.S, Target: target, Op: v.Op, Value: val}
	case *ast.IfStmt:
		then := c.checkBlock(v.Then)
		var els *Block
		if v.Else != nil {
			if eb, ok := v.Else.(*ast.Block); ok {
				els = c.checkBlock(eb)
			} else {
				// A nested conditional as the else part: `else if ..` or
				// `else if let ..` (the latter is a match). Both are checked in
				// their own scope and become the else block's only statement.
				old := c.scope
				c.scope = NewScope(old)
				stmt := c.checkStmt(v.Else)
				els = &Block{Stmts: []Stmt{stmt}, Type: c.prog.Types.Unit, Span: v.Else.Span()}
				c.scope = old
			}
		}
		cond := c.checkExpr(v.Cond)
		// Coerce cond to bool
		if cond.Type() != nil && !cond.Type().IsBool() {
			c.bag.Error(diagnostics.EType021, v.Cond.Span(), "if condition must be bool, got %s", cond.Type())
		}
		return &IfStmt{SpanV: v.S, Cond: cond, Then: then, Else: els}
	case *ast.ComptimeIfStmt:
		// Evaluate the condition at compile time.
		result := c.evalComptimePredicate(v.Cond)
		if result < 0 {
			c.bag.Error(diagnostics.EType018, v.S, "comptime if condition could not be evaluated at compile time")
			result = 0 // treat as false
		}
		var thenBlock *Block
		var elsBlock *Block
		if result == 1 {
			thenBlock = c.checkBlock(v.Then)
		} else if v.Else != nil {
			if eb, ok := v.Else.(*ast.Block); ok {
				elsBlock = c.checkBlock(eb)
			}
		}
		return &ComptimeIfStmt{SpanV: v.S, Result: result == 1, Then: thenBlock, Else: elsBlock}
	case *ast.ComptimeForStmt:
		// Evaluate lo, hi and the optional step at compile time. A step that is
		// not a positive integer would never terminate the unrolled loop (it
		// would either stand still or walk away from the bound), so it is
		// rejected instead of being unrolled.
		lo := c.resolveComptimeInt(v.Lo)
		hi := c.resolveComptimeInt(v.Hi)
		if lo < 0 || hi < 0 {
			c.bag.Error(diagnostics.EType016, v.S, "comptime for loop bounds could not be evaluated at compile time")
			return nil
		}
		step := int64(1)
		if v.Step != nil {
			step = c.resolveComptimeInt(v.Step)
			if step <= 0 {
				c.bag.Error(diagnostics.ESliceStep, v.Step.Span(),
					"invalid comptime for loop step %s: a range's step must be a positive integer literal", sliceExprText(v.Step))
				return nil
			}
		}
		if (hi-lo)/step > 1024 {
			c.bag.Error(diagnostics.EType017, v.S, "comptime for loop exceeds 1024 iterations (limit)")
			return nil
		}
		// Unroll: for each iteration, push the loop variable as a
		// comptime value and check the body.
		var unrolledStmts []Stmt
		for i := lo; i < hi; i += step {
			ctEnv := map[string]int64{v.VarName: i}
			c.pushComptimeEnv(ctEnv)
			blk := c.checkBlock(v.Body)
			c.popComptimeEnv()
			if blk != nil {
				unrolledStmts = append(unrolledStmts, blk.Stmts...)
			}
		}
		return &ComptimeForStmt{SpanV: v.S, Body: &Block{Stmts: unrolledStmts, Type: c.prog.Types.Unit}}
	case *ast.WhileStmt:
		cond := c.checkExpr(v.Cond)
		body := c.checkBlock(v.Body)
		return &WhileStmt{SpanV: v.S, Cond: cond, Body: body}
	case *ast.LoopStmt:
		body := c.checkBlock(v.Body)
		return &LoopStmt{SpanV: v.S, Body: body}
	case *ast.ForStmt:
		// A numeric range loop (`for i in lo..hi` / `lo..=hi`) is its own
		// lowering: the bounds are runtime expressions, not a container.
		if re, ok := v.Iter.(*ast.RangeExpr); ok {
			return c.checkForRange(v, re)
		}
		iter := c.checkExpr(v.Iter)
		// Determine the element type before checking the body so the
		// loop variable is in scope inside the body.
		iterTy := iter.Type()
		var elemTy *Type
		if iterTy != nil {
			if iterTy.Kind == TypeSlice || iterTy.Kind == TypeArray || iterTy.Kind == TypeVec {
				elemTy = iterTy.Elem
			} else if iterTy.Kind == TypeStrRef || iterTy.Kind == TypeString {
				elemTy = c.prog.Types.Char
			} else {
				elemTy = c.prog.Types.Unit
			}
		} else {
			elemTy = c.prog.Types.Unit
		}
		// Bind pattern variable in a new scope around the body.
		oldScope := c.scope
		c.scope = NewScope(oldScope)
		c.scope.Func = oldScope.Func
		var lv *LocalVar
		if ip, ok := v.Pattern.(*ast.IdentPattern); ok {
			lv = &LocalVar{Name: ip.Name, Type: elemTy, Index: c.scope.NewSlot(), Span: ip.S}
			c.scope.Define(ip.Name, &Symbol{Kind: SymLocal, Name: ip.Name, Typ: elemTy, Var: lv, Span: ip.S})
		}
		body := c.checkBlock(v.Body)
		c.scope = oldScope
		return &ForStmt{SpanV: v.S, Var: lv, Iter: iter, Body: body}
	case *ast.MatchStmt:
		// In trailing position the match statement is the block's value, so it
		// carries the block's declared type (see checkBlockExpecting).
		expected := c.takeExpectedType()
		scrut := c.checkExpr(v.Scrutinee)
		// A match statement's value is discarded, so an arm that yields no
		// value is not an error here. The arms are still unified: a match
		// statement in trailing position is converted into a match expression
		// by checkBlock, and must report the same result type.
		arms, matchTy := c.checkMatchArms(v.S, scrut.Type(), v.Arms, false, expected)
		exhaustive := c.checkMatchExhaustive(v.S, scrut.Type(), arms)
		if matchTy == nil {
			matchTy = c.prog.Types.Unit
		}
		return &MatchStmt{SpanV: v.S, Scrutinee: scrut, Arms: arms, Ty: matchTy, Exhaustive: exhaustive}
	case *ast.Block:
		// A bare block as a statement. Its body has to be lowered like any
		// other statement body: returning nil here dropped the whole block
		// from the HIR, so `{ println(2) }` never ran and a trailing `{ 5 }`
		// made the enclosing function return 0 without any diagnostic. The
		// block keeps its own scope (checkBlockExpecting pushes one), and in
		// trailing position it takes the enclosing block's declared value
		// type; checkBlockExpecting then promotes it to that block's value,
		// exactly like a trailing expression statement or match statement.
		blk := c.checkBlockExpecting(v, c.takeExpectedType())
		return &ExprStmt{SpanV: v.S, X: &BlockExpr{SpanV: v.S, Block: blk, Ty: blk.Type}}
	}
	return nil
}

func (c *checker) checkLet(v *ast.LetStmt) *LetStmt {
	// The annotation is resolved before the initializer so that the initializer
	// can be checked against it - a match in initializer position unifies its
	// arms at the declared type.
	var ty *Type
	if v.Type != nil {
		ty = c.resolveType(v.Type)
	}
	var initTy *Type
	var init Expr
	if v.Init != nil {
		if ty != nil {
			init = c.expectExpr(v.Init, ty)
		} else {
			init = c.checkExpr(v.Init)
		}
		initTy = init.Type()
	}
	if ty == nil {
		ty = initTy
	}
	init = c.checkDeclaredValue(init, ty, v.S)
	// Bind pattern: a plain identifier binds directly; every other irrefutable
	// pattern (a tuple, a struct, an array, `_`) is lowered by desugaring into
	// projections of a temporary (see checker_unpack.go). Before p2-05 the
	// non-identifier forms were accepted here and bound nothing, so
	// `let (a, b) = pair` type-checked and then reported `undefined name a`.
	if ip, ok := v.Pattern.(*ast.IdentPattern); ok {
		lv := &LocalVar{Name: ip.Name, Type: ty, IsMut: v.IsMut || ip.IsMut, IsComptime: v.IsComptime, Index: c.scope.NewSlot(), Span: ip.S}
		c.scope.Define(ip.Name, &Symbol{Kind: SymLocal, Name: ip.Name, Typ: ty, Var: lv, IsMut: v.IsMut, Span: ip.S})
		return &LetStmt{SpanV: v.S, Name: ip.Name, Ty: ty, Init: init, IsMut: v.IsMut, IsComptime: v.IsComptime, Var: lv}
	}
	return c.checkUnpackLet(v, ty, init)
}

// checkDeclaredValue checks a value written at a position whose type is already
// fixed - a `let` annotation or the target of an assignment - against that
// declared type.
//
// It inserts the conversions the declared type promises (concrete -> dyn Trait,
// trait upcasting, &str <-> String, closure -> fn, fn -> dyn Fn/FnMut/FnOnce,
// Result/Option slot rebuilds; tryCoerce is a no-op when nothing is needed) and
// then reports a value that still cannot be used there. The two positions must
// behave identically, because they mean the same thing:
//
//	let mut v: dyn Shape = Circle { r: 1 }   // coerced
//	v = Square { s: 3 }                      // used to store a bare Square
//
// The second line left a `{ i32 }` value in the `{ ptr, ptr }` slot of the
// fat-pointer local, so `./kova check` succeeded and llc rejected the module
// ("'%sval.15' defined with type '{ i32 }' but expected '{ ptr, ptr }'").
//
// The assignability error is the same one the `let` spelling reports, so an
// assignment cannot be more permissive than the equivalent `let`. An integer
// literal that does not fit already got the precise "integer literal ... does
// not fit in ..." diagnostic from tryCoerce, and intLitDoesNotFit suppresses
// the generic message so the value is not reported twice; a *value* of a
// different integer width or signedness is reported here ("cannot assign i64 to
// i32"), exactly as it already was for `let x: i32 = big()`.
//
// `char` <-> `i32` is the one pair excluded from that strictness, because it is
// a representation identity rather than a conversion: a `char` *is* an i32 in
// the backend (README: "ch has type char (i32)"), the two already mix in
// arithmetic (`ch + off`), and every `.chars()` accumulator is written that way:
//
//	let last = 0            // inferred i32
//	for ch in s.chars() { last = ch }
//
// Treating that as a type error would reject working programs whose value is
// never even converted, so the identity is accepted in both directions.
func (c *checker) checkDeclaredValue(e Expr, target *Type, span diagnostics.Span) Expr {
	if e == nil || target == nil {
		return e
	}
	// A byte string where text is required (PRD p3-06 section 12). Report the
	// rule, not the two types, and do not also report the assignment mismatch.
	if c.byteStringAsText(e, target, span) {
		return e
	}
	e = c.tryCoerce(e, target)
	if !c.assignable(e.Type(), target) {
		if c.intLitDoesNotFit(e, target) {
			return e
		}
		if !isCharI32Identity(e.Type(), target) {
			c.bag.Error(diagnostics.EType014, span, "cannot assign %s to %s", e.Type(), target)
		}
	}
	return e
}

// isTextType reports whether t is one of the two text types, `&str` and
// `String`. They are the positions a byte string may not occupy (PRD p3-06
// section 12's E-BYTES-TYPE).
func isTextType(t *Type) bool {
	if t == nil {
		return false
	}
	return t.Kind == TypeStrRef || t.Kind == TypeString
}

// badFloatSuffixAdopts gives a float literal whose suffix was rejected the
// float type it is written next to, so the rejected literal does not also
// produce a type-mismatch diagnostic at the position it occupies.
//
// `1.5f16` is one mistake: `f16` is a type name without a literal suffix
// (chapter 03 section 2.4), and E-TYPE-043 says so at the literal, which is the
// only place the reader can fix it. The literal then keeps the f64 every
// unsuffixed literal has, which made `let b: f16 = 1.5f16` report a second
// error - "cannot assign f64 to f16" - that names the annotation as the problem
// and sends the reader to change `f16` instead of the suffix. Adopting the
// adjacent float type removes the consequence and leaves the cause: one
// diagnostic, at the token that is wrong. The value's width follows the type it
// ends up stored or compared in, so nothing is converted at the wrong width
// either.
//
// Only a float target is adopted: `println(1.5f16)` has no adjacent type and
// stays the f64 the message names.
func (c *checker) badFloatSuffixAdopts(e Expr, target *Type) {
	fl, ok := e.(*FloatLit)
	if !ok || !fl.BadSuffix || target == nil || !target.IsFloat() {
		return
	}
	fl.Ty = target
}

// byteStringAsText reports E-BYTES-TYPE when e is a byte string literal and
// target is a text type, and returns true when it did.
//
// The value of `b"..."` is a `[u8; N]`, so every position that declares text
// would reject it anyway - but "cannot assign [u8; 3] to &str" says nothing
// about *why*, and the answer is that the two are different kinds of thing
// rather than two spellings of one. PRD p3-06 section 12 states the rule as
// "byte string used where `str` is required", and section 16 forbids the
// implicit reading, so the rule is applied at every position where the checker
// knows the type is text (a `let`, an assignment, a `return`, a struct-literal
// field and a call argument) rather than only where the sentence was first
// written. The caller returns immediately on true so the position gets one
// diagnostic, the one that names the rule, instead of that plus a generic
// type-mismatch message about the same value.
func (c *checker) byteStringAsText(e Expr, target *Type, span diagnostics.Span) bool {
	al, ok := e.(*ArrayLit)
	if !ok || !al.FromByteString || !isTextType(target) {
		return false
	}
	c.bag.Error(diagnostics.EBytesType, span,
		"a byte string is bytes, not text: it cannot be used where %s is required; use a string literal for text or %s for the bytes", target, al.Type())
	return true
}

// isCharI32Identity reports whether src and dest are the char/i32 pair, which
// share one LLVM representation (both are `i32`), so storing one in the other
// converts nothing and must not be diagnosed as an assignment type error.
func isCharI32Identity(src, dest *Type) bool {
	if src == nil || dest == nil {
		return false
	}
	return (src.Kind == TypeChar && dest.Kind == TypeI32) ||
		(src.Kind == TypeI32 && dest.Kind == TypeChar)
}

// assignable returns true if src can be assigned to dest.
// Includes implicit coercion from concrete types to dyn Trait when the
// concrete type implements the trait, and trait upcasting.
func (c *checker) assignable(src, dest *Type) bool {
	if src == nil || dest == nil {
		return true
	}
	if src == dest {
		return true
	}
	// Coercion to dyn Trait
	if dest.Kind == TypeTraitObj && dest.Trait != nil {
		// Fn/FnMut/FnOnce trait object: any callable (TypeFn or TypeClosure)
		// whose signature matches can be coerced.
		if isFnTraitName(dest.Trait.Name) {
			if src.Kind == TypeFn || src.Kind == TypeClosure {
				return c.fnSignaturesMatch(src, dest)
			}
		}
		// Concrete type implements trait. The impl may live in another module
		// (e.g. `let d: dyn Shape = Circle { .. }` in an importing module), so
		// look it up program-wide rather than only in the current module.
		if src.Named != nil {
			if c.traitImplFor(src.Named, dest.Trait) != nil {
				return true
			}
		}
		// Trait upcasting: dyn SubTrait -> dyn SuperTrait
		if src.Kind == TypeTraitObj && src.Trait != nil {
			if c.traitImplements(src.Trait, dest.Trait) {
				return true
			}
		}
		return false
	}
	// Never (the type of `panic(...)`) unifies with every type; a function
	// may return `panic("...")` regardless of its declared return type.
	if src.Kind == TypeNever {
		return true
	}
	// Structured built-in types must agree on their parameters. A matching
	// Kind alone is not enough: Result<i32, String> is NOT assignable to
	// Result<String, String>, and Vec<i32> is not assignable to Vec<String>.
	// (Before this check every Result/Option/Vec pair was accepted, because
	// they all share a nil Named back-reference.)
	if src.Kind == dest.Kind {
		switch src.Kind {
		case TypeResult:
			return c.typesCompatible(src.Elem, dest.Elem) && c.typesCompatible(src.Output, dest.Output)
		case TypeOption:
			return c.typesCompatible(src.Elem, dest.Elem)
		case TypeVec, TypeSlice, TypeArray:
			// The length of a fixed-size array is part of its value, and a
			// `[T; N]` is not a `[T; M]` (chapter 03 section 4.2). Comparing
			// only the element type made every pair of arrays of one element
			// type assignable to each other, so `let a: [[i32; 2]; 2] =
			// [[1, 2], [3]]`, `let two: [i32; 2] = three` (a `[i32; 3]`) and a
			// `Vec<[i32; 2]>` initialised from a `Vec<[i32; 3]>` all passed the
			// checker and then died in the backend on a value of the wrong
			// LLVM type. A length that is still unresolved (Len < 0) is a
			// const generic inference has not bound yet, so it stays a
			// wildcard - the same rule compositeArgCompatible applies to a
			// const-generic parameter.
			if src.Kind == TypeArray && dest.Kind == TypeArray &&
				src.Len >= 0 && dest.Len >= 0 && src.Len != dest.Len {
				return false
			}
			return c.typesCompatible(src.Elem, dest.Elem)
		case TypeHashMap, TypeSet:
			return c.typesCompatible(src.Elem, dest.Elem) && c.typesCompatible(src.Output, dest.Output)
		case TypeTuple:
			// A tuple is assignable only when every element is, exactly like an
			// array. Before this case existed the check fell through to
			// `src.Named == dest.Named` (both nil for tuples) and returned true
			// for *any* pair of tuples, so `let t: (i32, i32) = (x, 1)` with
			// `x: i64` type-checked cleanly and then died in the backend with
			// "'%tupval.8' defined with type '{ i64, i32 }' but expected
			// '{ i32, i32 }'".
			return c.typesCompatible(src, dest)
		}
	}
	if src.Kind == dest.Kind && src.Named == dest.Named {
		return true
	}
	// Capturing closure (TypeClosure) -> function pointer (TypeFn) coercion.
	// Allows returning capturing closures from functions declared with fn(...) -> ...
	// return types, and assigning them to fn-typed variables / parameters.
	if src.Kind == TypeClosure && dest.Kind == TypeFn {
		return c.fnSignaturesMatch(src, dest)
	}
	// &[T; N] / &Vec[T] -> &[T]: a borrowed whole array (or Vec) is a slice.
	// tryCoerce builds the { i8*, i64 } fat pointer for it (the array's static
	// length, or the Vec's own len field); this predicate is what makes the
	// `let`-annotation, assignment and return positions accept the spelling
	// instead of reporting `cannot assign &[i32; 3] to &[i32]`.
	if dest.Kind == TypeSlice && src.Kind == TypeRef && src.Elem != nil &&
		(src.Elem.Kind == TypeArray || src.Elem.Kind == TypeVec) {
		return c.typesCompatible(src.Elem.Elem, dest.Elem)
	}
	// Integer widening
	if src.IsInteger() && dest.IsInteger() {
		if src.IsSigned() == dest.IsSigned() {
			return src.Size <= dest.Size
		}
	}
	// &str to String not implicit
	return false
}

// literalCheckTarget returns the expression an integer-literal-fit check should
// look at. A closure body such as `|| -> u8 { 300 }` is a block that holds the
// literal as its value, and checkIntLitFits only walks composite literals, so
// the block's value expression is the thing to test: without unwrapping it the
// user would only get a type-mismatch message instead of the precise
// "integer literal 300 does not fit in u8".
func literalCheckTarget(e Expr) Expr {
	if b, ok := e.(*BlockExpr); ok && b.Block != nil && b.Block.Expr != nil {
		return b.Block.Expr
	}
	return e
}

// checkDeclaredReturn checks a value that a declared return type has to accept:
// the value of a `return`, a function body's trailing expression, or the body of
// a closure annotated with `-> T`.
//
// Two of those three positions used to be unguarded. A body that ends in a
// literal was neither coerced nor checked (`fn f() -> i32 { 9000000000 }` printed
// 0), and a closure's annotation was ignored altogether
// (`|| -> i32 { 9000000000 }` printed 410065408 - the low 32 bits of
// 0x218711A00, the very truncation `let big: i32 = 9000000000` is rejected for,
// while `|| -> String { "x" }` type-checked and then died in llc on the
// '{ ptr, i64 }' vs '{ ptr, i64, i64 }' store).
//
// Outcomes, in order:
//
//   - an assignable value is accepted. The caller has already run tryCoerce,
//     which inserts the &str -> String and concrete -> dyn Trait coercions and
//     the Result/Option slot rebuilds;
//   - an integer literal the declared type cannot represent is reported with the
//     precise "integer literal N does not fit in T" message. checkIntLitFits
//     de-duplicates by source position, so a report the coercion site already
//     made is not repeated, and literalCheckTarget makes sure the literal inside
//     a closure body block is the expression being checked;
//   - a *value* whose type is an integer of a different width or signedness is
//     left to the backend, which extends or truncates it (zext/sext/trunc, or a
//     bitcast for a same-width signedness change). That leniency is deliberate
//     and pinned by TestReturnIntegerWidthCoercion and
//     tests/integration/test_return_int_coercion.kova - `return len(s)` from a
//     function declared `-> i32` (`usize -> i32`) and `return n` from `-> u8`
//     for `n: u64` are documented as accepted, because `len` and indexing hand
//     out `usize` everywhere. A program that needs a specific width writes the
//     conversion, `return x as i32`, rather than relying on the backend's;
//   - the char/i32 pair is accepted as the backend identity, exactly as it is in
//     an assignment: both are one `i32` register, so a `-> i32` function may
//     return the `char` it reads from `s.chars()` (and `-> char` may return the
//     `i32` code point) without any conversion;
//   - everything else keeps the long-standing "cannot return X from a function
//     declared to return Y" diagnostic.
//
// `what` names the construct in the diagnostic ("function" or "closure").
// Reference, pointer, type-parameter, Future and trait-object targets are left
// alone: in those positions the declared type is a carrier (indirection, a
// generic slot, dyn Trait) rather than the value's own type.
func (c *checker) checkDeclaredReturn(val Expr, rt *Type, span diagnostics.Span, what string) {
	if val == nil || rt == nil {
		return
	}
	vt := val.Type()
	if vt == nil || vt.Kind == TypeNever || vt.Kind == TypeUnit {
		return
	}
	if vt.Kind == TypeTypeParam || vt.Kind == TypeRef || vt.Kind == TypePtr ||
		rt.Kind == TypeTypeParam || rt.Kind == TypeRef || rt.Kind == TypePtr ||
		rt.Kind == TypeFuture || rt.Kind == TypeTraitObj {
		return
	}
	if c.assignable(vt, rt) {
		return
	}
	// A literal the declared type cannot represent gets the precise message,
	// reported once per source position, instead of the generic one.
	if c.intLitDoesNotFit(literalCheckTarget(val), rt) {
		c.checkIntLitFits(literalCheckTarget(val), rt)
		return
	}
	// The decided conversion rule for a *value* at a declared boundary: an
	// integer of any width or signedness is converted by the backend, and the
	// char/i32 pair is the backend identity. See boundaryValueConversion for
	// the full matrix and README "Declared return boundaries" for the
	// rationale (and for why this is more permissive than a `let`).
	if _, ok := boundaryValueConversion(vt, rt); ok {
		return
	}
	// A byte string where the declared return type is *text* says so in its own
	// words (PRD p3-06 section 12), exactly as a `let` and an assignment do.
	if c.byteStringAsText(literalCheckTarget(val), rt, span) {
		return
	}
	c.bag.Error(diagnostics.EType015, span, "cannot return %s from a %s declared to return %s", vt, what, rt)
}

// boundaryValueConversion reports whether a *value* of type src may be returned
// where the declared type dst has been written, and names the conversion the
// backend inserts for it.
//
// This is the decided rule for a *value* at a declared return boundary - the
// value of a `return`, a function body's trailing expression, a match arm whose
// result is the body's value, and the body of a closure annotated `-> T`. It is
// deliberately more permissive than the `let` and assignment rule next door,
// and the difference is intentional:
//
//   - an integer of any width or signedness is accepted and converted by the
//     backend: `trunc` when the value is narrowed, `sext`/`zext` when it is
//     widened, and nothing at all when the LLVM register widths already match
//     (a same-width signedness change, `u32 -> i32`). `len` and indexing hand
//     out `usize` everywhere, so `fn size(s: String) -> i32 { return len(s) }` -
//     a `usize -> i32` narrowing - has to stay legal; a program that wants the
//     width stated writes `return x as i32` instead of relying on the backend;
//   - the char/i32 pair is accepted as the backend identity, exactly as it is
//     for an assignment (isCharI32Identity). Both are one `i32` register, so
//     `fn code(s: String) -> i32 { for ch in s.chars() { return ch } }` stores
//     the code point unchanged, while `char` against any other integer type is
//     still a mismatch;
//   - a float is accepted only when the conversion *preserves the value*:
//     `f32 -> f64` is exactly the widening CanBeLosslesslyConverted already
//     declares lossless - the predicate CommonNumericType uses to promote
//     `1.5f32 + 2.5` and to join the elements of `[1.5f32, 2.5]` - so
//     `fn f(b: f32) -> f64 { return b }` is accepted and converted with
//     `fpext`. The opposite direction, `f64 -> f32`, *rounds* the value to a
//     different real number, is granted nowhere else in the language
//     (`let x: f32 = 1.5` is already `cannot assign f64 to f32`) and is not
//     forced by any std API, so it keeps the diagnostic and has to be written
//     `x as f32`;
//   - every other type mismatch (bool, a string, a struct, a float against a
//     non-float, ...) is not a conversion and keeps the "cannot return X from a
//     function declared to return Y" diagnostic.
//
// An integer *literal* that cannot be represented by the declared type never
// reaches this helper: checkDeclaredReturn reports it first, so
// `fn f() -> i32 { 9000000000 }` stays an error while
// `fn f(b: i64) -> i32 { return b }` is accepted with the documented truncation.
//
// The returned op is what the backend emits ("trunc", "sext", "zext" or "none"
// for the identity); it exists so the decision can be pinned by a table test
// (TestBoundaryValueConversionMatrix) rather than only by the diagnostics.
func boundaryValueConversion(src, dst *Type) (string, bool) {
	if src == nil || dst == nil {
		return "", false
	}
	if isCharI32Identity(src, dst) {
		return "none", true
	}
	// Floats: only the *value-preserving* conversion is implicit. `f32 -> f64`
	// is exactly the widening CanBeLosslesslyConverted already declares lossless
	// - the predicate CommonNumericType uses to promote `1.5f32 + 2.5` and to
	// join the elements of `[1.5f32, 2.5]` - so it is accepted here too and
	// converted with `fpext`. The opposite direction, `f64 -> f32`, *rounds* the
	// value to a different real number, is granted nowhere else in the language
	// (`let x: f32 = 1.5` is already `cannot assign f64 to f32`) and is not
	// forced by any std API, so it keeps the diagnostic and has to be written
	// `x as f32`.
	if src.IsFloat() && dst.IsFloat() {
		if src == dst {
			return "none", true
		}
		if src.CanBeLosslesslyConverted(dst) {
			return "fpext", true
		}
		return "", false
	}
	if !src.IsInteger() || !dst.IsInteger() {
		return "", false
	}
	switch {
	case src.Size == dst.Size:
		return "none", true
	case src.Size < dst.Size:
		if src.IsSigned() {
			return "sext", true
		}
		return "zext", true
	default:
		return "trunc", true
	}
}

// fnSignaturesMatch returns true if two function-typed Types (TypeFn or
// TypeClosure) have identical parameter and return types. Used for
// TypeClosure -> TypeFn implicit coercion.
func (c *checker) fnSignaturesMatch(a, b *Type) bool {
	if a == nil || b == nil {
		return false
	}
	if len(a.Params) != len(b.Params) {
		return false
	}
	for i := range a.Params {
		if a.Params[i] != b.Params[i] {
			return false
		}
	}
	return a.Ret == b.Ret
}

// intLitDoesNotFit reports whether e contains an integer literal (possibly
// under a unary sign) whose value cannot be represented by the type of the
// slot it is stored in.
func (c *checker) intLitDoesNotFit(e Expr, ty *Type) bool {
	found := false
	c.forEachLitMisfit(e, ty, func(Expr, *Type) { found = true })
	return found
}

// forEachLitMisfit calls fn with every (integer literal, slot type) pair inside
// e whose literal cannot be represented by that slot type.
//
// The walk descends into composite literals because a nested literal is
// constrained by the element or field type rather than by the composite type:
// the element type of `[i32; 2]` is what makes the second element of
// `[1, 9000000000]` a truncation, and `P { n: 9000000000 }` with `n: i32` is
// the same bug one field down. Descending here means those programs get the
// precise "integer literal ... does not fit in ..." message (instead of the
// generic assignability message, which is suppressed for them through
// intLitDoesNotFit). A composite whose shape does not match the slot type is
// left to the ordinary assignability diagnostics.
func (c *checker) forEachLitMisfit(e Expr, slot *Type, fn func(Expr, *Type)) {
	if e == nil || slot == nil {
		return
	}
	switch v := e.(type) {
	case *ArrayLit:
		if slot.Kind != TypeArray && slot.Kind != TypeSlice {
			return
		}
		if v.RepeatVal != nil {
			c.forEachLitMisfit(v.RepeatVal, slot.Elem, fn)
			return
		}
		for _, el := range v.Elems {
			c.forEachLitMisfit(el, slot.Elem, fn)
		}
	case *TupleLit:
		if slot.Kind != TypeTuple || len(v.Elems) != len(slot.Fields) {
			return
		}
		for i, el := range v.Elems {
			c.forEachLitMisfit(el, slot.Fields[i].Type, fn)
		}
	case *StructLit:
		if slot.Named == nil || v.Named != slot.Named {
			return
		}
		for _, f := range v.Fields {
			if f.Field == nil {
				continue
			}
			c.forEachLitMisfit(f.Value, f.Field.Type, fn)
		}
	case *MatchExpr:
		// The arms are unified and the result is then converted to the slot
		// type, so an arm's literal is checked against the position the whole
		// match lands in: `fn f(n: i32) -> i32 { match n { 0 => 9000000000, _ => 1 } }`
		// used to print 410065408, the low 32 bits of the arm's value.
		for _, arm := range v.Arms {
			if arm.Body != nil {
				c.forEachLitMisfit(arm.Body.Expr, slot, fn)
			}
		}
	case *IfExpr:
		// The same for an `if`/`else` used as a value: its branches are joined
		// and the result is then converted to the slot type, so a branch's
		// literal lands in the slot exactly like a match arm's. Without this,
		// `let x: i32 = if c { 9000000000 } else { 1 }` reported the generic
		// `cannot assign i64 to i32` (the branches join at the wider i64) and
		// the same `if` in a `-> i32` return was accepted and silently
		// truncated - while the match spelling of both programs already
		// reported the literal (see README "Declared return boundaries": a
		// literal is not a value, so the literal-fit check runs first).
		//
		// An `if` without an `else` has no value of its own - its then-branch
		// value is discarded, so it lands in no slot and is not walked.
		if v.Else == nil {
			return
		}
		if v.Then != nil {
			c.forEachLitMisfit(v.Then.Expr, slot, fn)
		}
		if v.Else != nil {
			c.forEachLitMisfit(v.Else.Expr, slot, fn)
		}
	case *BlockExpr:
		// A block used as a value delivers its trailing expression to the
		// slot, so descend into it as well: `let x: i8 = { 9000000000 }` is
		// the same truncation one block down.
		if v.Block != nil {
			c.forEachLitMisfit(v.Block.Expr, slot, fn)
		}
	default:
		if lv, ok := intLitMagOf(e); ok && !lv.fitsIn(slot) {
			fn(e, slot)
		}
	}
}

// checkIntLitFits reports an error when e is (or contains) an integer literal
// whose value cannot be represented by the integer type target.
//
// Literals are typed from their value (i32 by default, i64 when the value does
// not fit in i32), so a literal written where the type is already fixed and
// narrower - a let annotation, a call argument, a struct or enum field, an
// array element, a return value, the sibling operand of an arithmetic
// expression - used to be truncated silently by the backend: `let big: i32 =
// 9000000000` emitted `sext i32 9000000000 to i64`, which LLVM wraps to
// 410065408. The diagnostic is reported once per source position, so the
// several tryCoerce call sites cannot duplicate it.
func (c *checker) checkIntLitFits(e Expr, target *Type) {
	c.forEachLitMisfit(e, target, func(lit Expr, slot *Type) {
		lv, _ := intLitMagOf(lit)
		span := lit.Span()
		msg := fmt.Sprintf("integer literal %s does not fit in %s", lv, slot)
		for _, d := range c.bag.All() {
			if d.Span == span && d.Message == msg {
				return
			}
		}
		c.bag.Error(diagnostics.EType001, span, "%s", msg)
	})
}

// tryCoerce wraps an expression in a CoerceExpr if its type needs to be
// coerced to the target type (e.g. concrete -> dyn Trait). If no coercion
// is needed, returns the expression unchanged.
// Also handles trait upcasting: dyn SubTrait -> dyn SuperTrait.
// Also handles TypeClosure -> TypeFn coercion for returning capturing
// closures from functions declared with fn(...) -> ... return types.
// Also handles TypeFn/TypeClosure -> dyn Fn/FnMut/FnOnce callable
// trait object coercion.
func (c *checker) tryCoerce(e Expr, target *Type) Expr {
	if e == nil || target == nil {
		return e
	}
	// Every coercion site knows the type the value must end up as, so this is
	// the one place where an integer literal can be checked against a fixed
	// target type (see checkIntLitFits).
	c.checkIntLitFits(e, target)
	c.badFloatSuffixAdopts(e, target)
	src := e.Type()
	if src == nil {
		return e
	}
	// &str -> String coercion: a &str literal can be returned from a
	// function declared to return String by allocating a copy of the
	// bytes. Codegen emits the copy via kova_str_concat (which handles
	// the case where src is a &str slice — we treat it as a 1-arg concat
	// producing an owned String).
	if src.Kind == TypeStrRef && target.Kind == TypeString {
		return &CoerceExpr{
			SpanV:            e.Span(),
			Inner:            e,
			Ty:               target,
			IsStrRefToString: true,
		}
	}
	// String -> &str coercion: an owned String can be borrowed as a &str
	// view (drops the capacity field). This is a no-op at the LLVM level
	// because &str is { i8*, i64 } and String is { i8*, i64, i64 }; we
	// just extract the first two fields.
	if src.Kind == TypeString && target.Kind == TypeStrRef {
		return &CoerceExpr{
			SpanV:            e.Span(),
			Inner:            e,
			Ty:               target,
			IsStringToStrRef: true,
		}
	}
	// &[T; N] / &Vec[T] -> &[T]: a borrowed whole array (or Vec) viewed as a
	// slice.
	//
	// A slice is the fat pointer { i8* data, i64 len }, while a reference to
	// an array - or to a Vec - is a bare pointer to the aggregate, so the two
	// representations differ and the length has to be produced. Before this
	// coercion existed the argument was accepted (the comparison in
	// checkArgValue deliberately skips a composite parameter) and the emitter
	// passed the array/Vec pointer where the callee's signature declared a
	// slice: `fn count(s: &[i32]) -> i32 { return len(s) }` called as
	// `count(&a)` for `a = [10, 20, 30]` printed -886764008, and
	// `fn var(s: &[i32], i: i32) -> i32 { return s[i] }` called as
	// `var(&a, 1)` printed 31518, because the callee read the "length" (and,
	// with a second argument, the index) from a register the caller never
	// filled. Codegen now builds the real fat pointer
	// (see lowerSliceFromRefCoerce), and the same coercion serves the `let`
	// annotation and return positions, which is why
	// `let s: &[i32] = &a` no longer reports `cannot assign &[i32; 3] to
	// &[i32]`.
	if target.Kind == TypeSlice && src.Kind == TypeRef && src.Elem != nil &&
		(src.Elem.Kind == TypeArray || src.Elem.Kind == TypeVec) &&
		c.typesCompatible(src.Elem.Elem, target.Elem) {
		return &CoerceExpr{
			SpanV:          e.Span(),
			Inner:          e,
			Ty:             target,
			IsSliceFromRef: true,
		}
	}
	// Result / Option rebuild.
	//
	// The Ok / Err / None constructors leave one generic parameter
	// unresolved when it cannot be derived from the payload alone; the
	// unresolved slot holds the unit type as a placeholder and the
	// surrounding context (let annotation, function return type, call
	// argument) supplies the real type here. A rebuild is only sound when
	// *every* slot either already matches, is that placeholder, or has a
	// supported inner conversion (&str <-> String, recursive
	// Result/Option). A slot that genuinely disagrees (e.g. `Ok(42)`
	// assigned to `Result<String, String>`) is a type error and is left
	// alone so the caller reports it.
	if src.Kind == TypeResult && target.Kind == TypeResult {
		if typesEqualPtr(src.Elem, target.Elem) && typesEqualPtr(src.Output, target.Output) {
			return e
		}
		if c.innerCoercible(src.Elem, target.Elem) && c.innerCoercible(src.Output, target.Output) {
			return &CoerceExpr{
				SpanV:              e.Span(),
				Inner:              e,
				Ty:                 target,
				IsResultErrRebuild: true,
				IsResultOkRebuild:  true,
			}
		}
		return e
	}
	if src.Kind == TypeOption && target.Kind == TypeOption {
		if typesEqualPtr(src.Elem, target.Elem) {
			return e
		}
		if c.innerCoercible(src.Elem, target.Elem) {
			return &CoerceExpr{
				SpanV:             e.Span(),
				Inner:             e,
				Ty:                target,
				IsResultOkRebuild: true, // shares the rebuild lowering path
			}
		}
		return e
	}
	// Option<T> -> Option<U>: when T and U have the same LLVM
	// representation (e.g. String and &str have the same { i8*, i64 } +
	// extra cap for String — actually different sizes; skip for now).
	// This case is rare and not necessary for the current stdlib.
	// TypeClosure -> TypeFn coercion: capturing closures can be assigned to
	// fn-typed slots (return values, fn-typed variables, fn-typed parameters).
	// Codegen generates a per-site thunk + global pair that captures the
	// closure's { fn_ptr, env_ptr } so the resulting fn-typed value can be
	// called like a regular function pointer.
	if src.Kind == TypeClosure && target.Kind == TypeFn {
		if c.fnSignaturesMatch(src, target) {
			return &CoerceExpr{
				SpanV:         e.Span(),
				Inner:         e,
				Ty:            target,
				IsClosureToFn: true,
			}
		}
		return e
	}
	// TypeFn or TypeClosure -> dyn Fn/FnMut/FnOnce trait object coercion.
	// Codegen builds a vtable with a call thunk appropriate to the source
	// type and wraps the callable as a { vtable, data } fat pointer.
	if target.Kind == TypeTraitObj && target.Trait != nil && isFnTraitName(target.Trait.Name) {
		if src.Kind == TypeFn || src.Kind == TypeClosure {
			if c.fnSignaturesMatch(src, target) {
				return &CoerceExpr{
					SpanV:        e.Span(),
					Inner:        e,
					Ty:           target,
					Trait:        target.Trait,
					IsFnTraitObj: true,
					SrcType:      src,
				}
			}
		}
		return e
	}
	if target.Kind != TypeTraitObj || target.Trait == nil {
		return e
	}
	// Direct impl: concrete type implements the trait. The impl may be declared
	// in another module (e.g. a `dyn Shape` local in an importing module), so
	// this is a program-wide lookup.
	if src.Named != nil {
		if c.traitImplFor(src.Named, target.Trait) != nil {
			return &CoerceExpr{
				SpanV:        e.Span(),
				Inner:        e,
				Ty:           target,
				Trait:        target.Trait,
				ConcreteType: src,
			}
		}
	}
	// Trait upcasting: dyn SubTrait -> dyn SuperTrait.
	// Skip when src and target are the same trait (no actual upcast needed).
	if src.Kind == TypeTraitObj && src.Trait != nil && src.Trait != target.Trait {
		if c.traitImplements(src.Trait, target.Trait) {
			// Find the original concrete type by searching impls.
			// For v1: we find the first impl that implements the subtrait
			// for some type, and use that type as the source concrete type.
			// This is a simplification — in general, we'd need runtime type info.
			sourceConcrete := c.traitImplOwner(src.Trait)
			return &CoerceExpr{
				SpanV:              e.Span(),
				Inner:              e,
				Ty:                 target,
				Trait:              target.Trait,
				ConcreteType:       src,
				IsUpcast:           true,
				SourceConcreteType: sourceConcrete,
			}
		}
	}
	return e
}

// typesEqualPtr reports whether two types are equal by pointer identity
// (TypeTable interns types, so equal types have the same *Type pointer).
// Used by the Result-coercion logic to determine whether the Ok / Err
// field types already match between source and target.
func typesEqualPtr(a, b *Type) bool {
	return a == b
}

// traitImplements returns true if subTrait implements superTrait (directly
// or via supertrait chain).
func (c *checker) traitImplements(subTrait, superTrait *NamedType) bool {
	if subTrait == superTrait {
		return true
	}
	if subTrait == nil || superTrait == nil {
		return false
	}
	for _, st := range subTrait.SuperTraits {
		if c.traitImplements(st, superTrait) {
			return true
		}
	}
	return false
}

// makeFunctionRef builds a FunctionRefExpr for a function name used as a
// value (not called). The expression has TypeFn type with the function's
// declared params and return type. When used as a callee in a CallExpr,
// the call dispatches directly to the referenced function; when used as
// a value, it lowers to the function's address (@fn_name).
func (c *checker) makeFunctionRef(fn *Function, span diagnostics.Span) Expr {
	if fn == nil {
		return &UnitLit{SpanV: span}
	}
	// Build the function's TypeFn type from its params and return type.
	var params []*Type
	for _, p := range fn.Params {
		params = append(params, p.Type)
	}
	retTy := fn.RetType
	if retTy == nil {
		retTy = c.prog.Types.Unit
	}
	ty := &Type{Kind: TypeFn, Params: params, Ret: retTy, IsAsync: fn.IsAsync, Size: 8, Align: 8}
	return &FunctionRefExpr{SpanV: span, Fn: fn, Ty: ty}
}

// getOrRegisterFnTrait returns a synthetic NamedType for the built-in
// callable trait kind ("Fn", "FnMut", or "FnOnce"). The NamedType is
// cached in the symbol table so the same instance is returned across
// the compilation. We attach the param/return types and a single
// "call" method (for vtable dispatch) so the existing trait-object
// machinery in codegen can be reused with minimal changes.
func (c *checker) getOrRegisterFnTrait(kind string, params []*Type, ret *Type) *NamedType {
	if c.prog.Symbols.FnTraits == nil {
		c.prog.Symbols.FnTraits = make(map[string]*NamedType)
	}
	// Cache by kind only — the param/return types are stored on the
	// resolved *Type itself (not on the NamedType) since the same trait
	// kind can be instantiated with different signatures.
	if nt, ok := c.prog.Symbols.FnTraits[kind]; ok {
		return nt
	}
	nt := &NamedType{
		Kind: NamedTrait,
		Name: kind,
		Path: kind,
	}
	// Add a single "call" method stub. Codegen recognizes this when
	// emitting/dispatching the vtable for Fn trait objects.
	callFn := &Function{
		Name:     "call",
		Path:     kind + "::call",
		IsMethod: true,
		Owner:    nt,
		LLVMName: "kova_" + kind + "_call",
	}
	nt.Methods = append(nt.Methods, callFn)
	c.prog.Symbols.FnTraits[kind] = nt
	return nt
}

// checkExprWithExpected is like checkExpr but propagates expected parameter
// types to nested closure expressions. When `e` is an unannotated closure
// (or a `move`-wrapped closure), the closure's parameters inherit types
// from `expectedParamTypes`. For all other expression kinds, this falls
// through to checkExpr.
//
// Contextual closure-parameter inference is bidirectional type-checking:
// the surrounding call constrains the closure's parameter types so that
// users can write `vec.map(|x| x * 2)` instead of `vec.map(|x: i32| x * 2)`
// when `vec: Vec<i32>`.
func (c *checker) checkExprWithExpected(e ast.Expr, expectedParamTypes []*Type) Expr {
	if e == nil {
		return &UnitLit{}
	}
	switch v := e.(type) {
	case *ast.ClosureExpr:
		return c.checkClosureWithExpected(v, expectedParamTypes)
	case *ast.MoveExpr:
		if cl, ok := v.Inner.(*ast.ClosureExpr); ok {
			cl.IsMove = true
			return c.checkClosureWithExpected(cl, expectedParamTypes)
		}
		return c.checkExpr(e)
	}
	return c.checkExpr(e)
}

// checkExpr lowers an AST expression to HIR and returns its type.
func (c *checker) checkExpr(e ast.Expr) Expr {
	if e == nil {
		return &UnitLit{}
	}
	// The context's declared type (if any) applies to *this* expression only:
	// consume it here so a nested sub-expression of a different type never sees
	// it. Match lowering is the consumer that needs it (see checkMatchArms).
	expected := c.takeExpectedType()
	switch v := e.(type) {
	case *ast.IntLit:
		// Default integer literal type is i32 unless a suffix overrides it.
		//
		// A literal whose value does not fit in i32 is typed i64 instead.
		// Typing it i32 made codegen emit the constant in an i32 context,
		// where LLVM wraps it modulo 2^32, so `let big: i64 = 9000000000`
		// stored 410065408 (the low 32 bits of 0x218711A00) and printed it.
		//
		// A position whose type is already fixed (`let u: u8 = 42`, an
		// element of `[u8; 2]`, a call argument of type u32) constrains the
		// literal to that type, so an unsuffixed literal takes it whenever
		// the value can be represented. Without this the literal kept the
		// i32 default and the annotation was compared against it:
		// `let u: u8 = 42` was rejected with "cannot assign i32 to u8" even
		// though 42 fits a u8, because assignable only widens within one
		// signedness (i32 -> i64). See intLitTakesAnnotation.
		ty := c.prog.Types.I32
		if suf := intSuffix(v.Raw); suf != "" {
			if st := c.suffixType(suf, ty); st != nil {
				ty = st
			} else {
				// An unknown suffix is a mistake in the literal, not a
				// reason to keep the default: falling back silently typed
				// `42zz` as an unsuffixed i32.
				c.bag.Error(diagnostics.EType037, v.S, "unknown integer type suffix %q in literal %s", suf, v.Raw)
			}
		} else {
			// The magnitude, not the (possibly narrowed) int64 value: a
			// literal above i64::MAX has no int64 value at all.
			m := litMag{M: v.Mag()}
			if at := intLitTakesAnnotation(m, expected, c.modularNegLit, c.modularNegOutOfRange); at != nil {
				ty = at
			} else if !m.fitsIn(c.prog.Types.I32) {
				// Too wide for i32, so i64; and too wide for i64 (only
				// possible above i64::MAX, which the parser accepts up to
				// u64::MAX) means u64, the widest integer type. Without the
				// last step the rule stopped at i64 and a value only u64 can
				// hold had to be suffixed or annotated to be usable at all.
				if m.fitsIn(c.prog.Types.I64) {
					ty = c.prog.Types.I64
				} else {
					ty = c.prog.Types.U64
				}
			}
		}
		return &IntLit{SpanV: v.S, Val: v.Value, UVal: v.UVal, Big: v.Big, Ty: ty, Raw: v.Raw}
	case *ast.FloatLit:
		ty := c.prog.Types.F64
		bad := false
		if suf := floatSuffix(v.Raw); suf != "" {
			if st := c.suffixType(suf, ty); st != nil {
				ty = st
			} else {
				// An unknown suffix is a mistake in the literal, not a
				// reason to keep the f64 default silently: `f16` and
				// `f128` are type *names* with no literal suffix (chapter
				// 03 section 2.4), so `1.5f16` used to be typed f64 with
				// no diagnostic at all, and the suffix the reader wrote
				// was quietly ignored. It is reported here, at the
				// literal, which is the only place the reader can fix it.
				//
				// The remedy is spelled out only when the suffix names a
				// float type that exists: `f16` does, so `1.5f16` has an
				// exact rewrite, while `f128` resolves to `()` (the same
				// section) and offering `1.5 as f128` would be advice that
				// does not compile.
				hint := ""
				if t := c.resolvePrimitive(suf); t != nil && t.IsFloat() {
					hint = fmt.Sprintf("; write %s as %s instead",
						strings.TrimSuffix(v.Raw, suf), suf)
				}
				c.bag.Error(diagnostics.EType043, v.S,
					"%q is not a float literal suffix in %s (only f32 and f64 are), so the literal has type f64%s",
					suf, v.Raw, hint)
				bad = true
			}
		}
		return &FloatLit{SpanV: v.S, Val: v.Value, Ty: ty, BadSuffix: bad}
	case *ast.BoolLit:
		return &BoolLit{SpanV: v.S, Val: v.Value, Ty: c.prog.Types.Bool}
	case *ast.CharLit:
		return &CharLit{SpanV: v.S, Val: v.Value, Ty: c.prog.Types.Char}
	case *ast.StringLit:
		// String literals default to &str; assign an index for codegen.
		idx := len(c.prog.Strings)
		c.prog.Strings = append(c.prog.Strings, &StringLit{Val: v.Value})
		return &StringLit{SpanV: v.S, Val: v.Value, Ty: c.prog.Types.Str, Index: idx}
	case *ast.UnitLit:
		return &UnitLit{SpanV: v.S}
	case *ast.Ident:
		return c.checkIdent(v)
	case *ast.BinaryExpr:
		return c.checkBinary(v, expected)
	case *ast.UnaryExpr:
		return c.checkUnary(v, expected)
	case *ast.RefExpr:
		inner := c.checkExpr(v.Inner)
		ty := &Type{Kind: TypeRef, Elem: inner.Type(), IsMut: v.IsMut, Size: 8, Align: 8}
		return &RefExpr{SpanV: v.S, Inner: inner, IsMut: v.IsMut, Ty: ty}
	case *ast.DerefExpr:
		inner := c.checkExpr(v.Inner)
		// A reference and a raw pointer are both dereferenceable here. The
		// reference case is the language's ordinary `&T`/`&mut T` view; the
		// pointer case is the escape hatch a runtime written in Kova needs,
		// because managed memory is reached through a `*T` obtained from
		// allocation and from `as` casts, never through a reference (there is
		// no way to spell `&header_of(p)`). Both lower identically - the
		// emitter loads the pointee - so allowing `*T` costs no new codegen
		// path, and `*p = v` works because lowerAddr of a deref is just `p`.
		if inner.Type() == nil ||
			(inner.Type().Kind != TypeRef && inner.Type().Kind != TypePtr) {
			c.bag.Error(diagnostics.EType013, v.S, "cannot dereference %s", inner.Type())
			return &DerefExpr{SpanV: v.S, Inner: inner, Ty: c.prog.Types.Unit}
		}
		return &DerefExpr{SpanV: v.S, Inner: inner, Ty: inner.Type().Elem}
	case *ast.CallExpr:
		return c.checkCall(v)
	case *ast.MethodCallExpr:
		return c.checkMethodCall(v)
	case *ast.FieldExpr:
		return c.checkField(v)
	case *ast.IndexExpr:
		return c.checkIndex(v)
	case *ast.SliceExpr:
		return c.checkSlice(v)
	case *ast.ArrayLit:
		return c.checkArrayLit(v, expected)
	case *ast.ByteStringLit:
		return c.checkByteStringLit(v)
	case *ast.TupleLit:
		return c.checkTupleLit(v, expected)
	case *ast.IfExpr:
		return c.checkIfExpr(v, expected)
	case *ast.ForExpr:
		// A `for` whose body values are consumed: the loop collects them into
		// a `Vec<T>` and that vector is the value (see checker_for_expr.go).
		return c.checkForExpr(v)
	case *ast.BlockExpr:
		// A block used as a value has the type of its trailing expression, so
		// the surrounding declared type applies to that expression (an `if` or
		// a `match` there unifies its branches at it).
		//
		// A block in expression position is consumed by construction - that is
		// what put it here rather than in statement position - so the block is
		// marked as delivering a value even when nothing declares its type.
		// Without the mark a trailing `if`, `match` or `for` stayed a statement
		// and the block's type was `()`: `let pick = { if c { 1 } else { 2 } }`
		// bound a unit (PRD p2-06, "blocks create scopes and yield their last
		// expression").
		oldConsumed := c.blockValueConsumed
		c.blockValueConsumed = true
		blk := c.checkBlockExpecting(v.Block, expected)
		c.blockValueConsumed = oldConsumed
		return &BlockExpr{SpanV: v.S, Block: blk, Ty: blk.Type}
	case *ast.MatchExpr:
		scrut := c.checkExpr(v.Scrutinee)
		// The match's value is consumed here, so every arm must yield one.
		arms, armTy := c.checkMatchArms(v.S, scrut.Type(), v.Arms, true, expected)
		exhaustive := c.checkMatchExhaustive(v.S, scrut.Type(), arms)
		if armTy == nil {
			armTy = c.prog.Types.Unit
		}
		return &MatchExpr{SpanV: v.S, Scrutinee: scrut, Arms: arms, Ty: armTy, Exhaustive: exhaustive}
	case *ast.InterpString:
		return c.checkInterp(v)
	case *ast.AwaitExpr:
		inner := c.checkExpr(v.Inner)
		innerTy := inner.Type()
		// `await` is only meaningful in a body that can suspend, and only on a
		// value that is actually a future. Both conditions are source-level
		// facts, so both are reported here rather than left to the emitter (PRD
		// p4-01 section 12, "await outside async" / "await on non-future";
		// section 14 asks for exactly these negative tests).
		missingCtx := false
		if !c.asyncCtx {
			// Reported once and not again as a type error below: outside an
			// async body there is nothing to suspend, so the future-ness of the
			// operand is not the author's first problem. Lowering continues with
			// the same shape the successful path produces, so one mistake yields
			// one diagnostic instead of a cascade.
			c.bag.Error(diagnostics.EAsyncCtx, v.S,
				"`await` outside an async function or async closure: there is no suspendable body for it to suspend")
			missingCtx = true
		}
		// await unwraps Future<T> -> T
		if innerTy != nil && innerTy.IsFuture() {
			out := innerTy.FutureOutput()
			if out == nil {
				out = c.prog.Types.Unit
			}
			return &AwaitExpr{SpanV: v.S, Inner: inner, Ty: out}
		}
		if innerTy == nil {
			// The operand itself was already reported (unknown name, bad call,
			// ...). Adding "await expects a Future" on top would blame this
			// expression for a mistake somebody else made.
			return &AwaitExpr{SpanV: v.S, Inner: inner, Ty: c.prog.Types.Unit}
		}
		if !missingCtx {
			// Not a future and there is a suspendable body: the operand is the
			// problem. This used to be a silent no-op ("back-compat" with
			// sync-downgraded async fns), which meant `let v = await 41` and
			// `await some_int` type-checked and the fold-in of the awaited value
			// hid the fact that nothing was awaited at all.
			c.bag.Error(diagnostics.EAsyncType, v.S,
				"`await` expects a `Future<T>`, but this expression has type %s, so there is nothing to poll", innerTy)
		}
		return &AwaitExpr{SpanV: v.S, Inner: inner, Ty: innerTy}
	case *ast.TryCatch:
		// `try` in expression position: the body's value on success, the
		// matching catch block's value on the error path.
		return c.checkTryCatch(v)
	case *ast.TryExpr:
		// `?` operator: inner must be Result<T, E>. The expression's
		// type is T. If inner is Err, the enclosing function returns
		// the Err early (after Result coercion to the function's
		// declared Result<U, E2> return type).
		inner := c.checkExpr(v.Inner)
		innerTy := inner.Type()
		if innerTy == nil || !innerTy.IsResult() {
			c.bag.Error(diagnostics.EType002, v.S, "? operator requires a Result<T, E> value, got %s", innerTy)
			return &UnitLit{SpanV: v.S}
		}
		okTy := innerTy.Elem
		errTy := innerTy.Output
		if okTy == nil {
			okTy = c.prog.Types.Unit
		}
		if errTy == nil {
			errTy = c.prog.Types.Unit
		}
		// A `?` inside a `try` body whose clauses name this error type
		// transfers to that clause instead of returning from the enclosing
		// function (PRD p3-08 section 8, "a `?` or failing expression
		// transfers to the matching catch"). The choice is made here, at
		// compile time, because the error type is known and Kova errors
		// carry no run-time tag; it also means the enclosing function does
		// not have to be fallible for a handled `?` to be legal.
		if handler := c.catchFor(errTy); handler != nil {
			return &TryExpr{SpanV: v.S, Inner: inner, Ty: okTy, ErrType: errTy, Catch: handler}
		}
		// Validate that the enclosing function returns a compatible
		// Result<U, E2>. If the enclosing function isn't fallible
		// (returns Unit or a non-Result type), the ? is invalid.
		var fnResult *Type
		if c.curFn != nil {
			fnResult = c.curFn.RetType
		}
		if fnResult == nil || !fnResult.IsResult() {
			c.bag.Error(diagnostics.EType003, v.S, "? operator used in a function that does not return Result<_, _>")
			return &TryExpr{SpanV: v.S, Inner: inner, Ty: okTy, ErrType: errTy, FnResultType: fnResult}
		}
		// Check that the function's E2 is compatible with the inner's E.
		fnErrTy := fnResult.Output
		if fnErrTy == nil {
			fnErrTy = c.prog.Types.Unit
		}
		// When the two error types differ, the conversion must be one the
		// program actually declares. A registered `impl From<E> for E2` is
		// selected here and the real `from` function is called by codegen, so
		// the converted error value reaches the caller. A generic
		// `impl[T] From[T] for E2` is instantiated for this concrete E. Anything
		// else is a compile-time error (an unsupported conversion, or an
		// ambiguous one when several `From` impls match the same pair).
		var conv *FromImpl
		if !c.typesCompatible(errTy, fnErrTy) && !typesEqualPtr(errTy, fnErrTy) {
			conv = c.selectFromConversion(errTy, fnErrTy, v.S)
		}
		return &TryExpr{SpanV: v.S, Inner: inner, Ty: okTy, ErrType: errTy, FnResultType: fnResult, Conv: conv}
	case *ast.CastExpr:
		x := c.checkExpr(v.X)
		ty := c.resolveType(v.Type)
		// Resolving the target is not enough: the backend has conversions only
		// for the numeric pairs and the address pairs, and passes everything
		// else through unchanged, so `"x" as char` and `true as char` used to
		// type-check and then fail in llc. The rule lives in one place
		// (checker_cast.go) so sema and the emitter's matrix cannot drift.
		srcTy := x.Type()
		if srcTy == nil {
			// A unit expression carries no type of its own (UnitLit.Type is
			// nil: unit is "no value"), which is also how an already-reported
			// expression looks. Naming unit here is what makes `() as char`
			// a diagnosed cast instead of one the backend compiles into a
			// read of whatever the slot held.
			if _, isUnit := x.(*UnitLit); isUnit {
				srcTy = c.prog.Types.Unit
			}
		}
		c.checkCast(v.S, srcTy, ty)
		return &CastExpr{SpanV: v.S, X: x, Ty: ty}
	case *ast.TupleFieldExpr:
		recv := c.checkExpr(v.Recv)
		// A reference receiver is dereferenced first, so `r.0` on a
		// `&(i32, i32)` is the tuple's first field instead of a rejected
		// access (see derefReceiver).
		recv = c.derefReceiver(recv)
		recvTy := recv.Type()
		if recvTy != nil && recvTy.Kind == TypeTuple {
			if v.Idx >= 0 && v.Idx < len(recvTy.Fields) {
				return &FieldExpr{SpanV: v.S, Recv: recv, Field: &recvTy.Fields[v.Idx], Ty: recvTy.Fields[v.Idx].Type}
			}
			// The index is what is wrong here: the receiver really is a
			// tuple, so the message names the index.
			c.bag.Error(diagnostics.EType028, v.S, "tuple index out of range")
			return &UnitLit{SpanV: v.S}
		}
		// The *receiver* is what is wrong: it is not a tuple at all (an i32,
		// a string, a struct, ...). Reporting this as an out-of-range index
		// blamed the one part that was fine.
		if recvTy != nil {
			c.bag.Error(diagnostics.EType030, v.S, "type %s is not a tuple, so it has no field %d", recvTy, v.Idx)
		}
		return &UnitLit{SpanV: v.S}
	case *ast.ComprehensionExpr:
		return c.checkComprehension(v)
	case *ast.MacroCallExpr:
		return c.checkMacro(v)
	case *ast.StructLit:
		return c.checkStructLit(v)
	case *ast.ClosureExpr:
		return c.checkClosure(v)
	case *ast.MoveExpr:
		// move expr wrapping a closure: unwrap and set IsMove.
		if cl, ok := v.Inner.(*ast.ClosureExpr); ok {
			cl.IsMove = true
			// Defer to checkExpr so any expected-types context
			// is propagated (we don't currently thread expected
			// types through MoveExpr; if needed, callers can
			// special-case MoveExpr-wrapped closures directly).
			return c.checkClosure(cl)
		}
		// Otherwise, just unwrap the move expression.
		return c.checkExpr(v.Inner)
	case *ast.RangeExpr:
		// A range is not a first-class value in Kova: it is only meaningful
		// as the iterable of a `for` loop (`for i in lo..hi`, see
		// checkForRange) or of a `comptime for`. Reaching here means the
		// range was used as an ordinary value, so name the supported form
		// instead of the internal `unsupported expression` message.
		c.bag.Error(diagnostics.EType005, v.S, "a range expression (`..`) is only supported as the iterable of a `for` loop, e.g. `for i in 0..n`")
		return &UnitLit{SpanV: v.S}
	}
	c.bag.Error(diagnostics.EType040, e.Span(), "unsupported expression %T", e)
	return &UnitLit{SpanV: e.Span()}
}

// checkForRange lowers `for i in lo..hi` (or `lo..=hi`) to a numeric range
// loop. The bounds are ordinary runtime expressions, evaluated once before the
// loop; they must be integers, and the loop variable takes their common numeric
// type (i32 when both bounds are unsuffixed literals). The loop iterates over
// lo, lo+1, ..., hi-1, or up to and including hi for the `..=` spelling.
//
// Before this, a runtime `for i in 0..3` reached checkExpr's default case and
// was rejected with the internal-looking `unsupported expression *ast.RangeExpr`,
// even though `comptime for i in 0..3` (unrolled) and `for x in iter` (over an
// array/slice/string/Vec) both worked. The bounds are lowered at the loop
// variable's type so the backend can emit a single induction-variable loop.
func (c *checker) checkForRange(v *ast.ForStmt, re *ast.RangeExpr) Stmt {
	lo := c.checkExpr(re.Lo)
	hi := c.checkExpr(re.Hi)
	lt, ht := lo.Type(), hi.Type()
	var elemTy *Type
	switch {
	case bothIntegerLike(lt, ht):
		if common := CommonNumericType(lt, ht); common != nil {
			elemTy = common
		} else {
			elemTy = lt
		}
	default:
		c.bag.Error(diagnostics.EType020, re.S, "for loop range bounds must be integers, but they have types %s and %s", lt, ht)
		elemTy = c.prog.Types.I32
	}
	// Lower the bounds at the loop variable's type so the backend can emit a
	// single induction-variable loop over them.
	lo = c.tryCoerce(lo, elemTy)
	hi = c.tryCoerce(hi, elemTy)
	// `for i in lo..hi..step` walks every step-th value instead of every value.
	// The step is an ordinary runtime integer expression of the loop variable's
	// type; a step written as a literal must be positive, because a zero step
	// would never reach the end and a negative one would walk away from it (the
	// range is documented as ascending - PRD p2-04 section 8).
	var step Expr
	if re.Step != nil {
		step = c.checkExpr(re.Step)
		if t := step.Type(); t == nil || !t.IsInteger() {
			c.bag.Error(diagnostics.ESliceStep, re.Step.Span(),
				"invalid for loop step %s: a step is an integer", sliceExprText(re.Step))
			step = nil
		} else {
			step = c.tryCoerce(step, elemTy)
			if n, ok := sliceConstIndex(re.Step); ok && n <= 0 {
				c.bag.Error(diagnostics.ESliceStep, re.Step.Span(),
					"invalid for loop step %d: a range's step must be positive", n)
				step = nil
			}
		}
	}
	// Bind the loop variable in a new scope around the body, exactly like the
	// container form of `for`.
	oldScope := c.scope
	c.scope = NewScope(oldScope)
	c.scope.Func = oldScope.Func
	var lv *LocalVar
	if ip, ok := v.Pattern.(*ast.IdentPattern); ok {
		lv = &LocalVar{Name: ip.Name, Type: elemTy, Index: c.scope.NewSlot(), Span: ip.S}
		c.scope.Define(ip.Name, &Symbol{Kind: SymLocal, Name: ip.Name, Typ: elemTy, Var: lv, Span: ip.S})
	} else if v.Pattern != nil {
		if _, ok := v.Pattern.(*ast.WildPattern); !ok {
			c.bag.Error(diagnostics.EType004, v.Pattern.Span(), "a for loop over a range binds a single loop variable, e.g. `for i in 0..n`")
		}
	}
	body := c.checkBlock(v.Body)
	c.scope = oldScope
	return &ForStmt{SpanV: v.S, Var: lv, Range: &ForRange{Lo: lo, Hi: hi, Step: step, Inclusive: re.Inclusive, ElemTy: elemTy}, Body: body}
}

// derefReceiver strips references from a receiver that is about to be read
// through, so `r.0` on a `&(i32, i32)` is the first field of the value the
// reference points at, and `r[0]` on a `&[i32; 3]` is its first element - the
// very values the explicit spellings `(*r).0` and `(*r)[0]` name.
//
// The dereference is inserted as an ordinary DerefExpr, one per reference level:
// exactly the node the user would have written. Keeping it in the HIR (rather
// than letting the backend guess from the receiver's type) is what makes the
// checker and the emitter agree - the checker then sees a plain tuple, array or
// slice and the emitter lowers the inserted node the way it lowers any explicit
// `*`, at any depth. Before this, the tuple-field case accepted only
// `TypeTuple`, so a tuple behind a reference could not be read at all, and the
// diagnostic blamed the index, which was in range (a `&((i32, i32), i32)` is
// simply not a tuple); indexing had the same gap (`cannot index type &[i32; 3]`
// for a perfectly indexable array one dereference away).
//
// Only `&T`/`&mut T` are followed, matching struct field access (checkField) and
// every other receiver position. A receiver that is not a reference is returned
// unchanged, and so is one whose type is unknown, so the caller does not report
// a second diagnostic for an expression that already failed.
func (c *checker) derefReceiver(recv Expr) Expr {
	for recv != nil && recv.Type() != nil && recv.Type().Kind == TypeRef && recv.Type().Elem != nil {
		recv = &DerefExpr{SpanV: recv.Span(), Inner: recv, Ty: recv.Type().Elem}
	}
	return recv
}

func (c *checker) checkIdent(v *ast.Ident) Expr {
	// `Self::assoc` used as a value (not a call): rewrite the literal head
	// segment "Self" to the current impl owner, mirroring checkCall.
	v.Path = c.selfQualifiedPath(v.Path)
	name := v.Path[len(v.Path)-1]
	// Builtin identifiers
	switch name {
	case "true", "false":
		// Should not reach here as identifier (handled in lexer)
	}
	// Check for comptime value parameters first — if the name
	// resolves to a known compile-time value, return an IntLit
	// so the codegen emits the constant directly. Use the
	// declared type of the comptime param (or i32 as fallback).
	if val, ok := c.lookupComptimeValue(name); ok {
		// Determine the type from the generic param declaration.
		ty := c.prog.Types.I32
		if c.curFn != nil {
			genericParams := c.curFn.GenericParams
			if len(genericParams) == 0 && c.curFn.Decl != nil {
				genericParams = c.curFn.Decl.Generics
			}
			for _, gp := range genericParams {
				if gp.Name == name && gp.IsComptimeValue && gp.ValueType != nil {
					ty = c.resolveType(gp.ValueType)
					break
				}
			}
		}
		return &IntLit{SpanV: v.S, Val: val, Ty: ty}
	}
	// Look up local
	if sym := c.scope.Lookup(name); sym != nil {
		switch sym.Kind {
		case SymLocal:
			return &VarExpr{SpanV: v.S, Var: sym.Var}
		case SymFunction:
			return c.makeFunctionRef(sym.Func, v.S)
		case SymStatic:
			// A static is storage: the reference names the global, and the
			// emitter loads or stores it. It has no stack slot, which is why
			// the *Static travels on the var reference.
			//
			// `pub` governs whether another module may name it here, exactly
			// as it does for a function or a constant (staticAccessible).
			if !c.staticAccessible(sym.Static, name, v.S) {
				return &UnitLit{SpanV: v.S}
			}
			return staticRef(sym.Static, v.S)
		}
	}
	// A `static` is not a lexical binding, so the scope lookup above does not
	// see it; it is a module item with one address for the whole run.
	if s := c.lookupStatic(v.Path); s != nil {
		if !c.staticAccessible(s, strings.Join(v.Path, "::"), v.S) {
			return &UnitLit{SpanV: v.S}
		}
		return staticRef(s, v.S)
	}
	// If the path has multiple segments, look up by qualified path. The
	// spelling is relative to the module the expression is written in, so a
	// nested module's item (`wrap::shout` inside a.kova) is found under its
	// module-qualified path before the enclosing module's same-named item.
	if len(v.Path) > 1 {
		if fn := c.lookupQualifiedFunction(v.Path); fn != nil {
			return c.makeFunctionRef(fn, v.S)
		}
		// A `const` declared in another module, written qualified
		// (`shape::N`). It folds to the literal the constant stands for, so a
		// use needs no storage and works in every position a literal works in.
		fullPath := strings.Join(v.Path, "::")
		if ref, isConst := c.constRefForQualified(v.Path, fullPath, v.S); isConst {
			if ref != nil {
				return ref
			}
			return &UnitLit{SpanV: v.S}
		}
	}
	// Look up function in global symbol table, through the module's own
	// declarations and imported names first: a function used as a *value*
	// (`let f = helper; f(1)`) has to resolve to the same declaration the
	// equivalent call `helper(1)` resolves to, including a private helper of
	// the module the expression is written in.
	if fn := c.lookupFunctionName(name); fn != nil {
		return c.makeFunctionRef(fn, v.S)
	}
	// A `const` (of this module, or imported by short name). It is consulted
	// after the function table so that adding constants cannot change the
	// meaning of a name that already resolved to a function; locals, which a
	// constant must not shadow from inside a body, are looked up before both.
	//
	// Only a single-segment name reaches this lookup. A qualified path is
	// resolved by its full spelling above, so `i32::MIN` cannot be mistaken for
	// a constant named `MIN` (which is exactly the mistake a two-segment path
	// looked up by its last segment would make).
	if len(v.Path) == 1 {
		if ref, isConst := c.constRefFor(name, v.S); isConst {
			if ref != nil {
				return ref
			}
			// The name *is* a constant, but its initializer was rejected. That
			// diagnostic is already in the bag, so reporting `undefined name`
			// here would blame the use for a problem at the declaration.
			return &UnitLit{SpanV: v.S}
		}
	}
	// Builtin Option/Result constructors
	switch name {
	case "Some":
		// Some(value) -> Option<T> — needs to be called with one arg
		// Return a CallExpr placeholder that checkCall will handle
		return &BuiltinExpr{SpanV: v.S, Name: "some_ctor", Args: nil, Ty: nil}
	case "None":
		// None -> Option<T> (type inferred from context).
		// The explicit form `None[i32]` is also supported; it is the
		// only parenthesised-less turbofish constructor, since the
		// unit variant takes no payload.
		if len(v.TurbofishTypeArgs) > 0 {
			return c.checkNoneTypeArg(v)
		}
		return &BuiltinExpr{SpanV: v.S, Name: "none", Ty: c.prog.Types.makeOption(c.prog.Types.Unit), Unresolved: CtorHoleElem}
	case "Ok":
		return &BuiltinExpr{SpanV: v.S, Name: "ok_ctor", Args: nil, Ty: c.prog.Types.makeResult(c.prog.Types.Unit, c.prog.Types.Unit)}
	case "Err":
		return &BuiltinExpr{SpanV: v.S, Name: "err_ctor", Args: nil, Ty: c.prog.Types.makeResult(c.prog.Types.Unit, c.prog.Types.Unit)}
	}
	// Look up a user-defined enum variant used as a value (e.g.
	// `Shape::Circle`). A variant that declares payload fields must be
	// called, which is checked here rather than silently producing a
	// payload-less value.
	if e, ok := c.checkEnumVariantValue(v); ok {
		return e
	}
	// Associated constants on the primitive integer types: `i64::MAX`,
	// `u32::MIN`, `usize::MAX`, ... A two-segment path whose first segment
	// names a built-in integer type and whose last segment is MAX or MIN is
	// that type's boundary value, so it can be written by name instead of as a
	// literal (`18446744073709551615u64`). This is resolved after the ordinary
	// name lookups above, so a real function, enum variant or local of the same
	// spelling still wins, and before the undefined-name fallback so a mistyped
	// member gets a precise diagnostic rather than "undefined name".
	if len(v.Path) == 2 {
		if ty := c.builtinIntTypeName(v.Path[0]); ty != nil {
			if cty, mag, ok := c.builtinIntAssocConst(v.Path[0], v.Path[1]); ok {
				return intLitForMag(v.S, cty, mag)
			}
			c.bag.Error(diagnostics.EType029, v.S, "type %s has no associated constant %s; the primitive integer types define MAX and MIN", v.Path[0], v.Path[1])
			return &UnitLit{SpanV: v.S}
		}
	}
	c.bag.Error(diagnostics.EType035, v.S, "undefined name %s", name)
	return &UnitLit{SpanV: v.S}
}

// operandType returns the type both operands of a binary numeric operation
// are computed in, or nil when the two operand types have no common numeric
// type.
//
// The rule is CommonNumericType (a lossless implicit conversion exists, e.g.
// i32 -> i64, u8 -> i64, f32 -> f64) plus the cases arithmetic needs to be
// usable at all:
//
//   - two integers of the same width but different signedness (i32 and u32)
//     have the same LLVM width, so no conversion is needed and the left
//     operand's type is used - what the emitter used to do by accident;
//   - char is an i32 at the LLVM level, so char combined with an integer is
//     computed in that integer's type.
//
// Everything else has no common numeric type: two integers of different width
// and different signedness (u32 + i64) would need an implicit conversion whose
// signedness has to be guessed, and an integer combined with a float has no
// implicit conversion at all. The caller decides what to do with that answer:
// two integer-like operands keep the historical rule (compute in the left
// operand's type), while an integer/float or numeric/non-numeric pair is
// diagnosed.
func operandType(lt, rt *Type) *Type {
	if lt == nil || rt == nil {
		return nil
	}
	if c := CommonNumericType(lt, rt); c != nil && (c.IsNumeric() || c.Kind == TypeChar) {
		return c
	}
	if lt.IsInteger() && rt.IsInteger() && lt.Size == rt.Size {
		return lt
	}
	if lt.IsInteger() && rt.Kind == TypeChar {
		return lt
	}
	if rt.IsInteger() && lt.Kind == TypeChar {
		return rt
	}
	return nil
}

// isNumericOperand reports whether t can take part in arithmetic at all
// (integer or float, plus char, which is an i32 in the backend).
func isNumericOperand(t *Type) bool {
	return t != nil && (t.IsNumeric() || t.Kind == TypeChar)
}

// bothIntegerLike reports whether both operands are integer or char, i.e.
// values the backend can convert into one another with sext/zext/trunc. It
// excludes the float types, whose constants and conversions an integer
// operation cannot absorb.
func bothIntegerLike(lt, rt *Type) bool {
	intLike := func(t *Type) bool { return t != nil && (t.IsInteger() || t.Kind == TypeChar) }
	return intLike(lt) && intLike(rt)
}

// reportNoCommonOperandType diagnoses a binary operation whose operands share
// no common numeric type, for example `1 + "x"` (i32 and &str), `n * 1.0` (i32
// and f64) or `u32 + i64`. The diagnostic names both operand types, which is
// the information the previous behaviour withheld: the expression was typed as
// its left operand and lowered with the instruction that operand selected, so
// the user saw a backend failure ('%tmp.4' defined with type 'i32' but
// expected 'i64', 'integer constant must have integer type', 'use of undefined
// value') instead of a type error.
//
// The check only fires when at least one operand is numeric. Two non-numeric
// operands (String + String, bool & bool) keep the previous behaviour: those
// forms are handled or diagnosed elsewhere.
//
// Two *integer-like* operands never reach this function: the caller falls back
// to the left operand's type for them, so `u32 + i64` and `usize - 1` type-check
// as they always did.
func (c *checker) reportNoCommonOperandType(span diagnostics.Span, op string, lt, rt *Type) {
	if !isNumericOperand(lt) && !isNumericOperand(rt) {
		return
	}
	c.bag.Error(diagnostics.EType008, span, "cannot apply '%s' to %s and %s: the operands have no common numeric type", op, lt, rt)
}

// isStringType reports whether t is one of Kova's two string types (`&str`,
// the borrowed slice, or the owned `String`). Both are structs at the LLVM
// level, which is why they cannot share the numeric operand paths.
func isStringType(t *Type) bool { return t != nil && t.IsString() }

// checkStringBinary type-checks a binary expression with at least one string
// operand.
//
// These operations are not numeric, so they cannot go through the arithmetic
// and comparison paths of checkBinary: a string is a struct at the LLVM level
// ({ ptr, len } for `&str`, { ptr, len, cap } for `String`), and the emitter
// used to produce either no instruction at all or `icmp` on a struct. The
// program then type-checked ("OK: 1 file(s) type-checked") and died inside llc:
//
//	error: use of undefined value '%tmp.11'
//	  %sptr.13 = extractvalue { i8*, i64 } %tmp.11, 0     // from `a + b`
//	error: icmp requires integer operands
//	  %tmp.9 = icmp eq { i8*, i64 } %ld.5, %sval2.8       // from `a == b`
//
// The rules implemented here mirror the comptime evaluator (pkg/meta), which
// already concatenates with `+` and compares strings:
//
//   - `+` on two strings concatenates; because it allocates a fresh buffer,
//     the result is an owned `String` whatever the operand spellings are.
//   - `==` / `!=` compare by length and bytes; `<` / `>` / `<=` / `>=` order
//     lexicographically by bytes.
//   - every other operator (and `+` / a comparison against a non-string) has
//     no meaning for a string operand and is rejected here, so the user gets a
//     source-spanned diagnostic instead of invalid IR.
//   - a string mixed with a *number* keeps the pre-existing "no common numeric
//     type" diagnostic (the README table and `test_mixed_width_arith_str`
//     document it), with the string rule appended.
func (c *checker) checkStringBinary(v *ast.BinaryExpr, l, r Expr, lt, rt *Type) Expr {
	bothStrings := isStringType(lt) && isStringType(rt)
	// A string paired with a *number* is the mixed operand pair the checker has
	// always reported (`1 + "x"`, i32 and &str). Its wording - "the operands
	// have no common numeric type" - is documented in the README and asserted
	// by `test_mixed_width_arith_str` and TestNoCommonOperandTypeIsDiagnosed, so
	// it is kept verbatim and only *appended* to: the string rule is what the
	// user actually needs to hear. The expression stays typed as its left
	// operand and its comparison/logical result, exactly as the numeric rule
	// typed it, so the error does not cascade into unrelated diagnostics.
	if !bothStrings && (isNumericOperand(lt) || isNumericOperand(rt)) {
		if v.Op == "==" || v.Op == "!=" || v.Op == "<" || v.Op == ">" || v.Op == "<=" || v.Op == ">=" {
			c.bag.Error(diagnostics.EType012, v.S, "cannot compare %s with %s", lt, rt)
			return &BinaryExpr{SpanV: v.S, Op: v.Op, L: l, R: r, Ty: c.prog.Types.Bool}
		}
		hint := "(a string supports '+' concatenation and the comparison operators only)"
		if v.Op == "+" {
			hint = "(a string concatenates with another string using '+')"
		}
		c.bag.Error(diagnostics.EType009, v.S, "cannot apply '%s' to %s and %s: the operands have no common numeric type %s",
			v.Op, lt, rt, hint)
		return &BinaryExpr{SpanV: v.S, Op: v.Op, L: l, R: r, Ty: lt, OperandTy: lt}
	}
	switch v.Op {
	case "+":
		if !bothStrings {
			c.bag.Error(diagnostics.EType010, v.S, "cannot apply '+' to %s and %s: string concatenation needs two strings", lt, rt)
		}
		return &BinaryExpr{SpanV: v.S, Op: v.Op, L: l, R: r, Ty: c.prog.Types.String}
	case "==", "!=", "<", ">", "<=", ">=":
		if !bothStrings {
			c.bag.Error(diagnostics.EType012, v.S, "cannot compare %s with %s", lt, rt)
		}
		return &BinaryExpr{SpanV: v.S, Op: v.Op, L: l, R: r, Ty: c.prog.Types.Bool}
	}
	c.bag.Error(diagnostics.EType007, v.S, "cannot apply '%s' to %s and %s: a string supports concatenation with '+' and the comparison operators only", v.Op, lt, rt)
	return &BinaryExpr{SpanV: v.S, Op: v.Op, L: l, R: r, Ty: c.prog.Types.String}
}

// checkBinaryOperands lowers the two operands of a binary expression that the
// annotation does not type as a whole (see annotatedConstIntValue).
//
// It adds the sibling rule that makes the two spellings of one sum agree: when
// the position declares the integer type T and one operand is a bare unsuffixed
// integer literal whose sibling already has exactly the type T, the literal is
// typed T instead of keeping its i32 default. Before this rule `x + 1` was
// accepted - the left operand's type wins the operandType fallback, so the
// expression was u8 - while the mirrored `1 + x` was rejected with "cannot
// assign i32 to u8", because operandType(i32, u8) is nil and the expression was
// then typed as its left operand i32. The printed value therefore depended on
// the operand order, the same shape of defect goal #46 removed from array
// elements.
//
// The sibling must have *exactly* T. A sibling of a different type keeps its
// ordinary typing, so a genuine mismatch still names the real types
// (`let u: u8 = 1 + y` with `y: i64` is still "cannot assign i64 to u8"), and a
// literal whose value does not fit T keeps its default, so checkIntLitFits
// still reports "integer literal N does not fit in T". The rule is applied to
// every binary operator: the two non-integer operators (`&&`, `||`) never have
// an integer annotation, and for the rest the declared type is exactly the type
// the user asked the operands to be computed in.
//
// When the position declares no usable integer type, the *sibling* operand's
// own type still supplies one, whichever direction it differs in: a bare
// literal takes a wider sibling's type, so `i64::MAX > 0` (and its literal
// spelling `9223372036854775807 > 0`) types the small literal i64 instead of
// leaving it an i32 and then rejecting the wide operand as "integer literal
// 9223372036854775807 does not fit in i32"; and it also takes a *narrower*
// sibling's type, so `1 + x` and `x + 1` with `x: u16` both compute in u16
// rather than the literal's i32 default making the first one i32. A literal
// that genuinely does not fit its sibling keeps its default, so the range
// diagnostic is still produced. See binaryLitOperand.
func (c *checker) checkBinaryOperands(v *ast.BinaryExpr, expected *Type) (Expr, Expr) {
	// Lower the operand whose type is already known first, so the other side's
	// bare literal can take that type. When neither operand is a bare literal
	// there is nothing to re-type.
	lb := isBareIntLitOperand(v.L)
	rb := isBareIntLitOperand(v.R)
	switch {
	case lb && !rb:
		r := c.checkExpr(v.R)
		return c.binaryLitOperand(v.L, r.Type(), expected), r
	case rb && !lb:
		l := c.checkExpr(v.L)
		return l, c.binaryLitOperand(v.R, l.Type(), expected)
	case lb && rb:
		// Two bare literals with no annotation that types the pair (an
		// annotated all-literal expression was already handled by
		// annotatedConstIntValue): lower the one whose own default type is
		// wider first, and let the other widen to it. Without this the pair
		// `9223372036854775807 > 0` left the `0` an i32 and the sibling rule
		// then rejected the wide literal, so the comparison could only be
		// written with a suffix or a typed local.
		if intWidthRank(c.bareIntLitDefault(v.R)) > intWidthRank(c.bareIntLitDefault(v.L)) {
			r := c.checkExpr(v.R)
			return c.binaryLitOperand(v.L, r.Type(), expected), r
		}
		l := c.checkExpr(v.L)
		return l, c.binaryLitOperand(v.R, l.Type(), expected)
	}
	return c.checkExpr(v.L), c.checkExpr(v.R)
}

// binaryLitOperand lowers one bare integer literal operand, typing it at the
// position's declared type when the sibling operand already has exactly that
// integer type, and at its own default otherwise. See checkBinaryOperands.
//
// The annotation is offered through expectExpr rather than applied here, so the
// literal's own rule decides: an unsuffixed literal takes an integer annotation
// only when its value is representable (intLitTakesAnnotation), and a negated
// literal likewise (checkUnary). A value that does not fit therefore keeps its
// default and the precise range diagnostic is still produced.
//
// When no usable annotation is in play the *sibling's* own type is offered
// instead. That is what makes `i64::MAX > 0` and `9223372036854775807 > 0`
// work: the `0` takes i64, the type the other operand already has, instead of
// staying an i32 that the wide literal could not be compared with.
//
// The sibling is offered whether it is wider *or narrower* than the literal's
// own default. Offering it in both directions is what makes the inferred type
// independent of the order the operands are written in: with `x: u16`,
// `x + 1` computed in u16 (the left operand's type wins the operandType
// fallback) while `1 + x` kept the literal's i32 default and computed in i32,
// because operandType(i32, u16) is nil - so the same sum had two different
// types depending on where the literal was written. The literal's own rule
// still decides: an unsuffixed literal takes an integer type only when its
// value is representable (intLitTakesAnnotation), so a literal that genuinely
// does not fit the sibling keeps its default and checkBinary's sibling rule
// reports the precise range diagnostic rather than narrowing silently.
func (c *checker) binaryLitOperand(e ast.Expr, siblingTy, expected *Type) Expr {
	if expected != nil && expected.IsInteger() && siblingTy != nil && siblingTy.Kind == expected.Kind {
		return c.expectExpr(e, expected)
	}
	if siblingTy != nil && siblingTy.IsInteger() {
		return c.expectExpr(e, siblingTy)
	}
	return c.checkExpr(e)
}

// bareIntLitDefault returns the integer type a bare unsuffixed literal operand
// would be typed at on its own: i32 when its value fits, i64 when only i64 can
// hold it, and u64 for a value above i64::MAX. It mirrors the IntLit case of
// checkExpr (and checkUnary for a negated literal) so the pair rule in
// checkBinaryOperands can lower the operand whose own default is wider first,
// and thereby type the smaller literal of the pair at it.
func (c *checker) bareIntLitDefault(e ast.Expr) *Type {
	m, ok := bareIntLitMag(e)
	if !ok {
		return nil
	}
	if m.fitsIn(c.prog.Types.I32) {
		return c.prog.Types.I32
	}
	if m.fitsIn(c.prog.Types.I64) {
		return c.prog.Types.I64
	}
	return c.prog.Types.U64
}

// intWidthRank orders the integer types by the number of values they can
// represent, so "wider" is well defined for the literal-widening rule: an
// unsigned type of n bits holds one more bit of magnitude than the signed type
// of the same width (u32 > i32, u64 > i64). A non-integer (or unknown) type
// ranks below every integer type.
func intWidthRank(t *Type) int {
	if t == nil || !t.IsInteger() {
		return -1
	}
	bits := t.Size * 8
	if t.IsSigned() {
		return bits
	}
	return bits + 1
}

// bareIntLitMag returns the exact magnitude and sign of a bare unsuffixed
// integer literal operand - a literal, or such a literal written under a unary
// minus - or ok=false for any other expression.
func bareIntLitMag(e ast.Expr) (litMag, bool) {
	switch v := e.(type) {
	case *ast.IntLit:
		if intSuffix(v.Raw) != "" {
			return litMag{}, false
		}
		return litMag{M: v.Mag()}, true
	case *ast.UnaryExpr:
		lit, ok := v.X.(*ast.IntLit)
		if v.Op != "-" || !ok || intSuffix(lit.Raw) != "" {
			return litMag{}, false
		}
		return litMag{M: lit.Mag(), Neg: true}, true
	}
	return litMag{}, false
}

// isBareIntLitOperand reports whether e is an unsuffixed integer literal, or
// such a literal written under a unary minus. These are the operand shapes
// whose type the position's declared type can supply on its own: checkExpr's
// IntLit case and checkUnary both honour an integer annotation, and both leave
// a value that does not fit at its default.
//
// A *suffixed* literal is deliberately not included: `1 + 2u8` writes the
// second operand's type explicitly, so that operand is the sibling a bare
// literal may take its type from, never the other way round.
func isBareIntLitOperand(e ast.Expr) bool {
	_, ok := bareIntLitMag(e)
	return ok
}

// checkBinary lowers a binary expression. `expected` is the type the position
// declares (nil for "none"). A constant integer expression whose every leaf is
// an unsuffixed literal the annotation can represent is lowered *at* the
// annotation, so `let u: u8 = 1 + 2` takes u8 exactly as the bare literal
// `let u: u8 = 42` does; a folded value the annotation cannot represent is
// reported rather than truncated by the backend (`let u: u8 = 200 + 100` used
// to be rejected with a misleading "cannot assign i32 to u8", and would
// otherwise have stored 44). A *mixed* expression - one bare literal beside a
// value that already has the declared type - is handled by checkBinaryOperands,
// so `1 + x` and `x + 1` agree. Every other expression keeps its ordinary
// operand typing and diagnostics. See checker_constint.go and
// checkBinaryOperands.
// expectConstIntOperand lowers one operand of a constant integer expression
// that the annotation types as a whole (see checkBinary and
// annotatedConstIntValue).
//
// Every leaf of such an expression is a bare literal or a literal under a unary
// minus - constIntExprValue refuses anything else - so offering the declared
// type to the operand is enough; the operand's own rule decides whether to take
// it. `modular` is modularNegationSafe for the enclosing expression and is set
// around exactly this operand, so checkUnary may type a negated leaf the
// annotation cannot represent at it (the operand is then the value taken modulo
// the type's width, see checker.go's modularNegLit and modularNegationSafe). It
// is restored on the way out, so a negated literal anywhere else keeps its own
// typing and the precise "integer literal -1 does not fit in u8" diagnostic.
//
// `intermediates` is true when the enclosing folded expression is congruent
// modulo the target's width (`!hasNonModularOperator`), so this operand's own
// folded value is an unobservable intermediate of a computation that agrees
// with the annotation's folded value (see checker.go's constIntIntermediates).
func (c *checker) expectConstIntOperand(e ast.Expr, expected *Type, modular, intermediates bool) Expr {
	oldLit, oldInt, oldDepth, oldLarge := c.modularNegLit, c.constIntIntermediates, c.constIntOperandDepth, c.modularNegOutOfRange
	c.modularNegLit = modular
	c.constIntIntermediates = intermediates
	c.constIntOperandDepth = oldDepth + 1
	x := c.expectExpr(e, expected)
	c.modularNegLit = oldLit
	c.constIntIntermediates = oldInt
	c.constIntOperandDepth = oldDepth
	c.modularNegOutOfRange = oldLarge
	return x
}

func (c *checker) checkBinary(v *ast.BinaryExpr, expected *Type) Expr {
	var l, r Expr
	// folded records that the annotation typed the whole expression, so every
	// leaf is already known to be representable by it (or is an allowed modular
	// negation, see modularNegationSafe) and the folded value has been
	// range-checked below. The per-literal sibling check is therefore redundant
	// *and* would contradict the modular rule: the operand `-2` of
	// `let f: u8 = -2 + 3` is deliberately the u8 254, which intLitMagOf still
	// reports as the negative literal -2.
	//
	// The range check applies to the value of the annotated position itself,
	// never to an intermediate of a nested operand: `let f: u32 = -1 - 1 + 4`
	// folds to 2 and is accepted, where checking the nested `-1 - 1` reported
	// its -2. That is only sound while every operator of the expression is
	// congruent modulo the target's width (+, -, *, <<, the bitwise operators),
	// because then the computed value agrees with the folded one; the moment
	// the expression contains /, % or >> the intermediate *is* observable
	// (`(200 + 100) / 3` computes 44 / 3 = 14 in a u8, not the folded 100), so
	// there the nested value keeps its own range check. See
	// checker.go's constIntOperandDepth/constIntIntermediates.
	folded := false
	if val, ok := annotatedConstIntValue(v, expected); ok {
		if c.constIntOperandDepth == 0 || !c.constIntIntermediates {
			if !bigIntFitsType(val, expected) {
				c.bag.Error(diagnostics.EType024, v.S, "integer expression evaluates to %s, which does not fit in %s", val.String(), expected)
			}
		}
		modularNeg := modularNegationSafe(v, expected)
		// An expression containing a modular-negated leaf whose magnitude exceeds
		// the target's bit pattern has to reduce every leaf modulo the target's
		// width, so that leaf is carried at the annotation even though its own
		// magnitude does not fit.
		large := modularNeg && hasOutOfRangeModularNegLeaf(v, expected)
		oldLarge := c.modularNegOutOfRange
		c.modularNegOutOfRange = large
		// An operand inherits the enclosing expression's "intermediates are
		// unobservable" property; only the annotated position itself computes
		// it, so one /, % or >> anywhere in the expression keeps every nested
		// value checked.
		intermediates := !hasNonModularOperator(v)
		if c.constIntOperandDepth > 0 {
			intermediates = c.constIntIntermediates
		}
		l = c.expectConstIntOperand(v.L, expected, modularNeg, intermediates)
		r = c.expectConstIntOperand(v.R, expected, modularNeg, intermediates)
		c.modularNegOutOfRange = oldLarge
		folded = true
	} else {
		l, r = c.checkBinaryOperands(v, expected)
	}
	lt := l.Type()
	rt := r.Type()
	// A rejected float suffix (`1.5f16`) leaves the literal typed f64, so
	// comparing it with the f16 it was written beside would report
	// "cannot compare f16 with f64" on top of E-TYPE-043 - the cause, one
	// token to the left. Let the literal take its sibling's float type
	// instead, so the comparison is checked (and emitted) in the type the
	// reader meant. See badFloatSuffixAdopts.
	c.badFloatSuffixAdopts(l, rt)
	c.badFloatSuffixAdopts(r, l.Type())
	lt = l.Type()
	rt = r.Type()
	// A string operand takes the string rules, never the numeric ones below.
	if isStringType(lt) || isStringType(rt) {
		return c.checkStringBinary(v, l, r, lt, rt)
	}
	// An integer literal operand has to be representable by the type the two
	// operands are actually computed in. Without a check here,
	// `let a: i32 = 5; a + 9000000000` silently wrapped the literal modulo
	// 2^32 (it printed 410065413).
	//
	// The type is `operandType(lt, rt)` - the type the operands promote to -
	// and *not* the raw sibling type. When the operands share a lossless
	// common type the wider one wins and the other operand is converted to it
	// at the store (goal #29's promotion), so a literal that fits that common
	// type is not truncated and must not be rejected: `let small: i32 = 5;
	// println(small < i64::MAX)` promotes to i64 and compares correctly, yet
	// the old sibling-type check named `small`'s i32 and rejected the
	// comparison with a range message about a value nothing truncates.
	//
	// Only when there is *no* common type does the raw sibling type still
	// decide: the arithmetic below then falls back to the left operand's type
	// and converts the right operand into it, so a literal the sibling cannot
	// hold would be truncated. That is the i32/u64 pair, a same-size
	// mixed-signedness pair (i32/u32), and the narrower-than-i32 siblings
	// (u8/i32 has no lossless join either), so `let x: u8 = 3;
	// println(x + 300)` is still the precise `integer literal 300 does not fit
	// in u8`. Keep that diagnostic there, in both operand orders.
	switch v.Op {
	case "+", "-", "*", "/", "%", "&", "|", "^", "<<", ">>",
		"==", "!=", "<", ">", "<=", ">=":
		if !folded {
			if pt := operandType(lt, rt); pt != nil {
				c.checkIntLitFits(l, pt)
				c.checkIntLitFits(r, pt)
			} else {
				c.checkIntLitFits(l, rt)
				c.checkIntLitFits(r, lt)
			}
		}
	}
	// Raw-pointer arithmetic: `p + n` and `p - n` step by whole elements of
	// `*T`, which is how a runtime written in Kova walks a buffer it owns.
	// The emitter lowers both to a GEP, so the index is scaled by the
	// pointee's size rather than by bytes. Only a pointer on the left with an
	// integer on the right is an address calculation; `n + p` and `p + q`
	// have no meaning here and fall through to the ordinary rules, which
	// report them.
	if (v.Op == "+" || v.Op == "-") && lt != nil && lt.Kind == TypePtr &&
		rt != nil && rt.IsInteger() {
		return &BinaryExpr{SpanV: v.S, Op: v.Op, L: l, R: r, Ty: lt, OperandTy: lt}
	}
	switch v.Op {
	case "==", "!=", "<", ">", "<=", ">=":
		if !c.comparable(lt, rt) {
			c.bag.Error(diagnostics.EType012, v.S, "cannot compare %s with %s", lt, rt)
		}
		// The comparison itself is boolean, but its operands still have to be
		// computed in a common type: `small: i32 < big: i64` used to truncate
		// the i64 side to i32 and silently compare the wrong values.
		return &BinaryExpr{SpanV: v.S, Op: v.Op, L: l, R: r, Ty: c.prog.Types.Bool, OperandTy: operandType(lt, rt)}
	case "&&", "||":
		return &BinaryExpr{SpanV: v.S, Op: v.Op, L: l, R: r, Ty: c.prog.Types.Bool}
	case "+", "-", "*", "/", "%", "&", "|", "^", "<<", ">>":
		ty := operandType(lt, rt)
		if ty == nil {
			// No lossless common type. Two integer-like operands still have an
			// obvious (and long-standing) meaning: compute in the left
			// operand's type, converting the right one - which is what the
			// emitter did before promotions existed, and what the standard
			// library relies on for `n: usize - 1` and `len - i`. Keep it
			// instead of breaking those programs.
			//
			// Anything else - an integer with a float, or a numeric operand
			// with a non-numeric one - is reported: there is no conversion the
			// user could have meant, and typing the expression as its left
			// operand only moved the failure into the backend (an LLVM
			// verification error such as "'%tmp.4' defined with type 'i32' but
			// expected 'i64'", or "use of undefined value").
			if bothIntegerLike(lt, rt) {
				ty = lt
			} else {
				c.reportNoCommonOperandType(v.S, v.Op, lt, rt)
				ty = lt
			}
		}
		return &BinaryExpr{SpanV: v.S, Op: v.Op, L: l, R: r, Ty: ty, OperandTy: ty}
	}
	c.bag.Error(diagnostics.EType036, v.S, "unknown binary op %s", v.Op)
	return &BinaryExpr{SpanV: v.S, Op: v.Op, L: l, R: r, Ty: lt}
}

func (c *checker) comparable(a, b *Type) bool {
	if a == nil || b == nil {
		return true
	}
	if a == b {
		return true
	}
	if a.IsInteger() && b.IsInteger() {
		return true
	}
	// Allow comparison between char and integer types (char is i32 at LLVM level)
	if a.Kind == TypeChar && b.IsInteger() {
		return true
	}
	if b.Kind == TypeChar && a.IsInteger() {
		return true
	}
	if a.Kind == TypeChar && b.Kind == TypeChar {
		return true
	}
	if a.IsBool() && b.IsBool() {
		return true
	}
	if a.IsString() && b.IsString() {
		return true
	}
	return false
}

// checkUnary lowers a unary expression. `expected` is the type the position
// declares (nil for "none"): a negated integer literal that the declared type
// can represent takes that type, exactly like the unnegated literal does in the
// IntLit case of checkExpr. Without it `let x: i8 = 5` would work while
// `let x: i8 = -5` stayed a "cannot assign i32 to i8" error, and the annotation
// would be honoured only for the positive half of the literal domain.
func (c *checker) checkUnary(v *ast.UnaryExpr, expected *Type) Expr {
	if v.Op == "-" && expected != nil && expected.IsInteger() {
		if lit, ok := v.X.(*ast.IntLit); ok {
			// The magnitude comes from the literal itself, not from a negated
			// int64: `let x: i64 = -9223372036854775808` is i64::MIN, whose
			// magnitude (2^63) does not fit in i64 even though the negated value
			// does. Testing the negated magnitude is what lets the annotation be
			// honoured for the whole literal domain instead of only for the half
			// an int64 can hold.
			m := litMag{M: lit.Mag(), Neg: true}
			// The second disjunct is the modular rule of the constant-folding
			// path: as a leaf of a constant integer expression the annotation
			// already folded and range-checked, a negated literal it cannot
			// represent still takes it, because the expression is computed
			// modulo the type's width (see modularNegationSafe). -2 as a u8 is
			// 254, and `-2 + 3` is then 1, which is the folded value.
			if m.fitsIn(expected) || (c.modularNegLit && !expected.IsSigned()) {
				// The negated literal is a value of the declared type, so the
				// inner literal is typed at the annotation directly (typing it at
				// its own rule would type 9223372036854775808 as u64 and then
				// reject the negated assignment).
				inner := &IntLit{SpanV: lit.S, Val: lit.Value, UVal: lit.UVal, Big: lit.Big, Ty: expected, Raw: lit.Raw}
				return &UnaryExpr{SpanV: v.S, Op: "-", X: inner, Ty: expected}
			}
		}
	}
	x := c.checkExpr(v.X)
	switch v.Op {
	case "-":
		return &UnaryExpr{SpanV: v.S, Op: "-", X: x, Ty: x.Type()}
	case "!":
		if x.Type() != nil && x.Type().IsBool() {
			return &UnaryExpr{SpanV: v.S, Op: "!", X: x, Ty: c.prog.Types.Bool}
		}
		// Bitwise not for integers
		return &UnaryExpr{SpanV: v.S, Op: "!", X: x, Ty: x.Type()}
	}
	return &UnaryExpr{SpanV: v.S, Op: v.Op, X: x, Ty: x.Type()}
}

// closureCounter generates unique names for closure functions.
var closureCounter int

// checkClosure type-checks a closure expression and lowers it to a HIR
// checkClosureReturnValue checks the value of a `return` that appears inside a
// closure body against the closure's own return type, and records it when the
// closure has no `-> T` annotation yet.
//
// A closure is a callable of its own, so its `return` must not be checked
// against the enclosing function's return type: doing so rejected
// `fn main() { let f = |n: i32| -> i32 { return n } }` with
// "cannot return i32 from a function declared to return ()" and accepted the
// same closure inside `fn main() -> i32` only because the enclosing type
// happened to be i32. An annotated closure gets exactly the treatment a
// function's `return` gets - the value is checked at the declared type, the
// coercions the annotation promises are inserted, and a value the annotation
// cannot accept is reported by checkDeclaredReturn with `what` = "closure".
//
// An unannotated closure has no declared type while its body is being lowered,
// so the value is checked without an expectation and its type is recorded in
// cr.seen; checkClosureWithExpected infers the closure's return type from those
// values once the body is complete (`|x: i32| { return x }` is i32, not unit).
func (c *checker) checkClosureReturnValue(cr *closureReturnCtx, v *ast.ReturnStmt) Expr {
	if cr.ret == nil {
		val := c.checkExpr(v.Value)
		cr.seen = append(cr.seen, val)
		return val
	}
	val := c.expectExpr(v.Value, cr.ret)
	val = c.tryCoerce(val, cr.ret)
	c.checkDeclaredReturn(val, cr.ret, v.S, "closure")
	return val
}

// ClosureExpr. The closure is represented as a generated function with
// a unique name.
//
// Capturing closures: when the closure body references variables from
// enclosing scopes, those variables become captures. The closure's
// generated function takes an environment pointer as its first
// parameter. The environment is a compiler-generated struct with one
// field per captured variable. The closure value is a fat pointer:
// { fn_ptr, env_ptr }.
//
// Non-capturing closures: no environment is allocated. The closure
// value is just a function pointer.
//
// Capture mode inference (v1 simplified):
//   - If `move` keyword is used, all captures are by-value (move).
//   - Otherwise, all captures are by-reference (&T).
//   - Mutable capture is not yet distinguished from shared capture.
func (c *checker) checkClosure(v *ast.ClosureExpr) Expr {
	return c.checkClosureWithExpected(v, nil)
}

// checkClosureWithExpected type-checks a closure expression with optional
// expected parameter types. When expectedParamTypes is non-nil and has
// the same length as the closure's parameter list, parameters declared
// without an explicit type (p.Type == nil) inherit their type from the
// corresponding expected entry. This enables contextual closure-parameter
// inference: `vec.map(|x| x * 2)` infers `x: i32` from `Vec<i32>.map`'s
// signature `fn(T) -> U`.
func (c *checker) checkClosureWithExpected(v *ast.ClosureExpr, expectedParamTypes []*Type) Expr {
	// Create a new scope for the closure body.
	oldScope := c.scope
	c.scope = NewScope(oldScope)
	c.scope.Func = oldScope.Func // preserve function context
	// Add closure parameters to the scope.
	var params []*LocalVar
	for i, p := range v.Params {
		pt := c.prog.Types.Unit
		if p.Type != nil {
			pt = c.resolveType(p.Type)
		} else if expectedParamTypes != nil && i < len(expectedParamTypes) && expectedParamTypes[i] != nil {
			// Contextual inference: borrow the type from the expected
			// callable signature. This is bidirectional type-checking:
			// the closure's parameter type is constrained by the
			// surrounding call's expected argument type.
			pt = expectedParamTypes[i]
		}
		lv := &LocalVar{Name: p.Name, Type: pt, Index: c.scope.NewSlot(), Span: p.Span}
		params = append(params, lv)
		c.scope.Define(p.Name, &Symbol{Kind: SymLocal, Name: p.Name, Typ: pt, Var: lv, Span: p.Span})
	}
	// Resolve the declared return type *before* checking the body: an
	// annotated closure constrains its body exactly like a function's
	// declaration constrains the function body - the trailing expression is
	// checked at that type, and tryCoerce/checkDeclaredReturn report a literal
	// that does not fit and a structurally incompatible value, while inserting
	// the coercions the annotation promises. The annotation used to be ignored
	// altogether: `|| -> i32 { 9000000000 }` printed 410065408, `|| -> u8 { 300 }`
	// printed 44, and `|| -> String { "x" }` type-checked and then died in llc on
	// the '{ ptr, i64 }' vs '{ ptr, i64, i64 }' store.
	var retType *Type
	if v.Ret != nil {
		retType = c.resolveType(v.Ret)
	}
	// Install the closure's return-type context around the body check, so a
	// `return` inside the body returns from *this* closure: it is checked
	// against `-> T` when the closure is annotated, and it contributes the
	// type the closure returns when it is not (see checkClosureReturnValue).
	// The previous context is restored on the way out, so a closure nested in
	// another closure's body describes itself and not its enclosing closure.
	ctx := &closureReturnCtx{ret: retType}
	oldClosureRet := c.closureReturn
	c.closureReturn = ctx
	// A closure body is a callable of its own, so it also decides whether
	// `await` may appear in it: an `async` closure can suspend, a plain one
	// cannot, whatever the enclosing function is. Without this the two cases
	// were indistinguishable - `async fn f() { let g = || await
	// make_future(1) }` type-checked - because the flag simply stayed set for
	// the whole body of the enclosing async fn.
	oldAsyncCtx := c.asyncCtx
	c.asyncCtx = v.IsAsync
	// Check the body.
	var bodyExpr Expr
	if retType != nil {
		bodyExpr = c.expectExpr(v.Body, retType)
	} else {
		bodyExpr = c.checkExpr(v.Body)
	}
	c.closureReturn = oldClosureRet
	c.asyncCtx = oldAsyncCtx
	if retType != nil {
		c.checkIntLitFits(literalCheckTarget(bodyExpr), retType)
		bodyExpr = c.tryCoerce(bodyExpr, retType)
		c.checkDeclaredReturn(bodyExpr, retType, v.Body.Span(), "closure")
	} else {
		retType = bodyExpr.Type()
		if retType == nil {
			retType = c.prog.Types.Unit
		}
		// A block-bodied closure whose value comes from `return` statements
		// rather than a trailing expression (`|x: i32| { return x }`, or an
		// `if`/`else` whose branches both return) has a unit-typed block, so
		// the block's own type says nothing about what the closure returns.
		// The returned expressions are what fixes it. Without this the closure
		// was typed `void (i32)*`, codegen emitted `ret void`, and the call
		// yielded garbage instead of the returned value.
		if retType.Kind == TypeUnit && len(ctx.seen) > 0 {
			if rt := ctx.seen[0].Type(); rt != nil {
				retType = rt
			}
		}
		// Every returned value has to agree with the type the closure now has.
		// checkDeclaredReturn keeps the same rules the annotated case uses (an
		// integer width/signedness difference is left to the backend, a
		// structurally incompatible value is reported), so the diagnostic is
		// the same whether the closure's return type was written or inferred.
		for _, rv := range ctx.seen {
			c.checkDeclaredReturn(rv, retType, rv.Span(), "closure")
		}
	}
	// Restore scope.
	c.scope = oldScope
	// ---- Capture analysis ----
	// Walk the checked body to find VarExpr nodes whose Var was
	// defined in the enclosing scope (not in the closure's own scope).
	// The closure's own scope includes its parameters AND any local
	// variables defined inside the body via `let` statements.
	closureScopeVars := make(map[*LocalVar]bool)
	for _, p := range params {
		closureScopeVars[p] = true
	}
	// Also collect LocalVars defined inside the closure body.
	collectLocalVars(bodyExpr, func(lv *LocalVar) {
		closureScopeVars[lv] = true
	})
	var captures []Capture
	seenCaptures := make(map[*LocalVar]bool)
	collectCaptures(bodyExpr, closureScopeVars, func(lv *LocalVar) {
		if !seenCaptures[lv] {
			seenCaptures[lv] = true
			mode := CaptureByRef
			if v.IsMove {
				mode = CaptureByValue
			} else {
				// A by-reference capture stores the local's address, so the
				// local has to outlive the frame. The emitter moves it onto the
				// managed heap when the closure is created; nothing here has to
				// reject anything.
				lv.NeedsHeapSlot = true
			}
			captures = append(captures, Capture{
				Var:      lv,
				Mode:     mode,
				EnvIndex: len(captures),
			})
		}
	})
	// Build the environment type if there are captures.
	var envType *Type
	hasEnv := len(captures) > 0
	if hasEnv {
		var envFields []Field
		for _, cap := range captures {
			fieldType := cap.Var.Type
			if cap.Mode == CaptureByRef {
				fieldType = &Type{Kind: TypeRef, Elem: cap.Var.Type, Size: 8, Align: 8}
			}
			envFields = append(envFields, Field{
				Name:  cap.Var.Name,
				Type:  fieldType,
				Index: cap.EnvIndex,
			})
		}
		envType = &Type{
			Kind:   TypeStruct,
			Fields: envFields,
			Name:   "ClosureEnv",
			Size:   0, // computed below
			Align:  1,
		}
		// Compute size & align
		size, align := 0, 1
		for _, f := range envFields {
			if f.Type != nil {
				size = roundUp(size, f.Type.Align) + f.Type.Size
				if f.Type.Align > align {
					align = f.Type.Align
				}
			}
		}
		envType.Size = roundUp(size, align)
		envType.Align = align
	}
	// Build the function type.
	var paramTypes []*Type
	for _, p := range params {
		paramTypes = append(paramTypes, p.Type)
	}
	// Determine the closure's value type:
	// - Non-capturing closures: TypeFn (function pointer) — efficient, no env.
	// - Capturing closures: TypeClosure (fat pointer { fn_ptr, env_ptr }).
	//
	// For async closures:
	//   - If the body has real awaits: the closure's external return type
	//     becomes Future<T> (the closure, when called, returns a Future
	//     that the caller can `await`). This mirrors the async-fn lowering
	//     for top-level functions.
	//   - If the body has no real awaits: sync-downgrade — the closure
	//     behaves as a regular sync closure returning T directly.
	closureHasAwaits := false
	closureRetType := retType
	closureInternalRet := retType
	if v.IsAsync {
		closureHasAwaits = blockExprHasRealAwait(bodyExpr)
		if closureHasAwaits {
			closureRetType = c.prog.Types.makeFuture(retType)
			// InternalRet stays as `retType` (T, not Future<T>).
		}
	}
	var fnType *Type
	if hasEnv {
		fnType = &Type{Kind: TypeClosure, Params: paramTypes, Ret: closureRetType, Size: 16, Align: 8}
	} else {
		fnType = &Type{Kind: TypeFn, Params: paramTypes, Ret: closureRetType, Size: 8, Align: 8}
	}
	// Generate a unique function name for this closure.
	closureCounter++
	fnName := fmt.Sprintf("__kova_closure_%d", closureCounter)
	// Create a HIR Function for the closure and add it to the program.
	clFn := &Function{
		Name:        fnName,
		Path:        fnName,
		Params:      params,
		RetType:     closureRetType,
		InternalRet: closureInternalRet,
		IsAsync:     v.IsAsync,
		HasAwaits:   closureHasAwaits,
		LLVMName:    "kova_" + fnName,
		Span:        v.S,
	}
	// Build the body as a Block with the checked body expression.
	clFn.Body = &Block{Stmts: nil, Expr: bodyExpr, Type: retType, Span: v.S}
	c.prog.Symbols.Functions[fnName] = clFn
	if c.cur != nil {
		c.cur.Functions = append(c.cur.Functions, clFn)
	}
	return &ClosureExpr{
		SpanV:    v.S,
		Params:   params,
		RetType:  retType,
		Body:     bodyExpr,
		Ty:       fnType,
		FnName:   fnName,
		IsMove:   v.IsMove,
		IsAsync:  v.IsAsync,
		Captures: captures,
		EnvType:  envType,
		HasEnv:   hasEnv,
	}
}

// collectCaptures walks a HIR expression tree and calls `found` for
// each VarExpr whose Var is NOT in the closureLocalVars set (i.e.
// it was defined in an enclosing scope and is thus a captured variable).
func collectCaptures(e Expr, closureLocalVars map[*LocalVar]bool, found func(*LocalVar)) {
	if e == nil {
		return
	}
	switch v := e.(type) {
	case *VarExpr:
		if v.Var != nil && !closureLocalVars[v.Var] {
			found(v.Var)
		}
	case *BinaryExpr:
		collectCaptures(v.L, closureLocalVars, found)
		collectCaptures(v.R, closureLocalVars, found)
	case *UnaryExpr:
		collectCaptures(v.X, closureLocalVars, found)
	case *CallExpr:
		collectCaptures(v.CalleeExpr, closureLocalVars, found)
		for _, a := range v.Args {
			collectCaptures(a, closureLocalVars, found)
		}
	case *MethodCallExpr:
		collectCaptures(v.Recv, closureLocalVars, found)
		for _, a := range v.Args {
			collectCaptures(a, closureLocalVars, found)
		}
	case *FieldExpr:
		collectCaptures(v.Recv, closureLocalVars, found)
	case *IndexExpr:
		collectCaptures(v.Recv, closureLocalVars, found)
		collectCaptures(v.Idx, closureLocalVars, found)
	case *SliceExpr:
		collectCaptures(v.Recv, closureLocalVars, found)
		if v.Lo != nil {
			collectCaptures(v.Lo, closureLocalVars, found)
		}
		if v.Hi != nil {
			collectCaptures(v.Hi, closureLocalVars, found)
		}
		if v.Step != nil {
			collectCaptures(v.Step, closureLocalVars, found)
		}
	case *IfExpr:
		collectCaptures(v.Cond, closureLocalVars, found)
		if v.Then != nil {
			collectCapturesBlock(v.Then, closureLocalVars, found)
		}
		if v.Else != nil {
			collectCapturesBlock(v.Else, closureLocalVars, found)
		}
	case *BlockExpr:
		collectCapturesBlock(v.Block, closureLocalVars, found)
	case *ForExpr:
		// A `for` value's body is evaluated inside the enclosing function, so a
		// name it reads from the surrounding frame is still a capture.
		if v.Loop != nil {
			if v.Loop.Range != nil {
				collectCaptures(v.Loop.Range.Lo, closureLocalVars, found)
				collectCaptures(v.Loop.Range.Hi, closureLocalVars, found)
				collectCaptures(v.Loop.Range.Step, closureLocalVars, found)
			} else {
				collectCaptures(v.Loop.Iter, closureLocalVars, found)
			}
			collectCapturesBlock(v.Loop.Body, closureLocalVars, found)
		}
	case *InterpExpr:
		for _, p := range v.Parts {
			if p.IsExpr {
				collectCaptures(p.Expr, closureLocalVars, found)
			}
		}
	case *BuiltinExpr:
		for _, a := range v.Args {
			collectCaptures(a, closureLocalVars, found)
		}
	case *TupleLit:
		for _, el := range v.Elems {
			collectCaptures(el, closureLocalVars, found)
		}
	case *ArrayLit:
		for _, el := range v.Elems {
			collectCaptures(el, closureLocalVars, found)
		}
	case *ClosureExpr:
		// Nested closures: their own captures are handled separately.
		// We don't recurse into nested closure bodies for capture
		// propagation in v1 — nested closures must capture independently.
	}
}

func collectCapturesBlock(b *Block, closureLocalVars map[*LocalVar]bool, found func(*LocalVar)) {
	if b == nil {
		return
	}
	for _, s := range b.Stmts {
		collectCapturesStmt(s, closureLocalVars, found)
	}
	if b.Expr != nil {
		collectCaptures(b.Expr, closureLocalVars, found)
	}
}

func collectCapturesStmt(s Stmt, closureLocalVars map[*LocalVar]bool, found func(*LocalVar)) {
	if s == nil {
		return
	}
	switch v := s.(type) {
	case *LetStmt:
		if v.Init != nil {
			collectCaptures(v.Init, closureLocalVars, found)
		}
	case *ExprStmt:
		collectCaptures(v.X, closureLocalVars, found)
	case *ReturnStmt:
		if v.Value != nil {
			collectCaptures(v.Value, closureLocalVars, found)
		}
	case *AssignStmt:
		collectCaptures(v.Target, closureLocalVars, found)
		collectCaptures(v.Value, closureLocalVars, found)
	case *IfStmt:
		collectCaptures(v.Cond, closureLocalVars, found)
		collectCapturesBlock(v.Then, closureLocalVars, found)
		if v.Else != nil {
			collectCapturesBlock(v.Else, closureLocalVars, found)
		}
	case *WhileStmt:
		collectCaptures(v.Cond, closureLocalVars, found)
		collectCapturesBlock(v.Body, closureLocalVars, found)
	case *ForStmt:
		if v.Range != nil {
			collectCaptures(v.Range.Lo, closureLocalVars, found)
			collectCaptures(v.Range.Hi, closureLocalVars, found)
		} else {
			collectCaptures(v.Iter, closureLocalVars, found)
		}
		collectCapturesBlock(v.Body, closureLocalVars, found)
	}
}

// collectLocalVars walks a HIR expression tree and calls `found` for
// each LocalVar that is defined in a LetStmt inside the expression.
// This is used to identify closure-local variables that should NOT be
// treated as captures.
func collectLocalVars(e Expr, found func(*LocalVar)) {
	if e == nil {
		return
	}
	switch v := e.(type) {
	case *BlockExpr:
		collectLocalVarsBlock(v.Block, found)
	case *IfExpr:
		if v.Then != nil {
			collectLocalVarsBlock(v.Then, found)
		}
		if v.Else != nil {
			collectLocalVarsBlock(v.Else, found)
		}
	}
}

func collectLocalVarsBlock(b *Block, found func(*LocalVar)) {
	if b == nil {
		return
	}
	for _, s := range b.Stmts {
		if ls, ok := s.(*LetStmt); ok && ls.Var != nil {
			found(ls.Var)
		}
		// Recurse into nested blocks/ifs.
		switch v := s.(type) {
		case *IfStmt:
			collectLocalVarsBlock(v.Then, found)
			if v.Else != nil {
				collectLocalVarsBlock(v.Else, found)
			}
		case *WhileStmt:
			collectLocalVarsBlock(v.Body, found)
		case *ForStmt:
			collectLocalVarsBlock(v.Body, found)
		}
	}
	if b.Expr != nil {
		collectLocalVars(b.Expr, found)
	}
}
