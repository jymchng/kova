package llvm

import (
	"fmt"

	"github.com/kova/kova-compiler/pkg/diagnostics"
	"github.com/kova/kova-compiler/pkg/sema"
)

// lowerMatchStmt lowers a match statement with real runtime discriminant
// checking. For built-in Result/Option, the discriminant is the is_ok /
// is_some byte (field 0). For user-defined enums, the discriminant is
// the first field (an i32). For literal patterns, we compare the
// scrutinee value to the literal.
//
// The lowering strategy:
//  1. Evaluate the scrutinee once.
//  2. For each arm, test the pattern against the scrutinee value.
//  3. If the test passes, bind pattern variables and execute the arm body.
//     For a guarded arm, evaluate the guard first: a false guard skips the
//     body and continues with the following arm.
//  4. If no arm matches, an exhaustive match continues at the end label
//     (dead code, because no value can reach it); a non-exhaustive match
//     traps instead of continuing with an arbitrary value.
func (e *Emitter) lowerMatchStmt(v *sema.MatchStmt) {
	scrutVal := e.lowerExpr(v.Scrutinee)
	scrutTy := v.Scrutinee.Type()

	endLabel := fmt.Sprintf("match_end%d", e.freshId)
	e.freshId++

	armLabels := make([]string, len(v.Arms))
	for i := range v.Arms {
		armLabels[i] = fmt.Sprintf("match_arm%d_%d", e.freshId, i)
	}
	// nextLabel is the "else" fallthrough after this arm's test fails.
	for i, arm := range v.Arms {
		nextLabel := fmt.Sprintf("match_next%d_%d", e.freshId, i)
		e.emitPatternTest(arm.Pattern, scrutVal, scrutTy, armLabels[i], nextLabel, i)
		// Arm body.
		e.newBB(armLabels[i])
		// Bind pattern variables.
		e.bindPatternVars(arm.Pattern, scrutVal, scrutTy)
		// A guard makes the arm refutable, exactly as in the expression
		// form: evaluate it after the bindings exist (a guard may read the
		// values the pattern bound) and, when it is false, skip the body and
		// continue with the following arm.
		e.emitArmGuard(arm.Guard, armLabels[i], nextLabel)
		e.lowerBlock(arm.Body)
		if !e.cur.curBB.terminated {
			e.emitf("br label %%%s", endLabel)
		}
		// nextLabel: fall through to the next arm's test (or to end).
		e.newBB(nextLabel)
	}
	// After all arms: control reaches here only when no arm matched. An
	// exhaustive match makes this path dead code; a non-exhaustive match
	// (for example `match n { 0 => .., 1 => .. }` called with 7) must fail
	// loudly rather than quietly continue.
	if v.Exhaustive {
		e.emitf("br label %%%s", endLabel)
	} else {
		e.emitUnmatchedMatchTrap(v.SpanV)
	}
	e.newBB(endLabel)
}

// lowerMatchExpr lowers a match expression (returns a value). Like
// lowerMatchStmt but with a phi at the end to select the matched arm's
// value.
func (e *Emitter) lowerMatchExpr(v *sema.MatchExpr) string {
	scrutVal := e.lowerExpr(v.Scrutinee)
	scrutTy := v.Scrutinee.Type()

	endLabel := fmt.Sprintf("mexpr_end%d", e.freshId)
	e.freshId++

	armLabels := make([]string, len(v.Arms))
	for i := range v.Arms {
		armLabels[i] = fmt.Sprintf("mexpr_arm%d_%d", e.freshId, i)
	}

	// Track each arm's result value and its block label for the phi.
	// armReachesEnd[i] is false for an arm whose body diverges; such an arm
	// is not a predecessor of the end block.
	armVals := make([]string, len(v.Arms))
	armBlocks := make([]string, len(v.Arms))
	armReachesEnd := make([]bool, len(v.Arms))

	for i, arm := range v.Arms {
		nextLabel := fmt.Sprintf("mexpr_next%d_%d", e.freshId, i)
		e.emitPatternTest(arm.Pattern, scrutVal, scrutTy, armLabels[i], nextLabel, i)
		// Arm body: evaluate the arm's expression.
		e.newBB(armLabels[i])
		e.bindPatternVars(arm.Pattern, scrutVal, scrutTy)
		// A guard makes the arm refutable: it is evaluated here, after the
		// pattern's variables are bound (a guard may reference them), and a
		// false guard skips the body and falls through to the next arm.
		e.emitArmGuard(arm.Guard, armLabels[i], nextLabel)
		// The arm body is a Block — lower it and get the result.
		armVals[i] = e.lowerBlock(arm.Body)
		// Coerce the arm's value to the match's result type. The checker
		// unifies the arms (checkMatchArms), but a conversion such as an
		// integer-width widening carries no CoerceExpr, so apply it here: the
		// phi below is typed by the match and every incoming value must match
		// it exactly.
		if armVals[i] != "" {
			armValTy := arm.Body.Type
			if arm.Body.Expr != nil {
				armValTy = arm.Body.Expr.Type()
			}
			armVals[i] = e.coerce(armVals[i], armValTy, v.Ty)
		}
		if armVals[i] == "" {
			armVals[i] = "undef"
		}
		// Record the current block label for the phi (this is the block
		// that branches to endLabel). An arm whose body already terminated
		// (it returned, panicked, or broke out) has no path to the end of the
		// match and must therefore contribute no phi entry: a phi needs
		// exactly one entry per predecessor of its block.
		if !e.cur.curBB.terminated {
			armBlocks[i] = e.cur.curBB.label
			armReachesEnd[i] = true
			e.emitf("br label %%%s", endLabel)
		}
		// nextLabel: fall through.
		e.newBB(nextLabel)
	}
	// After all arms: the fall-through means no arm matched. For an
	// exhaustive match this is dead code, so `unreachable` is safe. For a
	// non-exhaustive match it is a real runtime failure, and `unreachable`
	// is undefined behaviour: the backend filled the result phi from an
	// uninitialized register (observed values such as 31469), so trap
	// instead.
	if v.Exhaustive {
		e.emitf("unreachable")
		e.cur.curBB.terminated = true
	} else {
		e.emitUnmatchedMatchTrap(v.SpanV)
	}
	e.newBB(endLabel)

	// Build phi for the result value.
	retTy := e.llvmType(v.Ty)
	if v.Ty != nil && v.Ty.Kind == sema.TypeNever {
		// Every arm diverges (they all return/panic), so control never
		// reaches the end of the match and there is no value to select.
		e.emitf("unreachable")
		e.cur.curBB.terminated = true
		return ""
	}
	if retTy == "{}" || retTy == "void" {
		// Unit result: the value is not observed.
		return ""
	}
	phiReg := e.fresh("mexpr.phi")
	parts := ""
	n := 0
	for i := range v.Arms {
		if !armReachesEnd[i] {
			continue
		}
		if n > 0 {
			parts += ", "
		}
		parts += fmt.Sprintf("[ %s, %%%s ]", armVals[i], armBlocks[i])
		n++
	}
	if n == 0 {
		// No arm reaches the end of the match (they all diverge): there is
		// no value to select.
		e.emitf("unreachable")
		e.cur.curBB.terminated = true
		return ""
	}
	e.emitf("%s = phi %s %s", phiReg, retTy, parts)
	return phiReg
}

// emitArmGuard evaluates an arm's guard in the current block and, when a guard
// is present, finishes that block with a branch to a fresh body block (when the
// guard holds) or to nextLabel, the arm's fall-through (when it does not).
//
// It must be called after bindPatternVars, because a guard may reference the
// values the pattern bound (`Some(x) if x > 0 => ...`). A guard makes the arm
// refutable, so a false guard must skip the arm body and continue with the
// following arms exactly as if the pattern had failed. Before this the guard
// was never evaluated at all: `match n { 0 if n > 100 => 1, _ => 2 }` returned
// 1 for n = 0, and `match n { 0 => 100, _ if n > 0 => 200 }` returned 200 for
// n = -3, contradicting the checker, which already treats a guarded arm as
// refutable.
//
// When the guard is absent (or its own evaluation diverged, terminating the
// block) nothing is emitted and the body stays in the current block.
func (e *Emitter) emitArmGuard(guard sema.Expr, armLabel, nextLabel string) {
	if guard == nil || e.cur == nil || e.cur.curBB == nil || e.cur.curBB.terminated {
		return
	}
	// The body label is derived from the arm's (already unique) match label so
	// it cannot collide with any other block, including blocks created while
	// lowering the guard itself (for example a nested match).
	bodyLabel := armLabel + "_guard"
	cond := e.lowerExpr(guard)
	if !e.cur.curBB.terminated {
		e.emitf("br i1 %s, label %%%s, label %%%s", cond, bodyLabel, nextLabel)
	}
	e.newBB(bodyLabel)
}

// emitPatternTest emits a conditional branch that goes to matchLabel if
// the pattern matches the scrutinee, or to nextLabel if it doesn't.
// For wildcard/identifier patterns, always match.
func (e *Emitter) emitPatternTest(pat sema.Pattern, scrutVal string, scrutTy *sema.Type, matchLabel, nextLabel string, armIdx int) {
	switch p := pat.(type) {
	case *sema.WildPat:
		// Always matches.
		e.emitf("br label %%%s", matchLabel)
	case *sema.IdentPat:
		// Always matches (binds the whole value).
		e.emitf("br label %%%s", matchLabel)
	case *sema.BuiltinVariantPat:
		// Built-in Ok/Err/Some/None: test the is_ok/is_some byte *and*
		// recursively test any sub-pattern, exactly like user-defined enum
		// patterns below. Testing only the discriminant would make `Ok(0)`
		// and `Ok(_)` both match every `Ok` value, so the first arm would
		// always win regardless of the payload.
		cond, always := e.emitPatternCond(p, scrutVal, scrutTy)
		if always {
			e.emitf("br label %%%s", matchLabel)
			return
		}
		e.emitf("br i1 %s, label %%%s, label %%%s", cond, matchLabel, nextLabel)
	case *sema.EnumPat:
		// User-defined enum: test the discriminant (field 0, i32) against the
		// variant index and, recursively, test each sub-pattern against the
		// corresponding payload field. Without the recursive part a nested
		// pattern such as `Expr::Neg(Expr::Lit(n))` would match every
		// `Expr::Neg(_)` value.
		cond, always := e.emitPatternCond(p, scrutVal, scrutTy)
		if always {
			e.emitf("br label %%%s", matchLabel)
			return
		}
		e.emitf("br i1 %s, label %%%s, label %%%s", cond, matchLabel, nextLabel)
	case *sema.LitPat:
		// Literal pattern: scalar comparison, or a real length+byte string
		// comparison when the scrutinee is a `str`/`String` (an LLVM string
		// struct cannot be compared with `icmp`).
		cond, always := e.emitLitPatternCond(p, scrutVal, scrutTy)
		if always {
			e.emitf("br label %%%s", matchLabel)
			return
		}
		e.emitf("br i1 %s, label %%%s, label %%%s", cond, matchLabel, nextLabel)
	case *sema.SeqPat:
		// A sequence pattern is refutable through its length (and any refutable
		// element), so it takes the ordinary two-way branch.
		cond, always := e.emitPatternCond(pat, scrutVal, scrutTy)
		if always {
			e.emitf("br label %%%s", matchLabel)
			return
		}
		e.emitf("br i1 %s, label %%%s, label %%%s", cond, matchLabel, nextLabel)
	case *sema.OrPat:
		// An or-pattern is the one pattern whose *tests* and *bindings* cannot be
		// separated: the arm body is compiled once and must read the values of
		// whichever alternative matched. So each alternative gets its own test and
		// its own binding block, and every alternative writes the same variables
		// (the checker unified them onto one set).
		//
		// This case used to be missing entirely: an or-pattern arm fell into the
		// conservative "always match" default, so `(0, y) | (y, 0) => y` matched
		// every tuple, swallowed the arms after it, and answered 0.
		e.emitOrPatternTest(p, scrutVal, scrutTy, matchLabel, nextLabel)
	case *sema.TuplePat, *sema.StructPat:
		// Destructuring pattern: test every element/field the pattern names
		// (`(0, ..)` must not match `(1, 2)`), then branch. An irrefutable
		// destructuring pattern falls into the always-match path.
		cond, always := e.emitPatternCond(pat, scrutVal, scrutTy)
		if always {
			e.emitf("br label %%%s", matchLabel)
			return
		}
		e.emitf("br i1 %s, label %%%s, label %%%s", cond, matchLabel, nextLabel)
	default:
		// Unknown pattern: always match (conservative).
		e.emitf("br label %%%s", matchLabel)
	}
}

// bindPatternVars binds the pattern's variables to the appropriate
// fields of the scrutinee value. This must be called AFTER entering
// the matching arm's basic block (so the bindings are only visible
// inside the arm body).
//
// For BuiltinVariantPat, we directly store the extracted value into
// the LocalVar's slot (created by the checker). The slot was already
// allocated via a LetStmt or via the pattern's own slot assignment.
// We use an alloca here for simplicity.
func (e *Emitter) bindPatternVars(pat sema.Pattern, scrutVal string, scrutTy *sema.Type) {
	switch p := pat.(type) {
	case *sema.IdentPat:
		// Bind the whole scrutinee to the identifier. We create an
		// alloca and store the value, then register the slot.
		// The alloca is placed inside the arm block (which dominates
		// the arm body that uses the variable).
		if p.Var != nil {
			ty := e.llvmType(scrutTy)
			// The variables of an or-pattern are shared by its alternatives, so a
			// slot that already exists for this variable is reused and written
			// again: allocating a second slot per alternative would leave the arm
			// body reading the slot of an alternative that did not match.
			// A slot that already exists is reused and written again: the
			// variables of an or-pattern are shared by its alternatives, and a
			// second slot per alternative would leave the arm body reading the one
			// that did not match.
			slot := e.ensureVarSlot(p.Var, ty)
			e.emitf("store %s %s, %s* %s", ty, scrutVal, ty, slot)
		}
	case *sema.BuiltinVariantPat:
		switch p.Variant {
		case "Ok":
			if scrutTy.IsResult() && len(p.Subs) >= 1 {
				okLL := e.llvmType(scrutTy.Elem)
				errLL := e.llvmType(scrutTy.Output)
				valReg := e.fresh("bv.ok")
				e.emitf("%s = extractvalue { i8, %s, %s } %s, 1", valReg, okLL, errLL, scrutVal)
				e.bindPatternVars(p.Subs[0], valReg, scrutTy.Elem)
			}
		case "Err":
			if scrutTy.IsResult() && len(p.Subs) >= 1 {
				okLL := e.llvmType(scrutTy.Elem)
				errLL := e.llvmType(scrutTy.Output)
				valReg := e.fresh("bv.err")
				e.emitf("%s = extractvalue { i8, %s, %s } %s, 2", valReg, okLL, errLL, scrutVal)
				e.bindPatternVars(p.Subs[0], valReg, scrutTy.Output)
			}
		case "Some":
			if scrutTy.IsOption() && len(p.Subs) >= 1 {
				elemLL := e.llvmType(scrutTy.Elem)
				valReg := e.fresh("bv.some")
				e.emitf("%s = extractvalue { i8, %s } %s, 1", valReg, elemLL, scrutVal)
				e.bindPatternVars(p.Subs[0], valReg, scrutTy.Elem)
			}
		case "None":
			// No sub-patterns to bind.
		}
	case *sema.WildPat:
		// Nothing to bind.
	case *sema.EnumPat:
		// User-defined enum: destructure the payload and bind sub-patterns.
		e.bindEnumPatternVars(p, scrutVal, scrutTy)
	case *sema.TuplePat:
		// Tuple pattern: extract the field each written element binds (the
		// `..` rest stands for the fields the pattern does not name).
		e.bindTuplePatternVars(p, scrutVal, scrutTy)
	case *sema.StructPat:
		// Struct pattern: extract every named field and bind its sub-pattern.
		e.bindStructPatternVars(p, scrutVal, scrutTy)
	case *sema.SeqPat:
		// Sequence pattern: load the elements it names and build the `..rest` view.
		e.bindSeqPatternVars(p, scrutVal, scrutTy)
	case *sema.OrPat:
		// Nothing to do here: an or-pattern binds in the per-alternative blocks
		// emitOrPatternTest emitted, so that the alternative which matched is the
		// one whose values the body reads.
	}
}

// emitUnmatchedMatchTrap terminates the current basic block with a loud runtime
// failure: no arm of the match matched its scrutinee.
//
// It replaces a bare `unreachable` for a non-exhaustive match. `unreachable`
// is undefined behaviour, and the backend turned the missing match into an
// arbitrary value (`match n { 0 => 100, 1 => 200 }` called with 7 printed
// 31469; `match b { true => 1 }` with false printed 532815584). Calling the
// runtime's kova_panic makes the failure deterministic and diagnosable: the
// program prints a panic message naming the match's source location and exits
// with a non-zero status instead of continuing with garbage.
func (e *Emitter) emitUnmatchedMatchTrap(span diagnostics.Span) {
	ptr := e.internTrapString(fmt.Sprintf(
		"non-exhaustive match at %s: no arm matched the scrutinee value",
		formatTrapSpan(span)))
	e.emitf("call void @kova_panic(i8* %s)", ptr)
	e.emitf("call void @exit(i32 1) noreturn")
	e.emitf("unreachable")
	e.cur.curBB.terminated = true
}

// formatTrapSpan renders a source span for a runtime panic message, falling
// back to "<unknown>" when the span carries no position.
func formatTrapSpan(span diagnostics.Span) string {
	p := span.Start
	switch {
	case p.File == "" && p.Line == 0:
		return "<unknown>"
	case p.File == "":
		return fmt.Sprintf("%d:%d", p.Line, p.Column)
	default:
		return fmt.Sprintf("%s:%d:%d", p.File, p.Line, p.Column)
	}
}

// internTrapString registers a private string constant holding msg and returns
// an `i8*` GEP expression pointing at its first byte. The constant is written
// to lateGlobals and emitted at the end of the module (see Emit), because code
// generation creates these messages on demand.
func (e *Emitter) internTrapString(msg string) string {
	name := fmt.Sprintf("@.str.trap.%d", e.trapStrCount)
	e.trapStrCount++
	size := len(msg) + 1
	e.lateGlobals.WriteString(fmt.Sprintf(
		"%s = private unnamed_addr constant [%d x i8] c\"%s\\00\"\n",
		name, size, llvmEsc(msg)))
	// The pointer is materialized with a real GEP instruction rather than a
	// constant expression: a constant-expression GEP used as a call operand
	// needs the parenthesised `getelementptr (ty, ptr, ...)` form, while an
	// instruction uses the `getelementptr ty, ptr, ...` form also used for
	// string literals in emitter_expressions.go.
	ptr := e.fresh("trapstr")
	e.emitf("%s = getelementptr [%d x i8], [%d x i8]* %s, i32 0, i32 0", ptr, size, size, name)
	return ptr
}
