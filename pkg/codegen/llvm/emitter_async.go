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

// lowerDriveFuture emits the loop that polls a `{ poll, state }` future until it
// reports Ready, and returns the register holding the result pointer.
//
// This loop used to be the C function `kova_block_on`, and later a Kova one, but
// it was the last thing the emitted module needed from outside itself and all it
// did was this: call the poll function stored in the future, read the status the
// future wrote back (0 = Pending, 1 = Ready) and repeat until Ready. Emitting it
// here means a future needs no runtime entry point at all - the protocol is the
// struct layout, which the emitter already owns.
//
// The iteration bound is the C version's, and so are the message and the abort:
// a future that never becomes Ready is a bug in the program, and hanging is the
// one outcome that leaves the user nothing to read.
func (e *Emitter) lowerDriveFuture(futReg, futLL, prefix string) string {
	pollFn := e.fresh(prefix + ".poll")
	e.emitf("%s = extractvalue %s %s, 0", pollFn, futLL, futReg)
	state := e.fresh(prefix + ".state")
	e.emitf("%s = extractvalue %s %s, 1", state, futLL, futReg)
	// The status out-parameter. An alloca, so it is hoisted to the entry block
	// (see emitf) and one slot serves every iteration.
	statusSlot := e.fresh(prefix + ".status")
	e.emitf("%s = alloca i32", statusSlot)
	e.emitf("store i32 0, i32* %s", statusSlot)
	itersSlot := e.fresh(prefix + ".iters")
	e.emitf("%s = alloca i32", itersSlot)
	e.emitf("store i32 0, i32* %s", itersSlot)

	// Labels get numeric suffixes from freshId, like the assert lowering, so two
	// drivers in one function cannot collide.
	e.freshId++
	pollLabel := fmt.Sprintf("%s_poll%d", prefix, e.freshId)
	e.freshId++
	againLabel := fmt.Sprintf("%s_again%d", prefix, e.freshId)
	e.freshId++
	readyLabel := fmt.Sprintf("%s_ready%d", prefix, e.freshId)
	e.freshId++
	stuckLabel := fmt.Sprintf("%s_stuck%d", prefix, e.freshId)

	e.emitf("br label %%%s", pollLabel)
	e.cur.curBB.terminated = true

	e.newBB(pollLabel)
	res := e.fresh(prefix + ".res")
	e.emitf("%s = call i8* %s(i8* %s, i32* %s)", res, pollFn, state, statusSlot)
	status := e.fresh(prefix + ".sv")
	e.emitf("%s = load i32, i32* %s", status, statusSlot)
	ready := e.fresh(prefix + ".ready")
	e.emitf("%s = icmp eq i32 %s, 1", ready, status)
	e.emitf("br i1 %s, label %%%s, label %%%s", ready, readyLabel, againLabel)
	e.cur.curBB.terminated = true

	// A Pending future is polled again, but only so many times: the bound turns a
	// future that never completes into a diagnostic instead of a hang.
	e.newBB(againLabel)
	n := e.fresh(prefix + ".n")
	e.emitf("%s = load i32, i32* %s", n, itersSlot)
	n1 := e.fresh(prefix + ".n1")
	e.emitf("%s = add i32 %s, 1", n1, n)
	e.emitf("store i32 %s, i32* %s", n1, itersSlot)
	inBound := e.fresh(prefix + ".bound")
	e.emitf("%s = icmp slt i32 %s, 1000000", inBound, n1)
	e.emitf("br i1 %s, label %%%s, label %%%s", inBound, pollLabel, stuckLabel)
	e.cur.curBB.terminated = true

	e.newBB(stuckLabel)
	msg := "kova: block_on exceeded iteration bound\n"
	msgPtr := e.internTrapString(msg)
	e.emitf("call i64 @write(i32 2, i8* %s, i64 %d)", msgPtr, len(msg))
	e.emitf("call void @abort()")
	e.emitf("unreachable")
	e.cur.curBB.terminated = true

	e.newBB(readyLabel)
	return res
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
