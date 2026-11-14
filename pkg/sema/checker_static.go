package sema

import (
	"strings"

	"github.com/kova/kova-compiler/pkg/ast"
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
// before any code runs: a literal, a `&str` literal, arithmetic, comparison or
// shift over those, a cast or negation of one, or an aggregate (struct, tuple or
// array) whose every part is a constant. It is folded here to the literal or
// aggregate of literals it stands for, using the same evaluator a `const`
// initializer is checked with, so `static THRESHOLD: i32 = 1024 * 1024` and
// `const THRESHOLD: i32 = 1024 * 1024` cannot disagree about what is constant.
// Computing the value at run time would need an entry point that runs before
// `main`, and an ordering guarantee against every function that might read the
// static.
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
	c.resolveStaticDeclaredType(s)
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
	if folded := c.foldStaticInit(val); folded != nil {
		val = folded
	} else if _, alreadyReported := val.(*UnitLit); !alreadyReported {
		c.bag.Error(diagnostics.EConstUnsupported, s.Decl.Value.Span(),
			"a `static` initializer must be a constant expression (a literal, arithmetic, comparison or shift over literals, a cast or negation of one, or a struct, tuple or array literal whose every field is one): the storage exists before any code runs, so it cannot be computed")
	}
	s.Value = val
}

// prepareStatics resolves every static's declared type, in every module,
// before any function body is checked.
//
// One pass over the whole program rather than per module, because the first
// body to be checked may belong to the root module while the static it reads is
// declared in a child module that is checked later.
func (c *checker) prepareStatics() {
	for _, m := range c.prog.Modules {
		for _, s := range m.Statics {
			c.resolveStaticDeclaredType(s)
		}
	}
}

// resolveStaticDeclaredType resolves a static's *declared* type once.
//
// The type of a static belongs to its declaration, not to the module whose
// body happens to be checked first. A read of another module's static by
// qualified name (`a::x`) lowers to a load whose LLVM type comes from
// Static.Type, and a body in `main` can read `a::x` before module `a` has been
// checked. Leaving Type unset until checkStatic ran therefore gave that read a
// nil type: printArg drops a nil-typed argument without a word (`println(a::x)`
// printed only the newline) and a nil type in a branch condition reached
// codegen as `void`, which llc rejected with "void type only allowed for
// function results". So every static's declared type is resolved up front, for
// every module, before any body is checked - the same reason every function
// signature is resolved and every `const` is lowered before the bodies.
//
// The resolution runs with c.cur set to the *declaring* module, so a type name
// that is only visible inside that module (`static buf: Buf`) still resolves.
// TypeDone makes the call idempotent, so an unresolvable type is reported once
// by whichever call reaches it first and never a second time from checkStatic.
func (c *checker) resolveStaticDeclaredType(s *Static) {
	if s == nil || s.Decl == nil || s.TypeDone {
		return
	}
	s.TypeDone = true
	oldCur := c.cur
	if s.Mod != nil {
		c.cur = s.Mod
	}
	s.Type = c.resolveType(s.Decl.Type)
	c.cur = oldCur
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

// foldStaticInit reduces a lowered static initializer to the constant form
// codegen can write as an LLVM global initializer, or returns nil when the
// initializer is not a constant at all.
//
// The rule is the *same* rule a `const` initializer uses, and it is the same
// code: foldConstExpr (checker_const.go) is what a `const` is checked with, and
// this function reuses it for every leaf. Sharing the evaluator is the point -
// before this the static position had a second, narrower predicate that accepted
// only a literal, a cast or negation of one, so the two positions disagreed:
// `const N: i32 = 1024 * 1024` folded while `static N: i32 = 1024 * 1024` was
// E-CONST-UNSUPPORTED, and a runtime threshold had to be spelled as a folded
// decimal. They can no longer drift, because there is one folder.
//
// Three shapes are added on top of the scalar folder, and each is judged by the
// same rule recursively:
//
//   - a cast (`0 as *Node`, the null a pointer global starts as) is a constant
//     when its operand is;
//   - a struct or tuple literal is a constant when every field is, so
//     `static GC: GcState = GcState { threshold: 1024 * 1024, live: 0 }` is one
//     global of the aggregate's shape;
//   - an array literal is a constant when every element is, and the `[v; N]`
//     repeat form additionally needs a count that folds to a non-negative
//     integer, because the length is part of the storage's type.
//
// A call, a read of a local or a field access folds to nothing, which is the
// rejection: the storage exists before any code runs, so there is no moment at
// which such an expression could be evaluated. The refusal of an initializer
// that needs *storage* (a `String`, `Vec`, ...) happens earlier, on the declared
// type, in checkStatic.
func (c *checker) foldStaticInit(e Expr) Expr {
	if e == nil {
		return nil
	}
	// The scalar folder: literals, signed literals, `!`, and arithmetic,
	// comparison, bitwise or shift over those. A failed reduction that has
	// already been reported (division by zero, a value that does not fit) comes
	// back as a *UnitLit, which is deliberately treated as "folded" so the
	// caller does not add a second, less specific message about it.
	if folded := c.foldConstExpr(e); folded != nil {
		return folded
	}
	switch v := e.(type) {
	case *CastExpr:
		inner := c.foldStaticInit(v.X)
		if inner == nil {
			return nil
		}
		cp := *v
		cp.X = inner
		return &cp
	case *StructLit:
		fields := make([]StructLitField, len(v.Fields))
		for i, f := range v.Fields {
			val := c.foldStaticInit(f.Value)
			if val == nil {
				return nil
			}
			fields[i] = StructLitField{Field: f.Field, Value: val}
		}
		cp := *v
		cp.Fields = fields
		return &cp
	case *TupleLit:
		elems := make([]Expr, len(v.Elems))
		for i, el := range v.Elems {
			folded := c.foldStaticInit(el)
			if folded == nil {
				return nil
			}
			elems[i] = folded
		}
		cp := *v
		cp.Elems = elems
		return &cp
	case *ArrayLit:
		return c.foldStaticArray(v)
	}
	return nil
}

// foldStaticArray is the array half of foldStaticInit: every element must fold,
// and the repeat form's count must fold to a non-negative integer literal.
func (c *checker) foldStaticArray(v *ArrayLit) Expr {
	cp := *v
	if v.RepeatVal != nil {
		val := c.foldStaticInit(v.RepeatVal)
		if val == nil {
			return nil
		}
		cnt := c.foldConstExpr(v.RepeatCnt)
		n, ok := cnt.(*IntLit)
		if val == nil || !ok || n.Val < 0 {
			return nil
		}
		cp.RepeatVal = val
		cp.RepeatCnt = cnt
		return &cp
	}
	// An empty `[]` names no element type and cannot size a global.
	if len(v.Elems) == 0 {
		return nil
	}
	elems := make([]Expr, len(v.Elems))
	for i, el := range v.Elems {
		folded := c.foldStaticInit(el)
		if folded == nil {
			return nil
		}
		elems[i] = folded
	}
	cp.Elems = elems
	return &cp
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

// staticUseKey identifies one use site of one static, so the privacy
// diagnostic is emitted once per site even when an expression is checked more
// than once (a compound assignment reads its target and writes it, `&S` builds
// an address of the same name).
type staticUseKey struct {
	s    *Static
	file string
	off  int
}

// staticAccessible reports whether a use of the static `s`, written as
// `written`, is allowed from the module currently being checked, and reports a
// source-spanned diagnostic when it is not.
//
// It is constAccessible's rule applied to storage: a private static is not
// reachable from a *different* module, whether it is written qualified
// (`m::f_n`) or by a bare name that the program-wide table happens to hold (the
// root module's statics are in that table whatever their visibility).
//
// This was the last item kind with no visibility check at all, which is what
// made chapter 05 §8's "`pub` governs only whether another module may name it
// at all" false: a child module declaring `static f_n: i32 = 10` without `pub`
// and a root module reading `println(m::f_n)` type-checked clean and printed
// 10, while the same shape for a private constant (`m::SECRET`) or function
// (`m::hidden()`) was correctly `E-USE-PRIVATE`.
//
// A `pub` static, a static used inside the very module that declares it, and
// any static whose declaring module cannot be determined are always allowed, so
// a module's own state and every `pub` static keep working exactly as before -
// which is why every state static of the runtime (`std/runtime/gc.kova`,
// `io.kova`, `format.kova`) and of the front end (`compiler/*.kova`) can stay
// private: each is read and written only by its own module.
func (c *checker) staticAccessible(s *Static, written string, span diagnostics.Span) bool {
	if s == nil || s.Decl == nil || s.Decl.Visibility == ast.VisPub {
		return true
	}
	if c.cur == nil || s.Mod == nil || s.Mod.FullPath == c.cur.FullPath {
		return true
	}
	key := staticUseKey{s: s, file: span.Start.File, off: span.Start.Offset}
	if c.staticPrivateReported[key] {
		return false
	}
	if c.staticPrivateReported == nil {
		c.staticPrivateReported = make(map[staticUseKey]bool)
	}
	c.staticPrivateReported[key] = true
	c.bag.Error(diagnostics.EUsePrivate, span, "static %s is private and cannot be accessed from module %s",
		written, c.cur.FullPath)
	return false
}

// lookupStatic finds a static by the written path, relative to the module the
// use is written in. A bare name is the current module's static first and the
// bare-name table second (that table only holds pub items and the root
// module's), so two modules that each declare `static f_ready` do not shadow
// each other. A qualified path is tried as written and then relative to the
// enclosing module, so a nested module's item (`mem::HEAD` inside `mem`) is
// found before an outer module's same-named one.
func (c *checker) lookupStatic(path []string) *Static {
	if len(path) == 0 {
		return nil
	}
	name := path[len(path)-1]
	if len(path) > 1 {
		joined := strings.Join(path, "::")
		if s, ok := c.prog.Symbols.Statics[joined]; ok {
			return s
		}
		if c.cur != nil {
			if s, ok := c.prog.Symbols.Statics[mangleName(c.cur, joined)]; ok {
				return s
			}
		}
	}
	if c.cur != nil {
		if s, ok := c.prog.Symbols.Statics[mangleName(c.cur, name)]; ok {
			return s
		}
	}
	if s, ok := c.prog.Symbols.Statics[name]; ok {
		return s
	}
	return nil
}
