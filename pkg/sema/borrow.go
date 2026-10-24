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
        case *CoerceExpr:
                // Don't check the inner expression for moves — coercion boxes a
                // copy of the value, the original remains usable.
        case *EnumLit:
                for _, a := range v.Args {
                        bc.checkExpr(a)
                }
        }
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
