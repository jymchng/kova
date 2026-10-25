package llvm

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/kova/kova-compiler/pkg/sema"
)

// ---- Async helpers ----

// asyncLocalCollector walks an AST block collecting all LocalVar bindings
// that need to be promoted to state-struct fields. We conservatively
// promote every local declared with `let`; proper liveness analysis
// (only promote locals live across an await point) is a future optimization.
type asyncLocalCollector struct {
	locals []*sema.LocalVar
	seen   map[*sema.LocalVar]bool
}

func (c *asyncLocalCollector) walkBlock(b *sema.Block) {
	if b == nil {
		return
	}
	for _, s := range b.Stmts {
		c.walkStmt(s)
	}
	if b.Expr != nil {
		c.walkExpr(b.Expr)
	}
}

func (c *asyncLocalCollector) walkStmt(s sema.Stmt) {
	switch v := s.(type) {
	case *sema.LetStmt:
		if v.Var != nil && !c.seen[v.Var] {
			c.seen[v.Var] = true
			c.locals = append(c.locals, v.Var)
		}
		if v.Init != nil {
			c.walkExpr(v.Init)
		}
	case *sema.ExprStmt:
		c.walkExpr(v.X)
	case *sema.ReturnStmt:
		if v.Value != nil {
			c.walkExpr(v.Value)
		}
	case *sema.BreakStmt:
		if v.Value != nil {
			c.walkExpr(v.Value)
		}
	case *sema.AssignStmt:
		c.walkExpr(v.Target)
		c.walkExpr(v.Value)
	case *sema.IfStmt:
		c.walkExpr(v.Cond)
		c.walkBlock(v.Then)
		c.walkBlock(v.Else)
	case *sema.WhileStmt:
		c.walkExpr(v.Cond)
		c.walkBlock(v.Body)
	case *sema.LoopStmt:
		c.walkBlock(v.Body)
	case *sema.ForStmt:
		if v.Range != nil {
			c.walkExpr(v.Range.Lo)
			c.walkExpr(v.Range.Hi)
		} else {
			c.walkExpr(v.Iter)
		}
		c.walkBlock(v.Body)
	case *sema.MatchStmt:
		c.walkExpr(v.Scrutinee)
		for _, a := range v.Arms {
			c.walkBlock(a.Body)
		}
	}
}

func (c *asyncLocalCollector) walkExpr(ex sema.Expr) {
	switch v := ex.(type) {
	case *sema.VarExpr:
		// no-op
	case *sema.BinaryExpr:
		c.walkExpr(v.L)
		c.walkExpr(v.R)
	case *sema.UnaryExpr:
		c.walkExpr(v.X)
	case *sema.CallExpr:
		for _, a := range v.Args {
			c.walkExpr(a)
		}
	case *sema.MethodCallExpr:
		c.walkExpr(v.Recv)
		for _, a := range v.Args {
			c.walkExpr(a)
		}
	case *sema.FieldExpr:
		c.walkExpr(v.Recv)
	case *sema.IndexExpr:
		c.walkExpr(v.Recv)
		c.walkExpr(v.Idx)
	case *sema.SliceExpr:
		c.walkExpr(v.Recv)
		c.walkExpr(v.Lo)
		c.walkExpr(v.Hi)
		c.walkExpr(v.Step)
	case *sema.RefExpr:
		c.walkExpr(v.Inner)
	case *sema.DerefExpr:
		c.walkExpr(v.Inner)
	case *sema.ArrayLit:
		for _, el := range v.Elems {
			c.walkExpr(el)
		}
		if v.RepeatVal != nil {
			c.walkExpr(v.RepeatVal)
		}
	case *sema.TupleLit:
		for _, el := range v.Elems {
			c.walkExpr(el)
		}
	case *sema.StructLit:
		for _, f := range v.Fields {
			c.walkExpr(f.Value)
		}
	case *sema.CastExpr:
		c.walkExpr(v.X)
	case *sema.IfExpr:
		c.walkExpr(v.Cond)
		c.walkBlock(v.Then)
		c.walkBlock(v.Else)
	case *sema.BlockExpr:
		c.walkBlock(v.Block)
	case *sema.ForExpr:
		// A `for` value's body runs inside the loop, so an `await` in it still
		// makes the enclosing function async.
		if v.Loop != nil {
			c.walkExpr(v.Loop.Iter)
			if v.Loop.Range != nil {
				c.walkExpr(v.Loop.Range.Lo)
				c.walkExpr(v.Loop.Range.Hi)
				c.walkExpr(v.Loop.Range.Step)
			}
			c.walkBlock(v.Loop.Body)
		}
	case *sema.MatchExpr:
		c.walkExpr(v.Scrutinee)
		for _, a := range v.Arms {
			c.walkBlock(a.Body)
		}
	case *sema.InterpExpr:
		for _, p := range v.Parts {
			if p.IsExpr {
				c.walkExpr(p.Expr)
			}
		}
	case *sema.AwaitExpr:
		c.walkExpr(v.Inner)
	case *sema.BuiltinExpr:
		for _, a := range v.Args {
			c.walkExpr(a)
		}
	}
}

// countAwaits returns the number of await expressions in a block (recursively).
func countAwaits(b *sema.Block) int {
	if b == nil {
		return 0
	}
	n := 0
	for _, s := range b.Stmts {
		n += countAwaitsStmt(s)
	}
	if b.Expr != nil {
		n += countAwaitsExpr(b.Expr)
	}
	return n
}

func countAwaitsStmt(s sema.Stmt) int {
	switch v := s.(type) {
	case *sema.LetStmt:
		return countAwaitsExpr(v.Init)
	case *sema.ExprStmt:
		return countAwaitsExpr(v.X)
	case *sema.ReturnStmt:
		return countAwaitsExpr(v.Value)
	case *sema.BreakStmt:
		return countAwaitsExpr(v.Value)
	case *sema.AssignStmt:
		return countAwaitsExpr(v.Target) + countAwaitsExpr(v.Value)
	case *sema.IfStmt:
		return countAwaitsExpr(v.Cond) + countAwaits(v.Then) + countAwaits(v.Else)
	case *sema.WhileStmt:
		return countAwaitsExpr(v.Cond) + countAwaits(v.Body)
	case *sema.LoopStmt:
		return countAwaits(v.Body)
	case *sema.ForStmt:
		if v.Range != nil {
			return countAwaitsExpr(v.Range.Lo) + countAwaitsExpr(v.Range.Hi) + countAwaits(v.Body)
		}
		return countAwaitsExpr(v.Iter) + countAwaits(v.Body)
	case *sema.MatchStmt:
		n := countAwaitsExpr(v.Scrutinee)
		for _, a := range v.Arms {
			n += countAwaits(a.Body)
		}
		return n
	}
	return 0
}

func countAwaitsExpr(ex sema.Expr) int {
	if ex == nil {
		return 0
	}
	switch v := ex.(type) {
	case *sema.AwaitExpr:
		return 1 + countAwaitsExpr(v.Inner)
	case *sema.BinaryExpr:
		return countAwaitsExpr(v.L) + countAwaitsExpr(v.R)
	case *sema.UnaryExpr:
		return countAwaitsExpr(v.X)
	case *sema.CallExpr:
		n := 0
		for _, a := range v.Args {
			n += countAwaitsExpr(a)
		}
		return n
	case *sema.MethodCallExpr:
		n := countAwaitsExpr(v.Recv)
		for _, a := range v.Args {
			n += countAwaitsExpr(a)
		}
		return n
	case *sema.FieldExpr:
		return countAwaitsExpr(v.Recv)
	case *sema.IndexExpr:
		return countAwaitsExpr(v.Recv) + countAwaitsExpr(v.Idx)
	case *sema.SliceExpr:
		return countAwaitsExpr(v.Recv) + countAwaitsExpr(v.Lo) + countAwaitsExpr(v.Hi) + countAwaitsExpr(v.Step)
	case *sema.RefExpr, *sema.DerefExpr:
		inner := ex.(sema.Expr)
		_ = inner
		if r, ok := ex.(*sema.RefExpr); ok {
			return countAwaitsExpr(r.Inner)
		}
		if d, ok := ex.(*sema.DerefExpr); ok {
			return countAwaitsExpr(d.Inner)
		}
	case *sema.ArrayLit:
		n := 0
		for _, el := range v.Elems {
			n += countAwaitsExpr(el)
		}
		return n
	case *sema.TupleLit:
		n := 0
		for _, el := range v.Elems {
			n += countAwaitsExpr(el)
		}
		return n
	case *sema.StructLit:
		n := 0
		for _, f := range v.Fields {
			n += countAwaitsExpr(f.Value)
		}
		return n
	case *sema.CastExpr:
		return countAwaitsExpr(v.X)
	case *sema.IfExpr:
		return countAwaitsExpr(v.Cond) + countAwaits(v.Then) + countAwaits(v.Else)
	case *sema.BlockExpr:
		return countAwaits(v.Block)
	case *sema.ForExpr:
		if v.Loop == nil {
			return 0
		}
		n := countAwaits(v.Loop.Body)
		if v.Loop.Range != nil {
			n += countAwaitsExpr(v.Loop.Range.Lo) + countAwaitsExpr(v.Loop.Range.Hi) + countAwaitsExpr(v.Loop.Range.Step)
		} else {
			n += countAwaitsExpr(v.Loop.Iter)
		}
		return n
	case *sema.MatchExpr:
		n := countAwaitsExpr(v.Scrutinee)
		for _, a := range v.Arms {
			n += countAwaits(a.Body)
		}
		return n
	case *sema.InterpExpr:
		n := 0
		for _, p := range v.Parts {
			if p.IsExpr {
				n += countAwaitsExpr(p.Expr)
			}
		}
		return n
	case *sema.BuiltinExpr:
		n := 0
		for _, a := range v.Args {
			n += countAwaitsExpr(a)
		}
		return n
	}
	return 0
}

// sizeOfStruct approximates the size of an LLVM struct given its field types.
// This is conservative: we sum field sizes rounded up to alignment.
func sizeOfStruct(fields []asyncField) int64 {
	var sz, align int64 = 0, 1
	for _, f := range fields {
		fsz, fal := llvmTypeSizeAlign(f.Ty)
		sz = (sz + fal - 1) &^ (fal - 1)
		sz += fsz
		if fal > align {
			align = fal
		}
	}
	sz = (sz + align - 1) &^ (align - 1)
	if sz == 0 {
		sz = 1
	}
	return sz
}

// llvmTypeSizeAlign returns the size and alignment of an LLVM type string.
// This is a simple approximation; complex types (structs, arrays) are
// handled by recursing where possible, with a conservative default.
func llvmTypeSizeAlign(ty string) (int64, int64) {
	switch ty {
	case "i1":
		return 1, 1
	case "i8":
		return 1, 1
	case "i16":
		return 2, 2
	case "i32":
		return 4, 4
	case "i64":
		return 8, 8
	case "half":
		return 2, 2
	case "float":
		return 4, 4
	case "double":
		return 8, 8
	case "i8*":
		return 8, 8
	case "void":
		return 0, 1
	}
	if strings.HasPrefix(ty, "{ ") || strings.HasPrefix(ty, "{") {
		// struct - approximate by summing component types
		// Strip the { } and split by ", "
		inner := strings.TrimSpace(ty)
		inner = strings.TrimPrefix(inner, "{")
		inner = strings.TrimSuffix(inner, "}")
		inner = strings.TrimSpace(inner)
		if inner == "" {
			return 0, 1
		}
		parts := splitTopLevel(inner, ',')
		var sz, align int64 = 0, 1
		for _, p := range parts {
			p = strings.TrimSpace(p)
			fsz, fal := llvmTypeSizeAlign(p)
			sz = (sz + fal - 1) &^ (fal - 1)
			sz += fsz
			if fal > align {
				align = fal
			}
		}
		sz = (sz + align - 1) &^ (align - 1)
		return sz, align
	}
	if strings.HasPrefix(ty, "[") {
		// [N x T] form
		inner := strings.TrimPrefix(ty, "[")
		idx := strings.Index(inner, " x ")
		if idx < 0 {
			return 8, 8
		}
		nStr := inner[:idx]
		elemTy := strings.TrimSpace(inner[idx+3:])
		elemTy = strings.TrimSuffix(elemTy, "]")
		n, _ := strconv.ParseInt(nStr, 10, 64)
		es, ea := llvmTypeSizeAlign(elemTy)
		return n * es, ea
	}
	if strings.HasSuffix(ty, "*") {
		// pointer
		return 8, 8
	}
	// Default: assume pointer-sized
	return 8, 8
}

// splitTopLevel splits a string on sep, but ignores separators inside
// nested { } or [ ].
func splitTopLevel(s string, sep byte) []string {
	var out []string
	depth := 0
	start := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch c {
		case '{', '[':
			depth++
		case '}', ']':
			depth--
		case sep:
			if depth == 0 {
				out = append(out, s[start:i])
				start = i + 1
			}
		}
	}
	out = append(out, s[start:])
	return out
}

// asyncVarAddr returns the LLVM register holding the address of an async
// local var. If we're inside an async poll function, the var is stored
// in the state struct; otherwise it's a stack alloca.
func (e *Emitter) asyncVarAddr(lv *sema.LocalVar) (string, bool) {
	if e.cur == nil || !e.cur.isAsync {
		return "", false
	}
	v, ok := e.cur.varSlots[lv]
	if !ok {
		return "", false
	}
	if !strings.HasPrefix(v, "field:") {
		// Not an async-style slot; fall back to sync code path.
		return v, false
	}
	// Parse field index
	idxStr := strings.TrimPrefix(v, "field:")
	idx, err := strconv.Atoi(idxStr)
	if err != nil {
		return "", false
	}
	addr := e.fresh("lvaddr")
	e.emitf("%s = getelementptr inbounds %s, i8* %s, i32 0, i32 %d",
		addr, e.cur.stateTyName, e.cur.stateParam, idx)
	return addr, true
}

// awaitPoint promotes an await expression to a state-machine transition.
// Returns the LLVM register holding the awaited value (when Ready).
// On Pending, the current poll function returns NULL with status=0.
func (e *Emitter) lowerAwaitExpr(v *sema.AwaitExpr) string {
	// Lower the inner expression to get the Future<T> value.
	fut := e.lowerExpr(v.Inner)
	futTy := v.Inner.Type()
	if futTy == nil || !futTy.IsFuture() {
		// Not a real future — fall back to identity (back-compat)
		return fut
	}
	// Extract poll_fn and state from the future struct
	pollFnReg := e.fresh("aw.poll")
	e.emitf("%s = extractvalue %s %s, 0", pollFnReg, e.llvmType(futTy), fut)
	futStateReg := e.fresh("aw.state")
	e.emitf("%s = extractvalue %s %s, 1", futStateReg, e.llvmType(futTy), fut)
	// Allocate a stack slot for the status output
	statusSlot := e.fresh("aw.status")
	e.emitf("%s = alloca i32", statusSlot)
	e.emitf("store i32 0, i32* %s", statusSlot)
	// Call the poll function: i8* poll(i8* state, i32* status_out)
	resPtr := e.fresh("aw.res")
	e.emitf("%s = call i8* %s(i8* %s, i32* %s)",
		resPtr, pollFnReg, futStateReg, statusSlot)
	// Load status
	statusVal := e.fresh("aw.sv")
	e.emitf("%s = load i32, i32* %s", statusVal, statusSlot)
	// Compare status to 1 (Ready)
	readyCmp := e.fresh("aw.ready")
	e.emitf("%s = icmp eq i32 %s, 1", readyCmp, statusVal)
	// Allocate await point counter
	awaitN := e.cur.awaitIdx
	e.cur.awaitIdx++
	readyLabel := fmt.Sprintf("aw_ready_%d", awaitN)
	pendingLabel := fmt.Sprintf("aw_pending_%d", awaitN)
	endLabel := fmt.Sprintf("aw_end_%d", awaitN)
	e.emitf("br i1 %s, label %%%s, label %%%s", readyCmp, readyLabel, pendingLabel)
	e.cur.curBB.terminated = true
	// Pending block: save state, return NULL with status=0
	e.newBB(pendingLabel)
	// Update state field to awaitN+1 (so next poll jumps to the resume point)
	stateAddr := e.fresh("aw.sdaddr")
	e.emitf("%s = getelementptr inbounds %s, i8* %s, i32 0, i32 0",
		stateAddr, e.cur.stateTyName, e.cur.stateParam)
	stateCast := e.fresh("aw.sdcast")
	e.emitf("%s = bitcast i8* %s to i32*", stateCast, stateAddr)
	e.emitf("store i32 %d, i32* %s", awaitN+1, stateCast)
	// Save the sub-future so we can resume it later.
	subAddr := e.fresh("aw.subaddr")
	// Find __sub_future field index
	subFieldIdx := -1
	for i, fld := range e.cur.stateFields {
		if fld.Name == "__sub_future" {
			subFieldIdx = i
			break
		}
	}
	if subFieldIdx >= 0 {
		e.emitf("%s = getelementptr inbounds %s, i8* %s, i32 0, i32 %d",
			subAddr, e.cur.stateTyName, e.cur.stateParam, subFieldIdx)
		// Cast to { i8* (i8*, i32*)*, i8* }*
		subCast := e.fresh("aw.subcast")
		e.emitf("%s = bitcast i8* %s to { i8* (i8*, i32*)*, i8* }*",
			subCast, subAddr)
		// Store { poll_fn, state }
		insReg := e.fresh("aw.ins")
		e.emitf("%s = insertvalue { i8* (i8*, i32*)*, i8* } undef, i8* (i8*, i32*)* %s, 0",
			insReg, pollFnReg)
		insReg2 := e.fresh("aw.ins2")
		e.emitf("%s = insertvalue { i8* (i8*, i32*)*, i8* } %s, i8* %s, 1",
			insReg2, insReg, futStateReg)
		e.emitf("store { i8* (i8*, i32*)*, i8* } %s, { i8* (i8*, i32*)*, i8* }* %s",
			insReg2, subCast)
	}
	e.emitf("store i32 0, i32* %%status_out")
	e.emitf("ret i8* null")
	e.cur.curBB.terminated = true
	// Ready block: extract the result from the sub-future's state and continue
	e.newBB(readyLabel)
	// The result is in the sub-future's state struct at its "result" field.
	// We need to load it via the returned pointer (resPtr).
	outTy := v.Ty
	if outTy == nil || outTy.Kind == sema.TypeUnit {
		// No payload to load; just branch to end
		e.emitf("br label %%%s", endLabel)
		e.cur.curBB.terminated = true
		e.newBB(endLabel)
		return "undef"
	}
	// Cast resPtr to <outTy>* and load
	outLL := e.llvmType(outTy)
	castReg := e.fresh("aw.rcast")
	e.emitf("%s = bitcast i8* %s to %s*", castReg, resPtr, outLL)
	valReg := e.fresh("aw.rval")
	e.emitf("%s = load %s, %s* %s", valReg, outLL, outLL, castReg)
	e.emitf("br label %%%s", endLabel)
	e.cur.curBB.terminated = true
	e.newBB(endLabel)
	return valReg
}

// lowerComprehension lowers [expr for x in iter if cond] to a Vec<T>.
// Emits: Vec::new + while loop over iterable + optional filter + push.
func (e *Emitter) lowerComprehension(v *sema.ComprehensionExpr) string {
	// Create the result Vec<T>
	vecReg := e.fresh("comp.vec")
	e.emitf("%s = insertvalue { i8*, i64, i64 } undef, i8* null, 0", vecReg)
	vecReg2 := e.fresh("comp.vec2")
	e.emitf("%s = insertvalue { i8*, i64, i64 } %s, i64 0, 1", vecReg2, vecReg)
	vecReg3 := e.fresh("comp.vec3")
	e.emitf("%s = insertvalue { i8*, i64, i64 } %s, i64 0, 2", vecReg3, vecReg2)
	// Store the vec on the stack so we can mutate it
	vecSlot := e.fresh("comp.slot")
	e.emitf("%s = alloca { i8*, i64, i64 }", vecSlot)
	e.emitf("store { i8*, i64, i64 } %s, { i8*, i64, i64 }* %s", vecReg3, vecSlot)

	// Determine iteration strategy based on iter type
	iterTy := v.Iter.Type()
	if iterTy == nil {
		return "undef"
	}
	// Allocate loop counter
	iSlot := e.fresh("comp.i")
	e.emitf("%s = alloca i64", iSlot)
	e.emitf("store i64 0, i64* %s", iSlot)

	// Get the iterable length
	var lenVal string
	switch iterTy.Kind {
	case sema.TypeArray:
		lenVal = strconv.Itoa(iterTy.Len)
	case sema.TypeVec:
		iterVal := e.lowerExpr(v.Iter)
		lv := e.fresh("comp.len")
		e.emitf("%s = extractvalue { i8*, i64, i64 } %s, 1", lv, iterVal)
		lenVal = lv
	default:
		// Fallback: treat as array
		lenVal = "0"
	}

	// For array iteration, pre-compute the array value and store it on the
	// stack BEFORE the loop, so we don't reallocate each iteration.
	arrSlotName := ""
	if iterTy.Kind == sema.TypeArray {
		iterVal := e.lowerExpr(v.Iter)
		arrSlotName = e.fresh("comp.arr")
		e.emitf("%s = alloca %s", arrSlotName, e.llvmType(iterTy))
		e.emitf("store %s %s, %s* %s", e.llvmType(iterTy), iterVal, e.llvmType(iterTy), arrSlotName)
	}

	// Loop header — use raw labels (no % prefix for BB labels)
	condLabel := fmt.Sprintf("comp.cond.%d", e.freshId+1)
	bodyLabel := fmt.Sprintf("comp.body.%d", e.freshId+2)
	endLabel := fmt.Sprintf("comp.end.%d", e.freshId+3)
	e.freshId += 3
	e.emitf("br label %%%s", condLabel)

	e.newBB(condLabel)
	iVal := e.fresh("comp.iv")
	e.emitf("%s = load i64, i64* %s", iVal, iSlot)
	cmpReg := e.fresh("comp.cmp")
	e.emitf("%s = icmp slt i64 %s, %s", cmpReg, iVal, lenVal)
	e.emitf("br i1 %s, label %%%s, label %%%s", cmpReg, bodyLabel, endLabel)
	e.cur.curBB.terminated = true

	// Loop body
	e.newBB(bodyLabel)
	// Get the i-th element
	var elemVal string
	switch iterTy.Kind {
	case sema.TypeArray:
		// Use the pre-allocated array slot
		elemLL := e.llvmType(iterTy.Elem)
		ptrReg := e.fresh("comp.eptr")
		e.emitf("%s = getelementptr inbounds %s, %s* %s, i64 0, i64 %s",
			ptrReg, e.llvmType(iterTy), e.llvmType(iterTy), arrSlotName, iVal)
		ldReg := e.fresh("comp.elem")
		e.emitf("%s = load %s, %s* %s", ldReg, elemLL, elemLL, ptrReg)
		elemVal = ldReg
	case sema.TypeVec:
		iterVal := e.lowerExpr(v.Iter)
		elemLL := e.llvmType(iterTy.Elem)
		elemSize, _ := llvmTypeSizeAlign(elemLL)
		if elemSize == 0 {
			elemSize = 1
		}
		dataReg := e.fresh("comp.data")
		e.emitf("%s = extractvalue { i8*, i64, i64 } %s, 0", dataReg, iterVal)
		ptrReg := e.fresh("comp.eptr")
		e.emitf("%s = call i8* @kova_vec_get(i8* %s, i64 %s, i64 %d, i64 %s)",
			ptrReg, dataReg, lenVal, elemSize, iVal)
		castReg := e.fresh("comp.ecast")
		e.emitf("%s = bitcast i8* %s to %s*", castReg, ptrReg, elemLL)
		ldReg := e.fresh("comp.elem")
		e.emitf("%s = load %s, %s* %s", ldReg, elemLL, elemLL, castReg)
		elemVal = ldReg
	}

	// Store element into loop variable slot
	if v.Var != nil {
		varSlot := e.fresh("comp.var")
		e.cur.varSlots[v.Var] = varSlot
		elemLL := e.llvmType(v.Var.Type)
		e.emitf("%s = alloca %s", varSlot, elemLL)
		e.emitf("store %s %s, %s* %s", elemLL, elemVal, elemLL, varSlot)
	}

	// Optional filter
	filterSkipLabel := ""
	if v.Filter != nil {
		filterVal := e.lowerExpr(v.Filter)
		filterSkipLabel = fmt.Sprintf("comp.skip.%d", e.freshId+1)
		pushLabel := fmt.Sprintf("comp.push.%d", e.freshId+2)
		e.freshId += 2
		e.emitf("br i1 %s, label %%%s, label %%%s", filterVal, pushLabel, filterSkipLabel)
		e.cur.curBB.terminated = true
		// Push block
		e.newBB(pushLabel)
	}

	// Evaluate the value expression and push
	valExpr := e.lowerExpr(v.Expr)
	// Push to the vec: call vec_push
	elemLL := e.llvmType(v.Expr.Type())
	elemSize, _ := llvmTypeSizeAlign(elemLL)
	if elemSize == 0 {
		elemSize = 1
	}
	dataAddr := e.fresh("comp.pd")
	e.emitf("%s = getelementptr inbounds { i8*, i64, i64 }, { i8*, i64, i64 }* %s, i32 0, i32 0", dataAddr, vecSlot)
	lenAddr := e.fresh("comp.pl")
	e.emitf("%s = getelementptr inbounds { i8*, i64, i64 }, { i8*, i64, i64 }* %s, i32 0, i32 1", lenAddr, vecSlot)
	capAddr := e.fresh("comp.pc")
	e.emitf("%s = getelementptr inbounds { i8*, i64, i64 }, { i8*, i64, i64 }* %s, i32 0, i32 2", capAddr, vecSlot)
	dataVal := e.fresh("comp.pdv")
	e.emitf("%s = load i8*, i8** %s", dataVal, dataAddr)
	// Allocate temp for the element
	elemSlot := e.fresh("comp.es")
	e.emitf("%s = alloca %s", elemSlot, elemLL)
	e.emitf("store %s %s, %s* %s", elemLL, valExpr, elemLL, elemSlot)
	elemCast := e.fresh("comp.ec")
	e.emitf("%s = bitcast %s* %s to i8*", elemCast, elemLL, elemSlot)
	newData := e.fresh("comp.nd")
	e.emitf("%s = call i8* @kova_vec_push(i8* %s, i64* %s, i64* %s, i64 %d, i8* %s)",
		newData, dataVal, lenAddr, capAddr, elemSize, elemCast)
	e.emitf("store i8* %s, i8** %s", newData, dataAddr)

	// Increment i
	incReg := e.fresh("comp.inc")
	e.emitf("%s = add i64 %s, 1", incReg, iVal)
	e.emitf("store i64 %s, i64* %s", incReg, iSlot)
	e.emitf("br label %%%s", condLabel)
	e.cur.curBB.terminated = true

	// Skip block (for filtered elements) — increments i and jumps back
	if filterSkipLabel != "" {
		e.newBB(filterSkipLabel)
		// Reload i (since iVal was from the cond block)
		iVal2 := e.fresh("comp.iv2")
		e.emitf("%s = load i64, i64* %s", iVal2, iSlot)
		incReg2 := e.fresh("comp.inc2")
		e.emitf("%s = add i64 %s, 1", incReg2, iVal2)
		e.emitf("store i64 %s, i64* %s", incReg2, iSlot)
		e.emitf("br label %%%s", condLabel)
		e.cur.curBB.terminated = true
	}

	// End block
	e.newBB(endLabel)
	// Load the final vec
	resultReg := e.fresh("comp.result")
	e.emitf("%s = load { i8*, i64, i64 }, { i8*, i64, i64 }* %s", resultReg, vecSlot)
	return resultReg
}
