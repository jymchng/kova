package llvm

// Sequence patterns and or-patterns in a `match` arm (PRD p2-07).
//
// A sequence pattern `[a, b]` / `[head, ..tail]` is the arm counterpart of the
// `let [head, ..tail] = xs` binding form. There the arity had to be provable, so
// p2-05 rejected a rest-less pattern on a slice or a `Vec`; an arm may fail, so
// here the arity *is* the test: a pattern that writes k elements matches only a
// sequence of exactly k (of at least k, when it has a `..` rest).
//
// An array's length is known at compile time, so its elements are read straight
// out of the value with `extractvalue` and no test is emitted at all (the checker
// already rejected an impossible arity). A slice and a `Vec` carry their length in
// a field, so the test compares against it. The element loads must happen *after*
// that comparison has held - the test is emitted as a branch, and the loads and
// their sub-pattern tests live in the block it jumps to - because a sequence
// shorter than the pattern would otherwise read past its end on the failing path.
// Once inside that block every element index it reads is in range, so the loads
// themselves need no second check.

import (
	"fmt"

	"github.com/kova/kova-compiler/pkg/sema"
)

// seqLayout returns the data pointer, the length operand and the LLVM element
// type of a sequence value.
//
// An array lives in a register (or a slot) as `[N x T]`, so it is stored into a
// fresh slot to take its address; that is only needed when the pattern has to
// index it or build a `..rest` view, which is the only reason this is called for
// an array at all.
func (e *Emitter) seqLayout(val string, t *sema.Type) (data, length, elemLL string, ok bool) {
	switch t.Kind {
	case sema.TypeArray:
		elemLL = e.llvmType(t.Elem)
		arrLL := e.llvmType(t)
		slot := e.fresh("seqbuf")
		e.emitf("%s = alloca %s", slot, arrLL)
		e.emitf("store %s %s, %s* %s", arrLL, val, arrLL, slot)
		data = e.fresh("seq.base")
		e.emitf("%s = getelementptr inbounds %s, %s* %s, i64 0, i64 0", data, arrLL, arrLL, slot)
		return data, fmt.Sprintf("%d", t.Len), elemLL, true
	case sema.TypeSlice:
		elemLL = e.llvmType(t.Elem)
		data = e.fresh("seq.base")
		e.emitf("%s = extractvalue { i8*, i64 } %s, 0", data, val)
		length = e.fresh("seq.len")
		e.emitf("%s = extractvalue { i8*, i64 } %s, 1", length, val)
		return data, length, elemLL, true
	case sema.TypeVec:
		elemLL = e.llvmType(t.Elem)
		data = e.fresh("seq.base")
		e.emitf("%s = extractvalue { i8*, i64, i64 } %s, 0", data, val)
		length = e.fresh("seq.len")
		e.emitf("%s = extractvalue { i8*, i64, i64 } %s, 1", length, val)
		return data, length, elemLL, true
	}
	return "", "", "", false
}

// seqSubIndex is the element index the i-th written sub-pattern binds. Without a
// rest, or before it, that is the position written; after the rest the pattern
// binds from the end, so the index is `length - (number of subs remaining)` - a
// literal when the length is static, a subtraction at run time otherwise.
func (e *Emitter) seqSubIndex(i int, p *sema.SeqPat, length string) string {
	if !p.HasRest || i < p.RestIndex {
		return fmt.Sprintf("%d", i)
	}
	remaining := len(p.Subs) - i
	if p.StaticLen >= 0 {
		return fmt.Sprintf("%d", p.StaticLen-remaining)
	}
	idx := e.fresh("seq.idx")
	e.emitf("%s = sub i64 %s, %d", idx, length, remaining)
	return idx
}

// seqElemValue loads the element at idx through the sequence's data pointer.
func (e *Emitter) seqElemValue(data, idx, elemLL string) string {
	ptr := e.fresh("seq.ep")
	e.emitf("%s = getelementptr inbounds %s, %s* %s, i64 %s", ptr, elemLL, elemLL, data, idx)
	v := e.fresh("seq.ev")
	e.emitf("%s = load %s, %s* %s", v, elemLL, elemLL, ptr)
	return v
}

// emitSeqPatternCond computes the condition for a sequence pattern: the length
// test (a slice or a `Vec` only) and every element pattern's own test.
func (e *Emitter) emitSeqPatternCond(p *sema.SeqPat, val string, ty *sema.Type) (string, bool) {
	v, t := e.patternValue(val, ty)
	if t == nil {
		// Unresolved scrutinee: reported where it was lowered. Never-match (see
		// emitBuiltinVariantCond).
		return "false", false
	}
	// An array's arity and indices are compile-time facts: read the elements out
	// of the value and test only the patterns that are refutable.
	if t.Kind == sema.TypeArray {
		arrLL := e.llvmType(t)
		cond := ""
		for i, sub := range p.Subs {
			if sub == nil {
				continue
			}
			elem := e.fresh("patf")
			e.emitf("%s = extractvalue %s %s, %s", elem, arrLL, v, e.seqSubIndex(i, p, ""))
			subCond, always := e.emitPatternCond(sub, elem, t.Elem)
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
	data, length, elemLL, ok := e.seqLayout(v, t)
	if !ok {
		// The scrutinee type has no sequence layout (it is neither an array, a
		// slice nor a `Vec`), so there is no length to test and no element to
		// read. Irrefutable here meant the arm ran for every value with no
		// diagnostic (measured: `br label %mexpr_armN` with Err() nil).
		return e.failUntestablePattern("a sequence pattern", p,
			"the scrutinee is not an array, a slice or a `Vec`, so there is no length or element to test")
	}
	// The length test *is* the pattern's arity: exactly k elements without a
	// rest, at least k with one.
	test := e.fresh("seq.lenok")
	if p.HasRest {
		e.emitf("%s = icmp sge i64 %s, %d", test, length, len(p.Subs))
	} else {
		e.emitf("%s = icmp eq i64 %s, %d", test, length, len(p.Subs))
	}
	// When every written sub-pattern is a pure binding there is nothing to
	// test: the length test is the whole condition, and no element is loaded
	// (the arm body's own bindings read them once the pattern has matched).
	if !seqHasRefutableSub(p) {
		return test, false
	}
	// The elements can only be read once the length test has held: a slice
	// shorter than the pattern would otherwise load past its end on the failing
	// path. So the test becomes a branch first, and the loads and their
	// sub-pattern tests live in a block reached only when it did hold.
	base := e.freshId
	e.freshId++
	okLabel := fmt.Sprintf("seqok%d", base)
	failLabel := fmt.Sprintf("seqfail%d", base)
	doneLabel := fmt.Sprintf("seqdone%d", base)
	e.emitf("br i1 %s, label %%%s, label %%%s", test, okLabel, failLabel)
	e.newBB(okLabel)
	cond := ""
	for i, sub := range p.Subs {
		if sub == nil {
			continue
		}
		elem := e.seqElemValue(data, e.seqSubIndex(i, p, length), elemLL)
		subCond, always := e.emitPatternCond(sub, elem, t.Elem)
		if always {
			continue
		}
		cond = e.andCond(cond, subCond)
	}
	// The block that ran the element tests joins `done` carrying their
	// conjunction (or `true` when they all turned out to be irrefutable), so the
	// caller's single branch on the returned value sees one definition.
	if cond == "" {
		cond = "true"
	}
	e.emitf("br label %%%s", doneLabel)
	e.newBB(failLabel)
	e.emitf("br label %%%s", doneLabel)
	e.newBB(doneLabel)
	reg := e.fresh("seq.cond")
	e.emitf("%s = phi i1 [ %s, %%%s ], [ false, %%%s ]", reg, cond, okLabel, failLabel)
	return reg, false
}

// seqHasRefutableSub reports whether any written sub-pattern of a sequence
// pattern can fail to match. A pattern of pure bindings (`[a, b, ..rest]`) cannot,
// so its length test is its whole condition.
//
// A nested sequence pattern counts as refutable even when its own elements are
// bindings, because it carries its own arity test.
func seqHasRefutableSub(p *sema.SeqPat) bool {
	for _, sub := range p.Subs {
		if sub == nil {
			continue
		}
		if !patternBindsOnly(sub) {
			return true
		}
	}
	return false
}

// patternBindsOnly reports whether a pattern is a pure binding - a name, the
// wildcard, or an aggregate of them - and therefore always matches the value it
// is applied to.
func patternBindsOnly(p sema.Pattern) bool {
	switch q := p.(type) {
	case *sema.WildPat, *sema.IdentPat:
		return true
	case *sema.TuplePat:
		for _, sub := range q.Subs {
			if sub != nil && !patternBindsOnly(sub) {
				return false
			}
		}
		return true
	case *sema.StructPat:
		for _, f := range q.Fields {
			if f.Var == nil && !patternBindsOnly(f.Sub) {
				return false
			}
		}
		return true
	}
	// Literals, enum patterns and nested sequence or or-patterns all test
	// something.
	return false
}

// bindSeqPatternVars binds a sequence pattern's element names and its `..rest`
// view. It runs in the matched arm's block, after the length test has held, so
// every element index it reads is within the sequence.
func (e *Emitter) bindSeqPatternVars(p *sema.SeqPat, val string, ty *sema.Type) {
	v, t := e.patternValue(val, ty)
	if t == nil {
		return
	}
	if t.Kind == sema.TypeArray && p.RestVar == nil {
		arrLL := e.llvmType(t)
		for i, sub := range p.Subs {
			if sub == nil {
				continue
			}
			elem := e.fresh("patf")
			e.emitf("%s = extractvalue %s %s, %s", elem, arrLL, v, e.seqSubIndex(i, p, ""))
			e.bindPatternVars(sub, elem, t.Elem)
		}
		return
	}
	data, length, elemLL, ok := e.seqLayout(v, t)
	if !ok {
		return
	}
	for i, sub := range p.Subs {
		if sub == nil {
			continue
		}
		elem := e.seqElemValue(data, e.seqSubIndex(i, p, length), elemLL)
		e.bindPatternVars(sub, elem, t.Elem)
	}
	if p.RestVar != nil {
		e.bindSeqRest(p, data, length, elemLL)
	}
}

// bindSeqRest binds `..name` to the elements the pattern does not name, as the
// `&[T]` view `{ data + RestIndex, length - RestIndex - trailing }` of the
// scrutinee's own storage: a borrowed view, so nothing is copied or allocated.
func (e *Emitter) bindSeqRest(p *sema.SeqPat, data, length, elemLL string) {
	lo := "0"
	if p.RestIndex > 0 {
		lo = fmt.Sprintf("%d", p.RestIndex)
	}
	trailing := len(p.Subs) - p.RestIndex
	ptr := e.fresh("seq.rp")
	e.emitf("%s = getelementptr inbounds %s, %s* %s, i64 %s", ptr, elemLL, elemLL, data, lo)
	var n string
	if p.StaticLen >= 0 {
		n = fmt.Sprintf("%d", p.StaticLen-p.RestIndex-trailing)
	} else {
		n = e.fresh("seq.rn")
		e.emitf("%s = sub i64 %s, %d", n, length, p.RestIndex+trailing)
	}
	f0 := e.fresh("seq.r0")
	e.emitf("%s = insertvalue { i8*, i64 } undef, i8* %s, 0", f0, ptr)
	f1 := e.fresh("seq.r1")
	e.emitf("%s = insertvalue { i8*, i64 } %s, i64 %s, 1", f1, f0, n)
	slot := e.ensureVarSlot(p.RestVar, "{ i8*, i64 }")
	e.emitf("store { i8*, i64 } %s, { i8*, i64 }* %s", f1, slot)
}

// emitOrPatternCond computes the condition for an or-pattern: it matches when any
// alternative does. The alternatives carry no side effects, so evaluating every
// alternative's test is safe; which one matched decides the bindings, and only the
// arm path can know that (see emitPatternTest).
func (e *Emitter) emitOrPatternCond(p *sema.OrPat, val string, ty *sema.Type) (string, bool) {
	cond := ""
	for _, alt := range p.Alts {
		subCond, always := e.emitPatternCond(alt, val, ty)
		if always {
			return "", true
		}
		if cond == "" {
			cond = subCond
			continue
		}
		reg := e.fresh("pator")
		e.emitf("%s = or i1 %s, %s", reg, cond, subCond)
		cond = reg
	}
	if cond == "" {
		return "", true
	}
	return cond, false
}

// emitOrPatternTest emits the test and the binding of an or-pattern used as an
// arm pattern.
//
// Each alternative gets a test block and a binding block: on a hit, that
// alternative's bindings are written into the shared variables and control joins
// the arm body; on a miss the next alternative is tested, and the last miss goes
// to nextLabel - the same fall-through a failed pattern uses.
func (e *Emitter) emitOrPatternTest(p *sema.OrPat, val string, ty *sema.Type, matchLabel, nextLabel string) {
	if len(p.Alts) == 0 {
		e.emitf("br label %%%s", nextLabel)
		return
	}
	// Give every variable the alternatives share one slot *here*, in the block
	// that dominates all of the alternatives and the arm body. Allocating it
	// inside an alternative's binding block instead would define the slot in a
	// block the arm body cannot always be reached from, and the backend rejects
	// that ("Instruction does not dominate all uses").
	e.preallocPatternSlots(p)
	// One id for the whole or-pattern, so two or-patterns in one match cannot
	// share a block name.
	base := e.freshId
	e.freshId++
	for i, alt := range p.Alts {
		last := i == len(p.Alts)-1
		bindLabel := fmt.Sprintf("orbind%d_%d", base, i)
		failLabel := nextLabel
		if !last {
			failLabel = fmt.Sprintf("ortest%d_%d", base, i+1)
		}
		e.emitPatternTest(alt, val, ty, bindLabel, failLabel, i)
		e.newBB(bindLabel)
		e.bindPatternVars(alt, val, ty)
		if !e.cur.curBB.terminated {
			e.emitf("br label %%%s", matchLabel)
		}
		if !last {
			e.newBB(failLabel)
		}
	}
}

// ensureVarSlot returns the slot of a pattern variable, allocating it in the
// current block the first time it is needed.
func (e *Emitter) ensureVarSlot(v *sema.LocalVar, ll string) string {
	if slot, ok := e.cur.varSlots[v]; ok {
		return slot
	}
	slot := e.fresh("pv")
	e.emitf("%s = alloca %s", slot, ll)
	e.cur.varSlots[v] = slot
	return slot
}

// preallocPatternSlots allocates a slot for every variable a pattern binds, in the
// block current now, so that an or-pattern's alternatives (and the arm body they
// all branch to) share slots that dominate their uses.
func (e *Emitter) preallocPatternSlots(p sema.Pattern) {
	switch q := p.(type) {
	case nil:
		return
	case *sema.IdentPat:
		if q.Var != nil {
			e.ensureVarSlot(q.Var, e.llvmType(q.Var.Type))
		}
	case *sema.TuplePat:
		for _, sub := range q.Subs {
			e.preallocPatternSlots(sub)
		}
	case *sema.SeqPat:
		for _, sub := range q.Subs {
			e.preallocPatternSlots(sub)
		}
		if q.RestVar != nil {
			e.ensureVarSlot(q.RestVar, "{ i8*, i64 }")
		}
	case *sema.StructPat:
		for _, f := range q.Fields {
			if f.Var != nil {
				e.ensureVarSlot(f.Var, e.llvmType(f.Var.Type))
				continue
			}
			e.preallocPatternSlots(f.Sub)
		}
	case *sema.EnumPat:
		for _, sub := range q.Subs {
			e.preallocPatternSlots(sub)
		}
	case *sema.BuiltinVariantPat:
		for _, sub := range q.Subs {
			e.preallocPatternSlots(sub)
		}
	case *sema.OrPat:
		if len(q.Alts) > 0 {
			// The alternatives were unified onto one variable set, so the first
			// alternative names every slot they share.
			e.preallocPatternSlots(q.Alts[0])
		}
	}
}
