package sema

import (
	"github.com/kova/kova-compiler/pkg/ast"
	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// This file checks `with` (PRD p3-09) and lowers it.
//
// # Why the lowering is a desugaring, not a new emitter path
//
// PRD p3-09 section 9 asks for "a block with a hidden guard object whose
// destructor releases", with "cleanup on every exit edge". p3-08 already built
// and tested exactly that shape for `finally`: a `try` region runs its cleanup
// on the normal edge, on an escaping `?`, on `return`, and on `break`/`continue`
// out of the body, innermost region first, and its `pendingFinallyBase`
// machinery exists because getting the nesting wrong is easy - its own tests
// caught two exit edges the first implementation skipped. A second, parallel
// cleanup path in the emitter would have to reproduce all of that, and would be
// wrong in the same places.
//
// So `with` is lowered here, in the checker, onto nodes the emitter already
// runs:
//
//	with a = e1, b = e2 { body }
//
// becomes
//
//	{
//	    let a = e1
//	    let b = e2
//	    try { body } finally { b.close(); a.close() }
//	}
//
// The bindings keep source order - each acquire runs exactly once, before the
// body - and the synthesized `finally` closes them in reverse order, which is
// PRD section 8's "nested `with` blocks release in reverse order" written for a
// single block. The emitter is untouched: `with` has no IR of its own, so the
// exit-edge guarantee is the *existing, tested* one rather than a second promise
// that would have to be kept in step.
//
// # What the desugaring costs
//
// Recorded as deviations in PRD section 21 because they are visible: the
// resource local is an ordinary `let`, and a `with` statement produces no value.
// Python's `with` produces none either, and PRD p3-09 never asks for one.

// withBound is one checked resource: its acquire expression, the resolved
// `close` method (nil when the type was rejected), and the local it binds.
type withBound struct {
	span   diagnostics.Span
	name   string
	isMut  bool
	init   Expr
	close  *Function
	varRef *LocalVar
}

// withProtocolTrait returns the `ContextManager` trait the program declares, or
// nil when it declares none.
//
// Resolution is by bare name, which is how every trait reference in the
// compiler resolves: boundTrait, resolveImpl and traitImplFor all key on
// `Symbols.Types[name]`. A program that never loads `std::context` therefore
// has no protocol type at all, and the diagnostic for that case names the
// import instead of saying only that the resource is not a resource - the two
// situations are identical to the checker but not to the reader.
func (c *checker) withProtocolTrait() *NamedType {
	if c.prog == nil || c.prog.Symbols == nil {
		return nil
	}
	nt := c.prog.Symbols.Types["ContextManager"]
	if nt == nil || nt.Kind != NamedTrait {
		return nil
	}
	return nt
}

// withCloseMethod returns the `close` method that releases a value of type ty,
// or nil when ty does not implement the protocol.
//
// A primitive owner has no NamedType back-reference, so it is matched by name -
// the same fallback typeMeetsBound uses for `impl Trait for i32`.
func (c *checker) withCloseMethod(ty *Type, trait *NamedType) *Function {
	if ty == nil || trait == nil || c.prog == nil {
		return nil
	}
	var found *Impl
	if ty.Named != nil {
		found = c.traitImplFor(ty.Named, trait)
	} else {
		for _, m := range c.prog.Modules {
			if m == nil {
				continue
			}
			for _, cand := range m.Impls {
				if cand == nil || cand.Trait != trait || cand.Owner == nil {
					continue
				}
				if cand.Owner.Name == ty.String() {
					found = cand
					break
				}
			}
			if found != nil {
				break
			}
		}
	}
	if found == nil {
		return nil
	}
	return c.findImplMethod(found, "close")
}

// checkWith checks a `with` statement and lowers it to the nodes the emitter
// already runs (see the file comment).
func (c *checker) checkWith(v *ast.WithStmt) Stmt {
	trait := c.withProtocolTrait()
	bounds := make([]withBound, 0, len(v.Bindings))

	// The body gets its own scope: every binding is visible inside it and none
	// of them outlives it, which is what "the body runs in a new scope" means.
	outer := c.scope
	c.scope = NewScope(outer)
	defer func() { c.scope = outer }()

	// Acquires run in source order, exactly once each (PRD section 8).
	for _, ab := range v.Bindings {
		init := c.checkExpr(ab.Value)
		ty := init.Type()

		var closeFn *Function
		switch {
		case trait == nil:
			c.bag.Error(diagnostics.EWithTrait, ab.Span(),
				"`with` needs the `ContextManager` protocol, which this program does not declare: add `use std::context;`, or declare `trait ContextManager { fn close(self); }` yourself")
		default:
			closeFn = c.withCloseMethod(ty, trait)
			if closeFn == nil {
				// The bare name, not typeLabel: this message asks the reader to paste
				// the type into an `impl`, so it has to be the name they would write.
				// (Type.String trims a root-module type's qualifier - see
				// displayTypePath - but keeps a generic instantiation's arguments.)
				name := assocTypeName(ty)
				c.bag.Error(diagnostics.EWithTrait, ab.Span(),
					"`with` resource type `%s` does not implement `ContextManager`, so there is no cleanup to run: add `impl ContextManager for %s { fn close(self) { .. } }`",
					name, name)
			}
		}

		lv := &LocalVar{
			Name:  ab.Name,
			Type:  ty,
			IsMut: ab.IsMut,
			Index: c.scope.NewSlot(),
			Span:  ab.Span(),
		}
		c.scope.Define(ab.Name, &Symbol{
			Kind:  SymLocal,
			Name:  ab.Name,
			Typ:   ty,
			Var:   lv,
			IsMut: ab.IsMut,
			Span:  ab.Span(),
		})
		bounds = append(bounds, withBound{
			span:   ab.Span(),
			name:   ab.Name,
			isMut:  ab.IsMut,
			init:   init,
			close:  closeFn,
			varRef: lv,
		})
	}

	body := c.checkBlock(v.Body)

	for _, b := range bounds {
		// A resource that escapes its own block is released before the
		// reference is used: cleanup runs when the block ends, so anything that
		// leaves holding a reference to the resource would point at a released
		// value (PRD section 13, "a resource reference cannot escape").
		if span, why := withEscapeInBlock(body, b.varRef); why != "" {
			c.bag.Error(diagnostics.EWithEscape, span,
				"`with` resource `%s` escapes its own block: %s, but `close` runs when the block ends, so the escaped reference would outlive the resource it names",
				b.name, why)
		}
		// An unused binding is not an error: `with lock = mutex.lock() { .. }`
		// is a legitimate way to hold something for a region without touching
		// it, and the body doing nothing with the binding is not a mistake.
		if !mentionsVarInBlock(body, b.varRef) {
			c.bag.Warning(diagnostics.WWithUnused, b.span,
				"`with` binds `%s`, but the body never uses it, so the block only acquires and releases the resource", b.name)
		}
	}

	// Build the desugared HIR. The body is checked once and reused, so the
	// emitter sees one copy of it.
	stmts := make([]Stmt, 0, len(bounds)+1)
	for _, b := range bounds {
		stmts = append(stmts, &LetStmt{
			SpanV: b.span,
			Name:  b.name,
			Ty:    b.varRef.Type,
			Init:  b.init,
			IsMut: b.isMut,
			Var:   b.varRef,
		})
	}
	stmts = append(stmts, &TryCatch{
		SpanV:   v.S,
		Body:    body,
		Finally: c.withCloseBlock(bounds),
		Ty:      c.prog.Types.Unit,
	})
	return &ExprStmt{
		SpanV: v.S,
		X: &BlockExpr{
			SpanV: v.S,
			Block: &Block{Stmts: stmts, Type: c.prog.Types.Unit, Span: v.S},
			Ty:    c.prog.Types.Unit,
		},
	}
}

// withCloseBlock builds the synthesized `finally`: one `close` call per
// resource, last-acquired first.
//
// The reverse order is written here rather than left to the emitter because one
// `finally` block runs its statements in order, so reverse order means writing
// them backwards. A resource whose `close` could not be resolved is skipped:
// E-WITH-TRAIT has already rejected the program, and a nil callee would crash
// codegen rather than report the mistake twice.
func (c *checker) withCloseBlock(bounds []withBound) *Block {
	blk := &Block{Type: c.prog.Types.Unit}
	for i := len(bounds) - 1; i >= 0; i-- {
		b := bounds[i]
		if b.close == nil {
			continue
		}
		blk.Stmts = append(blk.Stmts, &ExprStmt{
			SpanV: b.span,
			X: &MethodCallExpr{
				SpanV:  b.span,
				Recv:   &VarExpr{SpanV: b.span, Var: b.varRef},
				Method: b.close,
				Ty:     c.prog.Types.Unit,
			},
		})
	}
	return blk
}

// mentionsVarInBlock reports whether the block reads the local v anywhere. It is
// what makes W-WITH-UNUSED decidable without running the body.
func mentionsVarInBlock(b *Block, v *LocalVar) bool {
	if b == nil {
		return false
	}
	if mentionsVar(b.Expr, v) {
		return true
	}
	for _, s := range b.Stmts {
		if mentionsVarStmt(s, v) {
			return true
		}
	}
	return false
}

// mentionsVar reports whether the expression reads the local v.
//
// The walk is deliberately total over the HIR expression set: a walker with
// holes is how PRD p3-08's `collectCaptures` came to drop a capture reached
// through one unhandled node (still recorded as an open defect), and an
// E-WITH-ESCAPE check that misses a node reports "no escape" for a program that
// escapes. A nested closure is descended into as well: a closure that captures
// the resource is a use of it, and whether that closure leaves the block is the
// escape question already asked of the enclosing statement.
func mentionsVar(e Expr, v *LocalVar) bool {
	switch x := e.(type) {
	case nil:
		return false
	case *VarExpr:
		return x.Var == v
	case *RefExpr:
		return mentionsVar(x.Inner, v)
	case *DerefExpr:
		return mentionsVar(x.Inner, v)
	case *CastExpr:
		return mentionsVar(x.X, v)
	case *UnaryExpr:
		return mentionsVar(x.X, v)
	case *BinaryExpr:
		return mentionsVar(x.L, v) || mentionsVar(x.R, v)
	case *CoerceExpr:
		return mentionsVar(x.Inner, v)
	case *FieldExpr:
		return mentionsVar(x.Recv, v)
	case *IndexExpr:
		return mentionsVar(x.Recv, v) || mentionsVar(x.Idx, v)
	case *SliceExpr:
		return mentionsVar(x.Recv, v) || mentionsVar(x.Lo, v) ||
			mentionsVar(x.Hi, v) || mentionsVar(x.Step, v)
	case *CallExpr:
		if mentionsVar(x.CalleeExpr, v) {
			return true
		}
		return mentionsAny(x.Args, v)
	case *MethodCallExpr:
		return mentionsVar(x.Recv, v) || mentionsAny(x.Args, v)
	case *BuiltinExpr:
		return mentionsAny(x.Args, v)
	case *ArrayLit:
		return mentionsAny(x.Elems, v) || mentionsVar(x.RepeatVal, v) ||
			mentionsVar(x.RepeatCnt, v)
	case *TupleLit:
		return mentionsAny(x.Elems, v)
	case *StructLit:
		for _, f := range x.Fields {
			if mentionsVar(f.Value, v) {
				return true
			}
		}
		return false
	case *EnumLit:
		return mentionsAny(x.Args, v)
	case *InterpExpr:
		for _, p := range x.Parts {
			if p.IsExpr && mentionsVar(p.Expr, v) {
				return true
			}
		}
		return false
	case *IfExpr:
		return mentionsVar(x.Cond, v) ||
			mentionsVarInBlock(x.Then, v) || mentionsVarInBlock(x.Else, v)
	case *MatchExpr:
		if mentionsVar(x.Scrutinee, v) {
			return true
		}
		for _, arm := range x.Arms {
			if mentionsVar(arm.Guard, v) || mentionsVarInBlock(arm.Body, v) {
				return true
			}
		}
		return false
	case *BlockExpr:
		return mentionsVarInBlock(x.Block, v)
	case *TryExpr:
		return mentionsVar(x.Inner, v)
	case *AwaitExpr:
		return mentionsVar(x.Inner, v)
	case *ForExpr:
		return x.Loop != nil && (mentionsVar(x.Loop.Iter, v) || mentionsVarInBlock(x.Loop.Body, v))
	case *ComprehensionExpr:
		if mentionsVar(x.Expr, v) {
			return true
		}
		// The map form has a second expression inside the clauses' scope.
		// Missing it let `with` decide that a resource used only as a
		// comprehension key was unused.
		if x.Key != nil && mentionsVar(x.Key, v) {
			return true
		}
		for _, cl := range x.Clauses {
			if mentionsVar(cl.Iter, v) || mentionsAny(cl.Filters, v) {
				return true
			}
		}
		return false
	case *ClosureExpr:
		return mentionsVar(x.Body, v)
	}
	return false
}

func mentionsAny(es []Expr, v *LocalVar) bool {
	for _, e := range es {
		if mentionsVar(e, v) {
			return true
		}
	}
	return false
}

func mentionsVarStmt(s Stmt, v *LocalVar) bool {
	switch x := s.(type) {
	case nil:
		return false
	case *LetStmt:
		return mentionsVar(x.Init, v)
	case *ExprStmt:
		return mentionsVar(x.X, v)
	case *ReturnStmt:
		return mentionsVar(x.Value, v)
	case *BreakStmt:
		return mentionsVar(x.Value, v)
	case *AssignStmt:
		return mentionsVar(x.Target, v) || mentionsVar(x.Value, v)
	case *IfStmt:
		return mentionsVar(x.Cond, v) ||
			mentionsVarInBlock(x.Then, v) || mentionsVarInBlock(x.Else, v)
	case *WhileStmt:
		return mentionsVar(x.Cond, v) || mentionsVarInBlock(x.Body, v)
	case *LoopStmt:
		return mentionsVarInBlock(x.Body, v)
	case *ForStmt:
		return mentionsVar(x.Iter, v) || mentionsVarInBlock(x.Body, v)
	case *MatchStmt:
		if mentionsVar(x.Scrutinee, v) {
			return true
		}
		for _, arm := range x.Arms {
			if mentionsVar(arm.Guard, v) || mentionsVarInBlock(arm.Body, v) {
				return true
			}
		}
		return false
	case *TryCatch:
		if mentionsVarInBlock(x.Body, v) {
			return true
		}
		for _, cc := range x.Catches {
			if mentionsVarInBlock(cc.Body, v) {
				return true
			}
		}
		return mentionsVarInBlock(x.Finally, v)
	}
	return false
}

// withEscapeInBlock reports why (and where) the body lets the resource out of
// its block, or an empty reason when it does not.
//
// The shapes recognised are the ones PRD p3-09 section 13 asks about: a `return`
// of the resource or of a reference to it, and a store into a binding that lives
// outside the block. Finding every possible escape would be an alias analysis;
// what is here is the set the PRD names, and PRD section 21 records that a
// resource handed to a function which stores it is not caught.
func withEscapeInBlock(b *Block, v *LocalVar) (diagnostics.Span, string) {
	if b == nil {
		return diagnostics.Span{}, ""
	}
	if b.Expr != nil {
		if sp, why := withEscapeInExpr(b.Expr, v); why != "" {
			return sp, why
		}
	}
	for _, s := range b.Stmts {
		if sp, why := withEscapeInStmt(s, v); why != "" {
			return sp, why
		}
	}
	return diagnostics.Span{}, ""
}

func withEscapeInStmt(s Stmt, v *LocalVar) (diagnostics.Span, string) {
	switch x := s.(type) {
	case *ReturnStmt:
		if mentionsVar(x.Value, v) {
			return x.SpanV, "it is returned"
		}
	case *AssignStmt:
		// A store into a binding that is not the resource itself hands it to a
		// slot which outlives this block's cleanup.
		if mentionsVar(x.Value, v) && !isVarOf(x.Target, v) {
			return x.SpanV, "it is stored into a binding declared outside the block"
		}
	case *IfStmt:
		if sp, why := withEscapeInBlock(x.Then, v); why != "" {
			return sp, why
		}
		if sp, why := withEscapeInBlock(x.Else, v); why != "" {
			return sp, why
		}
	case *WhileStmt:
		if sp, why := withEscapeInBlock(x.Body, v); why != "" {
			return sp, why
		}
	case *LoopStmt:
		if sp, why := withEscapeInBlock(x.Body, v); why != "" {
			return sp, why
		}
	case *ForStmt:
		if sp, why := withEscapeInBlock(x.Body, v); why != "" {
			return sp, why
		}
	case *MatchStmt:
		for _, arm := range x.Arms {
			if sp, why := withEscapeInBlock(arm.Body, v); why != "" {
				return sp, why
			}
		}
	case *TryCatch:
		if sp, why := withEscapeInBlock(x.Body, v); why != "" {
			return sp, why
		}
		for _, cc := range x.Catches {
			if sp, why := withEscapeInBlock(cc.Body, v); why != "" {
				return sp, why
			}
		}
		if sp, why := withEscapeInBlock(x.Finally, v); why != "" {
			return sp, why
		}
	case *ExprStmt:
		return withEscapeInExpr(x.X, v)
	case *LetStmt:
		return withEscapeInExpr(x.Init, v)
	}
	return diagnostics.Span{}, ""
}

func withEscapeInExpr(e Expr, v *LocalVar) (diagnostics.Span, string) {
	switch x := e.(type) {
	case nil:
		return diagnostics.Span{}, ""
	case *BlockExpr:
		return withEscapeInBlock(x.Block, v)
	case *IfExpr:
		if sp, why := withEscapeInBlock(x.Then, v); why != "" {
			return sp, why
		}
		return withEscapeInBlock(x.Else, v)
	case *MatchExpr:
		for _, arm := range x.Arms {
			if sp, why := withEscapeInBlock(arm.Body, v); why != "" {
				return sp, why
			}
		}
	}
	return diagnostics.Span{}, ""
}

// isVarOf reports whether e is exactly a read of v.
func isVarOf(e Expr, v *LocalVar) bool {
	ve, ok := e.(*VarExpr)
	return ok && ve != nil && ve.Var == v
}
