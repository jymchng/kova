package llvm

import (
	"testing"

	"github.com/kova/kova-compiler/pkg/sema"
)

// PRD p1-04 section 14 asks for "layout tests for tag/payload size and
// alignment" and section 9 for "max payload size, tag width, alignment".
// Before this file the only related assertion was e2e's negative
// `!strings.Contains(IR, "[1 x i8]")`, so nothing pinned the layout the
// emitter actually computes.
//
// The layout is documented at the top of emitter_enums.go:
//
//	{ i32 tag, [M x i64] payload }
//
// where M is the *max*, over all variants, of the variant's aligned field
// layout, rounded up to a multiple of 8 (minimum 1 word). Field offsets inside
// a variant are computed independently of M and respect each field's natural
// alignment, so a variant that mixes widths has padding holes. Construction
// (emitter_expressions.go) and destructuring (emitter_match.go) both go
// through these helpers, so a disagreement would be a miscompile - which is
// what these tests are here to prevent.
//
// The tag is deliberately always one i32 word: PRD section 17's "use the
// smallest tag that fits" is NOT implemented, and TestEnumTagIsAlwaysAnI32Word
// pins that so the deviation from the PRD is visible rather than silent.
// Narrowing the tag is an ABI change (the tag is stored and compared as i32 in
// every construction, match arm and switch), which section 19 says needs a
// versioned ABI; it also buys at most 3 bytes per value, next to a payload
// buffer that is already 8-byte aligned and a minimum of 8 bytes.

// enumLayoutEmitter returns an emitter sufficient for the layout helpers: they
// only consult sema types, never the program.
func enumLayoutEmitter() *Emitter {
	return New(nil)
}

// prim builds a primitive type of the given kind.
func prim(k sema.TypeKind) *sema.Type { return &sema.Type{Kind: k} }

// named builds the LLVM type string of a struct/enum field.
func strField(name string) sema.Field {
	return sema.Field{Name: name, Type: prim(sema.TypeString)}
}

func intField(name string, kind sema.TypeKind) sema.Field {
	return sema.Field{Name: name, Type: prim(kind)}
}

// intField2Variant builds a one-field variant whose field has the given kind.
func intField2Variant(name string, kind sema.TypeKind) sema.Variant {
	return sema.Variant{Name: name, Fields: []sema.Field{intField("v", kind)}}
}

// TestEnumFieldOffsetsAreNaturallyAligned pins the offset of every field of a
// variant: each field starts at the next offset that is a multiple of its own
// alignment, so `{ b: i8, n: i32, d: f64 }` is not the packed 0/1/5 but 0/4/8.
func TestEnumFieldOffsetsAreNaturallyAligned(t *testing.T) {
	e := enumLayoutEmitter()
	cases := []struct {
		name   string
		fields []sema.Field
		want   []int64
	}{
		{"unit variant has no payload slots", nil, nil},
		{"single i32", []sema.Field{intField("n", sema.TypeI32)}, []int64{0}},
		{"single i8", []sema.Field{intField("b", sema.TypeI8)}, []int64{0}},
		{"i8 then i32 is padded to 4", []sema.Field{
			intField("b", sema.TypeI8), intField("n", sema.TypeI32),
		}, []int64{0, 4}},
		{"i8 then i32 then f64 is padded to 0/4/8", []sema.Field{
			intField("b", sema.TypeI8), intField("n", sema.TypeI32), {Name: "d", Type: prim(sema.TypeF64)},
		}, []int64{0, 4, 8}},
		{"i64 then i8 leaves the second at 8", []sema.Field{
			{Name: "w", Type: prim(sema.TypeI64)}, intField("b", sema.TypeI8),
		}, []int64{0, 8}},
		{"String is pointer-aligned at 8 and 24 bytes wide", []sema.Field{
			intField("b", sema.TypeI8), strField("s"),
		}, []int64{0, 8}},
		{"all four widths in one variant", []sema.Field{
			intField("b", sema.TypeI8), intField("n", sema.TypeI32),
			{Name: "d", Type: prim(sema.TypeF64)}, strField("s"),
		}, []int64{0, 4, 8, 16}},
	}
	for _, c := range cases {
		got := e.enumFieldOffsets(sema.Variant{Fields: c.fields})
		if len(got) != len(c.want) {
			t.Errorf("%s: got %d offsets %v, want %d %v", c.name, len(got), got, len(c.want), c.want)
			continue
		}
		for i := range c.want {
			if got[i] != c.want[i] {
				t.Errorf("%s: offset %d = %d, want %d (all: %v)", c.name, i, got[i], c.want[i], got)
				break
			}
		}
	}
}

// TestEnumFieldOffsetsRecoverFromAnUnresolvedFieldType covers the error-recovery
// shape: a field whose type did not resolve contributes a slot at the current
// offset and, having no size, does not advance it. That keeps the offsets of
// the *other* fields aligned with construction after a diagnostic.
func TestEnumFieldOffsetsRecoverFromAnUnresolvedFieldType(t *testing.T) {
	e := enumLayoutEmitter()
	got := e.enumFieldOffsets(sema.Variant{Fields: []sema.Field{
		intField("n", sema.TypeI32),
		{Name: "unknown"}, // no Type: unresolved during error recovery
		{Name: "d", Type: prim(sema.TypeF64)},
	}})
	want := []int64{0, 4, 8}
	if len(got) != len(want) {
		t.Fatalf("got %d offsets %v, want %d %v", len(got), got, len(want), want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("offsets = %v, want %v", got, want)
		}
	}
}

// TestEnumPayloadSizeIsTheMaxOverVariants is section 9's "max payload size":
// every value of the enum is laid out with the *largest* variant's payload, so
// a match arm may write any variant into the same buffer.
func TestEnumPayloadSizeIsTheMaxOverVariants(t *testing.T) {
	e := enumLayoutEmitter()
	cases := []struct {
		name     string
		variants []sema.Variant
		want     int64
	}{
		{"no variants falls back to one word", nil, 8},
		{"all variants empty still reserves a word", []sema.Variant{
			{Name: "A", IsUnit: true}, {Name: "B", IsUnit: true},
		}, 8},
		{"one i32 rounds up to a word", []sema.Variant{
			{Name: "A", IsUnit: true}, {Name: "N", Fields: []sema.Field{intField("n", sema.TypeI32)}},
		}, 8},
		{"two i32s are two words", []sema.Variant{
			{Name: "A", IsUnit: true},
			{Name: "P", Fields: []sema.Field{intField("a", sema.TypeI32), intField("b", sema.TypeI32)}},
		}, 8},
		{"i64+i8 rounds 9 up to 16", []sema.Variant{
			{Name: "W", Fields: []sema.Field{{Name: "w", Type: prim(sema.TypeI64)}, intField("b", sema.TypeI8)}},
		}, 16},
		{"i8+i32+f64 is 16", []sema.Variant{
			{Name: "M", Fields: []sema.Field{
				intField("b", sema.TypeI8), intField("n", sema.TypeI32), {Name: "d", Type: prim(sema.TypeF64)},
			}},
		}, 16},
		{"a String payload is 24 bytes, 3 words", []sema.Variant{
			{Name: "S", Fields: []sema.Field{strField("s")}},
		}, 24},
		{"the max wins, not the last", []sema.Variant{
			{Name: "S", Fields: []sema.Field{strField("s")}},
			{Name: "N", Fields: []sema.Field{intField("n", sema.TypeI32)}},
		}, 24},
		// The largest variant must be found wherever it is declared. These two
		// cases exist because a mutation test showed the earlier list could not
		// tell "max over all variants" from "the first variant": every case had
		// the widest payload first, or was a single-variant enum, so replacing
		// the loop with `t.Variants[0]` slipped past this test (it was caught
		// only by the IR tests). Without these, sizing the buffer from the first
		// variant - which silently corrupts every wider variant at run time -
		// would have looked covered.
		{"the widest variant in the middle", []sema.Variant{
			{Name: "N", Fields: []sema.Field{intField("n", sema.TypeI32)}},
			{Name: "S", Fields: []sema.Field{strField("s")}},
			intField2Variant("B", sema.TypeI8),
		}, 24},
		{"the widest variant last", []sema.Variant{
			intField2Variant("B", sema.TypeI8),
			{Name: "N", Fields: []sema.Field{intField("n", sema.TypeI32)}},
			{Name: "S", Fields: []sema.Field{strField("s")}},
		}, 24},
	}
	for _, c := range cases {
		ty := &sema.Type{Kind: sema.TypeEnum, Variants: c.variants}
		if got := e.enumPayloadBytes(ty); got != c.want {
			t.Errorf("%s: payload = %d bytes, want %d", c.name, got, c.want)
		}
	}
	if got := e.enumPayloadBytes(nil); got != 8 {
		t.Errorf("payload of a nil type = %d, want 8", got)
	}
}

// TestEnumPayloadBytesIsMemoisedPerType: the size is cached on the type pointer
// because construction, destructuring and the type spelling all ask for it, and
// a re-entrant payload would otherwise recurse each time. A stale or
// half-populated cache would make the three disagree, so the second call has to
// return exactly what the first did.
func TestEnumPayloadBytesIsMemoisedPerType(t *testing.T) {
	e := enumLayoutEmitter()
	ty := &sema.Type{Kind: sema.TypeEnum, Variants: []sema.Variant{
		{Name: "S", Fields: []sema.Field{strField("s")}},
	}}
	first := e.enumPayloadBytes(ty)
	second := e.enumPayloadBytes(ty)
	if first != second {
		t.Fatalf("payload size changed between calls: %d then %d", first, second)
	}
	if first != 24 {
		t.Fatalf("payload = %d, want 24", first)
	}
	// Two distinct enum types must not share one cache entry.
	other := &sema.Type{Kind: sema.TypeEnum, Variants: []sema.Variant{
		{Name: "N", Fields: []sema.Field{intField("n", sema.TypeI32)}},
	}}
	if got := e.enumPayloadBytes(other); got != 8 {
		t.Fatalf("payload of the second enum = %d, want 8", got)
	}
	if got := e.enumPayloadBytes(ty); got != 24 {
		t.Fatalf("payload of the first enum changed to %d after caching a second, want 24", got)
	}
}

// TestEnumPayloadArrayTypeIsWordsOfI64 pins the payload buffer spelling: the
// byte size divided into 8-byte words, never fewer than one.
func TestEnumPayloadArrayTypeIsWordsOfI64(t *testing.T) {
	e := enumLayoutEmitter()
	cases := []struct {
		variants []sema.Variant
		want     string
	}{
		{nil, "[1 x i64]"},
		{[]sema.Variant{{Name: "A", IsUnit: true}}, "[1 x i64]"},
		{[]sema.Variant{{Name: "A", Fields: []sema.Field{
			intField("b", sema.TypeI8), intField("n", sema.TypeI32), {Name: "d", Type: prim(sema.TypeF64)},
		}}}, "[2 x i64]"},
		{[]sema.Variant{{Name: "S", Fields: []sema.Field{strField("s")}}}, "[3 x i64]"},
	}
	for _, c := range cases {
		ty := &sema.Type{Kind: sema.TypeEnum, Variants: c.variants}
		if got := e.enumPayloadArrayType(ty); got != c.want {
			t.Errorf("payload array of %d variant(s) = %s, want %s", len(c.variants), got, c.want)
		}
	}
}

// TestEnumLLVMTypeIsTagPlusPayload is the whole-layout assertion PRD section 14
// asks for: the enum's LLVM type is exactly one i32 tag followed by the payload
// buffer. Anything else - a byte array, a per-variant union, an extended tag -
// would break the ABI section 15 says must be preserved.
func TestEnumLLVMTypeIsTagPlusPayload(t *testing.T) {
	e := enumLayoutEmitter()
	tiny := &sema.Type{Kind: sema.TypeEnum, Variants: []sema.Variant{{Name: "A", IsUnit: true}}}
	if got := e.llvmType(tiny); got != "{ i32, [1 x i64] }" {
		t.Errorf("unit-only enum = %s, want { i32, [1 x i64] }", got)
	}
	mixed := &sema.Type{Kind: sema.TypeEnum, Variants: []sema.Variant{
		{Name: "Tiny", Fields: []sema.Field{intField("b", sema.TypeI8)}},
		{Name: "Rec", Fields: []sema.Field{
			intField("b", sema.TypeI8), intField("n", sema.TypeI32),
			{Name: "d", Type: prim(sema.TypeF64)}, strField("s"),
		}},
		{Name: "Empty", IsUnit: true},
	}}
	if got := e.llvmType(mixed); got != "{ i32, [5 x i64] }" {
		t.Errorf("mixed-width enum = %s, want { i32, [5 x i64] } (payload 40 bytes)", got)
	}
}

// TestEnumPayloadSizeOfARecursiveFieldIsBounded is the layout half of "inline
// recursion is rejected" (section 13): sema rejects `enum E { Wrap(E) }`, but
// the layout helpers must still terminate if one reaches them, which they do by
// giving the re-entrant field a single pointer-sized slot.
func TestEnumPayloadSizeOfARecursiveFieldIsBounded(t *testing.T) {
	e := enumLayoutEmitter()
	rec := &sema.Type{Kind: sema.TypeEnum}
	rec.Variants = []sema.Variant{
		{Name: "Wrap", Fields: []sema.Field{{Name: "inner", Type: rec}}},
	}
	got := e.enumPayloadBytes(rec)
	if got <= 0 || got > 1024 {
		t.Fatalf("payload of a self-referential variant = %d bytes, want a small finite size", got)
	}
	// The re-entrant field is laid out as one word of payload plus the tag, so
	// the buffer has to be at least that big and word-aligned.
	if got%8 != 0 {
		t.Errorf("payload = %d bytes, want a multiple of 8", got)
	}
}

// TestEnumTagIsAlwaysAnI32Word records PRD p1-04 section 17's "use the smallest
// tag that fits" as an explicit, tested deviation: the tag is one i32 word
// whatever the variant count, even for a single-variant enum where a u8 would
// do.
//
// Implementing the narrower tag means changing every tag store, comparison and
// switch at once and bumping the ABI (section 19), for at most 3 bytes per
// value next to a payload that is 8-byte aligned and at least 8 bytes - so it
// is recorded here rather than done as part of a coverage commit. This test
// fails deliberately if the tag width changes, so the ABI change cannot happen
// by accident.
func TestEnumTagIsAlwaysAnI32Word(t *testing.T) {
	e := enumLayoutEmitter()
	for _, n := range []int{1, 2, 255, 256, 300} {
		variants := make([]sema.Variant, n)
		for i := range variants {
			variants[i] = sema.Variant{Name: "V", IsUnit: true}
		}
		ty := &sema.Type{Kind: sema.TypeEnum, Variants: variants}
		if got := e.llvmType(ty); got[:6] != "{ i32," {
			t.Fatalf("enum with %d variants = %s, want an i32 tag ({ i32, ... })", n, got)
		}
	}
}
