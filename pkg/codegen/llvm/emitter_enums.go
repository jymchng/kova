package llvm

import (
	"fmt"

	"github.com/kova/kova-compiler/pkg/sema"
)

// User-defined enums are represented in LLVM IR as
//
//	{ i32 tag, [M x i64] payload }
//
// where the tag is the variant discriminant (index into NamedType.Variants)
// and the payload is a fixed-size, 8-byte-aligned buffer big enough for the
// largest variant payload. Using an i64 array (instead of [N x i8]) keeps the
// payload start 8-byte aligned inside the struct, so every field stored into
// it with a gep offset that respects the field's natural alignment is also
// naturally aligned.
//
// The tag is always one i32 word, whatever the variant count. PRD p1-04
// section 17 asks for "the smallest tag that fits"; that is not implemented,
// deliberately, and the deviation is pinned by
// pkg/codegen/llvm/emitter_enum_layout_test.go's TestEnumTagIsAlwaysAnI32Word
// and documented in README.md ("Struct variants and the enum value layout").
// A narrower tag would save at most 3 bytes per value next to a payload buffer
// that is 8-byte aligned and at least 8 bytes, while changing every tag store,
// comparison and switch at once - an ABI change under section 19.
//
// The helpers below are shared by enum construction (emitter_expressions.go)
// and enum destructuring in match arms (emitter_match.go), so the two sides
// can never disagree about the layout.

// enumPayloadBytes returns the size in bytes of the payload buffer of an
// enum type: the maximum over all variants of the aligned field layout,
// rounded up to a multiple of 8 (and at least 8).
//
// The result is memoised. A self-referential payload (an enum variant holding
// the enum itself, directly or indirectly) cannot be laid out inline at all —
// such a value has no finite size — so a recursive field is given one
// 8-byte slot instead of recursing forever. Programs that actually need a
// recursive datatype must indirect through a pointer/Box.
func (e *Emitter) enumPayloadBytes(t *sema.Type) int64 {
	if t == nil {
		return 8
	}
	if e.enumPayloadCache == nil {
		e.enumPayloadCache = make(map[*sema.Type]int64)
		e.enumPayloadBusy = make(map[*sema.Type]bool)
	}
	if sz, ok := e.enumPayloadCache[t]; ok {
		return sz
	}
	if e.enumPayloadBusy[t] {
		// Cyclic payload: fall back to a single pointer-sized slot.
		return 8
	}
	e.enumPayloadBusy[t] = true
	max := int64(0)
	for _, v := range t.Variants {
		if end := e.enumVariantPayloadEnd(v); end > max {
			max = end
		}
	}
	delete(e.enumPayloadBusy, t)
	if max < 8 {
		max = 8
	}
	if max%8 != 0 {
		max += 8 - (max % 8)
	}
	e.enumPayloadCache[t] = max
	return max
}

// enumVariantPayloadEnd returns the number of bytes a variant's fields
// occupy, respecting each field's natural alignment.
func (e *Emitter) enumVariantPayloadEnd(v sema.Variant) int64 {
	off := int64(0)
	for _, f := range v.Fields {
		if f.Type == nil {
			continue
		}
		sz, al := llvmTypeSizeAlign(e.llvmType(f.Type))
		if sz <= 0 {
			sz = 1
		}
		if al <= 0 {
			al = 1
		}
		off = (off + al - 1) &^ (al - 1)
		off += sz
	}
	return off
}

// enumPayloadArrayType returns the LLVM type of the payload buffer for the
// enum type t, e.g. "[2 x i64]".
func (e *Emitter) enumPayloadArrayType(t *sema.Type) string {
	m := e.enumPayloadBytes(t) / 8
	if m < 1 {
		m = 1
	}
	return fmt.Sprintf("[%d x i64]", m)
}

// enumFieldOffsets returns the payload byte offset of every field of a
// variant, using the same aligned layout as enumVariantPayloadEnd.
func (e *Emitter) enumFieldOffsets(v sema.Variant) []int64 {
	offs := make([]int64, 0, len(v.Fields))
	off := int64(0)
	for _, f := range v.Fields {
		if f.Type == nil {
			offs = append(offs, off)
			continue
		}
		sz, al := llvmTypeSizeAlign(e.llvmType(f.Type))
		if sz <= 0 {
			sz = 1
		}
		if al <= 0 {
			al = 1
		}
		off = (off + al - 1) &^ (al - 1)
		offs = append(offs, off)
		off += sz
	}
	return offs
}

// enumFieldPtr returns an i8* that points at payload byte offset off of the
// enum value stored in slot (LLVM type enumLL, payload array type arrLL).
func (e *Emitter) enumFieldPtr(enumLL, arrLL, slot string, off int64) string {
	base := e.fresh("enum.payload")
	e.emitf("%s = getelementptr inbounds %s, %s* %s, i32 0, i32 1", base, enumLL, enumLL, slot)
	baseRaw := e.fresh("enum.payloadraw")
	e.emitf("%s = bitcast %s* %s to i8*", baseRaw, arrLL, base)
	ptr := e.fresh("enum.fieldptr")
	e.emitf("%s = getelementptr inbounds i8, i8* %s, i64 %d", ptr, baseRaw, off)
	return ptr
}

// storeEnumField stores val (LLVM type fLL) into the payload slot at byte
// offset off of the enum value in slot.
func (e *Emitter) storeEnumField(enumLL, arrLL, slot, fLL, val string, off int64) {
	raw := e.enumFieldPtr(enumLL, arrLL, slot, off)
	ptr := e.fresh("enum.field")
	e.emitf("%s = bitcast i8* %s to %s*", ptr, raw, fLL)
	e.emitf("store %s %s, %s* %s", fLL, val, fLL, ptr)
}

// loadEnumField loads the field at payload byte offset off (LLVM type fLL)
// of the enum value in slot and returns the loaded SSA value.
func (e *Emitter) loadEnumField(enumLL, arrLL, slot, fLL string, off int64) string {
	raw := e.enumFieldPtr(enumLL, arrLL, slot, off)
	ptr := e.fresh("enum.field")
	e.emitf("%s = bitcast i8* %s to %s*", ptr, raw, fLL)
	val := e.fresh("enum.fieldval")
	e.emitf("%s = load %s, %s* %s", val, fLL, fLL, ptr)
	return val
}

// variantOfEnumLit resolves the sema.Variant descriptor for an enum
// construction site. The monomorphised enum type attached to the literal is
// preferred (it carries substituted generic field types); the declared named
// type is used as a fallback.
func variantOfEnumLit(v *sema.EnumLit) (sema.Variant, bool) {
	if v == nil {
		return sema.Variant{}, false
	}
	if t := enumTypeOf(v.Ty); t != nil && v.Variant >= 0 && v.Variant < len(t.Variants) {
		return t.Variants[v.Variant], true
	}
	if v.Named != nil && v.Variant >= 0 && v.Variant < len(v.Named.Variants) {
		return v.Named.Variants[v.Variant], true
	}
	return sema.Variant{}, false
}

// variantOfEnumPat resolves the sema.Variant descriptor for an enum pattern.
func variantOfEnumPat(p *sema.EnumPat, scrutTy *sema.Type) (sema.Variant, bool) {
	if p == nil {
		return sema.Variant{}, false
	}
	if t := enumTypeOf(scrutTy); t != nil && p.Variant >= 0 && p.Variant < len(t.Variants) {
		return t.Variants[p.Variant], true
	}
	if p.Named != nil && p.Variant >= 0 && p.Variant < len(p.Named.Variants) {
		return p.Named.Variants[p.Variant], true
	}
	return sema.Variant{}, false
}

// bindEnumPatternVars destructures a user-defined enum value that has matched
// variant p.Variant and binds each sub-pattern to the corresponding payload
// field. It must be called after entering the arm's basic block.
func (e *Emitter) bindEnumPatternVars(p *sema.EnumPat, scrutVal string, scrutTy *sema.Type) {
	et := enumTypeOf(scrutTy)
	if et == nil || len(p.Subs) == 0 {
		return
	}
	variant, ok := variantOfEnumPat(p, scrutTy)
	if !ok {
		return
	}
	enumLL := e.llvmType(scrutTy)
	arrLL := e.enumPayloadArrayType(scrutTy)
	slot := e.fresh("enum.pat")
	e.emitf("%s = alloca %s", slot, enumLL)
	e.emitf("store %s %s, %s* %s", enumLL, scrutVal, enumLL, slot)
	offs := e.enumFieldOffsets(variant)
	for i, sub := range p.Subs {
		fi := sema.RestFieldIndex(i, len(p.Subs), len(variant.Fields), p.HasRest, p.RestIndex)
		if sub == nil || fi < 0 || fi >= len(variant.Fields) || fi >= len(offs) {
			continue
		}
		f := variant.Fields[fi]
		if f.Type == nil {
			continue
		}
		fLL := e.llvmType(f.Type)
		val := e.loadEnumField(enumLL, arrLL, slot, fLL, offs[fi])
		e.bindPatternVars(sub, val, f.Type)
	}
}

// enumTypeOf returns t when t is a user-defined enum type, else nil.
func enumTypeOf(t *sema.Type) *sema.Type {
	if t != nil && t.Kind == sema.TypeEnum {
		return t
	}
	return nil
}
