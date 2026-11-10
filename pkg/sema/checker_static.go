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
// before any code runs: a literal, a cast of one, a `&str` literal, or an
// aggregate (struct, tuple or array) whose every part is one of those.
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
	// The declared type is passed in as the expected type, exactly as a `let`
	// annotation is, so an unsuffixed literal in the initializer takes the
	// declared type instead of the `i32`/`f64` default: `static A: [u8; 3] =
	// [7; 3]` is a `[u8; 3]`, not a `[i32; 3]` rejected for not being one.
	// Without this, aggregates inherited a literals-default wart that `let`
	// does not have.
	val := c.checkExprAs(s.Decl.Value, s.Type, nil)
	val = c.checkDeclaredValue(val, s.Type, s.Decl.Value.Span())
	s.Value = val
	if !isConstantStaticInit(val) {
		c.bag.Error(diagnostics.EConstUnsupported, s.Decl.Value.Span(),
			"a `static` initializer must be a constant expression (a literal, a cast or negation of one, or a struct, tuple or array literal whose every field is one): the storage exists before any code runs, so it cannot be computed")
	}
}

// staticTypeAllowed reports whether a `static` of type t is storable: no owned
// handle may appear *anywhere* inside it.
//
// The walk is recursive because an aggregate can hide an owner. Before statics
// could be initialised with aggregates this only had to look at the top-level
// type, and a `struct State { name: String }` slipped through the check: the
// initializer was rejected a moment later for a different reason, so the hole was
// invisible. Once `State { name: "x" }` became a legal constant, the reason the
// hole existed had to be fixed instead of avoided - the global would own a String
// that no scope ever releases.
//
// Pointers and references stop the walk: a `*u8` field is an address, not an
// owner, which is exactly what a runtime stores.
func staticTypeAllowed(t *Type) bool {
	return staticTypeAllowedSeen(t, map[*Type]bool{})
}

func staticTypeAllowedSeen(t *Type, seen map[*Type]bool) bool {
	if t == nil {
		return false
	}
	switch t.Kind {
	case TypeString, TypeVec, TypeSet, TypeHashMap, TypeClosure, TypeTraitObj:
		return false
	case TypeStruct, TypeTuple:
		// A recursive struct with inline self-reference is already rejected as
		// infinitely sized, but the guard keeps the walk finite regardless.
		if seen[t] {
			return true
		}
		seen[t] = true
		for _, f := range t.Fields {
			if !staticTypeAllowedSeen(f.Type, seen) {
				return false
			}
		}
	case TypeEnum:
		// An enum is an aggregate too, and its payload is where an owner hides
		// when the top-level type is a sum: `enum Maybe { S(String), N }` is no
		// more storable than `struct State { name: String }`. Every variant is
		// walked, not only the reachable ones, because a static's *type* has to
		// be storable whatever value it currently holds.
		if seen[t] {
			return true
		}
		seen[t] = true
		for _, v := range t.Variants {
			for _, f := range v.Fields {
				if !staticTypeAllowedSeen(f.Type, seen) {
					return false
				}
			}
		}
	case TypeArray, TypeSlice:
		return staticTypeAllowedSeen(t.Elem, seen)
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
//
// An aggregate is a constant exactly when every part of it is: a struct literal
// whose every field initializer is a constant, a tuple literal of constants, and
// an array literal of constants (including the `[v; N]` repeat form, whose count
// must be an integer literal because the initializer has to fix the storage's
// length). This is what lets module state be *one* global of the shape the code
// wants rather than several scalars that every reader has to reassemble:
// `static GC: GcState = GcState { threshold: 1024, live: 0 }` is one address.
//
// The rule is recursive rather than a whitelist of shapes because a global
// initializer is recursive in exactly the same way: LLVM writes a constant
// aggregate as its element constants, and a nested struct is no different from a
// nested array.
func isConstantStaticInit(e Expr) bool {
	switch v := e.(type) {
	case *IntLit, *FloatLit, *BoolLit, *CharLit, *UnitLit, *StringLit:
		return true
	case *UnaryExpr:
		return v.Op == "-" && isConstantStaticInit(v.X)
	case *CastExpr:
		return isConstantStaticInit(v.X)
	case *StructLit:
		for _, f := range v.Fields {
			if !isConstantStaticInit(f.Value) {
				return false
			}
		}
		return true
	case *TupleLit:
		for _, el := range v.Elems {
			if !isConstantStaticInit(el) {
				return false
			}
		}
		return true
	case *ArrayLit:
		if v.RepeatVal != nil {
			return isConstantStaticInit(v.RepeatVal) && isConstantArrayCount(v.RepeatCnt)
		}
		// An empty `[]` names no element type and cannot size a global.
		if len(v.Elems) == 0 {
			return false
		}
		for _, el := range v.Elems {
			if !isConstantStaticInit(el) {
				return false
			}
		}
		return true
	}
	return false
}

// isConstantArrayCount reports whether an array repeat count is a compile-time
// integer. The count sizes the storage, so it cannot be computed at run time:
// the global's type is `[N x T]` and N is part of it.
func isConstantArrayCount(e Expr) bool {
	switch v := e.(type) {
	case *IntLit:
		return v.Val >= 0
	case *CastExpr:
		return isConstantArrayCount(v.X)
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
