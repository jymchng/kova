package llvm

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/kova/kova-compiler/pkg/diagnostics"
	"github.com/kova/kova-compiler/pkg/sema"
)

// llvmFloatConst renders a float literal as an LLVM floating-point constant of
// the literal's declared width.
//
// The old `fmt.Sprintf("%v", v.Val)` produced the shortest decimal that
// round-trips as a float64, which is wrong for LLVM in two ways:
//
//   - A whole-number value printed without a fractional part ("0", "1") is
//     parsed as an *integer* constant, so `store double 0, double* %v` made llc
//     reject the whole module with "integer constant must have integer type" -
//     a `0.0` / `1.0` / `0.0f32` / `1.0f32` literal could not be built at all.
//     LLVM only recognises a floating-point literal that contains a '.', so one
//     is always inserted ("1e+06" is rejected the same way as "0").
//   - For an `f32` literal, LLVM parses the decimal as a *double* and then
//     requires the conversion to `float` to be exact, so the float64 spelling
//     of a value like 0.1 is rejected with "floating point constant invalid for
//     type". Rounding the value to float32 first and emitting the shortest
//     decimal that round-trips as a double (`0.10000000149011612`) makes that
//     conversion exact, so the constant carries the float32 value the literal
//     denotes.
//
// Infinities and NaN have no decimal spelling LLVM accepts, so they are emitted
// in the hexadecimal double form. That form is accepted for a `float` target
// too, because the double -> float conversion of an infinity or NaN is exact.
// Both are reachable from source: `1e400` parses to +Inf.
func llvmFloatConst(val float64, f32 bool) string {
	switch {
	case math.IsInf(val, 1):
		return "0x7FF0000000000000"
	case math.IsInf(val, -1):
		return "0xFFF0000000000000"
	case math.IsNaN(val):
		return "0x7FF8000000000000"
	}
	if f32 {
		// LLVM requires the decimal to be exactly representable as a float32,
		// so emit the double that *is* the float32 value.
		val = float64(float32(val))
	}
	s := strconv.FormatFloat(val, 'g', -1, 64)
	// LLVM only lexes a floating-point literal that contains a '.', so insert
	// one before the exponent (or append it) when the formatter omitted it.
	if !strings.Contains(s, ".") {
		if i := strings.IndexAny(s, "eE"); i >= 0 {
			s = s[:i] + ".0" + s[i:]
		} else {
			s += ".0"
		}
	}
	return s
}

// arrayLen returns the declared length of an array type, or 0 for anything
// that is not an array type (an already-reported program can still reach the
// lowering with a unit type).
func arrayLen(ty *sema.Type) int {
	if ty == nil || ty.Kind != sema.TypeArray {
		return 0
	}
	return ty.Len
}

// emitArrayRepeatFill stores n copies of val into the array at arrPtr.
//
// arrPtr must have been allocated as arrLL (e.g. "[3 x i32]") and elemLL must
// be the array's element type. The repeat form `[val; n]` used to allocate the
// array and store nothing at all: the lowering only walked ArrayLit.Elems, and
// the parser puts the value and the count of `[7; 3]` into RepeatVal/RepeatCnt
// with an empty Elems, so every element of the array kept the undefined value
// an `alloca` starts with - `let r = [7; 3]; println(r[0])` printed 0, and the
// same read inside a larger program returned whatever the previous frame had
// left on the stack.
//
// The copies are stored by a loop rather than unrolled n times, so a large
// count does not produce a large function body; n is a compile-time constant,
// so the trip count is fixed even though it is written as a loop.
func (e *Emitter) emitArrayRepeatFill(arrPtr, arrLL, elemLL, val string, n int) {
	if n <= 0 || e.cur == nil || e.cur.curBB == nil {
		return
	}
	idxSlot := e.fresh("repidx")
	e.emitf("%s = alloca i64", idxSlot)
	e.emitf("store i64 0, i64* %s", idxSlot)
	condLabel := fmt.Sprintf("rep_cond%d", e.freshId)
	bodyLabel := fmt.Sprintf("rep_body%d", e.freshId)
	endLabel := fmt.Sprintf("rep_end%d", e.freshId)
	e.freshId++
	e.emitf("br label %%%s", condLabel)
	e.newBB(condLabel)
	idx := e.fresh("repiv")
	e.emitf("%s = load i64, i64* %s", idx, idxSlot)
	cmp := e.fresh("repcmp")
	e.emitf("%s = icmp ult i64 %s, %d", cmp, idx, n)
	e.emitf("br i1 %s, label %%%s, label %%%s", cmp, bodyLabel, endLabel)
	e.cur.curBB.terminated = true
	e.newBB(bodyLabel)
	ptr := e.fresh("repptr")
	e.emitf("%s = getelementptr inbounds %s, %s* %s, i64 0, i64 %s",
		ptr, arrLL, arrLL, arrPtr, idx)
	e.emitf("store %s %s, %s* %s", elemLL, val, elemLL, ptr)
	next := e.fresh("repnext")
	e.emitf("%s = add i64 %s, 1", next, idx)
	e.emitf("store i64 %s, i64* %s", next, idxSlot)
	e.emitf("br label %%%s", condLabel)
	e.cur.curBB.terminated = true
	e.newBB(endLabel)
}

// lowerExpr returns an LLVM register (or constant) holding the value.
// lowerExpr lowers an expression to an LLVM value token, materialising a token
// for a zero-sized value.
//
// A zero-sized expression - a call to a function that returns `()` or a
// fieldless struct, a `{}`-typed `if`/`match` - has no SSA register, so the
// per-case lowering in lowerExprInner returns the empty string for it. Every
// consumer that *stores* the value (a `let`, an assignment, a struct/array/tuple
// field) interpolates that token straight into a `store`, and LLVM has no empty
// value token: the line came out as
//
//	store {} , {}* %v.1
//
// and llc rejected the whole module with "expected value token", so a program
// that merely *returned* a fieldless struct could not be built. Materialise
// `undef` of the empty type instead - `store {} undef, {}* %v.1` is well-formed
// and the value carries no bits to preserve.
//
// A `Never`-typed expression (a diverging `panic`/`return`) still lowers to "",
// because there is no value at all and its enclosing block is terminated; the
// callers that need to know about divergence keep checking for "".
func (e *Emitter) lowerExpr(ex sema.Expr) string {
	// Every expression reaches the backend through here, so this is where an
	// unresolved type is caught: a nil type means the checker left something
	// undecided, and emitting nothing for it would drop a value the source
	// wrote (see emitter_failures.go). Unit is the one node whose nil type is
	// the HIR's spelling of "no value" rather than a gap, so it is exempt:
	// `println(())` prints nothing because that is what unit means.
	// Naming the node and the position makes the compiler bug findable; `Err`
	// turns it into E-CG-001.
	if ex != nil && ex.Type() == nil && !intentionallyUntyped(ex) {
		e.failUntyped(ex, "an expression")
	}
	// An injected failure (tests only) reports through the same record, so the
	// driver's E-CG-001 path is exercised without waiting for a real sema gap.
	if takeLoweringFault() {
		e.failLowering("an expression", exprNodeName(ex), exprSpan(ex), reasonUntyped)
	}
	val := e.lowerExprInner(ex)
	if val == "" && ex != nil && e.llvmType(ex.Type()) == "{}" {
		return "undef"
	}
	e.rememberHandleVal(ex, val)
	return val
}

func (e *Emitter) lowerExprInner(ex sema.Expr) string {
	if ex == nil {
		return ""
	}
	switch v := ex.(type) {
	case *sema.IntLit:
		// A constant folded from a negated expression, or an associated
		// constant such as `i32::MIN`, is stored with its sign in Val (and
		// UVal == 0), exactly as intLitForMag records it. Mag() only ever
		// yields the (positive) magnitude, so the emitter must preserve the
		// sign itself; otherwise `-7` folds into the IntLit `Val = -7` and is
		// then emitted as `7` (issue: NEG test).
		if v.Val < 0 && !v.Big && v.UVal == 0 {
			return strconv.FormatInt(v.Val, 10)
		}
		// Carry the magnitude in the type's own width: a modular constant
		// expression may type a leaf whose magnitude exceeds the bit pattern
		// (e.g. `-300 + 400` as a u8) and the backend then needs the reduced
		// magnitude (`sub i8 0, 44`), not the source magnitude (which would not
		// fit in the type). For an unsuffixed literal that already fits, the
		// modulus is a no-op.
		mag := v.Mag()
		if v.Ty != nil && v.Ty.IsInteger() {
			bits := v.Ty.Size * 8
			if bits > 0 && bits < 64 {
				mag = mag % (uint64(1) << uint(bits))
			}
		}
		// A literal whose magnitude does not fit in int64 - the u64 range above
		// i64::MAX - is emitted from its exact unsigned magnitude. Formatting
		// Val would emit the wrapped bit pattern as a negative number, and
		// `18446744073709551615u64` would print as -1.
		if mag > math.MaxInt64 {
			return strconv.FormatUint(mag, 10)
		}
		return strconv.FormatInt(int64(mag), 10)
	case *sema.FloatLit:
		// Emit a constant LLVM parses as a float of the literal's width: a
		// whole-number value used to print as "0"/"1" (an integer constant),
		// which made llc reject the module.
		return llvmFloatConst(v.Val, v.Ty != nil && v.Ty.Kind == sema.TypeF32)
	case *sema.BoolLit:
		if v.Val {
			return "true"
		}
		return "false"
	case *sema.CharLit:
		return strconv.Itoa(int(v.Val))
	case *sema.StringLit:
		// Return a {i8*, i64} struct value via insertvalue
		if v.Index < 0 || v.Index >= len(e.strs) {
			return "undef"
		}
		name := e.strs[v.Index].Name
		// Build {i8*, i64} with ptr=getelementptr, len=length
		ptrReg := e.fresh("sptr")
		lenVal := strconv.Itoa(len(v.Val))
		e.emitf("%s = getelementptr [%d x i8], [%d x i8]* %s, i32 0, i32 0",
			ptrReg, len(v.Val)+1, len(v.Val)+1, name)
		// Construct the struct
		resReg := e.fresh("sval")
		e.emitf("%s = insertvalue { i8*, i64 } undef, i8* %s, 0", resReg, ptrReg)
		resReg2 := e.fresh("sval2")
		e.emitf("%s = insertvalue { i8*, i64 } %s, i64 %s, 1", resReg2, resReg, lenVal)
		return resReg2
	case *sema.UnitLit:
		return "undef"
	case *sema.VarExpr:
		// A read of a `static` is a load of its module-level storage. The
		// reference carries the *Static precisely so this check can happen
		// before the frame's slot table is consulted: a static has no slot.
		if v.Var != nil && v.Var.Static != nil {
			return e.staticLoad(v.Var.Static)
		}
		// In async mode, varSlots maps to "field:N" — get the address
		// from the state struct and load.
		if e.cur.isAsync {
			if addr, ok := e.asyncVarAddr(v.Var); ok {
				ty := e.llvmType(v.Var.Type)
				castReg := e.fresh("lv")
				e.emitf("%s = bitcast i8* %s to %s*", castReg, addr, ty)
				reg := e.fresh("ld")
				e.emitf("%s = load %s, %s* %s", reg, ty, ty, castReg)
				return reg
			}
		}
		if slot, ok := e.cur.varSlots[v.Var]; ok {
			ty := e.llvmType(v.Var.Type)
			// Check if this is a captured-by-ref variable.
			if mode, isCap := e.cur.captureModes[v.Var]; isCap && mode == sema.CaptureByRef {
				// Ref capture: load the pointer first, then load the value.
				ptrReg := e.fresh("crp")
				e.emitf("%s = load %s*, %s** %s", ptrReg, ty, ty, slot)
				reg := e.fresh("crv")
				e.emitf("%s = load %s, %s* %s", reg, ty, ty, ptrReg)
				return reg
			}
			reg := e.fresh("ld")
			e.emitf("%s = load %s, %s* %s", reg, ty, ty, slot)
			return reg
		}
		return "undef"
	case *sema.BinaryExpr:
		return e.lowerBinary(v)
	case *sema.UnaryExpr:
		return e.lowerUnary(v)
	case *sema.CallExpr:
		return e.lowerCall(v)
	case *sema.MethodCallExpr:
		return e.lowerMethodCall(v)
	case *sema.FieldExpr:
		recv := e.lowerExpr(v.Recv)
		// If the receiver is a reference (&T), load the struct value first
		recvTy := v.Recv.Type()
		if recvTy != nil && recvTy.Kind == sema.TypeRef && recvTy.Elem != nil {
			// Load the pointed-to struct
			innerTy := e.llvmType(recvTy.Elem)
			loaded := e.fresh("fldref")
			e.emitf("%s = load %s, %s* %s", loaded, innerTy, innerTy, recv)
			recv = loaded
			recvTy = recvTy.Elem
		}
		idx := v.Field.Index
		reg := e.fresh("fld")
		e.emitf("%s = extractvalue %s %s, %d", reg, e.llvmType(recvTy), recv, idx)
		return reg
	case *sema.IndexExpr:
		ty := v.Recv.Type()
		idx := e.ptrIndex(e.lowerExpr(v.Idx), v.Idx.Type())
		var elemTy string
		var ptrReg string
		if ty.Kind == sema.TypeArray {
			elemTy = e.llvmType(ty.Elem)
			// Use lowerAddr to get a pointer to the array storage
			// (the array value itself can't be GEP'd directly).
			recvAddr := e.lowerAddr(v.Recv)
			ptrReg = e.fresh("arrptr")
			e.emitf("%s = getelementptr inbounds %s, %s* %s, i64 0, i64 %s",
				ptrReg, e.llvmType(ty), e.llvmType(ty), recvAddr, idx)
		} else if ty.Kind == sema.TypeSlice || ty.Kind == sema.TypeStrRef || ty.Kind == sema.TypeString {
			// Extract the data pointer from the slice/string struct, then GEP.
			recv := e.lowerExpr(v.Recv)
			rawPtr := e.fresh("rawptr")
			e.emitf("%s = extractvalue %s %s, 0", rawPtr, e.llvmType(ty), recv)
			elemTy = "i8"
			if ty.Kind == sema.TypeSlice {
				elemTy = e.llvmType(ty.Elem)
			}
			if isStringTy(ty) {
				// A string is indexed by *byte offset*: the loaded `i8` is
				// zero-extended to the declared result type, `char` (i32).
				// The byte is read through a bounds check, because the string
				// is a borrowed buffer whose length is known here: an offset
				// at or past the byte length (or a negative one, which the
				// unsigned comparison reads as a huge offset) used to load
				// whatever followed the buffer and hand it to the rest of the
				// program as a `char`.
				_, lenReg := e.strPtrLenByType(recv, ty)
				e.emitStrIndexBoundsCheck(idx, lenReg, v.SpanV)
			}
			ptrReg = e.fresh("arrptr")
			e.emitf("%s = getelementptr inbounds %s, %s* %s, i64 %s",
				ptrReg, elemTy, elemTy, rawPtr, idx)
		} else {
			return "undef"
		}
		reg := e.fresh("elem")
		e.emitf("%s = load %s, %s* %s", reg, elemTy, elemTy, ptrReg)
		if isStringTy(ty) {
			// The declared result type of `s[i]` is `char`, one i32 register
			// (see sema.checkIndex), so the byte has to be widened rather than
			// handed over as an i8 - llc rejected the i8 with "'%elem.8'
			// defined with type 'i8' but expected 'i32'".
			chr := e.fresh("chr")
			e.emitf("%s = zext i8 %s to i32", chr, reg)
			return chr
		}
		return reg
	case *sema.SliceExpr:
		return e.lowerSlice(v)
	case *sema.RefExpr:
		// A reference (&T) is a pointer to the value. We return the
		// address of the inner expression, not its value.
		return e.lowerAddr(v.Inner)
	case *sema.DerefExpr:
		inner := e.lowerExpr(v.Inner)
		reg := e.fresh("deref")
		lt := e.llvmType(v.Ty)
		e.emitf("%s = load %s, %s* %s", reg, lt, lt, inner)
		return reg
	case *sema.ArrayLit:
		// Build an array via insertvalue
		ty := e.llvmType(v.Ty)
		reg := e.fresh("arr")
		e.emitf("%s = alloca %s", reg, ty)
		ety := v.Ty.Elem
		if ety == nil && len(v.Elems) > 0 {
			ety = v.Elems[0].Type()
		}
		if v.RepeatVal != nil {
			// `[val; n]`: the same value in every slot. The value is emitted
			// once, at the array's element type (so a `[u8; 2]` repeat stores
			// bytes rather than i32s), and copied into each element.
			val := e.coerce(e.lowerExpr(v.RepeatVal), v.RepeatVal.Type(), ety)
			e.emitArrayRepeatFill(reg, ty, e.llvmType(ety), val, arrayLen(v.Ty))
		} else {
			// Store every element as the array's element type, not as the element
			// expression's own type, and widen it if that is what the element
			// type requires: an array literal may now mix i32 and i64 literals
			// (`[1, 9000000000]`), and `store i32 42` into an i64 slot wrote only
			// the low half of the element.
			for i, el := range v.Elems {
				val := e.lowerExpr(el)
				ety := v.Ty.Elem
				if ety == nil {
					ety = el.Type()
				}
				val = e.coerce(val, el.Type(), ety)
				// An array element that holds a handle is an owner of it.
				e.retainStore(val, ety, isFreshHandleRef(el))
				ptr := e.fresh("aptr")
				e.emitf("%s = getelementptr inbounds %s, %s* %s, i64 0, i64 %d",
					ptr, ty, ty, reg, i)
				e.emitf("store %s %s, %s* %s", e.llvmType(ety), val, e.llvmType(ety), ptr)
			}
		}
		ld := e.fresh("arrval")
		e.emitf("%s = load %s, %s* %s", ld, ty, ty, reg)
		return ld
	case *sema.TupleLit:
		ty := e.llvmType(v.Ty)
		reg := e.fresh("tup")
		e.emitf("%s = alloca %s", reg, ty)
		for i, el := range v.Elems {
			// The slot type is the tuple's own field type, which is what the
			// `getelementptr` above and `llvmType(v.Ty)` were built from. It
			// agrees with the element's own type for every element that carries
			// a value; a unit element carries none and has a nil type in the HIR,
			// and lowering *that* gave `store void undef` into a `void` slot of
			// an `alloca {i32, void}` - a module llc rejects. The field type is
			// `{}` now (see sema's tupleFieldType), so the store is well-formed
			// and the slot keeps the index the source wrote.
			ety := el.Type()
			if v.Ty != nil && i < len(v.Ty.Fields) && v.Ty.Fields[i].Type != nil {
				ety = v.Ty.Fields[i].Type
			}
			val := e.lowerExpr(el)
			// A tuple element that holds a handle is an owner of it.
			e.retainStore(val, ety, isFreshHandleRef(el))
			ptr := e.fresh("tptr")
			e.emitf("%s = getelementptr inbounds %s, %s* %s, i64 0, i32 %d",
				ptr, ty, ty, reg, i)
			e.emitf("store %s %s, %s* %s", e.llvmType(ety), val, e.llvmType(ety), ptr)
		}
		ld := e.fresh("tupval")
		e.emitf("%s = load %s, %s* %s", ld, ty, ty, reg)
		return ld
	case *sema.CastExpr:
		// Explicit `as` conversion. The conversion itself lives in
		// numericConvert, which the implicit promotions of arithmetic also use,
		// so `x as f64` and `f32 + f64` widen the same way.
		return e.numericConvert(e.lowerExpr(v.X), "cast", v.X.Type(), v.Ty)
	case *sema.IfExpr:
		// A unit-typed if has no value to deliver (`if c { f() } else { g() }`
		// in expression position, or an `if` with no else): lower both branches
		// for their effects, without a result slot - storing the branches'
		// values into a `{}` slot would not even be well-formed IR.
		if v.Ty == nil || v.Ty.Kind == sema.TypeUnit || v.Ty.Kind == sema.TypeNever {
			cond := e.lowerExpr(v.Cond)
			thenLabel := fmt.Sprintf("ife_then%d", e.freshId)
			elseLabel := fmt.Sprintf("ife_else%d", e.freshId)
			endLabel := fmt.Sprintf("ife_end%d", e.freshId)
			e.freshId++
			e.emitf("br i1 %s, label %%%s, label %%%s", cond, thenLabel, elseLabel)
			e.newBB(thenLabel)
			e.lowerBlock(v.Then)
			e.emitf("br label %%%s", endLabel)
			e.newBB(elseLabel)
			if v.Else != nil {
				e.lowerBlock(v.Else)
			}
			e.emitf("br label %%%s", endLabel)
			e.newBB(endLabel)
			return ""
		}
		// Allocate a result slot, lower both branches
		ty := e.llvmType(v.Ty)
		resSlot := e.fresh("ifres")
		e.emitf("%s = alloca %s", resSlot, ty)
		cond := e.lowerExpr(v.Cond)
		thenLabel := fmt.Sprintf("ife_then%d", e.freshId)
		elseLabel := fmt.Sprintf("ife_else%d", e.freshId)
		endLabel := fmt.Sprintf("ife_end%d", e.freshId)
		e.freshId++
		e.emitf("br i1 %s, label %%%s, label %%%s", cond, thenLabel, elseLabel)
		e.newBB(thenLabel)
		tv := e.lowerBlock(v.Then)
		if tv != "" {
			// Widen/narrow the branch value to the if's result type: a branch
			// that only differs in integer width carries no CoerceExpr (see
			// sema's if lowering), so the store is where the conversion
			// happens, exactly as for a match's phi.
			tv = e.coerce(tv, v.Then.Type, v.Ty)
			e.emitf("store %s %s, %s* %s", ty, tv, ty, resSlot)
		}
		e.emitf("br label %%%s", endLabel)
		e.newBB(elseLabel)
		if v.Else != nil {
			ev := e.lowerBlock(v.Else)
			if ev != "" {
				ev = e.coerce(ev, v.Else.Type, v.Ty)
				e.emitf("store %s %s, %s* %s", ty, ev, ty, resSlot)
			}
		}
		e.emitf("br label %%%s", endLabel)
		e.newBB(endLabel)
		reg := e.fresh("ifval")
		e.emitf("%s = load %s, %s* %s", reg, ty, ty, resSlot)
		return reg
	case *sema.BlockExpr:
		return e.lowerBlock(v.Block)
	case *sema.InterpExpr:
		return e.lowerInterp(v)
	case *sema.TryCatch:
		// Expression position: the body's value on success, the matched
		// catch block's value on the error path (PRD p3-08 section 8).
		return e.lowerTryCatch(v)
	case *sema.MatchExpr:
		return e.lowerMatchExpr(v)
	case *sema.AwaitExpr:
		if e.cur != nil && e.cur.isAsync {
			return e.lowerAwaitExpr(v)
		}
		// Sync mode (e.g. inside a sync fn calling an async fn via block_on):
		// drive the future to completion inline. For back-compat with
		// existing examples, this treats await as a synchronous call.
		return e.lowerExpr(v.Inner)
	case *sema.TryExpr:
		// ? operator: extract is_ok from inner Result<T, E>; if 0,
		// build Result<Unit, E2> (the enclosing fn's return type) with
		// the Err value copied into the err slot, and return early.
		// Otherwise, extract the Ok value (T).
		return e.lowerTryExpr(v)
	case *sema.BuiltinExpr:
		return e.lowerBuiltin(v)
	case *sema.CoerceExpr:
		return e.lowerCoerceExpr(v)
	case *sema.ComprehensionExpr:
		return e.lowerComprehension(v)
	case *sema.ForExpr:
		// `let vs = for x in xs { .. }`: the ordinary loop lowering, with the
		// body's value pushed onto a vector that is the expression's value
		// (see lowerForStmt).
		return e.lowerForStmt(v.Loop)
	case *sema.StructLit:
		// Build a struct via alloca + store each field
		ty := e.llvmType(v.Ty)
		reg := e.fresh("slit")
		e.emitf("%s = alloca %s", reg, ty)
		for _, f := range v.Fields {
			val := e.lowerExpr(f.Value)
			// Widen or narrow the value to the declared field type: a signed
			// literal such as `-5` is materialised as an i32 register, and
			// storing that into an i64 field used to emit ill-typed IR that
			// llc rejected.
			val = e.coerce(val, f.Value.Type(), f.Field.Type)
			// A field that holds a handle is an owner of it (emitter_rc.go).
			e.retainStore(val, f.Field.Type, isFreshHandleRef(f.Value))
			fty := e.llvmType(f.Field.Type)
			ptr := e.fresh("fptr")
			e.emitf("%s = getelementptr inbounds %s, %s* %s, i32 0, i32 %d",
				ptr, ty, ty, reg, f.Field.Index)
			e.emitf("store %s %s, %s* %s", fty, val, fty, ptr)
		}
		ld := e.fresh("sval")
		e.emitf("%s = load %s, %s* %s", ld, ty, ty, reg)
		return ld
	case *sema.EnumLit:
		// Build an enum value: tag + payload
		ty := e.llvmType(v.Ty)
		reg := e.fresh("enum")
		e.emitf("%s = alloca %s", reg, ty)
		// Store tag at offset 0
		tagPtr := e.fresh("tagptr")
		e.emitf("%s = getelementptr inbounds %s, %s* %s, i64 0, i32 0",
			tagPtr, ty, ty, reg)
		e.emitf("store i32 %d, i32* %s", v.Variant, tagPtr)
		// Store payload fields at their natural (aligned) offsets.
		if variant, ok := variantOfEnumLit(v); ok {
			arrLL := e.enumPayloadArrayType(v.Ty)
			offs := e.enumFieldOffsets(variant)
			for i, a := range v.Args {
				if i >= len(variant.Fields) || i >= len(offs) {
					break
				}
				f := variant.Fields[i]
				if f.Type == nil {
					// The payload slot has no type, so the argument has no
					// width or layout to be stored at and used to be skipped
					// here: the enum value was built with a field the source
					// wrote still undefined. Recorded, so the CLI reports
					// E-CG-001 (emitter_failures.go).
					e.failLowering(fmt.Sprintf("payload field %d of variant `%s`", i, variant.Name),
						exprNodeName(a), exprSpan(a),
						"the variant's field has no resolved type, so the argument has nowhere to be stored")
					continue
				}
				val := e.lowerExpr(a)
				// An enum payload field that holds a handle is an owner of it.
				e.retainStore(val, f.Type, isFreshHandleRef(a))
				e.storeEnumField(ty, arrLL, reg, e.llvmType(f.Type), val, offs[i])
			}
		}
		ld := e.fresh("enumval")
		e.emitf("%s = load %s, %s* %s", ld, ty, ty, reg)
		return ld
	case *sema.FunctionRefExpr:
		// A function name used as a value. Lower to the function's
		// address (e.g., @kova___double). If the function is async
		// with real awaits, lower to its _create function (which
		// returns Future<T> when called).
		name := v.Fn.LLVMName
		if name == "" {
			name = "kova_" + v.Fn.Name
		}
		if v.Fn.IsAsync && v.Fn.HasAwaits {
			name = name + "_create"
		}
		return "@" + name
	case *sema.ClosureExpr:
		// Lower a closure expression.
		e.emitClosureFunction(v)
		// Async closures with real awaits: the closure value is the
		// _create function (which returns Future<T> when called).
		// For non-capturing closures: value is just `@<fn>_create`.
		// For capturing closures: value is a fat pointer
		// { @<fn>_create, env_ptr } (the env_ptr is passed as the
		// first arg to _create when the closure is called).
		if v.IsAsync {
			isAsyncWithAwaits := false
			if clFn, ok := e.prog.Symbols.Functions[v.FnName]; ok && clFn.HasAwaits {
				isAsyncWithAwaits = true
			}
			if isAsyncWithAwaits {
				createName := "@" + "kova_" + v.FnName + "_create"
				if v.HasEnv {
					// Capturing async closure: build fat pointer
					// { fn_ptr_to_create, env_ptr }.
					envLL := e.llvmType(v.EnvType)
					envSize, _ := llvmTypeSizeAlign(envLL)
					if envSize == 0 {
						envSize = 1
					}
					envSlotRaw := e.fresh("acenv.raw")
					e.emitf("%s = call i8* @kova_gc_alloc(i64 %d)", envSlotRaw, envSize)
					envSlot := e.fresh("acenv")
					e.emitf("%s = bitcast i8* %s to %s*", envSlot, envSlotRaw, envLL)
					// Fill env fields (same as sync capturing closure).
					for _, cap := range v.Captures {
						fieldPtr := e.fresh("acefp")
						e.emitf("%s = getelementptr inbounds %s, %s* %s, i32 0, i32 %d",
							fieldPtr, envLL, envLL, envSlot, cap.EnvIndex)
						if cap.Mode == sema.CaptureByRef {
							capVarSlot, ok := e.cur.varSlots[cap.Var]
							capVarSlot = e.heapSlotForCapture(cap.Var, capVarSlot)
							if ok {
								fieldTy := e.llvmType(v.EnvType.Fields[cap.EnvIndex].Type)
								e.emitf("store %s %s, %s* %s",
									fieldTy, capVarSlot, fieldTy, fieldPtr)
							}
						} else {
							capVal := e.lowerExpr(&sema.VarExpr{SpanV: v.SpanV, Var: cap.Var})
							capTy := e.llvmType(cap.Var.Type)
							e.emitf("store %s %s, %s* %s", capTy, capVal, capTy, fieldPtr)
						}
					}
					// Build fat pointer { i8* fn_ptr, i8* env_ptr }.
					fnCast := e.fresh("acfc")
					e.emitf("%s = bitcast i8* (i8*, ...)* %s to i8*", fnCast, createName)
					envCast := e.fresh("acec")
					e.emitf("%s = bitcast %s* %s to i8*", envCast, envLL, envSlot)
					fatVal1 := e.fresh("acfat1")
					e.emitf("%s = insertvalue { i8*, i8* } undef, i8* %s, 0", fatVal1, fnCast)
					fatVal2 := e.fresh("acfat2")
					e.emitf("%s = insertvalue { i8*, i8* } %s, i8* %s, 1", fatVal2, fatVal1, envCast)
					return fatVal2
				}
				// Non-capturing async closure: return the _create function ptr.
				return createName
			}
		}
		if v.HasEnv {
			// Capturing closure: value is { fn_ptr, env_ptr }.
			// 1. Heap-allocate the environment struct via kova_gc_alloc so it
			//    survives across function returns (capturing closures may escape).
			// 2. Fill each field with the captured variable's value/ref.
			// 3. Build the fat pointer { fn_ptr, env_ptr }.
			envLL := e.llvmType(v.EnvType)
			envSize, _ := llvmTypeSizeAlign(envLL)
			if envSize == 0 {
				envSize = 1
			}
			envSlotRaw := e.fresh("cenv.raw")
			// Owned: the closure value carries this reference, so the last
			// copy of the fat pointer frees the environment (word 1 -- see
			// `handleWord`). A count-0 environment, which is what
			// `kova_gc_alloc` returns, is never freed and leaked once per
			// closure a loop created.
			e.emitf("%s = call i8* @kova_gc_alloc_owned(i64 %d)", envSlotRaw, envSize)
			envSlot := e.fresh("cenv")
			e.emitf("%s = bitcast i8* %s to %s*", envSlot, envSlotRaw, envLL)
			// Fill each capture field.
			for _, cap := range v.Captures {
				fieldPtr := e.fresh("cefp")
				e.emitf("%s = getelementptr inbounds %s, %s* %s, i32 0, i32 %d",
					fieldPtr, envLL, envLL, envSlot, cap.EnvIndex)
				if cap.Mode == sema.CaptureByRef {
					// Store a reference (pointer) to the captured variable.
					capVarSlot, ok := e.cur.varSlots[cap.Var]
					capVarSlot = e.heapSlotForCapture(cap.Var, capVarSlot)
					if ok {
						fieldTy := e.llvmType(v.EnvType.Fields[cap.EnvIndex].Type)
						e.emitf("store %s %s, %s* %s",
							fieldTy, capVarSlot, fieldTy, fieldPtr)
					}
				} else {
					// Store the value directly (move capture).
					capVal := e.lowerExpr(&sema.VarExpr{SpanV: v.SpanV, Var: cap.Var})
					capTy := e.llvmType(cap.Var.Type)
					e.emitf("store %s %s, %s* %s", capTy, capVal, capTy, fieldPtr)
				}
			}
			// Build the fat pointer: { i8* fn_ptr, i8* env_ptr }.
			// Use insertvalue to construct the value directly (no alloca needed).
			fnCast := e.fresh("cfc")
			e.emitf("%s = bitcast i8* (i8*, ...)* @%s to i8*", fnCast, v.FnName)
			envCast := e.fresh("cec")
			e.emitf("%s = bitcast %s* %s to i8*", envCast, envLL, envSlot)
			fatVal1 := e.fresh("cfat1")
			e.emitf("%s = insertvalue { i8*, i8* } undef, i8* %s, 0", fatVal1, fnCast)
			fatVal2 := e.fresh("cfat2")
			e.emitf("%s = insertvalue { i8*, i8* } %s, i8* %s, 1", fatVal2, fatVal1, envCast)
			return fatVal2
		}
		// Non-capturing closure: value is just a function pointer.
		return "@" + v.FnName
	}
	return "undef"
}

// rebuildResultValue reconstructs a Result/Option value from one type
// representation to another. This is needed when Ok(x) creates
// Result<T, Unit> but the function returns Result<T, E>, or when
// Err(x) creates Result<Unit, &str> but the function returns
// Result<T, String>.
//
// We extract the fields from the source value, apply field-level
// coercions (e.g. &str → String), and rebuild with the target type's
// LLVM representation. When a source field is Unit (the default for
// Ok/Err's missing half), we insert a zero-initialized target field
// instead of extracting from the source.
func (e *Emitter) rebuildResultValue(val string, from, to *sema.Type) string {
	fromLL := e.llvmType(from)
	toLL := e.llvmType(to)
	if fromLL == toLL {
		return val
	}
	// Extract fields from source:
	// Result: { i8 tag, T ok, E err }
	// Option: { i8 tag, T value }
	tagReg := e.fresh("rb.tag")
	e.emitf("%s = extractvalue %s %s, 0", tagReg, fromLL, val)
	// Build target value
	resultReg := e.fresh("rb.0")
	e.emitf("%s = insertvalue %s undef, i8 %s, 0", resultReg, toLL, tagReg)
	// For Result, extract and insert ok value (field 1).
	if from.Kind == sema.TypeResult && to.Kind == sema.TypeResult {
		// Handle the Ok field.
		var okVal string
		if from.Elem != nil && from.Elem.Kind != sema.TypeUnit &&
			to.Elem != nil && to.Elem.Kind != sema.TypeUnit {
			// Source has a real Ok value AND target expects a real Ok value — extract it.
			okReg := e.fresh("rb.ok")
			okFromLL := e.llvmType(from.Elem)
			e.emitf("%s = extractvalue %s %s, 1", okReg, fromLL, val)
			okVal = okReg
			// Coerce to target Ok type if needed (e.g. &str → String).
			if okFromLL != e.llvmType(to.Elem) {
				okVal = e.coerceFieldValue(okVal, from.Elem, to.Elem)
			}
		} else if to.Elem != nil && to.Elem.Kind == sema.TypeUnit {
			// Target Ok type is Unit — use zeroinitializer (no value to extract
			// or insert). E.g. Ok(0) being returned as Result<(), E>.
			okVal = "zeroinitializer"
		} else {
			// Source Ok is Unit; target expects a real value — use zeroinitializer.
			okVal = "zeroinitializer"
		}
		toOkLL := e.llvmType(to.Elem)
		if okVal == "zeroinitializer" {
			resultReg2 := e.fresh("rb.1")
			e.emitf("%s = insertvalue %s %s, %s zeroinitializer, 1", resultReg2, toLL, resultReg, toOkLL)
			resultReg = resultReg2
		} else {
			resultReg2 := e.fresh("rb.1")
			e.emitf("%s = insertvalue %s %s, %s %s, 1", resultReg2, toLL, resultReg, toOkLL, okVal)
			resultReg = resultReg2
		}
		// Handle the Err field.
		var errVal string
		if from.Output != nil && from.Output.Kind != sema.TypeUnit &&
			to.Output != nil && to.Output.Kind != sema.TypeUnit {
			// Source has a real Err value AND target expects a real Err value — extract it.
			errReg := e.fresh("rb.err")
			errFromLL := e.llvmType(from.Output)
			e.emitf("%s = extractvalue %s %s, 2", errReg, fromLL, val)
			errVal = errReg
			// Coerce to target Err type if needed (e.g. &str → String).
			if errFromLL != e.llvmType(to.Output) {
				errVal = e.coerceFieldValue(errVal, from.Output, to.Output)
			}
		} else if to.Output != nil && to.Output.Kind == sema.TypeUnit {
			errVal = "zeroinitializer"
		} else {
			errVal = "zeroinitializer"
		}
		toErrLL := e.llvmType(to.Output)
		if errVal == "zeroinitializer" {
			resultReg3 := e.fresh("rb.2")
			e.emitf("%s = insertvalue %s %s, %s zeroinitializer, 2", resultReg3, toLL, resultReg, toErrLL)
			return resultReg3
		}
		resultReg3 := e.fresh("rb.2")
		e.emitf("%s = insertvalue %s %s, %s %s, 2", resultReg3, toLL, resultReg, toErrLL, errVal)
		return resultReg3
	}
	// For Option, extract and insert value (field 1)
	if from.Kind == sema.TypeOption && to.Kind == sema.TypeOption {
		var valReg string
		if from.Elem != nil && from.Elem.Kind != sema.TypeUnit {
			vReg := e.fresh("rb.val")
			fromValLL := e.llvmType(from.Elem)
			e.emitf("%s = extractvalue %s %s, 1", vReg, fromLL, val)
			valReg = vReg
			toValLL := e.llvmType(to.Elem)
			if fromValLL != toValLL {
				valReg = e.coerceFieldValue(valReg, from.Elem, to.Elem)
			}
		} else {
			valReg = "zeroinitializer"
		}
		toValLL := e.llvmType(to.Elem)
		if valReg == "zeroinitializer" {
			resultReg2 := e.fresh("rb.1")
			e.emitf("%s = insertvalue %s %s, %s zeroinitializer, 1", resultReg2, toLL, resultReg, toValLL)
			return resultReg2
		}
		resultReg2 := e.fresh("rb.1")
		e.emitf("%s = insertvalue %s %s, %s %s, 1", resultReg2, toLL, resultReg, toValLL, valReg)
		return resultReg2
	}
	return val
}

// coerceFieldValue applies a field-level coercion (e.g. &str → String,
// or recursive Result rebuild) when rebuilding a Result/Option value's
// inner field. This is the same logic as tryCoerce's cases, but
// operating on the already-lowered LLVM register.
func (e *Emitter) coerceFieldValue(val string, from, to *sema.Type) string {
	if from == nil || to == nil {
		return val
	}
	if from.Kind == sema.TypeStrRef && to.Kind == sema.TypeString {
		// &str → String: allocate a fresh copy via kova_str_concat.
		sp := e.fresh("cfv.ptr")
		sl := e.fresh("cfv.len")
		e.emitf("%s = extractvalue { i8*, i64 } %s, 0", sp, val)
		e.emitf("%s = extractvalue { i8*, i64 } %s, 1", sl, val)
		ptrReg := e.fresh("cfv.out")
		e.emitf("%s = call i8* @kova_str_concat(i8* null, i64 0, i8* %s, i64 %s)", ptrReg, sp, sl)
		return e.buildString(ptrReg, sl)
	}
	if from.Kind == sema.TypeString && to.Kind == sema.TypeStrRef {
		// String → &str: extract first two fields.
		ptrReg := e.fresh("cfv.ptr")
		e.emitf("%s = extractvalue { i8*, i64, i64 } %s, 0", ptrReg, val)
		lenReg := e.fresh("cfv.len")
		e.emitf("%s = extractvalue { i8*, i64, i64 } %s, 1", lenReg, val)
		strReg := e.fresh("cfv.str")
		e.emitf("%s = insertvalue { i8*, i64 } undef, i8* %s, 0", strReg, ptrReg)
		strReg2 := e.fresh("cfv.str2")
		e.emitf("%s = insertvalue { i8*, i64 } %s, i64 %s, 1", strReg2, strReg, lenReg)
		return strReg2
	}
	// Recursive Result / Option rebuild: if from and to are both
	// Result or both Option with differing inner types, recursively
	// rebuild via rebuildResultValue.
	if (from.Kind == sema.TypeResult && to.Kind == sema.TypeResult) ||
		(from.Kind == sema.TypeOption && to.Kind == sema.TypeOption) {
		return e.rebuildResultValue(val, from, to)
	}
	return val
}

// isIntegerWidth reports whether t is emitted as an LLVM integer, which is
// true of every integer type and also of char: a char is the 32-bit code point
// stored as "i32" (see llvmType), so a conversion to or from it is a width
// conversion like any other. Type.IsInteger() excludes char, and using it alone
// left `65u8 as char` emitted at its source width.
func isIntegerWidth(t *sema.Type) bool {
	return t != nil && (t.IsInteger() || t.Kind == sema.TypeChar)
}

// isAddressType reports whether t is an address quantity for conversion
// purposes: a raw pointer `*T` or a reference `&T`. Both are emitted as a
// pointer (`llvmType` returns "<elem>*" for either, see emitter.go), so
// ptrtoint, inttoptr and the address-to-address bitcast apply to a reference
// exactly as they apply to a raw pointer.
//
// Keying the pointer arms below on sema.TypePtr alone left every `&T` cast
// falling through to the unchanged return at the end of numericConvert:
//
//	let n: i32 = 1; let v: &i32 = &n; let r: i32 = v as i32
//	// ./kova check: OK
//	// llc: '%ld.4' defined with type 'ptr' but expected 'i32'
//	//      store i32 %ld.4, i32* %v.3
//
// and `0 as &i32` failed the same way in the other direction. sema's cast rule
// agrees with this helper rather than with the old arm tests: castClassOf in
// pkg/sema/checker_cast.go puts TypeRef and TypePtr in one castAddress class,
// so the rule accepts `&T as i32` and `0 as &i32`. The two layers have to name
// the same set or a program the checker accepts reaches llc with a register of
// the wrong type, which is the defect this whole cast rule exists to prevent.
func isAddressType(t *sema.Type) bool {
	return t != nil && (t.Kind == sema.TypePtr || t.Kind == sema.TypeRef)
}

// numericConvert inserts the LLVM instruction that converts the scalar value
// val from the numeric type from to the numeric type to, and returns the
// converted register. val is returned unchanged when no conversion is needed:
// the types are equal, the widths already match, or the pair is not a
// scalar-numeric one (a reference, a string, a struct value...).
//
// It is the single place that knows the conversion opcodes, so the implicit
// promotions of arithmetic (sema.BinaryExpr.OperandTy) cannot drift from an
// explicit cast: `f32 + f64` widens the f32 operand with fpext exactly as
// `x as f64` does. Before this helper the promotions went through coerce,
// which handled integers only, so `1.5f32 + 2.5` emitted `fadd double` with a
// float operand and llc rejected the module
// ("'%ld.3' defined with type 'float' but expected 'double'").
func (e *Emitter) numericConvert(val, prefix string, from, to *sema.Type) string {
	if from == nil || to == nil || from == to {
		return val
	}
	// `char` is stored as the signed 32-bit integer that holds a code point
	// (llvmType(TypeChar) is "i32"), but sema models it as its own kind so
	// Type.IsInteger() is false for it. Every integer conversion below has to
	// see a char operand as an integer of that width, otherwise `65u8 as char`
	// remains an i8 and is stored into the i32 slot of the char, which
	// `./kova check` accepts and llc rejects
	// ("'%ld.3' defined with type 'i8' but expected 'i32'" on
	// `store i32 %ld.3, i32* %v.2`); `67i64 as char` and a float source fail
	// the same way, while `66i32 as char` works only because the widths
	// happen to match.
	if isIntegerWidth(from) && isIntegerWidth(to) {
		if from.Size == to.Size {
			return val
		}
		reg := e.fresh(prefix)
		if from.Size < to.Size {
			// Widen: sign-extend a signed source, zero-extend an unsigned one,
			// so the wider value keeps the source's numeric value.
			if from.IsSigned() {
				e.emitf("%s = sext %s %s to %s", reg, e.llvmType(from), val, e.llvmType(to))
			} else {
				e.emitf("%s = zext %s %s to %s", reg, e.llvmType(from), val, e.llvmType(to))
			}
		} else {
			e.emitf("%s = trunc %s %s to %s", reg, e.llvmType(from), val, e.llvmType(to))
		}
		return reg
	}
	if isIntegerWidth(from) && to.IsFloat() {
		// Only an unsigned source is zero-extended: uitofp reads the payload as
		// 0..2^n, sitofp as -2^(n-1)..2^(n-1). Using sitofp for both turned a
		// `u8` payload of 200 into -56 - the same bits, the wrong number.
		reg := e.fresh(prefix)
		op := "sitofp"
		if !from.IsSigned() {
			op = "uitofp"
		}
		e.emitf("%s = %s %s %s to %s", reg, op, e.llvmType(from), val, e.llvmType(to))
		return reg
	}
	if from.IsFloat() && isIntegerWidth(to) {
		reg := e.fresh(prefix)
		op := "fptosi"
		if !to.IsSigned() {
			op = "fptoui"
		}
		e.emitf("%s = %s %s %s to %s", reg, op, e.llvmType(from), val, e.llvmType(to))
		return reg
	}
	if from.IsFloat() && to.IsFloat() {
		if from.Size == to.Size {
			return val
		}
		reg := e.fresh(prefix)
		if from.Size < to.Size {
			e.emitf("%s = fpext %s %s to %s", reg, e.llvmType(from), val, e.llvmType(to))
		} else {
			e.emitf("%s = fptrunc %s %s to %s", reg, e.llvmType(from), val, e.llvmType(to))
		}
		return reg
	}
	// Pointer conversions. An address is an integer of pointer width, so
	// `p as usize` is ptrtoint and `0 as *u8` is inttoptr. Without them the
	// address was handed to a store of the target type unchanged, and llc
	// rejected the module ("'%ld.5' defined with type 'ptr' but expected
	// 'i64'"), which left no way to test a malloc/mmap result against 0 - the
	// one check a libc-only program needs, since `*u8 == *u8` is not a
	// supported comparison. Both spellings of an address are covered
	// (isAddressType): a reference `&T` is emitted as a pointer too, and
	// leaving it out is what let `(&n) as i32` pass `check` and fail here.
	if isAddressType(from) && to.IsInteger() {
		reg := e.fresh(prefix)
		if to.Size >= 8 {
			e.emitf("%s = ptrtoint %s %s to %s", reg, e.llvmType(from), val, e.llvmType(to))
			return reg
		}
		wide := e.fresh(prefix)
		e.emitf("%s = ptrtoint %s %s to i64", wide, e.llvmType(from), val)
		e.emitf("%s = trunc i64 %s to %s", reg, wide, e.llvmType(to))
		return reg
	}
	// Pointer-to-pointer conversion: a bitcast. This is what reinterprets a
	// block of raw bytes as a typed header (`p as *GcHeader`), which a runtime
	// written in Kova needs on every allocation it manages. Without it the
	// value was handed on unchanged, and llc rejected the module because the
	// register's type (`i8*`) did not match the declared type (`%GcHeader*`).
	if isAddressType(from) && isAddressType(to) {
		if e.llvmType(from) == e.llvmType(to) {
			return val
		}
		reg := e.fresh(prefix)
		e.emitf("%s = bitcast %s %s to %s", reg, e.llvmType(from), val, e.llvmType(to))
		return reg
	}
	if from.IsInteger() && isAddressType(to) {
		addr := val
		if from.Size < 8 {
			addr = e.fresh(prefix)
			e.emitf("%s = zext %s %s to i64", addr, e.llvmType(from), val)
		}
		reg := e.fresh(prefix)
		e.emitf("%s = inttoptr i64 %s to %s", reg, addr, e.llvmType(to))
		return reg
	}
	return val
}

// coerce inserts a conversion if necessary. It is the implicit counterpart of
// numericConvert: same conversions, named "coerce" so a promotion is
// distinguishable from an explicit cast in the emitted IR.
func (e *Emitter) coerce(val string, from, to *sema.Type) string {
	if from == nil || to == nil || from == to {
		return val
	}
	return e.numericConvert(val, "coerce", from, to)
}

// ptrIndex widens an index expression's value to the integer type every
// getelementptr index operand uses in this backend (i64), and returns the
// value unchanged when no conversion is needed.
//
// The default integer type is i32, so the ordinary spelling of an index
//
//	let v = [10, 20, 30]; let i = 1; v[i]
//
// lowered the index as an i32 register while the GEP asked for an i64 operand,
// and llc rejected the module with "'%ld.8' defined with type 'i32' but
// expected 'i64'". The same hole existed for a string/slice index (`s[k]`) and
// for the address path behind `v[i] = x` (lowerAddr), so all of them call this
// helper.
//
// An i64-sized index type (i64/u64/isize/usize) needs no conversion: it is
// already an i64 at the LLVM level. A non-integer index has no meaning and is
// rejected by the checker (checkIndex); passing it through here merely keeps
// the emitter from inventing a conversion for an already-diagnosed program. An
// inline constant index (`v[2]` lowers to the literal text "2") is already a
// legal i64 GEP operand and must not be turned into a `sext` instruction.
func (e *Emitter) ptrIndex(idx string, idxTy *sema.Type) string {
	if idxTy == nil || !idxTy.IsInteger() {
		return idx
	}
	if e.llvmType(idxTy) == "i64" {
		return idx
	}
	if !strings.HasPrefix(idx, "%") {
		return idx
	}
	return e.coerce(idx, idxTy, e.prog.Types.I64)
}

// emitStrIndexBoundsCheck branches to a loud runtime failure when idx is not a
// valid byte offset into a string whose byte length is lenReg, and continues in
// a fresh block otherwise.
//
// The string's length is known at the point of the index expression, so an
// out-of-range `s[i]` does not have to be a read past the end of the buffer:
// the comparison is unsigned, so a negative index (which is not a valid offset
// in this language) is rejected by the same test. The failure path calls the
// runtime's kova_panic and exits, which is the shape the emitter already uses
// for a non-exhaustive match (emitUnmatchedMatchTrap) and for `unwrap` on
// None/Err, instead of handing the program whatever byte followed the buffer.
//
// Only the string case is checked here: array and slice indexing keep their
// existing lowering.
func (e *Emitter) emitStrIndexBoundsCheck(idx, lenReg string, span diagnostics.Span) {
	if e.cur == nil || e.cur.curBB == nil {
		return
	}
	e.freshId++
	failLabel := fmt.Sprintf("sidx_fail%d", e.freshId)
	e.freshId++
	okLabel := fmt.Sprintf("sidx_ok%d", e.freshId)
	oob := e.fresh("sidx.oob")
	e.emitf("%s = icmp uge i64 %s, %s", oob, idx, lenReg)
	e.emitf("br i1 %s, label %%%s, label %%%s", oob, failLabel, okLabel)
	e.newBB(failLabel)
	msg := e.internTrapString(fmt.Sprintf(
		"string index out of range at %s: the index is not a valid byte offset into the string",
		formatTrapSpan(span)))
	e.emitf("call void @kova_panic(i8* %s)", msg)
	e.emitf("call void @exit(i32 1) noreturn")
	e.emitf("unreachable")
	e.newBB(okLabel)
}

// emitNullTrap branches to a loud runtime failure when ptr is null and continues
// in a fresh block otherwise, leaving the non-null pointer for the caller to use.
//
// A runtime helper that reports "absent" by returning a null pointer (rather
// than by a value the caller can test) must not be dereferenced unchecked: the
// emitter used to load straight through the pointer, so a `HashMap.get` of a
// key the map does not contain died with SIGSEGV, exit 255 and no output at
// all. The message names the rule and the call site, so the failure reads as a
// program error instead of a crash.
func (e *Emitter) emitNullTrap(ptr string, span diagnostics.Span, format string, args ...any) {
	if e.cur == nil || e.cur.curBB == nil {
		return
	}
	e.freshId++
	failLabel := fmt.Sprintf("null_fail%d", e.freshId)
	e.freshId++
	okLabel := fmt.Sprintf("null_ok%d", e.freshId)
	isNull := e.fresh("null.is")
	e.emitf("%s = icmp eq i8* %s, null", isNull, ptr)
	e.emitf("br i1 %s, label %%%s, label %%%s", isNull, failLabel, okLabel)
	e.newBB(failLabel)
	msg := e.internTrapString(fmt.Sprintf(format, args...))
	e.emitf("call void @kova_panic(i8* %s)", msg)
	e.emitf("call void @exit(i32 1) noreturn")
	e.emitf("unreachable")
	e.newBB(okLabel)
}

func (e *Emitter) lowerBinary(v *sema.BinaryExpr) string {
	lty := v.L.Type()
	rty := v.R.Type()
	// String operands are structs at the LLVM level ({ i8*, i64 } for `&str`,
	// { i8*, i64, i64 } for `String`), so the numeric lowering below would
	// emit `add`/`icmp`/`fcmp` on a struct - invalid IR that llc rejects
	// ("icmp requires integer operands"), and for `+` it emitted no
	// instruction at all ("use of undefined value"). `+` allocates a fresh
	// buffer and yields an owned String; the comparison operators use the
	// runtime byte-comparison helpers, exactly like a string literal pattern
	// (emitLitPatternCond) and the comptime evaluator (pkg/meta) already do.
	if isStringTy(lty) && isStringTy(rty) {
		switch v.Op {
		case "+", "==", "!=", "<", ">", "<=", ">=":
			// `+` allocates the result and the comparisons read both operands,
			// so an operand the expression *built* (`"pre-" + label(i)`) is
			// released as soon as the operator has consumed it. The result of
			// `+` is a fresh String and carries its own reference, so releasing
			// the operands cannot touch it; a comparison returns a bool.
			mark := e.tempMark()
			l := e.lowerExpr(v.L)
			e.noteArgTemp(v.L)
			r := e.lowerExpr(v.R)
			e.noteArgTemp(v.R)
			res := e.lowerStringBinary(v.Op, l, lty, r, rty)
			e.releaseCallTemps(mark, v.Ty)
			return res
		}
	}
	// Raw-pointer arithmetic: `p + n` and `p - n` are element-scaled address
	// calculations - sema types only a pointer-left/integer-right pair this
	// way - so they lower to a GEP, which scales the index by the pointee's
	// size. Emitting an `add` instead would move by bytes and hand the load a
	// misaligned address; that is why the checker, not the emitter, decides
	// the shape and records the pointer as the operand type.
	if (v.Op == "+" || v.Op == "-") && lty != nil && lty.Kind == sema.TypePtr &&
		rty != nil && rty.IsInteger() {
		base := e.lowerExpr(v.L)
		idx := e.lowerExpr(v.R)
		// The GEP index is an i64. A narrow index is widened to it, signed
		// or unsigned by its own kind, so `p + -1` steps back one element.
		if rty.Size < 8 {
			wide := e.fresh("idx")
			ext := "zext"
			if rty.IsSigned() {
				ext = "sext"
			}
			e.emitf("%s = %s %s %s to i64", wide, ext, e.llvmType(rty), idx)
			idx = wide
		}
		if v.Op == "-" {
			neg := e.fresh("negidx")
			e.emitf("%s = sub i64 0, %s", neg, idx)
			idx = neg
		}
		reg := e.fresh("ptraddr")
		e.emitf("%s = getelementptr inbounds %s, %s %s, i64 %s",
			reg, e.llvmType(lty.Elem), e.llvmType(lty), base, idx)
		return reg
	}
	l := e.lowerExpr(v.L)
	r := e.lowerExpr(v.R)
	// Both operands are computed in the common operand type the checker chose
	// (sema.operandType), so `a: i32 + b: i64` promotes the i32 side and emits
	// an i64 add instead of an i32 add whose result was then stored as i64
	// (which llc rejected: "'%tmp.8' defined with type 'i32' but expected
	// 'i64'"). The same promotion applies to comparisons, where truncating the
	// wider side used to silently compare the wrong values.
	//
	// When the checker recorded no operand type - the boolean operators, or an
	// operand pair with no common numeric type - the left operand's type is
	// used, which is what this emitter has always done.
	ty := v.OperandTy
	if ty == nil {
		ty = lty
	}
	if lty != nil && lty != ty {
		l = e.coerce(l, lty, ty)
	}
	if rty != nil && rty != ty {
		r = e.coerce(r, rty, ty)
	}
	lt := e.llvmType(ty)
	// The ten arithmetic/bitwise operators go through emitArithOp, which
	// compound assignment (`x += 1`) uses as well, so the two positions cannot
	// disagree about which instruction a type gets.
	switch v.Op {
	case "+", "-", "*", "/", "%", "&", "|", "^", "<<", ">>":
		if res, ok := e.emitArithOp(v.Op, l, r, ty); ok {
			return res
		}
		// No instruction for this pair - `%` on a float, `+` on a struct. The
		// checker accepts those operand types (chapter 11 of the specification
		// records the gap), so the module is malformed rather than merely
		// unlowerable, and returning a register nothing defines keeps that
		// failure where it was: llc rejects the module by name. Inventing a
		// value here would turn "this cannot be compiled" into "this compiles
		// to something else", which is the worse of the two.
		return e.fresh("tmp")
	}
	reg := e.fresh("tmp")
	switch v.Op {
	case "==":
		switch {
		case ty.IsFloat():
			// A float is compared in the float domain. `oeq` is the ordered
			// comparison, so NaN != NaN answers false, which is what `==` means;
			// `icmp eq double %a, %b` is not a typo llc forgives, it is invalid
			// IR ("icmp requires integer operands"), so every `f32 == f32` used
			// to fail at link time.
			e.emitf("%s = fcmp oeq %s %s, %s", reg, lt, l, r)
		case ty.IsBool():
			e.emitf("%s = icmp eq i1 %s, %s", reg, l, r)
		default:
			e.emitf("%s = icmp eq %s %s, %s", reg, lt, l, r)
		}
	case "!=":
		if ty.IsFloat() {
			// `une` is "unordered or not equal": a NaN is not equal to anything,
			// itself included, so it answers true here and `one` would not.
			e.emitf("%s = fcmp une %s %s, %s", reg, lt, l, r)
			break
		}
		e.emitf("%s = icmp ne %s %s, %s", reg, lt, l, r)
	case "<":
		if ty.IsSigned() || ty.Kind == sema.TypeChar {
			e.emitf("%s = icmp slt %s %s, %s", reg, lt, l, r)
		} else if ty.IsInteger() {
			e.emitf("%s = icmp ult %s %s, %s", reg, lt, l, r)
		} else {
			e.emitf("%s = fcmp olt %s %s, %s", reg, lt, l, r)
		}
	case ">":
		if ty.IsSigned() || ty.Kind == sema.TypeChar {
			e.emitf("%s = icmp sgt %s %s, %s", reg, lt, l, r)
		} else if ty.IsInteger() {
			e.emitf("%s = icmp ugt %s %s, %s", reg, lt, l, r)
		} else {
			e.emitf("%s = fcmp ogt %s %s, %s", reg, lt, l, r)
		}
	case "<=":
		if ty.IsSigned() || ty.Kind == sema.TypeChar {
			e.emitf("%s = icmp sle %s %s, %s", reg, lt, l, r)
		} else if ty.IsInteger() {
			e.emitf("%s = icmp ule %s %s, %s", reg, lt, l, r)
		} else {
			e.emitf("%s = fcmp ole %s %s, %s", reg, lt, l, r)
		}
	case ">=":
		if ty.IsSigned() || ty.Kind == sema.TypeChar {
			e.emitf("%s = icmp sge %s %s, %s", reg, lt, l, r)
		} else if ty.IsInteger() {
			e.emitf("%s = icmp uge %s %s, %s", reg, lt, l, r)
		} else {
			e.emitf("%s = fcmp oge %s %s, %s", reg, lt, l, r)
		}
	case "&&":
		// v1: emit a simple `and` (not short-circuit) for simplicity
		e.emitf("%s = and i1 %s, %s", reg, l, r)
	case "||":
		e.emitf("%s = or i1 %s, %s", reg, l, r)
	default:
		// fallback: return l
		return l
	}
	return reg
}

// emitArithOp emits the instruction for one of the ten arithmetic/bitwise
// operators over two operands already computed in type ty, and reports whether
// it emitted one. `op` is the bare operator (`"+"`, not `"+="`).
//
// Two positions apply the same operator to a value of the same type: a binary
// expression (`a + b`) and a compound assignment (`a += b`, which is `a = a + b`
// over the value the place already holds). They share this table so a type can
// never get an instruction in one position and none in the other - which is
// exactly how `x += 1` came to store `1`: the assignment lowering never applied
// the operator at all, so the half that decides the instruction had nothing to
// disagree with.
//
// false means the pair has no instruction: `%` and the shifts are defined for
// integers, `&`, `|`, `^` for integers and `bool`, `+ - * /` for integers and
// floats. The caller decides what that means - the checker has already rejected
// such a pair in a compound store, so only a plain binary expression can reach
// it, and that is the checker gap chapter 11 records.
func (e *Emitter) emitArithOp(op, l, r string, ty *sema.Type) (string, bool) {
	if ty == nil {
		return "", false
	}
	lt := e.llvmType(ty)
	reg := e.fresh("tmp")
	switch op {
	case "+", "-", "*", "/":
		var prefix string
		switch op {
		case "+":
			prefix = "add"
		case "-":
			prefix = "sub"
		case "*":
			prefix = "mul"
		case "/":
			prefix = "div"
		}
		if ty.IsInteger() {
			if op == "/" {
				if ty.IsSigned() {
					prefix = "sdiv"
				} else {
					prefix = "udiv"
				}
			}
			e.emitf("%s = %s %s %s, %s", reg, prefix, lt, l, r)
			return reg, true
		}
		if ty.IsFloat() {
			e.emitf("%s = f%s %s %s, %s", reg, prefix, lt, l, r)
			return reg, true
		}
		return "", false
	case "%":
		if !ty.IsInteger() {
			return "", false
		}
		if ty.IsSigned() {
			e.emitf("%s = srem %s %s, %s", reg, lt, l, r)
		} else {
			e.emitf("%s = urem %s %s, %s", reg, lt, l, r)
		}
		return reg, true
	case "&", "|", "^":
		// `bool` carries these too: `a & b` on two `i1` values is `and i1`,
		// which is how the old unconditional emission behaved for them and
		// what a mask over flags is written as.
		if !ty.IsInteger() && !ty.IsBool() {
			return "", false
		}
		instr := map[string]string{"&": "and", "|": "or", "^": "xor"}[op]
		e.emitf("%s = %s %s %s, %s", reg, instr, lt, l, r)
		return reg, true
	case "<<":
		// A shift count is an integer either way; the value shifted is what
		// has to be one.
		if !ty.IsInteger() && !ty.IsBool() {
			return "", false
		}
		e.emitf("%s = shl %s %s, %s", reg, lt, l, r)
		return reg, true
	case ">>":
		if !ty.IsInteger() && !ty.IsBool() {
			return "", false
		}
		if ty.IsSigned() {
			e.emitf("%s = ashr %s %s, %s", reg, lt, l, r)
		} else {
			e.emitf("%s = lshr %s %s, %s", reg, lt, l, r)
		}
		return reg, true
	}
	return "", false
}

func (e *Emitter) lowerUnary(v *sema.UnaryExpr) string {
	x := e.lowerExpr(v.X)
	reg := e.fresh("un")
	switch v.Op {
	case "-":
		ty := v.X.Type()
		if ty.IsInteger() {
			e.emitf("%s = sub %s 0, %s", reg, e.llvmType(ty), x)
		} else if ty.IsFloat() {
			e.emitf("%s = fneg %s %s", reg, e.llvmType(ty), x)
		}
	case "!":
		ty := v.X.Type()
		if ty.IsBool() {
			e.emitf("%s = xor i1 %s, true", reg, x)
		} else if ty.IsInteger() {
			e.emitf("%s = xor %s %s, -1", reg, e.llvmType(ty), x)
		}
	default:
		return x
	}
	return reg
}
