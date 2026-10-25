package sema

// This file implements Kova's borrow checker — the component that enforces
// ownership and borrowing rules at compile time. The borrow checker tracks:
//
//   1. Moves: when a non-Copy value is assigned, passed by value, or returned,
//      the source variable is "moved" and can no longer be used.
//   2. Borrows: when a reference (&T or &mut T) is taken, the borrowed
//      variable enters a borrowed state. The "one mutable OR many shared"
//      rule is enforced.
//
// The borrow checker runs as a post-pass after type checking, walking the
// HIR and validating each expression and statement.

import (
        "fmt"

        "github.com/kova/kova-compiler/pkg/diagnostics"
)

// varState tracks the ownership state of a local variable.
type varState int

const (
        stateUninitialized varState = iota
        stateAlive
        stateMoved
        stateBorrowedShared // has 1+ active shared borrows
        stateBorrowedMut    // has 1 active mutable borrow
)

// borrowedRef records that a reference variable borrows another variable, so
// the borrow can be released when the reference goes out of scope.
type borrowedRef struct {
        target *LocalVar
        isMut  bool
}

// borrowChecker tracks move and borrow state for local variables within
// a single function body. It's created per-function and discarded after.
type borrowChecker struct {
        prog    *Program
        bag     *diagnostics.Bag
        curFn   *Function
        states  map[*LocalVar]varState
        // borrowCount tracks how many active borrows each variable has.
        borrowCount map[*LocalVar]int
        // mutBorrower tracks which variable holds the mutable borrow (if any).
        mutBorrower map[*LocalVar]bool
        // scopeStack tracks which variables are in scope for cleanup on scope exit.
        scopeStack [][]*LocalVar
        // borrowOf maps a reference variable to the variable it borrows, so
        // popScope can release exactly the borrows that scope created.
        borrowOf map[*LocalVar]borrowedRef
        // closureOf maps a local to the closures its value carries, so that a
        // closure escaping through a binding is recognised as the same escape
        // as one returned directly (see recordLocalClosure).
        closureOf map[*LocalVar][]*ClosureExpr
        // closureIn maps a local to the closures carried by *individual fields*
        // of the value it was built from, keyed by field name. closureOf answers
        // "does this local hold a closure anywhere?", which is what `return h`
        // needs, but it cannot answer `return h.f`: it knows only that *some*
        // field holds a closure, not which one. A field absent from the map
        // carries no closure, which is what keeps `return h.pad` accepted so the
        // per-field precision does not become a new false positive.
        closureIn map[*LocalVar]map[string][]*ClosureExpr
        // moveSite and borrowSite remember where the state a later error
        // complains about was established, so the diagnostic can point at both
        // the offending use and the move or borrow that caused it.
        moveSite   map[*LocalVar]diagnostics.Span
        borrowSite map[*LocalVar]diagnostics.Span
}

// newBorrowChecker creates a borrow checker for a function.
func newBorrowChecker(prog *Program, bag *diagnostics.Bag, fn *Function) *borrowChecker {
        return &borrowChecker{
                prog:        prog,
                bag:         bag,
                curFn:       fn,
                states:      make(map[*LocalVar]varState),
                borrowCount: make(map[*LocalVar]int),
                mutBorrower: make(map[*LocalVar]bool),
                borrowOf:    make(map[*LocalVar]borrowedRef),
                closureOf:   make(map[*LocalVar][]*ClosureExpr),
                closureIn:   make(map[*LocalVar]map[string][]*ClosureExpr),
                moveSite:    make(map[*LocalVar]diagnostics.Span),
                borrowSite:  make(map[*LocalVar]diagnostics.Span),
        }
}

// pushScope begins a new lexical scope.
func (bc *borrowChecker) pushScope() {
        bc.scopeStack = append(bc.scopeStack, nil)
}

// popScope ends the current lexical scope, releasing all borrows
// on variables declared in it.
func (bc *borrowChecker) popScope() {
        if len(bc.scopeStack) == 0 {
                return
        }
        scope := bc.scopeStack[len(bc.scopeStack)-1]
        bc.scopeStack = bc.scopeStack[:len(bc.scopeStack)-1]
        for _, lv := range scope {
                // A reference that dies here releases the borrow it held. Without
                // this, a borrow would last until the end of the function, so
                // `{ let r = &p; }` followed by `&mut p` would be rejected even
                // though no borrow is live at the second site. Releasing at scope
                // exit is the documented rule (PRD p1-02 section 8); releasing at
                // last use is the NLL refinement section 5 lists as a non-goal.
                ref, ok := bc.borrowOf[lv]
                if !ok {
                        continue
                }
                if ref.isMut {
                        bc.releaseBorrowMut(ref.target)
                } else {
                        bc.releaseBorrowShared(ref.target)
                }
        }
}

// releaseAutoRef ends the borrow that an auto-reference receiver took (see
// checker.receiverArgFor and RefExpr.IsAutoRef).
//
// A method call whose declared receiver is `&self` / `&mut self` is lowered
// with an inserted `&`/`&mut` on the receiver value, and that borrow is a
// temporary: it lasts for the call and no longer. Releasing it here is what
// makes `m.bump(); m.bump();` and `m.bump(); println(m.get())` legal - the
// lexical rule the checker otherwise applies (a borrow taken by an expression
// lasts until the enclosing scope closes) would reject the second statement for
// a borrow nobody holds any more. Only inserted auto-references are released;
// a written `(&mut m)` keeps the documented scope-exit rule.
func (bc *borrowChecker) releaseAutoRef(recv Expr) {
        ref, ok := recv.(*RefExpr)
        if !ok || !ref.IsAutoRef {
                return
        }
        ve, ok := ref.Inner.(*VarExpr)
        if !ok || ve.Var == nil {
                return
        }
        if ref.IsMut {
                bc.releaseBorrowMut(ve.Var)
        } else {
                bc.releaseBorrowShared(ve.Var)
        }
}

// declareVar registers a new local variable in the current scope.
func (bc *borrowChecker) declareVar(lv *LocalVar, initialized bool) {
        if initialized {
                bc.states[lv] = stateAlive
        } else {
                bc.states[lv] = stateUninitialized
        }
        if len(bc.scopeStack) > 0 {
                bc.scopeStack[len(bc.scopeStack)-1] = append(bc.scopeStack[len(bc.scopeStack)-1], lv)
        }
}

// isCopyType returns true if values of type t are Copy (never moved).
// Primitive types are Copy; structs and owning types are not.
func (bc *borrowChecker) isCopyType(t *Type) bool {
        if t == nil {
                return true
        }
        switch t.Kind {
        case TypeUnit, TypeBool, TypeI8, TypeI16, TypeI32, TypeI64, TypeISize,
                TypeU8, TypeU16, TypeU32, TypeU64, TypeUSize,
                TypeF16, TypeF32, TypeF64, TypeF128, TypeChar:
                return true
        case TypeRef, TypePtr:
                return true // references are Copy
        case TypeArray:
                return bc.isCopyType(t.Elem) // arrays of Copy are Copy
        case TypeTuple:
                // A tuple is Copy exactly when every field is: it is a value with
                // inline layout, like an array. Without this a tuple of integers
                // counted as movable, so `let t2 = pair` and - once destructuring
                // landed (PRD p2-05) - `let (a, b) = pair` reported a move of a
                // value that is copied, and the original could never be read
                // again.
                for _, f := range t.Fields {
                        if !bc.isCopyType(f.Type) {
                                return false
                        }
                }
                return true
        }
        return false // structs, String, etc. are not Copy
}

// useVar checks that a variable is alive (not moved) before using it.
// Returns true if the variable can be used, false if it's an error.
func (bc *borrowChecker) useVar(lv *LocalVar, span diagnostics.Span) bool {
        state, ok := bc.states[lv]
        if !ok {
                return true // not tracked (e.g. param, global) — allow
        }
        switch state {
        case stateMoved:
                bc.errorAtMove(diagnostics.EMove, span, lv,
                        "use of moved value: `%s`", lv.Name)
                return false
        case stateBorrowedMut:
                bc.errorAtBorrow(diagnostics.EConflict, span, lv,
                        "cannot use `%s` because it is mutably borrowed", lv.Name)
                return false
        case stateUninitialized:
                bc.bag.Error(diagnostics.EBorrow012, span, "use of possibly-uninitialized value: `%s`", lv.Name)
                return false
        case stateAlive, stateBorrowedShared:
                return true
        }
        return true
}

// errorAtMove reports an error whose cause is an earlier move, pointing at both
// the offending use (span) and the move that invalidated the value.
//
// The pair of spans is the whole point: "use of moved value" without saying
// where it moved sends the reader hunting through the function for the line
// that did it.
func (bc *borrowChecker) errorAtMove(code diagnostics.Code, span diagnostics.Span, lv *LocalVar, format string, args ...any) {
        if at, ok := bc.moveSite[lv]; ok {
                bc.bag.ErrorRelated(code, span, at, "`"+lv.Name+"` was moved here", format, args...)
                return
        }
        bc.bag.Error(code, span, format, args...)
}

// errorAtBorrow is errorAtMove for an earlier borrow.
func (bc *borrowChecker) errorAtBorrow(code diagnostics.Code, span diagnostics.Span, lv *LocalVar, format string, args ...any) {
        if at, ok := bc.borrowSite[lv]; ok {
                bc.bag.ErrorRelated(code, span, at, "`"+lv.Name+"` was mutably borrowed here", format, args...)
                return
        }
        bc.bag.Error(code, span, format, args...)
}

// moveVar marks a variable as moved (if non-Copy type).
// Called when a value is assigned, passed by value, or returned.
func (bc *borrowChecker) moveVar(lv *LocalVar, span diagnostics.Span) {
        if lv == nil {
                return
        }
        state, ok := bc.states[lv]
        if !ok {
                return // not tracked
        }
        // Only non-Copy types are moved
        if !bc.isCopyType(lv.Type) {
                if state == stateBorrowedMut {
                        bc.bag.Error(diagnostics.EConflict, span, "cannot move out of `%s` because it is mutably borrowed", lv.Name)
                        return
                }
                if state == stateBorrowedShared {
                        bc.bag.Error(diagnostics.EConflict, span, "cannot move out of `%s` because it is borrowed", lv.Name)
                        return
                }
                bc.states[lv] = stateMoved
                bc.moveSite[lv] = span
        }
}

// borrowShared records a shared borrow (&T) of a variable.
func (bc *borrowChecker) borrowShared(lv *LocalVar, span diagnostics.Span) bool {
        state, ok := bc.states[lv]
        if !ok {
                return true // not tracked
        }
        switch state {
        case stateMoved:
                bc.errorAtMove(diagnostics.EMoved, span, lv,
                        "cannot borrow `%s` as immutable because it was moved", lv.Name)
                return false
        case stateBorrowedMut:
                bc.bag.Error(diagnostics.EConflict, span, "cannot borrow `%s` as immutable because it is also borrowed as mutable", lv.Name)
                return false
        case stateUninitialized:
                bc.bag.Error(diagnostics.EBorrow002, span, "cannot borrow `%s` as immutable because it is not initialized", lv.Name)
                return false
        case stateAlive:
                bc.states[lv] = stateBorrowedShared
                bc.borrowCount[lv]++
                bc.borrowSite[lv] = span
        case stateBorrowedShared:
                bc.borrowCount[lv]++ // additional shared borrow is fine
        }
        return true
}

// borrowMut records a mutable borrow (&mut T) of a variable.
func (bc *borrowChecker) borrowMut(lv *LocalVar, span diagnostics.Span) bool {
        state, ok := bc.states[lv]
        if !ok {
                return true // not tracked
        }
        switch state {
        case stateMoved:
                bc.errorAtMove(diagnostics.EMoved, span, lv,
                        "cannot borrow `%s` as mutable because it was moved", lv.Name)
                return false
        case stateBorrowedMut:
                bc.bag.Error(diagnostics.EConflict, span, "cannot borrow `%s` as mutable more than once", lv.Name)
                return false
        case stateBorrowedShared:
                bc.bag.Error(diagnostics.EConflict, span, "cannot borrow `%s` as mutable because it is also borrowed as immutable", lv.Name)
                return false
        case stateUninitialized:
                bc.bag.Error(diagnostics.EBorrow005, span, "cannot borrow `%s` as mutable because it is not initialized", lv.Name)
                return false
        case stateAlive:
                bc.states[lv] = stateBorrowedMut
                bc.mutBorrower[lv] = true
                bc.borrowSite[lv] = span
        }
        return true
}

// releaseBorrowShared releases a shared borrow (when the reference goes out of scope).
func (bc *borrowChecker) releaseBorrowShared(lv *LocalVar) {
        if bc.borrowCount[lv] > 0 {
                bc.borrowCount[lv]--
                if bc.borrowCount[lv] == 0 {
                        if bc.states[lv] == stateBorrowedShared {
                                bc.states[lv] = stateAlive
                        }
                }
        }
}

// releaseBorrowMut releases a mutable borrow.
func (bc *borrowChecker) releaseBorrowMut(lv *LocalVar) {
        if bc.mutBorrower[lv] {
                bc.mutBorrower[lv] = false
                if bc.states[lv] == stateBorrowedMut {
                        bc.states[lv] = stateAlive
                }
        }
}

// assignVar marks a variable as alive (newly assigned).
func (bc *borrowChecker) assignVar(lv *LocalVar) {
        if lv == nil {
                return
        }
        bc.states[lv] = stateAlive
}

// bstate is a snapshot of the ownership state. A branch is checked from the
// state that precedes it, and the states of the two arms are then combined:
// walking the else arm from the then arm's state would report a use in else as
// "use of moved value" when the value was only moved on the other path.
type bstate struct {
        states      map[*LocalVar]varState
        borrowCount map[*LocalVar]int
        mutBorrower map[*LocalVar]bool
        moveSite    map[*LocalVar]diagnostics.Span
        borrowSite  map[*LocalVar]diagnostics.Span
}

// snapshot copies the current state so it can be restored.
func (bc *borrowChecker) snapshot() bstate {
        out := bstate{
                states:      make(map[*LocalVar]varState, len(bc.states)),
                borrowCount: make(map[*LocalVar]int, len(bc.borrowCount)),
                mutBorrower: make(map[*LocalVar]bool, len(bc.mutBorrower)),
                moveSite:    make(map[*LocalVar]diagnostics.Span, len(bc.moveSite)),
                borrowSite:  make(map[*LocalVar]diagnostics.Span, len(bc.borrowSite)),
        }
        for k, v := range bc.states {
                out.states[k] = v
        }
        for k, v := range bc.borrowCount {
                out.borrowCount[k] = v
        }
        for k, v := range bc.mutBorrower {
                out.mutBorrower[k] = v
        }
        for k, v := range bc.moveSite {
                out.moveSite[k] = v
        }
        for k, v := range bc.borrowSite {
                out.borrowSite[k] = v
        }
        return out
}

// restore installs a previously taken snapshot.
func (bc *borrowChecker) restore(s bstate) {
        bc.states = s.states
        bc.borrowCount = s.borrowCount
        bc.mutBorrower = s.mutBorrower
        bc.moveSite = s.moveSite
        bc.borrowSite = s.borrowSite
}

// mergeStates combines the state after two alternative paths.
//
// A value moved on either path counts as moved afterwards: the compiler does not
// know which path ran, so using it would be unsafe on at least one of them. A
// borrow that outlived its branch is kept for the same reason. This is the
// conservative direction — it may reject a program whose use is only reachable
// on the path where the value is still owned, never accept one where it is not.
func mergeStates(a, b bstate) bstate {
        out := b
        for lv, sa := range a.states {
                sb, ok := out.states[lv]
                if !ok {
                        out.states[lv] = sa
                        continue
                }
                switch {
                case sa == stateMoved || sb == stateMoved:
                        out.states[lv] = stateMoved
                        if at, ok := a.moveSite[lv]; ok {
                                if _, ok2 := out.moveSite[lv]; !ok2 {
                                        out.moveSite[lv] = at
                                }
                        }
                case sa == stateBorrowedMut || sb == stateBorrowedMut:
                        out.states[lv] = stateBorrowedMut
                case sa == stateBorrowedShared || sb == stateBorrowedShared:
                        out.states[lv] = stateBorrowedShared
                }
                if a.borrowCount[lv] > out.borrowCount[lv] {
                        out.borrowCount[lv] = a.borrowCount[lv]
                }
                if a.mutBorrower[lv] {
                        out.mutBorrower[lv] = true
                }
        }
        return out
}

// checkBranches checks two alternative arms from the same state and leaves the
// checker in their merge.
func (bc *borrowChecker) checkBranches(then, els *Block) {
        before := bc.snapshot()
        bc.checkBlock(then)
        afterThen := bc.snapshot()
        bc.restore(before)
        bc.checkBlock(els)
        afterElse := bc.snapshot()
        bc.restore(mergeStates(afterThen, afterElse))
}

// checkArms does the same for match arms, which are equally exclusive.
func (bc *borrowChecker) checkArms(arms []MatchArm) {
        before := bc.snapshot()
        merged := bstate{}
        for i, arm := range arms {
                bc.restore(before)
                bc.checkBlock(arm.Body)
                if i == 0 {
                        merged = bc.snapshot()
                        continue
                }
                merged = mergeStates(merged, bc.snapshot())
        }
        if len(arms) > 0 {
                bc.restore(merged)
        } else {
                bc.restore(before)
        }
}

// checkBlock walks a HIR block and validates borrow rules.
func (bc *borrowChecker) checkBlock(b *Block) {
        if b == nil {
                return
        }
        bc.pushScope()
        defer bc.popScope()
        for _, s := range b.Stmts {
                bc.checkStmt(s)
        }
        if b.Expr != nil {
                bc.checkExpr(b.Expr)
        }
}

// checkStmt validates borrow rules for a statement.
func (bc *borrowChecker) checkStmt(s Stmt) {
        if s == nil {
                return
        }
        switch v := s.(type) {
        case *LetStmt:
                if v.Var != nil {
                        bc.declareVar(v.Var, v.Init != nil)
                }
                if v.Init != nil {
                        bc.checkExpr(v.Init)
                        // Only move the source if it's a direct VarExpr being assigned
                        // to a new variable of the same non-Copy type (not coerced).
                        if ve, ok := v.Init.(*VarExpr); ok && ve.Var != nil {
                                // Don't move if the target is a trait object (coercion boxes a copy)
                                if v.Ty == nil || v.Ty.Kind != TypeTraitObj {
                                        bc.moveVar(ve.Var, v.SpanV)
                                }
                        }
                        // Remember the closure this variable holds, so that
                        // `return g` returning it is checked as returning the
                        // closure itself.
                        bc.recordLocalClosure(v.Var, v.Init)
                        // `let r = &x` binds a reference: remember what it borrows
                        // so the borrow is released when r goes out of scope.
                        if re, ok := v.Init.(*RefExpr); ok && v.Var != nil {
                                if ve, ok := re.Inner.(*VarExpr); ok && ve.Var != nil {
                                        bc.borrowOf[v.Var] = borrowedRef{target: ve.Var, isMut: re.IsMut}
                                }
                        }
                }
        case *ExprStmt:
                bc.checkExpr(v.X)
        case *ReturnStmt:
                if v.Value != nil {
                        bc.checkExpr(v.Value)
                        // Only move for direct VarExpr returns (not expressions)
                        if ve, ok := v.Value.(*VarExpr); ok && ve.Var != nil {
                                bc.moveVar(ve.Var, v.SpanV)
                        }
                        bc.checkReturnedClosureCaptures(v.Value)
                }
        case *AssignStmt:
                bc.checkExpr(v.Value)
                // Assignment re-initializes the target — don't check it for
                // use-after-move first, since the assignment makes it valid again.
                // Move the source only for direct VarExpr
                if ve, ok := v.Value.(*VarExpr); ok && ve.Var != nil {
                        bc.moveVar(ve.Var, v.SpanV)
                }
                // Re-initialize the target
                if ve, ok := v.Target.(*VarExpr); ok && ve.Var != nil {
                        bc.assignVar(ve.Var)
                        bc.recordLocalClosure(ve.Var, v.Value)
                }
        case *IfStmt:
                bc.checkExpr(v.Cond)
                bc.checkBranches(v.Then, v.Else)
        case *WhileStmt:
                bc.checkExpr(v.Cond)
                bc.checkBlock(v.Body)
        case *LoopStmt:
                bc.checkBlock(v.Body)
        case *ForStmt:
                if v.Range != nil {
                        bc.checkExpr(v.Range.Lo)
                        bc.checkExpr(v.Range.Hi)
                } else {
                        bc.checkExpr(v.Iter)
                }
                bc.checkBlock(v.Body)
        case *MatchStmt:
                bc.checkExpr(v.Scrutinee)
                bc.checkArms(v.Arms)
        }
}

// checkExpr validates borrow rules for an expression.
func (bc *borrowChecker) checkExpr(e Expr) {
        if e == nil {
                return
        }
        switch v := e.(type) {
        case *VarExpr:
                if v.Var != nil {
                        bc.useVar(v.Var, v.SpanV)
                }
        case *BinaryExpr:
                bc.checkExpr(v.L)
                bc.checkExpr(v.R)
        case *UnaryExpr:
                bc.checkExpr(v.X)
        case *CallExpr:
                // Check arguments — but DON'T move them (Kova copies values at runtime)
                for _, a := range v.Args {
                        bc.checkExpr(a)
                }
        case *MethodCallExpr:
                bc.checkExpr(v.Recv)
                bc.releaseAutoRef(v.Recv)
                // Don't move the receiver — Kova's current semantics copy values
                // rather than truly moving them. A future version with proper move
                // semantics would move non-Copy receivers passed by value.
                for _, a := range v.Args {
                        bc.checkExpr(a)
                }
        case *FieldExpr:
                bc.checkExpr(v.Recv)
        case *IndexExpr:
                bc.checkExpr(v.Recv)
                bc.checkExpr(v.Idx)
        case *SliceExpr:
                // A slice borrows the sequence it views, so the receiver is read
                // the way an index reads it; the bounds are ordinary values.
                bc.checkExpr(v.Recv)
                if v.Lo != nil {
                        bc.checkExpr(v.Lo)
                }
                if v.Hi != nil {
                        bc.checkExpr(v.Hi)
                }
                if v.Step != nil {
                        bc.checkExpr(v.Step)
                }
        case *RefExpr:
                // A reference to a plain variable is judged by the borrow itself,
                // not by useVar first: useVar would report "use of moved value"
                // and then the borrow would report "cannot borrow because it was
                // moved", two errors for one mistake (PRD section 9 asks for
                // cascades to be suppressed). borrowShared/borrowMut already
                // cover every state a use could complain about.
                if ve, ok := v.Inner.(*VarExpr); ok && ve.Var != nil {
                        if v.IsMut {
                                bc.borrowMut(ve.Var, v.SpanV)
                        } else {
                                bc.borrowShared(ve.Var, v.SpanV)
                        }
                } else {
                        bc.checkExpr(v.Inner)
                }
        case *DerefExpr:
                bc.checkExpr(v.Inner)
        case *ArrayLit:
                for _, el := range v.Elems {
                        bc.checkExpr(el)
                }
        case *TupleLit:
                for _, el := range v.Elems {
                        bc.checkExpr(el)
                }
        case *StructLit:
                for _, f := range v.Fields {
                        bc.checkExpr(f.Value)
                }
        case *CastExpr:
                bc.checkExpr(v.X)
        case *IfExpr:
                bc.checkExpr(v.Cond)
                bc.checkBranches(v.Then, v.Else)
        case *BlockExpr:
                bc.checkBlock(v.Block)
        case *ForExpr:
                // A `for` used as a value runs its body once per element, so the
                // body's moves and borrows are checked exactly as the statement
                // form's are - the loop is the same ForStmt either way.
                if v.Loop != nil {
                        bc.checkStmt(v.Loop)
                }
        case *MatchExpr:
                bc.checkExpr(v.Scrutinee)
                bc.checkArms(v.Arms)
        case *InterpExpr:
                for _, p := range v.Parts {
                        if p.IsExpr {
                                bc.checkExpr(p.Expr)
                        }
                }
        case *AwaitExpr:
                bc.checkExpr(v.Inner)
        case *BuiltinExpr:
                for _, a := range v.Args {
                        bc.checkExpr(a)
                }
        case *ClosureExpr:
                bc.checkClosureCaptures(v)
        case *CoerceExpr:
                // Don't check the inner expression for moves — coercion boxes a
                // copy of the value, the original remains usable. A closure is
                // the exception: `let f: fn() -> i32 = move || p.x` coerces the
                // closure fat pointer, but the `move` still took `p`.
                if cl, ok := v.Inner.(*ClosureExpr); ok {
                        bc.checkClosureCaptures(cl)
                }
        case *EnumLit:
                for _, a := range v.Args {
                        bc.checkExpr(a)
                }
        }
}

// checkClosureCaptures applies PRD p1-07 section 8 ("`move` captures by value;
// default captures by reference") and section 16 ("`move` must transfer
// ownership exactly once") to a closure's captures. `move |..|` takes each
// captured non-Copy value out of the enclosing scope exactly like `let q = p`
// does, so a later use is E-BORROW-MOVE with the note pointing at the closure
// that took it; a closure without `move` only reads its captures, so capturing
// an already-moved binding is reported at the closure instead of silently
// reading a dead binding at call time.
//
// The borrow pass had no *ClosureExpr case at all before this, so neither rule
// was enforced: `let f = move || p.x; println(p.x)` compiled and printed 1,
// while the identical `let q = p; println(p.x)` was rejected with
// E-BORROW-MOVE.
func (bc *borrowChecker) checkClosureCaptures(cl *ClosureExpr) {
        if cl == nil {
                return
        }
        for _, cap := range cl.Captures {
                if cap.Var == nil {
                        continue
                }
                if cap.Mode == CaptureByValue {
                        // A Copy capture (`move || x` on an i32) is a copy, so
                        // moveVar leaves it usable - the same rule `let q = x`
                        // follows.
                        bc.moveVar(cap.Var, cl.SpanV)
                        continue
                }
                // By-reference captures read the variable; reading a moved or
                // uninitialized binding is an error everywhere else, and it is
                // one here too.
                bc.useVar(cap.Var, cl.SpanV)
        }
}

// checkReturnedClosureCaptures enforces PRD p1-07 section 16's "captured
// references must not outlive their source" for the escapes this pass can see
// without lifetime inference: a closure that leaves the function owning the
// variables it captured by reference.
//
// The environment struct is GC-allocated and does survive the return, but a
// by-reference capture stores a pointer to the *declaring frame's* slot
// (emitter_expressions.go, CaptureByRef), so such a closure reads a dead stack
// slot. Before this check the program below compiled and printed garbage
// (22404 in the run that found it) instead of 5:
//
//	fn make() -> fn() -> i32 {
//	    let x = 5
//	    return || x          // capture by reference, then return
//	}
//
// `move` fixes it, which is why the diagnostic names the fix.
//
// What counts as "leaving" is decided by walkReturnedValue, which walks the
// positions a returned value is assembled from and no others. The distinction is
// not cosmetic: an earlier draft walked every expression a `return` mentions, so
// it rejected `return apply_n(|| x)` even though apply_n only calls the closure
// and returns an i32. A closure a local was bound to is followed as well, because
// `let g = || x; return g` is the same escape spelled with one more binding and
// used to compile to the same garbage.
func (bc *borrowChecker) checkReturnedClosureCaptures(e Expr) {
        bc.walkReturnedValue(e, func(cl *ClosureExpr) {
                for _, cap := range cl.Captures {
                        if cap.Var == nil || cap.Mode == CaptureByValue {
                                continue
                        }
                        if _, local := bc.states[cap.Var]; !local {
                                continue
                        }
                        bc.bag.Error(diagnostics.EBorrow013, cl.SpanV,
                                "closure captures `%s` by reference, but it is returned from the function that owns `%s`: use `move` to capture it by value",
                                cap.Var.Name, cap.Var.Name)
                }
        })
}

// walkReturnedValue calls found for every closure that may leave the frame as
// part of the value of e, and only for those.
//
// The question is "does this position carry the value out?", not "does this
// position mention a closure":
//
//   - carried: the expression itself; the coercions and casts wrapped around it;
//     the branches of an `if` and the arms of a `match`; a block's trailing
//     expression; the elements of a tuple, array, struct or enum literal (the
//     aggregate is returned with the closure inside it); and a local the value
//     was bound to (see recordLocalClosure);
//   - carried only if the callee can hand it back: a call argument, decided by
//     the call's own type - `return id(|| x)` escapes because id returns a
//     callable, `return apply_n(|| x)` does not because apply_n returns an i32;
//   - consumed: a call's callee and receiver, an `if` condition, a `match`
//     scrutinee, and a returned block's statements. A closure in one of those
//     positions is called, tested or discarded, so it never leaves with the
//     value and reporting it would reject working programs.
func (bc *borrowChecker) walkReturnedValue(e Expr, found func(*ClosureExpr)) {
        switch v := e.(type) {
        case nil:
                return
        case *ClosureExpr:
                found(v)
        case *VarExpr:
                // `let g = || x; return g`: the same escape one binding later.
                // Without this it evaded the check completely and read a dead
                // slot at call time.
                if v.Var != nil {
                        for _, cl := range bc.closureOf[v.Var] {
                                found(cl)
                        }
                }
        case *FieldExpr:
                // `return h.f`: the closure was built into a field of a local,
                // so the projection carries it out. Before this case the pass
                // knew only that the local held *some* closure, could not say
                // which field, and let `return h.f` compile to a read of a dead
                // stack slot (it printed 157392360 instead of 5). A field that
                // carries no closure stays accepted - see closureFieldsOf.
                for _, cl := range bc.closureValues(v) {
                        found(cl)
                }
        case *CoerceExpr:
                bc.walkReturnedValue(v.Inner, found)
        case *RefExpr:
                bc.walkReturnedValue(v.Inner, found)
        case *DerefExpr:
                bc.walkReturnedValue(v.Inner, found)
        case *CastExpr:
                bc.walkReturnedValue(v.X, found)
        case *BlockExpr:
                bc.walkReturnedBlockTail(v.Block, found)
        case *ForExpr:
                // A closure collected by a `for` value is part of the returned
                // vector, so its captures escape with the return.
                if v.Loop != nil {
                        bc.walkReturnedBlockTail(v.Loop.Body, found)
                }
        case *IfExpr:
                bc.walkReturnedBlockTail(v.Then, found)
                bc.walkReturnedBlockTail(v.Else, found)
        case *MatchExpr:
                for _, arm := range v.Arms {
                        bc.walkReturnedBlockTail(arm.Body, found)
                }
        case *TupleLit:
                for _, el := range v.Elems {
                        bc.walkReturnedValue(el, found)
                }
        case *ArrayLit:
                for _, el := range v.Elems {
                        bc.walkReturnedValue(el, found)
                }
        case *StructLit:
                for _, f := range v.Fields {
                        bc.walkReturnedValue(f.Value, found)
                }
        case *EnumLit:
                for _, a := range v.Args {
                        bc.walkReturnedValue(a, found)
                }
        case *CallExpr:
                if typeMayCarryClosure(v.Type()) {
                        for _, a := range v.Args {
                                bc.walkReturnedValue(a, found)
                        }
                }
        case *MethodCallExpr:
                if typeMayCarryClosure(v.Type()) {
                        for _, a := range v.Args {
                                bc.walkReturnedValue(a, found)
                        }
                }
        }
}

// walkReturnedBlockTail walks a block's trailing expression only. Its statements
// run before the value is produced, are already checked as statements by
// checkStmt (including any `return` in them), and cannot carry a closure out
// through this value.
func (bc *borrowChecker) walkReturnedBlockTail(b *Block, found func(*ClosureExpr)) {
        if b == nil {
                return
        }
        bc.walkReturnedValue(b.Expr, found)
}

// recordLocalClosure remembers the closures a local's value carries, following a
// plain re-binding (`let h = g`) and an aggregate literal (`let h = Holder { f:
// || x }`), so a binding is not a way out of checkReturnedClosureCaptures.
// Binding a value with no closure in it clears the entry, because the variable no
// longer holds one.
func (bc *borrowChecker) recordLocalClosure(lv *LocalVar, init Expr) {
        if lv == nil {
                return
        }
        if cls := bc.closureValues(init); len(cls) > 0 {
                bc.closureOf[lv] = cls
        } else {
                delete(bc.closureOf, lv)
        }
        bc.recordLocalClosureFields(lv, init)
}

// recordLocalClosureFields remembers which fields of a local's value carry a
// closure, so that a field projection out of the local can be resolved to the
// closure the field was built with (`return h.f`). It is the per-field companion
// of recordLocalClosure: that map answers "does this local carry a closure?" for
// a whole-value return, this one answers "does *this field* carry one?", which is
// the only precision that lets `return h.f` be rejected while `return h.pad`
// keeps compiling.
func (bc *borrowChecker) recordLocalClosureFields(lv *LocalVar, init Expr) {
        if in := bc.closureFieldsOf(init); len(in) > 0 {
                bc.closureIn[lv] = in
                return
        }
        delete(bc.closureIn, lv)
}

// closureFieldsOf maps field name -> the closures that field's value carries, for
// a struct literal and for a local that was itself built from one (so an alias,
// `let h2 = h; return h2.f`, is not a way around the check). Fields whose value
// carries no closure are absent from the map.
func (bc *borrowChecker) closureFieldsOf(e Expr) map[string][]*ClosureExpr {
        switch v := e.(type) {
        case *StructLit:
                out := make(map[string][]*ClosureExpr, len(v.Fields))
                for _, f := range v.Fields {
                        if f.Field == nil {
                                continue
                        }
                        if cls := bc.closureValues(f.Value); len(cls) > 0 {
                                out[f.Field.Name] = cls
                        }
                }
                return out
        case *CoerceExpr:
                return bc.closureFieldsOf(v.Inner)
        case *VarExpr:
                if v.Var != nil {
                        return bc.closureIn[v.Var]
                }
        }
        return nil
}

// closureValues returns the closures an expression's value carries: the closure
// itself, the same value behind a trait-object coercion, a plain re-binding of a
// local, or the elements of an aggregate literal. Anything else - a call, a
// field read, a literal without a closure - carries none, and a closure reached
// that way was not created in this frame.
func (bc *borrowChecker) closureValues(e Expr) []*ClosureExpr {
        switch v := e.(type) {
        case *ClosureExpr:
                return []*ClosureExpr{v}
        case *CoerceExpr:
                return bc.closureValues(v.Inner)
        case *VarExpr:
                if v.Var != nil {
                        return bc.closureOf[v.Var]
                }
        case *FieldExpr:
                // The field a closure was built into, if the struct value is one
                // this frame assembled into a local (`let h = Holder { f: || x }`).
                // A projection out of anything else - a call result, a parameter -
                // names a value this frame did not create, so it carries none.
                if ve, ok := v.Recv.(*VarExpr); ok && ve.Var != nil && v.Field != nil {
                        return bc.closureIn[ve.Var][v.Field.Name]
                }
        case *TupleLit:
                return bc.closureValuesIn(v.Elems)
        case *ArrayLit:
                return bc.closureValuesIn(v.Elems)
        case *EnumLit:
                return bc.closureValuesIn(v.Args)
        case *StructLit:
                out := make([]*ClosureExpr, 0, len(v.Fields))
                for _, f := range v.Fields {
                        out = append(out, bc.closureValues(f.Value)...)
                }
                return out
        }
        return nil
}

// closureValuesIn concatenates closureValues over a list of elements.
func (bc *borrowChecker) closureValuesIn(elems []Expr) []*ClosureExpr {
        var out []*ClosureExpr
        for _, el := range elems {
                out = append(out, bc.closureValues(el)...)
        }
        return out
}

// typeMayCarryClosure reports whether a value of type t can be, or contain, a
// closure - that is, whether returning it could carry a closure out of the
// frame. It is what separates `return id(|| x)` (id returns fn() -> i32, so the
// argument may be the value that comes back) from `return apply_n(|| x)`
// (apply_n returns i32, so it cannot). An unknown type stays conservative: a
// missing diagnostic here would be a silent read of freed memory.
func typeMayCarryClosure(t *Type) bool {
        if t == nil {
                return true
        }
        switch t.Kind {
        case TypeFn, TypeClosure, TypeTypeParam:
                return true
        case TypeTraitObj:
                return t.IsFnTraitObject()
        case TypeTuple:
                for _, f := range t.Fields {
                        if typeMayCarryClosure(f.Type) {
                                return true
                        }
                }
                return false
        case TypeArray:
                if t.Elem != nil && typeMayCarryClosure(t.Elem) {
                        return true
                }
                for _, f := range t.Fields {
                        if typeMayCarryClosure(f.Type) {
                                return true
                        }
                }
                return false
        case TypeStruct:
                for _, f := range t.Fields {
                        if typeMayCarryClosure(f.Type) {
                                return true
                        }
                }
                return false
        case TypeEnum:
                for _, va := range t.Variants {
                        for _, f := range va.Fields {
                                if typeMayCarryClosure(f.Type) {
                                        return true
                                }
                        }
                }
                return false
        }
        return false
}

// checkFunction runs the borrow checker on a function's body.
func (bc *borrowChecker) checkFunction(f *Function) {
        if f == nil || f.Body == nil {
                return
        }
        // Register params as alive
        for _, p := range f.Params {
                bc.declareVar(p, true)
        }
        if f.Receiver != nil {
                bc.declareVar(f.Receiver, true)
        }
        bc.checkBlock(f.Body)
}

// runBorrowCheck runs the borrow checker on all functions in a module.
func runBorrowCheck(prog *Program) {
        for _, m := range prog.Modules {
                for _, f := range m.Functions {
                        if f.Body != nil {
                                bc := newBorrowChecker(prog, prog.Bag, f)
                                bc.checkFunction(f)
                        }
                }
                for _, im := range m.Impls {
                        for _, f := range im.Methods {
                                if f.Body != nil {
                                        bc := newBorrowChecker(prog, prog.Bag, f)
                                        bc.checkFunction(f)
                                }
                        }
                }
        }
}

// keep fmt import
var _ = fmt.Sprintf
