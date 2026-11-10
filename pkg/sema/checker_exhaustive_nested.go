package sema

// Nested payload coverage for match exhaustiveness.
//
// checker_exhaustive.go judges one level: does an arm cover *every value* of
// the variant it names, or only some of them (`subsIrrefutable`)? That is
// enough for `match e { Ready => .., Running => .., Failed => .. }` and for
// `Some(v)`/`None`, but it reads a nested constructor pattern as "not every
// value of this variant", which is all it can say - and the caller treated
// "not every value" as "still covered", because the variant itself had an arm.
// The result was a match that compiled and then fell off the end at run time:
//
//	fn f(o: Option[Option[i32]]) -> i32 {
//	    match o {
//	        Some(Some(v)) => return v,
//	        None => return -2,
//	    }
//	}
//	f(Some(None))        // compiled; exited 255 with no output
//
// The missing case has a name the user can act on - `Some(None)` - and this
// file computes it. Coverage is now recursive: when a variant's single payload
// is itself an enumerable type (a user enum, Option, Result), the arms that
// match that variant are grouped by the sub-variants their payload patterns
// name, and every sub-variant with no arm is reported as a missing path.
//
// The recursion stops where the compiler's knowledge stops. A payload that is
// not enumerable - an i32, a String, a struct - is judged at the constructor
// level only, exactly as before: `Some(0)` covers "Some" as far as this pass is
// concerned, because deciding whether a set of literals covers an integer is
// not something this compiler does anywhere (see the package comment in
// checker_exhaustive.go). Reporting `Some` there would reject programs that
// compile today without making the diagnostic any more actionable.

// maxNestedCoverageDepth bounds the recursion. Each level is one payload type
// of one variant, so four levels describe Option<Option<Result<T, E>>> in full;
// deeper shapes fall back to the outer path name, which is what the pass
// reported before this file existed.
const maxNestedCoverageDepth = 4

// variantPayloadTypes returns the types of a variant's payload fields, in
// declaration order, for the three enumerable scrutinee kinds.
func (c *checker) variantPayloadTypes(scrutTy *Type, variant string) []*Type {
	if scrutTy == nil {
		return nil
	}
	switch scrutTy.Kind {
	case TypeOption:
		return []*Type{scrutTy.Elem}
	case TypeResult:
		// Ok carries the success payload, Err the failure payload: one position
		// each, not both. (Returning both for both variants made every Result
		// payload look like a two-field payload, so a nested `Ok(Ok(v))` match
		// was never judged at all.)
		switch variant {
		case "Ok":
			return []*Type{scrutTy.Elem}
		case "Err":
			return []*Type{scrutTy.Output}
		}
		return nil
	case TypeEnum:
		variants := c.enumVariantList(scrutTy)
		for i := range variants {
			if variants[i].Name != variant {
				continue
			}
			tys := make([]*Type, len(variants[i].Fields))
			for j := range variants[i].Fields {
				tys[j] = variants[i].Fields[j].Type
				if tys[j] == nil {
					tys[j] = c.prog.Types.Unit
				}
			}
			return tys
		}
	}
	return nil
}

// payloadIsEnumerable reports whether a variant's payload is the one position
// whose sub-variants this pass can name. Multi-field payloads and non-enumerable
// payloads are left at the constructor level.
func (c *checker) payloadIsEnumerable(tys []*Type) (*Type, bool) {
	if len(tys) != 1 || tys[0] == nil {
		return nil, false
	}
	if _, ok := c.matchDomainOf(tys[0]); !ok {
		return nil, false
	}
	return tys[0], true
}

// collectVariantArms returns, for one domain variant, the payload pattern lists
// of every unguarded arm that can match it. A guarded arm contributes nothing:
// its guard may be false for every value the pattern matches, which is the same
// reason checker_exhaustive.go never lets a guarded arm establish coverage.
func (c *checker) collectVariantArms(arms []MatchArm, scrutTy *Type, dom matchDomain, want string) [][]Pattern {
	var out [][]Pattern
	for i := range arms {
		if arms[i].Guard != nil {
			continue
		}
		c.collectVariantArmsInto(arms[i].Pattern, scrutTy, dom, want, &out)
	}
	return out
}

func (c *checker) collectVariantArmsInto(pat Pattern, scrutTy *Type, dom matchDomain, want string, out *[][]Pattern) {
	switch p := pat.(type) {
	case *OrPat:
		for _, alt := range p.Alts {
			c.collectVariantArmsInto(alt, scrutTy, dom, want, out)
		}
	case *EnumPat:
		if p.Named == nil || p.Variant < 0 || p.Variant >= len(dom.variants) {
			return
		}
		if root := scrutTy.Named; root != nil && p.Named.Path != root.Path {
			return
		}
		if dom.variants[p.Variant] == want {
			*out = append(*out, p.Subs)
		}
	case *BuiltinVariantPat:
		if p.Variant == want {
			*out = append(*out, p.Subs)
		}
	}
}

// subPatternsOf returns a pattern's payload patterns, for the pattern kinds that
// carry them. Literal and binding patterns have none.
func subPatternsOf(pat Pattern) []Pattern {
	switch p := pat.(type) {
	case *EnumPat:
		return p.Subs
	case *BuiltinVariantPat:
		return p.Subs
	case *TuplePat:
		return p.Subs
	}
	return nil
}

// payloadsCovered reports whether one arm's payload pattern list matches every
// possible payload of the variant: no payload patterns at all (the arm tests the
// discriminant only), or an irrefutable pattern in every position.
func (c *checker) payloadsCovered(subs []Pattern, tys []*Type) bool {
	for i := range subs {
		if subs[i] == nil {
			continue
		}
		if i >= len(tys) {
			// More pattern positions than the variant has payload fields: the
			// arity mismatch is reported by the pattern checker, and it is not
			// this pass's job to guess what the extra position matches.
			return false
		}
		if !c.patternCoversType(subs[i], tys[i]) {
			return false
		}
	}
	return true
}

// patternCoversType reports whether pat matches every value of type ty.
//
// This is irrefutability as a fact about the *pattern and its type*, which is
// what a nested exhaustiveness claim needs: `v`, `_` and `Some(v)` over a
// single-variant enum all cover everything; `Some(1)`, `Inner::A(v)` over a
// two-variant enum and anything carrying a refutable sub-pattern do not.
func (c *checker) patternCoversType(pat Pattern, ty *Type) bool {
	switch p := pat.(type) {
	case *WildPat:
		return !p.Rejected
	case *IdentPat:
		return true
	case *OrPat:
		for _, alt := range p.Alts {
			if c.patternCoversType(alt, ty) {
				return true
			}
		}
		return false
	case *TuplePat:
		if ty == nil || (ty.Kind != TypeTuple && ty.Kind != TypeStruct) {
			// A tuple pattern over a type this pass does not model: fall back to
			// "every sub-pattern is itself irrefutable" without a type, which is
			// what checker_exhaustive.go did before it had types at hand.
			for _, sub := range p.Subs {
				if !c.patternCoversType(sub, nil) {
					return false
				}
			}
			return true
		}
		for i := range p.Subs {
			if p.Subs[i] == nil {
				continue
			}
			if i >= len(ty.Fields) {
				return false
			}
			if !c.patternCoversType(p.Subs[i], ty.Fields[i].Type) {
				return false
			}
		}
		return true
	case *StructPat:
		for _, f := range p.Fields {
			if f.Sub == nil {
				continue
			}
			var ft *Type
			if ty != nil {
				for j := range ty.Fields {
					if ty.Fields[j].Name == f.Name {
						ft = ty.Fields[j].Type
						break
					}
				}
			}
			if !c.patternCoversType(f.Sub, ft) {
				return false
			}
		}
		return true
	case *EnumPat, *BuiltinVariantPat:
		// A variant pattern covers its variant's whole payload only when the
		// type has exactly one variant, so naming it constrains nothing.
		dom, ok := c.matchDomainOf(ty)
		if !ok || len(dom.variants) != 1 {
			return false
		}
		if enum, isEnum := pat.(*EnumPat); isEnum && enum.Variant >= 0 && enum.Variant < len(dom.variants) {
			if dom.variants[enum.Variant] != dom.variants[0] {
				return false
			}
		}
		if builtin, isBuiltin := pat.(*BuiltinVariantPat); isBuiltin && builtin.Variant != dom.variants[0] {
			return false
		}
		return c.payloadsCovered(subPatternsOf(pat), c.variantPayloadTypes(ty, dom.variants[0]))
	}
	// Literal, range and every other refutable form.
	return false
}

// uncoveredPayloadPaths returns the payload paths of one variant that no arm
// matches, named as deeply as the types allow: `Some(None)` for the program in
// the file comment. An empty result means the variant's payload is covered.
func (c *checker) uncoveredPayloadPaths(subs [][]Pattern, tys []*Type, path string, depth int) []string {
	for _, s := range subs {
		if c.payloadsCovered(s, tys) {
			return nil
		}
	}
	inner, enumerable := c.payloadIsEnumerable(tys)
	if !enumerable || depth >= maxNestedCoverageDepth {
		// The payload is not something this pass can enumerate, so the honest
		// answer is the variant itself: an arm named it, no arm covers all of it.
		return []string{path}
	}
	innerDom, _ := c.matchDomainOf(inner)
	inDom := make(map[string]bool, len(innerDom.variants))
	for _, v := range innerDom.variants {
		inDom[v] = true
	}
	buckets := make(map[string][][]Pattern, len(innerDom.variants))
	for _, s := range subs {
		if len(s) == 0 || s[0] == nil {
			continue
		}
		cov := patternCoverage(s[0], inner, innerDom, inDom)
		if cov.irrefutable {
			return nil
		}
		for _, v := range cov.variants {
			buckets[v] = append(buckets[v], subPatternsOf(s[0]))
		}
	}
	var out []string
	for _, v := range innerDom.variants {
		bucket := buckets[v]
		if len(bucket) == 0 {
			out = append(out, path+"("+v+")")
			continue
		}
		out = append(out, c.uncoveredPayloadPaths(bucket, c.variantPayloadTypes(inner, v), path+"("+v+")", depth+1)...)
	}
	return out
}

// nestedMissingVariants returns the payload paths this match fails to cover, for
// every variant it does name. Variants with no arm at all are reported by
// checkMatchExhaustive under their bare name and are not repeated here.
func (c *checker) nestedMissingVariants(arms []MatchArm, scrutTy *Type, dom matchDomain, covered map[string]bool) []string {
	var out []string
	for _, v := range dom.variants {
		if !covered[v] {
			continue
		}
		tys := c.variantPayloadTypes(scrutTy, v)
		if _, enumerable := c.payloadIsEnumerable(tys); !enumerable {
			continue
		}
		subs := c.collectVariantArms(arms, scrutTy, dom, v)
		out = append(out, c.uncoveredPayloadPaths(subs, tys, v, 0)...)
	}
	return out
}
