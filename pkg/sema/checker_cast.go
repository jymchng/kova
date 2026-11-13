package sema

import (
	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// Checking `as` conversions.
//
// A cast used to be resolved and nothing else: the checker gave `expr as T` the
// type T and left the pair unvalidated (chapter 03 section 8.5 recorded the
// gap). The backend, however, implements a closed matrix - the numeric
// conversions in numericConvert plus the address conversions (ptrtoint,
// inttoptr, bitcast) - and returns the value unchanged for every other pair.
// So a cast the backend has no conversion for reached llc as a register of the
// wrong type, after `./kova check` had accepted the program:
//
//	let c: char = "x" as char
//	// llc: error: '%sval2.4' defined with type '{ ptr, i64 }' but expected 'i32'
//	//      store i32 %sval2.4, i32* %v.1
//
//	let c: char = true as char
//	// llc: error: constant expression type mismatch: got type 'i1' but expected 'i32'
//	//      store i32 true, i32* %v.1
//
// and, worse than failing, a cast of the unit value `() as char` compiled and
// printed U+FFFD: the register handed to the char was whatever the slot
// happened to hold. The same hole existed for every other target - `true as
// i32`, `"x" as u8`, `S { n: 1 } as i64`, `p as f64` - so the rule is stated
// once, for the whole cast, rather than per target type.
//
// The rule is the backend's matrix, written as one predicate so the two cannot
// drift: a cast is accepted exactly when the backend converts the pair.
// Everything else is E-TYPE-045, which names the source type, the target type
// and the set a cast does accept.

// castClass is the group a type belongs to for the purpose of `as`: a number
// (every integer width, `char`, f16/f32/f64), an address (`&T` or `*T`), or
// something a cast has no conversion for at all.
type castClass int

const (
	castOther castClass = iota
	castNumber
	castAddress
)

// castClassOf classifies t. `char` is a number here, not an address: it is the
// 32-bit code point, and it takes part in the numeric matrix like an i32
// (chapter 03 section 8.5).
func castClassOf(t *Type) castClass {
	if t == nil {
		return castOther
	}
	if t.IsInteger() || t.Kind == TypeChar || t.IsFloat() {
		return castNumber
	}
	if t.Kind == TypeRef || t.Kind == TypePtr {
		return castAddress
	}
	return castOther
}

// castIsDefined reports whether `from as to` is a conversion the backend
// implements. It mirrors pkg/codegen/llvm's numericConvert:
//
//   - number to number, in every direction (int/int, int/float, float/float);
//   - address to address (a bitcast, or no instruction when the pointee types
//     already agree);
//   - address to an integer and an integer to an address (ptrtoint/inttoptr).
//
// The last pair is stated with IsInteger, not with castClass, because that is
// what the backend implements: a `char` is not an address quantity, so
// `p as char` and `c as *u8` have no conversion and are rejected rather than
// emitting the address at the char's width.
//
// from or to may be nil (an earlier error already reported the expression), and
// a type parameter or an unreduced projection is accepted as well: what it
// stands for is not known here, and instantiation is where it becomes concrete.
func castIsDefined(from, to *Type) bool {
	if from == nil || to == nil {
		return true
	}
	if isUnresolvedForCast(from) || isUnresolvedForCast(to) {
		return true
	}
	if typesEqualPtr(from, to) {
		return true
	}
	cf, ct := castClassOf(from), castClassOf(to)
	switch {
	case cf == castOther || ct == castOther:
		return false
	case cf == castNumber && ct == castNumber:
		return true
	case cf == castAddress && ct == castAddress:
		return true
	case cf == castAddress && ct == castNumber:
		return to.IsInteger()
	case cf == castNumber && ct == castAddress:
		return from.IsInteger()
	}
	return false
}

// isUnresolvedForCast reports a type whose cast behaviour is only decided when
// it is instantiated.
func isUnresolvedForCast(t *Type) bool {
	return t.Kind == TypeTypeParam || t.Kind == TypeProjection
}

// castAcceptedSet describes, for a diagnostic, what a cast to to accepts. An
// empty answer means the target itself is the unusable side.
func castAcceptedSet(to *Type) string {
	switch {
	case to.Kind == TypeChar:
		// `char` is a number, not an address, so an address source is not in
		// this list: `p as char` has no conversion.
		return "an integer of any width, a `char` or a float (f16, f32 or f64)"
	case to.IsInteger() || to.IsFloat():
		return "a number (an integer of any width, a `char` or f16/f32/f64) or an address (`&T` or `*T`)"
	case to.Kind == TypeRef || to.Kind == TypePtr:
		return "an integer of any width, a `&T` or a `*T`"
	}
	return ""
}

// castKindPhrase names what a non-numeric, non-address type is, so the
// diagnostic can say why the cast has no meaning rather than only that it does
// not.
func castKindPhrase(t *Type) string {
	if t == nil {
		return "not a number or an address"
	}
	// A rejected address source (an address cast to `char`, say) is an
	// address, not "something a cast cannot name": the phrase has to say what
	// the operand actually is.
	switch castClassOf(t) {
	case castNumber:
		return "a number"
	case castAddress:
		return "an address"
	}
	switch t.Kind {
	case TypeUnit:
		return "the unit value"
	case TypeBool:
		return "a boolean"
	case TypeStrRef, TypeString, TypeSlice:
		return "a string"
	case TypeArray, TypeVec, TypeTuple, TypeStruct, TypeEnum, TypeHashMap, TypeSet, TypeOption, TypeResult:
		return "an aggregate value"
	case TypeFn:
		return "a function pointer"
	case TypeClosure:
		return "a closure"
	case TypeTraitObj:
		return "a trait object"
	case TypeFuture:
		return "a future"
	case TypeNever:
		return "the never type"
	}
	return "not a number or an address"
}

// checkCast validates an explicit conversion. The expression keeps the declared
// target type either way, so a rejected cast does not cascade into the
// positions it is written in: the one diagnostic is the cast itself.
func (c *checker) checkCast(span diagnostics.Span, from, to *Type) {
	if castIsDefined(from, to) {
		return
	}
	if castAcceptedSet(to) == "" {
		// The target is the unusable side: `65 as String`, `1 as S`.
		c.bag.Error(diagnostics.EType045, span,
			"cannot cast to %s: a cast target must be a number (an integer of any width, a `char` or f16/f32/f64) or an address (`&T` or `*T`), and %s is %s",
			to, to, castKindPhrase(to))
		return
	}
	c.bag.Error(diagnostics.EType045, span,
		"cannot cast %s to %s: `as` to %s takes %s, but %s is %s",
		from, to, to, castAcceptedSet(to), from, castKindPhrase(from))
}
