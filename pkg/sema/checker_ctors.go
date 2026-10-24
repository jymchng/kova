package sema

import (
	"github.com/kova/kova-compiler/pkg/ast"
	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// Explicit generic enum constructors.
//
// Kova's four built-in enum constructors are generic:
//
//	Ok[T, E](value)   -> Result<T, E>
//	Err[T, E](error)  -> Result<T, E>
//	Some[T](value)    -> Option<T>
//	None[T]           -> Option<T>
//
// Historically the checker ignored explicit type arguments written with the
// turbofish syntax (`Ok[i32, String](42)`) and simply derived everything from
// the payload, silently substituting the unit type for the parameters it
// could not see. This file implements the real behaviour:
//
//   - the number of explicit type arguments is checked against the
//     constructor's arity;
//   - every type argument is resolved through the normal type resolver, so
//     unknown or invalid type names are reported;
//   - the payload is checked against the declared payload slot, so
//     incompatible payload types are rejected;
//   - the payload is coerced to the declared slot when a supported
//     conversion exists (e.g. &str -> String);
//   - when no explicit type arguments are given, the payload still drives
//     inference exactly as before (the remaining slots are marked
//     "unresolved" and completed by context, or reported as ambiguous when
//     there is nothing at all to infer from).

// Unresolved-slot markers for BuiltinExpr.Unresolved.
const (
	// CtorHoleElem marks the element slot: T of Result<T, E> and the
	// payload slot of Option<T>.
	CtorHoleElem = 1
	// CtorHoleOutput marks the error slot: E of Result<T, E>.
	CtorHoleOutput = 2
)

// ctorInfo describes one built-in generic enum constructor.
type ctorInfo struct {
	// name is the surface name as written by the user.
	name string
	// arity is the number of generic parameters.
	arity int
	// payloads is the number of value arguments the constructor takes.
	payloads int
	// builtin is the HIR builtin name used by the emitter.
	builtin string
	// hole is the slot left unresolved when no turbofish is supplied.
	hole int
}

// ctorFor returns the descriptor for a built-in generic constructor name.
func ctorFor(name string) (ctorInfo, bool) {
	switch name {
	case "Ok":
		return ctorInfo{name: "Ok", arity: 2, payloads: 1, builtin: "ok_ctor", hole: CtorHoleOutput}, true
	case "Err":
		return ctorInfo{name: "Err", arity: 2, payloads: 1, builtin: "err_ctor", hole: CtorHoleElem}, true
	case "Some":
		return ctorInfo{name: "Some", arity: 1, payloads: 1, builtin: "some_ctor", hole: 0}, true
	case "None":
		return ctorInfo{name: "None", arity: 1, payloads: 0, builtin: "none", hole: CtorHoleElem}, true
	}
	return ctorInfo{}, false
}

// checkBuiltinCtor type-checks a call to a built-in generic enum constructor
// (Ok / Err / Some / None). It returns the lowered expression and true when the
// callee is one of those constructors; otherwise it returns (nil, false) so the
// caller can continue with normal call resolution.
func (c *checker) checkBuiltinCtor(v *ast.CallExpr, id *ast.Ident) (Expr, bool) {
	info, ok := ctorFor(id.Path[len(id.Path)-1])
	if !ok {
		return nil, false
	}

	// Arity of the payload.
	if len(v.Args) != info.payloads {
		if len(v.Args) == 0 {
			// Nothing at all to infer from: this is genuinely ambiguous.
			c.bag.Error(diagnostics.ECtor002, v.S,
				"cannot infer type arguments for `%s()`: the constructor has no payload argument to infer from; "+
					"write the turbofish form `%s[%s](value)`",
				info.name, info.name, ctorPlaceholders(info))
		} else {
			c.bag.Error(diagnostics.ECtor001, v.S, "`%s` takes %d payload argument(s), got %d",
				info.name, info.payloads, len(v.Args))
		}
		return &UnitLit{SpanV: v.S}, true
	}

	// Check the payload (if any).
	var arg Expr
	if info.payloads == 1 {
		arg = c.checkExpr(v.Args[0])
	}

	if len(id.TurbofishTypeArgs) > 0 {
		return c.checkExplicitCtor(v, id, info, arg), true
	}

	// No explicit type arguments: keep the inference behaviour. The payload
	// determines one slot; the other slot (if any) stays unresolved until
	// context completes it.
	var ty *Type
	switch info.name {
	case "Some":
		ty = c.prog.Types.makeOption(c.typeOrUnit(arg))
	case "None":
		ty = c.prog.Types.makeOption(c.prog.Types.Unit)
	case "Ok":
		ty = c.prog.Types.makeResult(c.typeOrUnit(arg), c.prog.Types.Unit)
	case "Err":
		ty = c.prog.Types.makeResult(c.prog.Types.Unit, c.typeOrUnit(arg))
	}
	be := &BuiltinExpr{SpanV: v.S, Name: info.builtin, Ty: ty, Unresolved: info.hole}
	if arg != nil {
		be.Args = []Expr{arg}
	}
	return be, true
}

// checkExplicitCtor validates and lowers a constructor written with explicit
// type arguments, e.g. `Ok[i32, String](42)`.
func (c *checker) checkExplicitCtor(v *ast.CallExpr, id *ast.Ident, info ctorInfo, arg Expr) Expr {
	explicit := id.TurbofishTypeArgs
	if len(explicit) != info.arity {
		c.bag.Error(diagnostics.ECtor003, v.S, "generic constructor `%s` expects %d type argument(s), got %d; write `%s[%s]` or omit the type arguments and let inference determine them",
			info.name, info.arity, len(explicit), info.name, ctorPlaceholders(info))
		return &UnitLit{SpanV: v.S}
	}

	// Resolve each type argument. resolveType reports unknown/invalid names
	// itself; if it did, stop so we don't cascade a second diagnostic.
	errsBefore := len(c.bag.Errors())
	args := make([]*Type, len(explicit))
	for i, t := range explicit {
		args[i] = c.resolveType(t)
	}
	if len(c.bag.Errors()) > errsBefore {
		return &UnitLit{SpanV: v.S}
	}

	var ty *Type
	switch info.name {
	case "Ok", "Err":
		ty = c.prog.Types.makeResult(args[0], args[1])
	case "Some", "None":
		ty = c.prog.Types.makeOption(args[0])
	}

	// Validate the payload against the declared payload slot.
	if arg != nil {
		var slot *Type
		switch info.name {
		case "Ok":
			slot = ty.Elem
		case "Err":
			slot = ty.Output
		case "Some":
			slot = ty.Elem
		}
		at := arg.Type()
		switch {
		case slot == nil:
			// nothing to check
		case c.assignable(at, slot):
			arg = c.tryCoerce(arg, slot)
		case c.innerCoercible(at, slot):
			arg = c.tryCoerce(arg, slot)
		default:
			c.bag.Error(diagnostics.ECtor005, v.Args[0].Span(),
				"type argument mismatch in `%s`: the constructor was given the type %s for its payload, but the payload expression has type %s",
				info.name, slot, at)
		}
	}

	be := &BuiltinExpr{SpanV: v.S, Name: info.builtin, Ty: ty}
	if arg != nil {
		be.Args = []Expr{arg}
	}
	return be
}

// checkNoneTypeArg handles the parenthesised-less unit constructor form
// `None[i32]`, which is lowered by checkIdent (there is no call expression).
func (c *checker) checkNoneTypeArg(v *ast.Ident) Expr {
	info, _ := ctorFor("None")
	explicit := v.TurbofishTypeArgs
	if len(explicit) != info.arity {
		c.bag.Error(diagnostics.ECtor004, v.S, "generic constructor `None` expects %d type argument, got %d", info.arity, len(explicit))
		return &UnitLit{SpanV: v.S}
	}
	errsBefore := len(c.bag.Errors())
	elem := c.resolveType(explicit[0])
	if len(c.bag.Errors()) > errsBefore {
		return &UnitLit{SpanV: v.S}
	}
	return &BuiltinExpr{SpanV: v.S, Name: "none", Ty: c.prog.Types.makeOption(elem)}
}

// ctorPlaceholders renders the generic parameter names of a constructor for
// use in diagnostics.
func ctorPlaceholders(info ctorInfo) string {
	switch info.arity {
	case 2:
		return "T, E"
	default:
		return "T"
	}
}

// typeOrUnit returns the type of an expression, or the unit type when the
// expression has no type (e.g. a recovering error node).
func (c *checker) typeOrUnit(e Expr) *Type {
	if e == nil {
		return c.prog.Types.Unit
	}
	if t := e.Type(); t != nil {
		return t
	}
	return c.prog.Types.Unit
}

// innerCoercible reports whether a value of type `from` can be converted, by a
// supported built-in conversion, into a value of type `to` **when it sits in a
// payload slot of a rebuilt Result/Option value**. The accepted conversions
// mirror exactly what the LLVM emitter's coerceFieldValue / rebuildResultValue
// can generate:
//
//   - identical types;
//   - the unit type, which stands for an unresolved constructor slot that the
//     context is supplying (see BuiltinExpr.Unresolved);
//   - &str <-> String;
//   - Result/Option rebuilt recursively.
//
// Anything else is a genuine type error and must be reported rather than
// silently rebuilt with a zero initializer.
func (c *checker) innerCoercible(from, to *Type) bool {
	if from == nil || to == nil {
		return true
	}
	if from == to {
		return true
	}
	// Named types are materialised as a fresh *Type wrapper every time the
	// checker resolves them (c.namedType), so pointer identity is not enough
	// here: `Result<(), IoErr>` returned from a function declared
	// `Result<i32, IoErr>` must have its Ok slot rebuilt even though the two
	// IoErr wrappers differ. Compare named types by mangled path instead.
	if from.Kind == to.Kind && from.Named != nil && to.Named != nil {
		if from.Named == to.Named {
			return true
		}
		if from.Path != "" && from.Path == to.Path {
			return true
		}
	}
	if from.Kind == TypeUnit {
		// Placeholder for an unresolved constructor parameter.
		return true
	}
	if to.Kind == TypeUnit {
		// The target slot carries no value (`Result<(), E>`), so whatever the
		// source produced in that slot is simply dropped. The emitter inserts
		// a zero initializer for it.
		return true
	}
	if from.Kind == TypeStrRef && to.Kind == TypeString {
		return true
	}
	if from.Kind == TypeString && to.Kind == TypeStrRef {
		return true
	}
	if from.Kind == TypeResult && to.Kind == TypeResult {
		return c.innerCoercible(from.Elem, to.Elem) && c.innerCoercible(from.Output, to.Output)
	}
	if from.Kind == TypeOption && to.Kind == TypeOption {
		return c.innerCoercible(from.Elem, to.Elem)
	}
	return false
}
