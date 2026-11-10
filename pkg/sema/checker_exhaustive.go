package sema

import (
	"strings"

	"github.com/kova/kova-compiler/pkg/ast"
	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// Match exhaustiveness.
//
// Kova matches must cover every alternative of a *finite* scrutinee type:
// user-defined enums, Option<T> (Some/None) and Result<T, E> (Ok/Err). A
// match over such a type is rejected unless every variant is matched or an
// irrefutable pattern (a binding such as `x` or the wildcard `_`) appears
// without a guard.
//
// Scrutinee types without an enumerable set of constructors — integers,
// floats, bools, strings, tuples, structs, arrays, ... — are never forced to
// be exhaustive, because the compiler cannot (in general) decide whether a set
// of literal patterns covers the whole type. Only enum/Option/Result
// scrutinees are checked, and only at the top level of the pattern.
//
// Besides missing variants the pass diagnoses obviously unreachable arms:
//
//   - an arm that follows an irrefutable arm without a guard;
//   - an arm that repeats a variant already matched by an earlier arm.
//
// Those are reported as *warnings* with the arm's source location, not as
// errors: dead arms are dead code, and rejecting the program would break
// programs that compile today (a defensive trailing `_` arm, for example).
// Arms carrying a guard are always considered reachable, because the guard may
// evaluate to false for the values the pattern matches.

// matchDomain is the finite set of alternatives a scrutinee type can take.
type matchDomain struct {
	// name is used in diagnostics ("Shape", "Option", "Result").
	name string
	// variants holds the alternative names in declaration order.
	variants []string
}

// matchDomainOf returns the finite alternative set of ty. ok is false for
// scrutinee types that have no enumerable set of constructors; those matches
// are never required to be exhaustive.
func (c *checker) matchDomainOf(ty *Type) (matchDomain, bool) {
	if ty == nil {
		return matchDomain{}, false
	}
	switch ty.Kind {
	case TypeEnum:
		// An enum declared in a module that has not been checked yet may not
		// have had its variants resolved; variant *names* are registered by
		// the resolver pass, but fields are resolved on demand.
		if ty.Named != nil {
			c.ensureEnumFieldsResolved(ty.Named)
		}
		variants := c.enumVariantList(ty)
		if len(variants) == 0 {
			// Uninhabited (or unresolvable) enum: nothing to cover.
			return matchDomain{}, false
		}
		names := make([]string, 0, len(variants))
		for i := range variants {
			names = append(names, variants[i].Name)
		}
		name := ty.Name
		if name == "" && ty.Named != nil {
			name = ty.Named.Name
		}
		return matchDomain{name: name, variants: names}, true
	case TypeOption:
		return matchDomain{name: "Option", variants: []string{"Some", "None"}}, true
	case TypeResult:
		return matchDomain{name: "Result", variants: []string{"Ok", "Err"}}, true
	}
	return matchDomain{}, false
}

// enumVariantList returns the resolved variant list of an enum type, falling
// back to the declaration when the type instance has not been populated (which
// happens for an imported enum whose module has not been checked yet) and to a
// declaration-level resolution for generic enums, whose field lists are built
// per instantiation. Every consumer of the variant list - exhaustiveness
// checking included - must see the same field-carrying variants as the pattern
// checker, otherwise a missing-variant diagnostic can name a variant whose
// payload was never resolved.
func (c *checker) enumVariantList(ty *Type) []Variant {
	if ty == nil {
		return nil
	}
	// Follow an alias-typed scrutinee (`type SA = Shape`) so exhaustiveness
	// checks the enum that is really being matched instead of reporting the
	// alias as a non-enum.
	ty = c.aliasExpandingType(ty)
	return c.patternEnumVariants(ty.Named, ty)
}

// bareEnumVariantIndex reports whether name is one of the variants of the
// enum type ty, returning its index. Used to decide whether an unqualified
// identifier pattern is a variant pattern (see checkPattern) instead of a
// binding.
func (c *checker) bareEnumVariantIndex(ty *Type, name string) (int, bool) {
	if ty == nil || ty.Kind != TypeEnum {
		return -1, false
	}
	if ty.Named != nil {
		c.ensureEnumFieldsResolved(ty.Named)
	}
	variants := c.enumVariantList(ty)
	for i := range variants {
		if variants[i].Name == name {
			return i, true
		}
	}
	return -1, false
}

// bareVariantPattern lowers an unqualified identifier pattern to a variant
// pattern when the name denotes one of the scrutinee's variants. It returns
// ok=false when the identifier is not a variant name, in which case the caller
// keeps lowering it as an ordinary binding pattern.
//
// Both user-defined enums and the built-in Option/Result types are handled:
// only the parenthesised spellings (`Circle(r)`, `Some(x)`) reach the
// *ast.EnumPattern branch of checkPattern, so `match s { Circle => ... }` and
// `match o { None => ... }` are lowered here.
func (c *checker) bareVariantPattern(ty *Type, name string) (Pattern, bool) {
	switch {
	case ty == nil:
		return nil, false
	case ty.Kind == TypeOption:
		switch name {
		case "None":
			return &BuiltinVariantPat{Variant: "None"}, true
		case "Some":
			// Bare `Some` matches every Some value; the payload is not bound.
			return &BuiltinVariantPat{Variant: "Some"}, true
		}
		return nil, false
	case ty.Kind == TypeResult:
		switch name {
		case "Ok":
			return &BuiltinVariantPat{Variant: "Ok"}, true
		case "Err":
			return &BuiltinVariantPat{Variant: "Err"}, true
		}
		return nil, false
	}
	if vi, ok := c.bareEnumVariantIndex(ty, name); ok {
		return &EnumPat{Named: ty.Named, Variant: vi, IsUnit: len(c.enumVariantList(ty)[vi].Fields) == 0}, true
	}
	return nil, false
}

// armCoverage describes what a single arm pattern can match.
type armCoverage struct {
	// variants lists the domain variants the arm can match.
	variants []string
	// irrefutable is true when the pattern matches every value of the whole
	// domain (a wildcard or a binding).
	irrefutable bool
	// full records, per variant, that the pattern matches *every value* of
	// that variant. Only discriminants without refutable sub-patterns qualify:
	// `Wrap(other)` covers all Wrap values, `Wrap(Inner::One(n))` does not.
	full map[string]bool
}

// patternCoverage reports which variants of the domain a pattern matches and
// whether the pattern is irrefutable (i.e. matches every possible value, such
// as a binding or the wildcard `_`).
func patternCoverage(pat Pattern, scrutTy *Type, dom matchDomain, inDom map[string]bool) armCoverage {
	cov := armCoverage{full: map[string]bool{}}
	switch p := pat.(type) {
	case *WildPat:
		if p.Rejected {
			// A rejected pattern matches nothing. checkMatchExhaustive has
			// already stopped for the whole match when it sees one (see
			// patternHasRejection); this keeps the placeholder from being
			// mistaken for an irrefutable catch-all on any other path.
			return armCoverage{full: map[string]bool{}}
		}
		cov.irrefutable = true
	case *IdentPat:
		// A plain binding matches anything. (Bare variant names never reach
		// this point: checkPattern lowers them to variant patterns.)
		cov.irrefutable = true
	case *OrPat:
		for _, alt := range p.Alts {
			sub := patternCoverage(alt, scrutTy, dom, inDom)
			if sub.irrefutable {
				cov.irrefutable = true
			}
			cov.variants = append(cov.variants, sub.variants...)
			for v, full := range sub.full {
				if full {
					cov.full[v] = true
				}
			}
		}
	case *EnumPat:
		if p.Named == nil || p.Variant < 0 || p.Variant >= len(dom.variants) {
			return cov
		}
		// The pattern must belong to the scrutinee's enum: a mismatching enum
		// is reported as a type error elsewhere and must not count as
		// coverage here.
		if root := scrutTy.Named; root != nil && p.Named.Path != root.Path {
			return cov
		}
		name := dom.variants[p.Variant]
		if !inDom[name] {
			return cov
		}
		cov.variants = []string{name}
		cov.full[name] = subsIrrefutable(p.Subs, scrutTy, dom, inDom)
	case *BuiltinVariantPat:
		if !inDom[p.Variant] {
			return cov
		}
		cov.variants = []string{p.Variant}
		cov.full[p.Variant] = subsIrrefutable(p.Subs, scrutTy, dom, inDom)
	case *TuplePat:
		// A tuple pattern matches every value of a tuple scrutinee exactly when
		// each element it names (the rest ignores the others) is itself
		// irrefutable: `(a, ..)` is a catch-all, `(0, ..)` is not. Before this,
		// a tuple pattern was neither irrefutable nor a variant cover, so a
		// total `match t { (a, b) => ... }` was reported non-exhaustive and the
		// emitter appended a runtime trap to a match that could not fall
		// through.
		cov.irrefutable = subsIrrefutable(p.Subs, scrutTy, dom, inDom)
	case *StructPat:
		// Same rule for a struct pattern: irrefutable when every named field's
		// sub-pattern is (a struct pattern must name every field or say `..`).
		irref := true
		for _, f := range p.Fields {
			if f.Sub == nil {
				continue
			}
			if !patternCoverage(f.Sub, scrutTy, dom, inDom).irrefutable {
				irref = false
				break
			}
		}
		cov.irrefutable = irref
	}
	// Literal patterns are refutable and never cover a whole variant; nested
	// exhaustiveness is intentionally not required.
	return cov
}

// subsIrrefutable reports whether a variant pattern's sub-patterns match every
// possible payload of that variant. No sub-patterns at all means the arm tests
// the discriminant only, which covers the whole variant.
func subsIrrefutable(subs []Pattern, scrutTy *Type, dom matchDomain, inDom map[string]bool) bool {
	for _, sub := range subs {
		if sub == nil {
			continue
		}
		if !patternCoverage(sub, scrutTy, dom, inDom).irrefutable {
			return false
		}
	}
	return true
}

// fullyCoveredVariant reports whether every variant the arm can match has
// already been fully covered by an earlier arm, naming the first offending
// variant. Partially covered variants (refutable sub-patterns) stay reachable,
// so `Wrap(Inner::One(n))` followed by `Wrap(Inner::Two(n))` is not dead code.
func fullyCoveredVariant(cov armCoverage, seen map[string]bool) (string, bool) {
	if len(cov.variants) == 0 {
		return "", false
	}
	for _, v := range cov.variants {
		if !cov.full[v] || !seen[v] {
			return "", false
		}
	}
	return cov.variants[0], true
}

// patternHasRejection reports whether pat, or any sub-pattern of it, was
// rejected by checkPattern and lowered to the `WildPat{Rejected: true}`
// placeholder. Such an arm matches nothing as far as exhaustiveness is
// concerned; the diagnostic that explains the rejection has already been
// emitted, so checkMatchExhaustive gives up on the whole match instead of
// deriving further diagnostics from the placeholder.
func patternHasRejection(pat Pattern) bool {
	switch p := pat.(type) {
	case *WildPat:
		return p.Rejected
	case *TuplePat:
		for _, sub := range p.Subs {
			if patternHasRejection(sub) {
				return true
			}
		}
	case *EnumPat:
		for _, sub := range p.Subs {
			if patternHasRejection(sub) {
				return true
			}
		}
	case *BuiltinVariantPat:
		for _, sub := range p.Subs {
			if patternHasRejection(sub) {
				return true
			}
		}
	case *OrPat:
		for _, alt := range p.Alts {
			if patternHasRejection(alt) {
				return true
			}
		}
	case *StructPat:
		for _, f := range p.Fields {
			if patternHasRejection(f.Sub) {
				return true
			}
		}
	}
	return false
}

// checkMatchExhaustive verifies that the arms of a match cover every variant
// of a finite scrutinee type, and reports unreachable arms. span is the span
// of the whole match expression/statement (used for the "missing variants"
// error); each arm's own span is used for unreachable-arm diagnostics.
//
// It returns true when control can never fall off the end of the match
// without matching an arm: either the arms cover every variant of a finite
// scrutinee type, or a non-guarded irrefutable arm makes the match total. A
// non-enumerable scrutinee type is never forced to be exhaustive, so its
// result is true only when such a catch-all arm is present. The emitter uses
// the result to tell dead code apart from a genuine runtime failure.
// warnUnreachableArm reports one arm an earlier arm has made dead. `dup` is the
// variant an earlier arm already matched in full, or "" when the earlier arm
// was a catch-all.
//
// The wording follows the arm's origin, because the user cannot always act on
// "the arm is unreachable": the arm of an `if let`/`while let` that no one wrote
// (`ast.ArmLetFallthrough`) is the compiler's own total arm, so it is reported
// nowhere; the `else` of an `if let` (`ast.ArmLetElse`) is user source, but the
// thing to change is the `if let`'s pattern, not a match arm the user never
// mentioned - which is what W-LET-EXHAUST says.
func (c *checker) warnUnreachableArm(arm MatchArm, armSpan diagnostics.Span, dup string) {
	switch arm.Origin {
	case ast.ArmLetFallthrough:
		return
	case ast.ArmLetElse:
		c.bag.Warning(diagnostics.WLetExhaust, armSpan,
			"the `else` branch of this `if let` can never run: the pattern always matches")
		return
	}
	if dup != "" {
		c.bag.Warning(diagnostics.WMatch002, armSpan, "unreachable match arm: variant `%s` is already matched by an earlier arm", dup)
		return
	}
	c.bag.Warning(diagnostics.WMatch001, armSpan, "unreachable match arm: an earlier arm already matches every value")
}

// armSpanOf is the source location to report an arm diagnostic at: the arm's
// own span when the parser or the desugaring gave it one, and the match's span
// otherwise, so a diagnostic never lands at line 0.
func armSpanOf(arm MatchArm, matchSpan diagnostics.Span) diagnostics.Span {
	if arm.Span.Start.Line != 0 {
		return arm.Span
	}
	return matchSpan
}

func (c *checker) checkMatchExhaustive(span diagnostics.Span, scrutTy *Type, arms []MatchArm) bool {
	// An arm whose pattern could not be checked at all (arity mismatch, unknown
	// variant, wrong scrutinee type) is lowered to a `WildPat{Rejected: true}`
	// placeholder so that the rest of the arm is still checked. The placeholder
	// is irrefutable, so this pass used to read it as a catch-all: every
	// following arm was reported as `unreachable match arm`, and the match was
	// *also* reported as non-exhaustive because the rejected pattern had
	// contributed no variant. Only the diagnostic that explains the rejection
	// is worth reporting, so derive nothing from this match.
	for i := range arms {
		if patternHasRejection(arms[i].Pattern) {
			return false
		}
	}
	dom, enumerable := c.matchDomainOf(scrutTy)
	inDom := make(map[string]bool, len(dom.variants))
	for _, v := range dom.variants {
		inDom[v] = true
	}
	covered := make(map[string]bool, len(dom.variants))
	// fullyCovered tracks the variants for which an earlier arm matched every
	// possible payload, which is what makes a later duplicate arm dead code.
	fullyCovered := make(map[string]bool, len(dom.variants))
	catchAll := false
	for i := range arms {
		arm := arms[i]
		cov := patternCoverage(arm.Pattern, scrutTy, dom, inDom)
		// A non-enumerable scrutinee type (integers, bools, strings, structs,
		// ...) never forces exhaustiveness and never produces unreachable-arm
		// warnings here: the compiler cannot decide which literals a type can
		// take, so it does not judge a user's `match` over one. The `else` of an
		// `if let` is the exception, and it is not a judgement about the type's
		// constructors at all: the sugar is `match e { p => a, _ => b }`, so a
		// pattern that cannot fail leaves the second arm nothing to match
		// whatever `e`'s type is. Reporting it here is what makes
		// `if let x = 5 { .. } else { .. }` say W-LET-EXHAUST, as the README and
		// PRD section 12 promise, instead of only the Option/enum spellings.
		if !enumerable {
			if arm.Origin == ast.ArmLetElse && arm.Guard == nil && catchAll {
				c.warnUnreachableArm(arm, armSpanOf(arm, span), "")
			}
			if arm.Guard == nil && cov.irrefutable {
				catchAll = true
			}
			continue
		}
		armSpan := armSpanOf(arm, span)
		// A guarded arm never makes later arms unreachable: the guard can
		// fail for every value the pattern matches.
		if arm.Guard != nil {
			continue
		}
		if catchAll {
			c.warnUnreachableArm(arm, armSpan, "")
			continue
		}
		if dup, ok := fullyCoveredVariant(cov, fullyCovered); ok {
			c.warnUnreachableArm(arm, armSpan, dup)
			continue
		}
		for _, name := range cov.variants {
			covered[name] = true
			if cov.full[name] {
				fullyCovered[name] = true
			}
		}
		if cov.irrefutable {
			catchAll = true
		}
	}
	if catchAll {
		return true
	}
	if !enumerable {
		// No irrefutable arm: control can fall off the end of the match
		// without matching anything, which the emitter turns into a trap.
		return false
	}
	var missing []string
	for _, v := range dom.variants {
		if !covered[v] {
			missing = append(missing, v)
		}
	}
	// A variant can be named by an arm that only matches part of its payload
	// (`Some(Some(v))` leaves `Some(None)` open). Those paths are missing cases
	// too, and naming them is what makes the diagnostic actionable - see
	// checker_exhaustive_nested.go.
	missing = append(missing, c.nestedMissingVariants(arms, scrutTy, dom, covered)...)
	if len(missing) == 0 {
		return true
	}
	if len(missing) == 0 {
		return true
	}
	c.bag.Error(diagnostics.EMatch003, span,
		"non-exhaustive match on %s: %s; add the missing arm(s) or a wildcard (`_`) arm",
		dom.name, missingVariantsText(missing))
	return false
}

// firstCovered returns the first name in names that is already present in
// seen.
func firstCovered(names []string, seen map[string]bool) (string, bool) {
	for _, n := range names {
		if seen[n] {
			return n, true
		}
	}
	return "", false
}

// missingVariantsText renders `B` / `B`, `C` for diagnostics.
func missingVariantsText(missing []string) string {
	quoted := make([]string, 0, len(missing))
	for _, m := range missing {
		quoted = append(quoted, "`"+m+"`")
	}
	if len(quoted) == 1 {
		return "missing variant " + quoted[0]
	}
	return "missing variants " + strings.Join(quoted, ", ")
}
