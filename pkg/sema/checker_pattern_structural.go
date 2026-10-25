package sema

// Structural pattern matching (PRD p2-07): sequence patterns in a `match` arm,
// or-pattern binding unification, and the per-pattern binding rules.
//
// The binder half of this already existed. `let (a, b) = pair`, `let [head,
// ..tail] = xs` and struct patterns were built by p1-04, p1-05 and p2-05, and a
// `match` arm could already test a tuple or a struct by shape. What p2-07 adds
// is the part the arm form needs and the binder form never did:
//
//   - A sequence pattern `[a, b]` / `[head, ..tail]` in an *arm*. The binder form
//     must never fail, so p2-05 rejected a rest-less pattern on a type whose
//     length is unknown; an arm *may* fail, so the same pattern is legal here and
//     its arity becomes the arm's run-time test. p2-05 left this to p2-07 by
//     name (see patternFormName in checker_calls.go).
//   - Or-patterns that actually bind. Every alternative used to be checked in the
//     arm's scope on its own, so `(0, y) | (y, 0)` bound *two* distinct `y`
//     variables and the arm body read the last one - which no alternative wrote
//     when the first matched. The alternatives are now unified onto one set of
//     variables, and an alternative that does not bind the same names at the same
//     types is reported instead of silently shadowing.
//   - One binding per name (E-UNPACK-DUP) and no invented field (E-UNPACK-FIELD),
//     both of which the arm form accepted in silence: `(x, x)` bound `x` twice and
//     `Resp { nope, .. }` bound a unit-typed local for a field that does not exist.

import (
	"sort"
	"strings"

	"github.com/kova/kova-compiler/pkg/ast"
	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// checkSeqPattern checks a bracketed sequence pattern used as a *match arm*
// pattern, against any array, slice or `Vec` scrutinee.
//
// Unlike the `let` form, the arity need not be provable here: an arm is refutable,
// so a pattern that spells k elements simply tests the length at run time. For an
// array the length is a compile-time fact, so an impossible arity is still
// reported rather than compiled into a test that can never hold.
func (c *checker) checkSeqPattern(v *ast.ArrayPattern, ty *Type) Pattern {
	if ty == nil {
		var subs []Pattern
		for _, sub := range v.Subs {
			subs = append(subs, c.checkPattern(sub, nil))
		}
		return &SeqPat{Subs: subs, HasRest: v.HasRest, RestIndex: v.RestIndex, StaticLen: -1}
	}
	base := derefAll(ty)
	if base == nil || (base.Kind != TypeArray && base.Kind != TypeSlice && base.Kind != TypeVec) {
		c.bag.Error(diagnostics.EUnpackArity, v.S,
			"array pattern requires an array, a slice or a `Vec`, but this is %s", ty)
		c.defineUnpackPlaceholders(v.Subs, map[string]diagnostics.Span{})
		return &WildPat{Rejected: true}
	}
	elemTy := base.Elem
	if elemTy == nil {
		elemTy = c.prog.Types.Unit
	}
	staticLen := -1
	if base.Kind == TypeArray {
		staticLen = base.Len
	}
	// An array's length is known now, so an arity that cannot hold is a mistake
	// in the program rather than a test that always fails.
	if staticLen >= 0 {
		binds := len(v.Subs)
		if v.HasRest {
			binds--
		}
		if binds > staticLen {
			c.bag.Error(diagnostics.EUnpackArity, v.S,
				"sequence pattern binds %d element(s), but the array has %d", binds, staticLen)
			c.defineUnpackPlaceholders(v.Subs, map[string]diagnostics.Span{})
			return &WildPat{Rejected: true}
		}
	}
	// `..name` binds the elements the pattern does not name, as a `&[T]` view of
	// the scrutinee's own storage - no copy, and no allocation.
	var restVar *LocalVar
	if v.HasRest && v.RestName != "" {
		restTy := c.prog.Types.makeSlice(elemTy)
		restVar = &LocalVar{Name: v.RestName, Type: restTy, Index: c.scope.NewSlot(), Span: v.S}
		c.scope.Define(v.RestName, &Symbol{Kind: SymLocal, Name: v.RestName, Typ: restTy, Var: restVar, Span: v.S})
	}
	var subs []Pattern
	for _, sub := range v.Subs {
		subs = append(subs, c.checkPattern(sub, elemTy))
	}
	return &SeqPat{
		Subs:      subs,
		HasRest:   v.HasRest,
		RestIndex: v.RestIndex,
		RestVar:   restVar,
		ElemTy:    elemTy,
		SeqTy:     base,
		StaticLen: staticLen,
	}
}

// patternBinding is one name a pattern introduces: the variable the arm body
// reads, its type, and the span to report it at.
type patternBinding struct {
	name string
	v    *LocalVar
	typ  *Type
}

// patternBindings lists the names a checked pattern binds, in source order.
//
// An or-pattern contributes the names of its alternatives, which unification has
// already made identical, so the first alternative stands for the whole.
func patternBindings(p Pattern) []patternBinding {
	var out []patternBinding
	collectPatternBindings(p, &out)
	return out
}

func collectPatternBindings(p Pattern, out *[]patternBinding) {
	switch q := p.(type) {
	case nil:
		return
	case *IdentPat:
		if q.Var != nil {
			*out = append(*out, patternBinding{name: q.Name, v: q.Var, typ: q.Var.Type})
		}
	case *TuplePat:
		for _, s := range q.Subs {
			collectPatternBindings(s, out)
		}
	case *SeqPat:
		for _, s := range q.Subs {
			collectPatternBindings(s, out)
		}
		if q.RestVar != nil {
			*out = append(*out, patternBinding{name: q.RestVar.Name, v: q.RestVar, typ: q.RestVar.Type})
		}
	case *StructPat:
		for _, f := range q.Fields {
			if f.Var != nil {
				*out = append(*out, patternBinding{name: f.Name, v: f.Var, typ: f.Var.Type})
				continue
			}
			collectPatternBindings(f.Sub, out)
		}
	case *EnumPat:
		for _, s := range q.Subs {
			collectPatternBindings(s, out)
		}
	case *BuiltinVariantPat:
		for _, s := range q.Subs {
			collectPatternBindings(s, out)
		}
	case *OrPat:
		if len(q.Alts) > 0 {
			collectPatternBindings(q.Alts[0], out)
		}
	}
}

// checkPatternBindings reports a name bound twice by one pattern (E-UNPACK-DUP).
//
// `(x, x)` used to be accepted and bound the second element to `x`, silently
// discarding the first: the pattern read as "these two are equal", which is what
// a duplicated name means in the languages this spelling comes from, but nothing
// was tested. Each alternative of an or-pattern is a separate binding context, so
// the check runs per alternative - a repeated name *across* alternatives is what
// E-PAT-OR reports, not a duplicate.
func (c *checker) checkPatternBindings(p Pattern, fallback diagnostics.Span) {
	switch q := p.(type) {
	case *OrPat:
		for _, alt := range q.Alts {
			c.checkPatternBindings(alt, fallback)
		}
		return
	}
	seen := map[string]bool{}
	for _, b := range patternBindings(p) {
		if b.name == "" || b.name == "_" {
			continue
		}
		if seen[b.name] {
			sp := fallback
			if b.v != nil && b.v.Span.Start.Line != 0 {
				sp = b.v.Span
			}
			c.bag.Error(diagnostics.EUnpackDup, sp,
				"duplicate binding `%s` in one pattern: each name binds one element, so a second `%s` would discard the first",
				b.name, b.name)
			continue
		}
		seen[b.name] = true
	}
}

// unifyOrAlternatives checks the alternatives of an or-pattern after the first
// and re-points them at the first alternative's variables.
//
// It returns the first alternative's bindings so the caller can keep unifying;
// the alternatives are checked in a scratch scope so their own bindings do not
// land in the arm's scope, then rewritten onto the first alternative's slots.
func (c *checker) unifyOrAlternatives(alts []ast.Pattern, ty *Type, first Pattern) []Pattern {
	want := patternBindings(first)
	wantDesc := describeBindings(want)
	out := []Pattern{first}
	for i, a := range alts {
		old := c.scope
		c.scope = NewScope(old)
		c.scope.Func = old.Func
		alt := c.checkPattern(a, ty)
		c.scope = old
		got := patternBindings(alt)
		if problem := compareBindings(want, got); problem != "" {
			c.bag.Error(diagnostics.EPatOr, a.Span(),
				"or-pattern alternative %d binds %s, but alternative 1 binds %s%s, so the arm body has no single value to read",
				i+2, describeBindings(got), wantDesc, problem)
		}
		rebindPatternVars(alt, want)
		out = append(out, alt)
	}
	return out
}

// compareBindings describes how got differs from want, or returns "" when the two
// binding lists agree on every name and type.
func compareBindings(want, got []patternBinding) string {
	if len(want) == 0 && len(got) == 0 {
		return ""
	}
	byName := map[string]*Type{}
	for _, b := range want {
		byName[b.name] = b.typ
	}
	gotByName := map[string]*Type{}
	var extra []string
	for _, b := range got {
		if _, ok := byName[b.name]; !ok {
			extra = append(extra, "`"+b.name+"`")
		}
		gotByName[b.name] = b.typ
	}
	var missing, mismatched []string
	for _, b := range want {
		gt, ok := gotByName[b.name]
		if !ok {
			missing = append(missing, "`"+b.name+"`")
			continue
		}
		if typeText(b.typ) != typeText(gt) {
			mismatched = append(mismatched, "`"+b.name+"` is "+typeText(b.typ)+" there and "+typeText(gt)+" here")
		}
	}
	var parts []string
	if len(extra) > 0 {
		sort.Strings(extra)
		parts = append(parts, "nothing called "+strings.Join(extra, ", "))
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		parts = append(parts, "no "+strings.Join(missing, ", "))
	}
	if len(mismatched) > 0 {
		sort.Strings(mismatched)
		parts = append(parts, strings.Join(mismatched, ", "))
	}
	if len(parts) == 0 {
		return ""
	}
	return "; " + strings.Join(parts, " and ")
}

func describeBindings(bs []patternBinding) string {
	if len(bs) == 0 {
		return "no names"
	}
	names := make([]string, 0, len(bs))
	for _, b := range bs {
		names = append(names, b.name+": "+typeText(b.typ))
	}
	return strings.Join(names, ", ")
}

func typeText(t *Type) string {
	if t == nil {
		return "()"
	}
	return t.String()
}

// rebindPatternVars rewrites every binding of p onto the variable want holds for
// that name, so all the alternatives of an or-pattern write the same slots: the
// arm body then reads the values of whichever alternative matched.
func rebindPatternVars(p Pattern, want []patternBinding) {
	table := map[string]*LocalVar{}
	for _, b := range want {
		table[b.name] = b.v
	}
	var walk func(Pattern)
	walk = func(p Pattern) {
		switch q := p.(type) {
		case *IdentPat:
			if v, ok := table[q.Name]; ok && v != nil {
				q.Var = v
			}
		case *TuplePat:
			for _, s := range q.Subs {
				walk(s)
			}
		case *SeqPat:
			for _, s := range q.Subs {
				walk(s)
			}
			if q.RestVar != nil {
				if v, ok := table[q.RestVar.Name]; ok && v != nil {
					q.RestVar = v
				}
			}
		case *StructPat:
			for i := range q.Fields {
				if q.Fields[i].Var != nil {
					if v, ok := table[q.Fields[i].Name]; ok && v != nil {
						q.Fields[i].Var = v
					}
					continue
				}
				walk(q.Fields[i].Sub)
			}
		case *EnumPat:
			for _, s := range q.Subs {
				walk(s)
			}
		case *BuiltinVariantPat:
			for _, s := range q.Subs {
				walk(s)
			}
		case *OrPat:
			for _, s := range q.Alts {
				walk(s)
			}
		}
	}
	walk(p)
}

// unknownStructPatternField reports the first field a struct pattern names that
// the type does not have, or "" when every field exists.
//
// This used to be invisible when the pattern also wrote `..`: the field count was
// within range, so no arity check fired, and the emitter's field lookup returned
// -1 and skipped the field - the arm matched, and the shorthand bound a
// unit-typed local that read `undef` if the arm used it.
func unknownStructPatternField(fields []ast.StructPatternField, names []string) (ast.StructPatternField, bool) {
	have := map[string]bool{}
	for _, n := range names {
		have[n] = true
	}
	var zero ast.StructPatternField
	for _, f := range fields {
		if !have[f.Name] {
			return f, true
		}
	}
	return zero, false
}
