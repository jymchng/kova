package sema

import (
	"strings"

	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// Static items.
//
// A static is storage, not a value: the name has one address for the whole run,
// every read is a load of it and every write a store to it. That is the one
// thing a runtime written in Kova needs and the language had no way to express
// until now - the collector's object-list head, its counters, the allocation
// threshold and an input buffer are all module state, and a local cannot hold
// state that outlives the call that made it. Before this, `static` was parsed
// and then ignored (checkStatic was a no-op, and a use reported "undefined
// name"), which is why a Kova runtime could not be written at all.

// checkStatic types a `static` item and lowers its initializer.
//
// The initializer must be a **constant expression**, because the storage exists
// before any code runs: a literal, a cast of one, or a `&str` literal.
// Computing it at run time would need an entry point that runs before `main`,
// and an ordering guarantee against every function that might read the static.
//
// A static may not hold an owned handle either. A global is an owner that no
// scope ends for, so a `String`, `Vec`, `Set`, `HashMap`, closure environment
// or boxed trait object stored there would never be released - a leak the type
// system would be inviting. A raw pointer to an allocation is allowed, which is
// what a runtime actually stores.
func (c *checker) checkStatic(s *Static) {
	if s == nil || s.Decl == nil {
		return
	}
	s.Type = c.resolveType(s.Decl.Type)
	if s.Type == nil {
		return
	}
	if !staticTypeAllowed(s.Type) {
		c.bag.Error(diagnostics.EConstUnsupported, s.Decl.Type.Span(),
			"a `static` may not hold %s: a global is an owner that never goes out of scope, so the value would never be released; store a raw pointer and allocate into it instead", s.Type)
		return
	}
	val := c.checkExpr(s.Decl.Value)
	val = c.checkDeclaredValue(val, s.Type, s.Decl.Value.Span())
	s.Value = val
	if !isConstantStaticInit(val) {
		c.bag.Error(diagnostics.EConstUnsupported, s.Decl.Value.Span(),
			"a `static` initializer must be a constant expression (a literal or a cast of one): the storage exists before any code runs, so it cannot be computed")
	}
}

// staticTypeAllowed reports whether a `static` of type t is storable.
func staticTypeAllowed(t *Type) bool {
	if t == nil {
		return false
	}
	switch t.Kind {
	case TypeString, TypeVec, TypeSet, TypeHashMap, TypeClosure, TypeTraitObj:
		return false
	}
	return true
}

// isConstantStaticInit reports whether a lowered static initializer can be
// emitted as an LLVM global initializer.
//
// Only forms whose value is known before the program starts are accepted: the
// scalars, `&str` literals (the bytes live in .rodata), and a cast or negation
// of one of them - a cast of a literal is how a pointer global is initialized
// (`0 as *Node`), and negation is how a signed floor value is written.
func isConstantStaticInit(e Expr) bool {
	switch v := e.(type) {
	case *IntLit, *FloatLit, *BoolLit, *CharLit, *UnitLit, *StringLit:
		return true
	case *UnaryExpr:
		return v.Op == "-" && isConstantStaticInit(v.X)
	case *CastExpr:
		return isConstantStaticInit(v.X)
	}
	return false
}

// staticRef builds the expression a use of a static lowers to. It is a var
// reference carrying the *Static, so the emitter loads the module-level global
// of that name instead of reaching for a stack slot.
func staticRef(s *Static, span diagnostics.Span) Expr {
	return &VarExpr{
		SpanV: span,
		Var:   &LocalVar{Name: s.Name, Type: s.Type, IsMut: s.IsMut, Static: s, Span: span},
	}
}

// lookupStatic finds a static by the written path: the unqualified name first,
// then the qualified one, so a `static` of another module used as `mem::HEAD`
// resolves as well as a local module's plain `HEAD`.
func (c *checker) lookupStatic(path []string) *Static {
	if len(path) == 0 {
		return nil
	}
	if s, ok := c.prog.Symbols.Statics[path[len(path)-1]]; ok {
		return s
	}
	if s, ok := c.prog.Symbols.Statics[strings.Join(path, "::")]; ok {
		return s
	}
	return nil
}
