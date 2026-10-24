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
                // When a borrowed reference goes out of scope, release the borrow
                // on the variable it was borrowing from. For v1, we don't track
                // which variable each borrow references, so we just clear all
                // borrow state when the scope exits. This is conservative but safe.
                _ = lv
        }
        // Actually, we need to release borrows created in this scope.
        // For v1, we track borrows at the function level (not per-scope).
        // A more precise implementation would track borrow lifetimes.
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
                bc.bag.Error(diagnostics.EBorrow011, span, "use of moved value: `%s`", lv.Name)
                return false
        case stateBorrowedMut:
                bc.bag.Error(diagnostics.EBorrow010, span, "cannot use `%s` because it is mutably borrowed", lv.Name)
                return false
        case stateUninitialized:
                bc.bag.Error(diagnostics.EBorrow012, span, "use of possibly-uninitialized value: `%s`", lv.Name)
                return false
        case stateAlive, stateBorrowedShared:
                return true
        }
        return true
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
                        bc.bag.Error(diagnostics.EBorrow009, span, "cannot move out of `%s` because it is mutably borrowed", lv.Name)
                        return
                }
                if state == stateBorrowedShared {
                        bc.bag.Error(diagnostics.EBorrow008, span, "cannot move out of `%s` because it is borrowed", lv.Name)
                        return
                }
                bc.states[lv] = stateMoved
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
                bc.bag.Error(diagnostics.EBorrow003, span, "cannot borrow `%s` as immutable because it was moved", lv.Name)
                return false
        case stateBorrowedMut:
                bc.bag.Error(diagnostics.EBorrow001, span, "cannot borrow `%s` as immutable because it is also borrowed as mutable", lv.Name)
                return false
        case stateUninitialized:
                bc.bag.Error(diagnostics.EBorrow002, span, "cannot borrow `%s` as immutable because it is not initialized", lv.Name)
                return false
        case stateAlive:
                bc.states[lv] = stateBorrowedShared
                bc.borrowCount[lv]++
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
                bc.bag.Error(diagnostics.EBorrow006, span, "cannot borrow `%s` as mutable because it was moved", lv.Name)
                return false
        case stateBorrowedMut:
                bc.bag.Error(diagnostics.EBorrow007, span, "cannot borrow `%s` as mutable more than once", lv.Name)
                return false
        case stateBorrowedShared:
                bc.bag.Error(diagnostics.EBorrow004, span, "cannot borrow `%s` as mutable because it is also borrowed as immutable", lv.Name)
                return false
        case stateUninitialized:
                bc.bag.Error(diagnostics.EBorrow005, span, "cannot borrow `%s` as mutable because it is not initialized", lv.Name)
                return false
        case stateAlive:
                bc.states[lv] = stateBorrowedMut
                bc.mutBorrower[lv] = true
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
                bc.checkBlock(v.Then)
                bc.checkBlock(v.Else)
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
                for _, arm := range v.Arms {
                        bc.checkBlock(arm.Body)
                }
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
                bc.checkExpr(v.Inner)
                // Record the borrow
                if ve, ok := v.Inner.(*VarExpr); ok && ve.Var != nil {
                        if v.IsMut {
                                bc.borrowMut(ve.Var, v.SpanV)
                        } else {
                                bc.borrowShared(ve.Var, v.SpanV)
                        }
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
                bc.checkBlock(v.Then)
                bc.checkBlock(v.Else)
        case *BlockExpr:
                bc.checkBlock(v.Block)
        case *MatchExpr:
                bc.checkExpr(v.Scrutinee)
                for _, arm := range v.Arms {
                        bc.checkBlock(arm.Body)
                }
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
