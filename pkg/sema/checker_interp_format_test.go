package sema

import (
	"testing"

	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// Tests for compile-time validation of f-string format specs (PRD p2-03
// sections 8, 12 and 13).
//
// The specs themselves are parsed in format_spec.go and pinned by
// format_spec_test.go. What these tests pin is the *checker*: that a spec which
// cannot mean anything is rejected at compile time, that a value with no text
// form is reported rather than silently contributing nothing, and that a spec
// which does fit records the decoded fields codegen needs.

func TestInterpAcceptsSpecsThatFitTheType(t *testing.T) {
	_, bag := analyze(t, `
fn main() {
    let n = 255
    let f = 1.5
    let s = "txt"
    let b = true
    let c = 'x'
    let r = &n
    println(f"{n:>8} {n:02x} {n:o} {n:b} {n:X} {n:08d}")
    println(f"{f:.2f} {f:>10.3f} {f:e} {f:g}")
    println(f"{s:>6} {s:*^9} {b:>6} {c:>4}")
    println(f"{r:>6}")
}
`)
	if len(bag.All()) != 0 {
		t.Fatalf("every spec here fits its type and must be accepted, got: %v", bag.All())
	}
}

func TestInterpRejectsSpecThatDoesNotFitTheType(t *testing.T) {
	cases := []struct {
		name string
		src  string
		code diagnostics.Code
		want string
	}{
		{
			name: "float type on an integer",
			src:  "fn main() {\n    let n = 1\n    println(f\"{n:.2f}\")\n}\n",
			code: diagnostics.EFmtSpec,
			want: "integer format type",
		},
		{
			name: "integer base on a string",
			src:  "fn main() {\n    let s = \"txt\"\n    println(f\"{s:02x}\")\n}\n",
			code: diagnostics.EFmtSpec,
			want: "string format type",
		},
		{
			name: "integer type on a float",
			src:  "fn main() {\n    let f = 1.5\n    println(f\"{f:d}\")\n}\n",
			code: diagnostics.EFmtSpec,
			want: "float format type",
		},
		{
			name: "precision on an integer",
			src:  "fn main() {\n    let n = 1\n    println(f\"{n:.2d}\")\n}\n",
			code: diagnostics.EFmtSpec,
			want: "precision",
		},
		{
			name: "zero flag on a string",
			src:  "fn main() {\n    let s = \"txt\"\n    println(f\"{s:0s}\")\n}\n",
			code: diagnostics.EFmtSpec,
			want: "pads with zeros",
		},
		{
			name: "precision without digits",
			src:  "fn main() {\n    let f = 1.5\n    println(f\"{f:.}\")\n}\n",
			code: diagnostics.EFmtSpec,
			want: "precision",
		},
		{
			name: "trailing junk after the type",
			src:  "fn main() {\n    let n = 1\n    println(f\"{n:8x9}\")\n}\n",
			code: diagnostics.EFmtSpec,
			want: "not a format spec",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, bag := analyze(t, c.src)
			if !hasCode(bag, c.code) {
				t.Fatalf("%s must report %s, got: %v", c.name, c.code, bag.All())
			}
			msg := messageOfCode(bag, c.code)
			if !contains(msg, c.want) {
				t.Errorf("message %q must explain the problem: it should mention %q", msg, c.want)
			}
		})
	}
}

// The diagnostic underlines the spec, not the f-string. A reader who wrote
// `{n:.2f}` has to be shown the `f`; pointing at the opening quote (which is
// what the interpolation's own span covers) sends them to the wrong place.
func TestFormatSpecDiagnosticPointsAtTheSpec(t *testing.T) {
	_, bag := analyze(t, `
fn main() {
    let n = 1
    println(f"{n:.2f}")
}
`)
	if len(bag.All()) == 0 {
		t.Fatal("expected E-FMT-SPEC, got no diagnostics")
	}
	d := bag.All()[0]
	if d.Code != diagnostics.EFmtSpec {
		t.Fatalf("got %s, want %s", d.Code, diagnostics.EFmtSpec)
	}
	// Line 4, `    println(f"{n:.2f}")`: the spec `.2f` starts at column 18.
	if d.Span.Start.Line != 4 || d.Span.Start.Column != 18 {
		t.Errorf("diagnostic at %d:%d, want 4:18 (the spec, not the f-string)",
			d.Span.Start.Line, d.Span.Start.Column)
	}
	if got := d.Span.End.Column - d.Span.Start.Column; got != 3 {
		t.Errorf("the spec span covers %d columns, want 3 (`.2f`)", got)
	}
}

// A struct has no text form. Before E-FMT-DISPLAY existed the interpolation
// produced the empty string, so `f"point={p}"` printed `point=`: the program
// compiled, ran and lied.
func TestInterpRejectsValueWithNoTextForm(t *testing.T) {
	_, bag := analyze(t, `
struct P { x: i32 }

fn main() {
    let p = P { x: 1 }
    println(f"point={p}")
}
`)
	if !hasCode(bag, diagnostics.EFmtDisplay) {
		t.Fatalf("interpolating a struct must report E-FMT-DISPLAY, got: %v", bag.All())
	}
	msg := messageOfCode(bag, diagnostics.EFmtDisplay)
	for _, want := range []string{"P", "no text form"} {
		if !contains(msg, want) {
			t.Errorf("message %q must mention %q", msg, want)
		}
	}
}

// A call with no result contributes no text and is not an error: `f"{push(1)}"`
// is legal and contributes the empty string, which is what the fixtures rely on.
func TestInterpAcceptsUnitAsEmptyText(t *testing.T) {
	_, bag := analyze(t, `
fn push(v: i32) {}

fn main() {
    println(f"before{push(1)}after")
}
`)
	if len(bag.All()) != 0 {
		t.Fatalf("interpolating a unit value must be accepted, got: %v", bag.All())
	}
}

// A reference is displayed through its pointee, so a spec for the pointee's kind
// is accepted and a spec that cannot apply to it is not.
func TestInterpSpecOnReferenceUsesThePointeeKind(t *testing.T) {
	_, bag := analyze(t, `
fn main() {
    let n = 7
    let r = &n
    println(f"{r:>5}")
}
`)
	if len(bag.All()) != 0 {
		t.Fatalf("`&i32` with an integer spec must be accepted, got: %v", bag.All())
	}
	_, bag = analyze(t, `
fn main() {
    let n = 7
    let r = &n
    println(f"{r:.2f}")
}
`)
	if !hasCode(bag, diagnostics.EFmtSpec) {
		t.Fatalf("`&i32` with a float spec must be rejected, got: %v", bag.All())
	}
}

// The hand-off of the decoded fields from the checker to codegen is pinned
// end-to-end rather than here: tests/integration/test_interp_format_spec.kova
// prints `{n:08x}` and expects `000000ff`, which can only come out right if the
// spec the checker validated is the spec codegen passed to the runtime helper.
// A unit test would have to reach through function blocks and argument wrappers
// to find the InterpExpr, and would then be pinning the HIR's shape as much as
// the hand-off.
