package e2e

import (
	"fmt"
	"sort"
	"strings"
	"testing"
)

// PRD p1-04 section 14 asks for layout coverage ("tag/payload size and
// alignment"); the unit tests in pkg/codegen/llvm/emitter_enum_layout_test.go
// pin the arithmetic, and this file pins what actually comes out of the whole
// pipeline: the enum's LLVM type, and the byte offsets both sides of a match
// agree on.
//
// The program below is the layout stress case in one value: a variant that
// mixes 1-, 4-, 8- and 24-byte fields, so every offset but the first is padded
// (i8 at 0, i32 at 4, f64 at 8, String at 16 = 40 bytes = 5 words), next to a
// 1-byte variant and an empty one, which is what makes "the payload buffer is
// the *max* over variants" observable.
const enumLayoutProgram = `
enum Mixed {
    Tiny(i8),
    Rec { b: i8, n: i32, d: f64, s: String },
    Empty,
}

fn pick(m: Mixed) -> i32 {
    match m {
        Mixed::Rec { n: count, .. } => count,
        Mixed::Tiny(b) => 0,
        Mixed::Empty => 0 - 1,
    }
}

fn main() {
    println(pick(Mixed::Rec { b: 1, n: 42, d: 2.5, s: "hi" }))
    println(pick(Mixed::Tiny(3)))
    println(pick(Mixed::Empty))
}
`

// TestEnumLayoutIRIsTagPlusMaxPayloadBuffer: the enum type must be one i32 tag
// plus a payload buffer sized from the largest variant - 40 aligned bytes,
// five i64 words - not from the smallest variant and not a byte array.
func TestEnumLayoutIRIsTagPlusMaxPayloadBuffer(t *testing.T) {
	r := CompileOK(t, enumLayoutProgram, true)
	if !r.HasIR {
		t.Fatal("expected IR")
	}
	if !strings.Contains(r.LLVMIR, "{ i32, [5 x i64] }") {
		t.Fatalf("expected the enum type to be { i32, [5 x i64] } (40-byte payload); IR:\n%s",
			firstLines(r.LLVMIR, 40))
	}
	// A payload buffer is a word array, never a byte array: the i64 elements are
	// what keep the payload start 8-byte aligned inside the struct.
	for _, bad := range []string{"[40 x i8]", "[5 x i8]"} {
		if strings.Contains(r.LLVMIR, bad) {
			t.Errorf("payload laid out as %s, want [5 x i64]", bad)
		}
	}
}

// TestEnumLayoutIRFieldOffsetsArePadded is the alignment half: each field of
// the width-mixing variant is accessed at its naturally aligned payload offset
// (i8 at 0, i32 at 4, f64 at 8, String at 16) on both sides of the match -
// construction stores there and the arm reads back from there.
func TestEnumLayoutIRFieldOffsetsArePadded(t *testing.T) {
	r := CompileOK(t, enumLayoutProgram, true)
	if !r.HasIR {
		t.Fatal("expected IR")
	}
	got := payloadOffsets(r.LLVMIR)
	// A packed layout would give {0, 1, 5, 13}, so an exact set is the
	// assertion that matters; an offset-1 entry is the signature of one.
	want := []int64{0, 4, 8, 16}
	if len(got) != len(want) {
		t.Fatalf("payload field offsets = %v, want %v (packed layout?)", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("payload field offsets = %v, want %v (packed layout?)", got, want)
		}
	}
	// The i32 field `n` is the one the arm binds, so its offset must appear on
	// the destructuring side as well as the construction side: a gep for it is
	// emitted once per side.
	if n := strings.Count(r.LLVMIR, "i8* %enum.payloadraw"); n < 9 {
		t.Errorf("expected a payload gep per field access (4 stores + 5 reads), got %d", n)
	}
}

// payloadOffsets returns the sorted, de-duplicated byte offsets the emitter uses
// for payload field pointers. Every field access is a
// `getelementptr inbounds i8, i8* %enum.payloadraw.N, i64 <off>` over the i8*
// bitcast of the payload buffer, so those geps are the layout made visible.
func payloadOffsets(ir string) []int64 {
	var offs []int64
	seen := map[int64]bool{}
	for _, line := range strings.Split(ir, "\n") {
		if !strings.Contains(line, "getelementptr inbounds i8, i8* %enum.payloadraw") {
			continue
		}
		i := strings.LastIndex(line, "i64 ")
		if i < 0 {
			continue
		}
		var off int64
		if _, err := fmt.Sscanf(line[i+len("i64 "):], "%d", &off); err != nil {
			continue
		}
		if !seen[off] {
			seen[off] = true
			offs = append(offs, off)
		}
	}
	sort.Slice(offs, func(a, b int) bool { return offs[a] < offs[b] })
	return offs
}

// TestEnumLayoutIRTagIsOneI32Word pins the tag as section 9's "tag width": the
// discriminant is a single i32 word at field 0 of the struct, stored on
// construction and compared on every arm. PRD section 17's "smallest tag that
// fits" is a recorded deviation (see emitter_enum_layout_test.go): narrowing it
// would be an ABI change for at most 3 bytes per value.
func TestEnumLayoutIRTagIsOneI32Word(t *testing.T) {
	r := CompileOK(t, enumLayoutProgram, true)
	if !r.HasIR {
		t.Fatal("expected IR")
	}
	if strings.Contains(r.LLVMIR, "{ i8,") || strings.Contains(r.LLVMIR, "{ i16,") {
		t.Error("the enum tag must be one i32 word, not a narrower integer")
	}
	// Tag stores and tag reads are i32.
	if !strings.Contains(r.LLVMIR, "store i32 0, i32* %tagptr") {
		t.Error("expected the variant index to be stored as an i32 tag")
	}
	if !strings.Contains(r.LLVMIR, "extractvalue { i32, [5 x i64] }") {
		t.Error("expected the tag to be read back as field 0 of the enum struct")
	}
	if !strings.Contains(r.LLVMIR, "icmp eq i32") {
		t.Error("expected the match to compare the i32 tag")
	}
}

// TestEnumPayloadBufferShrinksWithTheLargestVariant is the complement of the
// max-payload rule: an enum whose variants are all small must not reserve the
// five words the stress variant needs. This is what would break if the buffer
// were sized from the first variant, or from a global maximum.
func TestEnumPayloadBufferShrinksWithTheLargestVariant(t *testing.T) {
	r := CompileOK(t, `
enum Small {
    A(i8),
    B(i32, i32),
    C,
}

fn take(s: Small) -> i32 {
    match s {
        Small::A(v) => 0 - 1,
        Small::B(x, y) => x + y,
        Small::C => 0,
    }
}

fn main() {
    println(take(Small::B(1, 2)))
    println(take(Small::A(3)))
    println(take(Small::C))
}
`, true)
	if !r.HasIR {
		t.Fatal("expected IR")
	}
	if !strings.Contains(r.LLVMIR, "{ i32, [1 x i64] }") {
		t.Fatalf("expected the small enum to be { i32, [1 x i64] } (8-byte payload), got:\n%s",
			firstLines(r.LLVMIR, 30))
	}
	if strings.Contains(r.LLVMIR, "[5 x i64]") {
		t.Error("the small enum must not inherit the payload size of another enum")
	}
}

// firstLines returns at most n leading lines of s, for readable failures.
func firstLines(s string, n int) string {
	lines := strings.Split(s, "\n")
	if len(lines) > n {
		lines = lines[:n]
	}
	return strings.Join(lines, "\n")
}
