package llvm

import (
	"github.com/kova/kova-compiler/pkg/sema"
)

// Destructuring patterns - tuple patterns and struct patterns - are lowered
// here. Both share the same shape: the scrutinee is a first-class aggregate
// value, each sub-pattern reads one field with `extractvalue`, and the field is
// then tested (emitPatternCond) and/or bound (bindPatternVars) recursively.
//
// Before this file existed, neither pattern kind was handled by the emitter at
// all: `emitPatternTest` fell into its conservative "always match" default and
// `bindPatternVars` had no case, so a tuple or struct arm matched every value
// and bound nothing. `match (1, 2) { (a, b) => println(a) }` printed a blank
// line and `match P { a: x, b: y } => println(x)` emitted `sext i32 undef`.
//
// A `..` rest element (TuplePat.HasRest / RestIndex) stands for the fields the
// pattern does not name; sema.RestFieldIndex maps a written sub-pattern to the
// field it binds, so `(first, ..)` binds field 0 and `(.., last)` binds the last
// field of any arity.

// patternValue resolves the value a destructuring pattern reads. A tuple or
// struct behind one or more references is loaded first, so
// `match &t { (a, b) => ... }` binds the fields of the pointed-to tuple exactly
// as the explicit `(*r).0` spelling would.
func (e *Emitter) patternValue(val string, ty *sema.Type) (string, *sema.Type) {
	for ty != nil && ty.Kind == sema.TypeRef && ty.Elem != nil {
		inner := e.llvmType(ty.Elem)
		loaded := e.fresh("patld")
		e.emitf("%s = load %s, %s* %s", loaded, inner, inner, val)
		val = loaded
		ty = ty.Elem
	}
	return val, ty
}

// fieldIndexByName returns the index of the field named name in a struct type,
// or -1 when the type has no such field.
func fieldIndexByName(t *sema.Type, name string) int {
	if t == nil {
		return -1
	}
	for i := range t.Fields {
		if t.Fields[i].Name == name {
			return i
		}
	}
	return -1
}

// emitTuplePatternCond computes the boolean condition for a tuple pattern:
// every written element must match the field it binds. It returns ("", true)
// when the pattern is irrefutable (no element is tested), so the caller can
// branch to the arm unconditionally.
func (e *Emitter) emitTuplePatternCond(p *sema.TuplePat, val string, ty *sema.Type) (string, bool) {
	v, t := e.patternValue(val, ty)
	if t == nil {
		// Unresolved scrutinee: reported where it was lowered. Never-match, so
		// an untestable arm cannot swallow every value (see
		// emitBuiltinVariantCond).
		return "false", false
	}
	if t.Kind != sema.TypeTuple {
		// A tuple pattern against something that is not a tuple has no field to
		// extract; answering "irrefutable" made the arm match every value with
		// no diagnostic (measured: `br label %mexpr_armN` with Err() nil), the
		// same silent control-flow rewrite emitEnumPatternCond reports.
		return e.failUntestablePattern("a tuple pattern", p,
			"the scrutinee is not a tuple, so there is no field to test")
	}
	if len(t.Fields) == 0 {
		// A zero-field tuple pattern (the unit pattern) genuinely matches every
		// value of its type: there is nothing to test.
		return "", true
	}
	structLL := e.llvmType(t)
	cond := ""
	for i, sub := range p.Subs {
		if sub == nil {
			continue
		}
		fi := sema.RestFieldIndex(i, len(p.Subs), len(t.Fields), p.HasRest, p.RestIndex)
		if fi < 0 || fi >= len(t.Fields) {
			continue
		}
		elem := e.fresh("patf")
		e.emitf("%s = extractvalue %s %s, %d", elem, structLL, v, fi)
		subCond, always := e.emitPatternCond(sub, elem, t.Fields[fi].Type)
		if always {
			continue
		}
		cond = e.andCond(cond, subCond)
	}
	if cond == "" {
		return "", true
	}
	return cond, false
}

// emitStructPatternCond computes the boolean condition for a struct pattern:
// every named field's sub-pattern must match that field.
func (e *Emitter) emitStructPatternCond(p *sema.StructPat, val string, ty *sema.Type) (string, bool) {
	v, t := e.patternValue(val, ty)
	if t == nil {
		// Unresolved scrutinee: reported where it was lowered. Never-match (see
		// emitBuiltinVariantCond).
		return "false", false
	}
	if t.Kind != sema.TypeStruct {
		// No field table to look a field up in: the pattern cannot be tested.
		// Irrefutable would widen the arm to every value, reported instead.
		return e.failUntestablePattern("a struct pattern", p,
			"the scrutinee is not a struct, so there is no field to test")
	}
	if len(t.Fields) == 0 {
		// An empty struct has no field to test, so its pattern genuinely matches
		// every value of that type.
		return "", true
	}
	structLL := e.llvmType(t)
	cond := ""
	for _, f := range p.Fields {
		if f.Sub == nil {
			continue
		}
		fi := fieldIndexByName(t, f.Name)
		if fi < 0 {
			continue
		}
		elem := e.fresh("patf")
		e.emitf("%s = extractvalue %s %s, %d", elem, structLL, v, fi)
		subCond, always := e.emitPatternCond(f.Sub, elem, t.Fields[fi].Type)
		if always {
			continue
		}
		cond = e.andCond(cond, subCond)
	}
	if cond == "" {
		return "", true
	}
	return cond, false
}

// andCond combines two conditions with `and i1`, or returns whichever one is
// present when the other is empty.
func (e *Emitter) andCond(a, b string) string {
	switch {
	case a == "":
		return b
	case b == "":
		return a
	}
	reg := e.fresh("patand")
	e.emitf("%s = and i1 %s, %s", reg, a, b)
	return reg
}

// bindTuplePatternVars binds the variables of a tuple pattern by extracting the
// field each written element binds. It must run inside the matched arm's block.
func (e *Emitter) bindTuplePatternVars(p *sema.TuplePat, val string, ty *sema.Type) {
	v, t := e.patternValue(val, ty)
	if t == nil || t.Kind != sema.TypeTuple || len(t.Fields) == 0 {
		return
	}
	structLL := e.llvmType(t)
	for i, sub := range p.Subs {
		if sub == nil {
			continue
		}
		fi := sema.RestFieldIndex(i, len(p.Subs), len(t.Fields), p.HasRest, p.RestIndex)
		if fi < 0 || fi >= len(t.Fields) {
			continue
		}
		elem := e.fresh("patf")
		e.emitf("%s = extractvalue %s %s, %d", elem, structLL, v, fi)
		e.bindPatternVars(sub, elem, t.Fields[fi].Type)
	}
}

// bindStructPatternVars binds the variables of a struct pattern from the fields
// it names.
func (e *Emitter) bindStructPatternVars(p *sema.StructPat, val string, ty *sema.Type) {
	v, t := e.patternValue(val, ty)
	if t == nil || len(t.Fields) == 0 {
		return
	}
	structLL := e.llvmType(t)
	for _, f := range p.Fields {
		if f.Sub == nil {
			continue
		}
		fi := fieldIndexByName(t, f.Name)
		if fi < 0 {
			continue
		}
		elem := e.fresh("patf")
		e.emitf("%s = extractvalue %s %s, %d", elem, structLL, v, fi)
		e.bindPatternVars(f.Sub, elem, t.Fields[fi].Type)
	}
}
