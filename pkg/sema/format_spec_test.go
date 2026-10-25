package sema

import (
	"strings"
	"testing"
)

// Tests for the f-string format-spec grammar (PRD p2-03 section 7).
//
// The grammar used to be nobody's job: the parser carried the text after the
// ':' into InterpPart.Format and every later stage ignored it, so `{n:>8}` and
// `{n:02x}` printed the bare number. These tests pin the parse itself; the
// end-to-end behaviour is pinned by
// tests/integration/test_interp_format_spec.kova.

func TestParseFormatSpecGrammar(t *testing.T) {
	cases := []struct {
		text  string
		fill  byte
		align FormatAlign
		zero  bool
		width int
		prec  int
		typ   byte
	}{
		{"", ' ', FormatAlignDefault, false, 0, -1, 0},
		{"8", ' ', FormatAlignDefault, false, 8, -1, 0},
		{">8", ' ', FormatAlignRight, false, 8, -1, 0},
		{"<8", ' ', FormatAlignLeft, false, 8, -1, 0},
		{"^8", ' ', FormatAlignCenter, false, 8, -1, 0},
		{"*^9", '*', FormatAlignCenter, false, 9, -1, 0},
		{"02x", ' ', FormatAlignDefault, true, 2, -1, 'x'},
		{"0>3", '0', FormatAlignRight, false, 3, -1, 0},
		{"08d", ' ', FormatAlignDefault, true, 8, -1, 'd'},
		{".2f", ' ', FormatAlignDefault, false, 0, 2, 'f'},
		{">10.3f", ' ', FormatAlignRight, false, 10, 3, 'f'},
		{"e", ' ', FormatAlignDefault, false, 0, -1, 'e'},
		{"s", ' ', FormatAlignDefault, false, 0, -1, 's'},
		{".0f", ' ', FormatAlignDefault, false, 0, 0, 'f'},
	}
	for _, c := range cases {
		spec, err := ParseFormatSpec(c.text)
		if err != nil {
			t.Errorf("ParseFormatSpec(%q) failed: %v", c.text, err)
			continue
		}
		if spec.Fill != c.fill || spec.Align != c.align || spec.Zero != c.zero ||
			spec.Width != c.width || spec.Prec != c.prec || spec.Type != c.typ {
			t.Errorf("ParseFormatSpec(%q) = %+v, want fill=%q align=%v zero=%v width=%d prec=%d type=%q",
				c.text, spec, c.fill, c.align, c.zero, c.width, c.prec, c.typ)
		}
	}
}

// A fill character is only a fill when an alignment follows it (Python's
// disambiguation): `0>3` fills with '0', while `03` sets the zero flag.
func TestParseFormatSpecFillNeedsAlignment(t *testing.T) {
	filled, err := ParseFormatSpec("0>3")
	if err != nil {
		t.Fatalf("`0>3`: %v", err)
	}
	if filled.Fill != '0' || filled.Align != FormatAlignRight || filled.Zero {
		t.Errorf("`0>3` = %+v, want fill '0', right aligned, no zero flag", filled)
	}
	flagged, err := ParseFormatSpec("03")
	if err != nil {
		t.Fatalf("`03`: %v", err)
	}
	if !flagged.Zero || flagged.Width != 3 {
		t.Errorf("`03` = %+v, want the zero flag and width 3", flagged)
	}
}

// Alignment is a mapping, not a conversion of the marker's byte value. Casting
// `'>'` to FormatAlign gave 62, a value no switch expects, so every alignment
// fell through to right alignment and `{n:<8}` padded on the wrong side.
func TestFormatAlignMapsMarkersToTheEnum(t *testing.T) {
	cases := map[byte]FormatAlign{'<': FormatAlignLeft, '>': FormatAlignRight, '^': FormatAlignCenter}
	for marker, want := range cases {
		got := alignOf(marker)
		if got != want {
			t.Errorf("alignOf(%q) = %v, want %v", marker, got, want)
		}
		if got == FormatAlignDefault {
			t.Errorf("alignOf(%q) returned the default alignment", marker)
		}
	}
	if got := alignOf('x'); got != FormatAlignDefault {
		t.Errorf("alignOf('x') = %v, want the default", got)
	}
}

func TestParseFormatSpecRejectsMalformedSpecs(t *testing.T) {
	cases := []string{
		".",     // precision without digits
		".f",    // still no digits
		">",     // legal: right align, no width -- see the accepted case below
		"8x9",   // trailing junk after the type letter
		"10.2ff",
		"{>3",   // a brace cannot be a fill character
	}
	for _, text := range cases {
		if text == ">" {
			// `>` alone is Python's "right align, default width": not an error.
			if _, err := ParseFormatSpec(text); err != nil {
				t.Errorf("ParseFormatSpec(%q) must be accepted, got %v", text, err)
			}
			continue
		}
		if _, err := ParseFormatSpec(text); err == nil {
			t.Errorf("ParseFormatSpec(%q) was accepted, want an error", text)
		}
	}
}

// A width big enough to be a typo is rejected rather than handed to the
// runtime, which would try to allocate it.
func TestParseFormatSpecRejectsUnboundedWidth(t *testing.T) {
	_, err := ParseFormatSpec("99999999999d")
	if err == nil {
		t.Fatal("an unbounded field width must be rejected")
	}
	if !strings.Contains(err.Error(), "width") {
		t.Errorf("the width error must say so, got %q", err)
	}
}

func TestFormatSpecCheckMatchesTheTypeKind(t *testing.T) {
	ok := []struct {
		text string
		kind FormatKind
	}{
		{"", FormatKindInt},
		{"d", FormatKindInt},
		{"x", FormatKindInt},
		{"X", FormatKindInt},
		{"o", FormatKindInt},
		{"b", FormatKindInt},
		{"08x", FormatKindInt},
		{"", FormatKindFloat},
		{"f", FormatKindFloat},
		{"e", FormatKindFloat},
		{"g", FormatKindFloat},
		{".2f", FormatKindFloat},
		{"", FormatKindString},
		{"s", FormatKindString},
		{">8", FormatKindString},
	}
	for _, c := range ok {
		spec, err := ParseFormatSpec(c.text)
		if err != nil {
			t.Fatalf("ParseFormatSpec(%q): %v", c.text, err)
		}
		if err := spec.Check(c.kind); err != nil {
			t.Errorf("%q on kind %v must be accepted: %v", c.text, c.kind, err)
		}
	}
	// The type letter is checked before the other fields, because a letter that
	// belongs to another kind of value is the more useful complaint: `{n:.2f}`
	// on an integer is about the `f`, not about the precision.
	bad := []struct {
		text string
		kind FormatKind
		want string
	}{
		{".2f", FormatKindInt, "integer format type"},
		{"s", FormatKindInt, "integer format type"},
		{"d", FormatKindFloat, "float format type"},
		{"x", FormatKindString, "string format type"},
		{".2d", FormatKindInt, "precision"},
		{".2s", FormatKindString, "precision"},
		{"0s", FormatKindString, "pads with zeros"},
		{"", FormatKindNone, "no text form"},
	}
	for _, c := range bad {
		spec, err := ParseFormatSpec(c.text)
		if err != nil {
			t.Fatalf("ParseFormatSpec(%q): %v", c.text, err)
		}
		err = spec.Check(c.kind)
		if err == nil {
			t.Errorf("%q on kind %v must be rejected", c.text, c.kind)
			continue
		}
		if !strings.Contains(err.Error(), c.want) {
			t.Errorf("%q on kind %v: message %q must contain %q", c.text, c.kind, err.Error(), c.want)
		}
	}
}

// Describe re-renders the spec the way the reader wrote it, so a diagnostic can
// quote it back without keeping the original text.
func TestFormatSpecDescribeRoundTrips(t *testing.T) {
	for _, text := range []string{"", "8", ">8", "<8", "^8", "*^9", "02x", "0>3", "08d", ".2f", ">10.3f", "e", "s"} {
		spec, err := ParseFormatSpec(text)
		if err != nil {
			t.Fatalf("ParseFormatSpec(%q): %v", text, err)
		}
		if got := spec.Describe(); got != text {
			t.Errorf("Describe() of %q = %q, want it unchanged", text, got)
		}
		again, err := ParseFormatSpec(spec.Describe())
		if err != nil {
			t.Fatalf("re-parsing %q: %v", spec.Describe(), err)
		}
		if again != spec {
			t.Errorf("round trip of %q changed the spec: %+v -> %+v", text, spec, again)
		}
	}
}

// Fields is the bridge to the runtime helpers: the encoding documented in
// runtime/kova.c. Each decoded field is pinned here so a change in either half
// fails in Go rather than in C.
func TestFormatSpecFieldsDecodeForTheRuntime(t *testing.T) {
	cases := []struct {
		text string
		kind FormatKind
		want FormatFields
	}{
		{"", FormatKindInt, FormatFields{Base: 10, Prec: -1, Align: 1, Fill: ' '}},
		{"x", FormatKindInt, FormatFields{Base: 16, Prec: -1, Align: 1, Fill: ' '}},
		{"X", FormatKindInt, FormatFields{Base: 16, Upper: 1, Prec: -1, Align: 1, Fill: ' '}},
		{"o", FormatKindInt, FormatFields{Base: 8, Prec: -1, Align: 1, Fill: ' '}},
		{"b", FormatKindInt, FormatFields{Base: 2, Prec: -1, Align: 1, Fill: ' '}},
		{"<6", FormatKindInt, FormatFields{Base: 10, Prec: -1, Align: 0, Fill: ' ', Width: 6}},
		{"^6", FormatKindInt, FormatFields{Base: 10, Prec: -1, Align: 2, Fill: ' ', Width: 6}},
		{"06", FormatKindInt, FormatFields{Base: 10, Prec: -1, Align: 1, Fill: ' ', Width: 6, Zero: 1}},
		{".3f", FormatKindFloat, FormatFields{Base: 10, Prec: 3, Align: 1, Fill: ' ', FloatT: 1}},
		{"e", FormatKindFloat, FormatFields{Base: 10, Prec: -1, Align: 1, Fill: ' ', FloatT: 2}},
		{"*<5s", FormatKindString, FormatFields{Base: 10, Prec: -1, Align: 0, Fill: '*', Width: 5}},
	}
	for _, c := range cases {
		spec, err := ParseFormatSpec(c.text)
		if err != nil {
			t.Fatalf("ParseFormatSpec(%q): %v", c.text, err)
		}
		if got := spec.Fields(c.kind); got != c.want {
			t.Errorf("Fields(%q) = %+v, want %+v", c.text, got, c.want)
		}
	}
}

// KindForType decides which specs a value accepts. A reference is displayed
// through its pointee (codegen dereferences it), so it has the pointee's kind;
// a struct has none, which is what E-FMT-DISPLAY reports.
func TestKindForType(t *testing.T) {
	i32 := &Type{Kind: TypeI32}
	cases := []struct {
		name string
		ty   *Type
		want FormatKind
	}{
		{"nil", nil, FormatKindNone},
		{"i32", i32, FormatKindInt},
		{"u8", &Type{Kind: TypeU8}, FormatKindInt},
		{"f64", &Type{Kind: TypeF64}, FormatKindFloat},
		{"f32", &Type{Kind: TypeF32}, FormatKindFloat},
		{"bool", &Type{Kind: TypeBool}, FormatKindString},
		{"String", &Type{Kind: TypeString}, FormatKindString},
		{"&str", &Type{Kind: TypeStrRef}, FormatKindString},
		{"char", &Type{Kind: TypeChar}, FormatKindString},
		{"&i32", &Type{Kind: TypeRef, Elem: i32}, FormatKindInt},
		{"&&f64", &Type{Kind: TypeRef, Elem: &Type{Kind: TypeRef, Elem: &Type{Kind: TypeF64}}}, FormatKindFloat},
		{"struct", &Type{Kind: TypeStruct, Name: "P"}, FormatKindNone},
	}
	for _, c := range cases {
		if got := KindForType(c.ty); got != c.want {
			t.Errorf("KindForType(%s) = %v, want %v", c.name, got, c.want)
		}
	}
}
