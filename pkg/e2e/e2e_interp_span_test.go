package e2e

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// The integration harness compares a negative fixture's `.expected` against the
// compiler's output with `grep -F "error[CODE]"` and a substring match on the
// message, so it never looks at the `file:line:col` prefix. A fixture such as
// tests/integration/test_borrow_use_after_move.kova exercised an f-string body
// and passed for years while that prefix read "<interp>:1:1" -- a location no
// file has. These tests assert the rendered location, which is the property the
// harness cannot see.

// TestInterpDiagnosticRendersItsRealLocation checks the whole path from a broken
// expression inside an f-string to the text a user reads: the header must name
// the real file and position, and the snippet must quote the line the reader
// wrote with the caret under the offending expression.
func TestInterpDiagnosticRendersItsRealLocation(t *testing.T) {
	const src = "fn main() {\n" +
		"    let s = \"x\"\n" +
		"    println(f\"v = {s + 1}\")\n" +
		"}\n"
	r := CompileFail(t, src)

	var buf bytes.Buffer
	r.Bag.Render(&buf, func(name string) (string, error) {
		if name != "<e2e>" {
			t.Errorf("renderer asked for source %q, want the real file <e2e>", name)
			return "", fmt.Errorf("unexpected source %q", name)
		}
		return src, nil
	})
	out := buf.String()

	// `s` is the first character of the offending `s + 1`, in column 20.
	const wantHeader = "<e2e>:3:20: error[E-TYPE-009]"
	if !strings.Contains(out, wantHeader) {
		t.Fatalf("rendered output does not contain %q:\n%s", wantHeader, out)
	}
	if strings.Contains(out, "<interp>") {
		t.Errorf("rendered output still names the detached interpolation source:\n%s", out)
	}
	// The caret sits under column 20 of the quoted line.
	wantSnippet := "  |     println(f\"v = {s + 1}\")\n  | " +
		strings.Repeat(" ", 19) + "^\n"
	if !strings.Contains(out, wantSnippet) {
		t.Fatalf("rendered output does not quote the interpolated line with the caret "+
			"under `s`:\nwant:\n%s\ngot:\n%s", wantSnippet, out)
	}
}

// TestBorrowUseAfterMoveInsideInterpolationPointsAtTheUse closes the gap the
// p1-02 audit left: test_borrow_use_after_move.kova makes its use of the moved
// value inside an f-string, and the integration harness pins only the message
// text, so the diagnostic's own location was never checked.
func TestBorrowUseAfterMoveInsideInterpolationPointsAtTheUse(t *testing.T) {
	const src = "struct Point {\n" +
		"    x: i32,\n" +
		"    y: i32,\n" +
		"}\n" +
		"\n" +
		"fn main() {\n" +
		"    let p = Point { x: 1, y: 2 }\n" +
		"    let q = p\n" +
		"    println(f\"x = {p.x}\")\n" +
		"    let _ = q\n" +
		"}\n"
	r := CompileFail(t, src)

	for _, d := range r.Bag.Errors() {
		if d.Code != diagnostics.EMove {
			continue
		}
		if d.Span.Start.File != "<e2e>" {
			t.Errorf("span file = %q, want the real file <e2e>", d.Span.Start.File)
		}
		// `p` is the first character of the body `{p.x}`, in column 20.
		if d.Span.Start.Line != 9 || d.Span.Start.Column != 20 {
			t.Errorf("use span = %d:%d, want 9:20",
				d.Span.Start.Line, d.Span.Start.Column)
		}
		if d.Related == nil {
			t.Fatalf("%s carries no related span; want the move location", d.Code)
		}
		if d.Related.Start.Line != 8 {
			t.Errorf("related span line = %d, want 8 (`let q = p` is the move)",
				d.Related.Start.Line)
		}
		return
	}
	t.Fatalf("no %s diagnostic reported: %v", diagnostics.EMove, r.Bag.Errors())
}

// TestInterpSpanOffsetIndexesTheFileItNames is the guard for the half of span
// fidelity a rendered line cannot show. The renderer needs File/Line/Column, so a
// body-relative Offset stayed invisible in the output while contradicting the
// file the diagnostic named. Any reader that slices File at Offset - an editor
// jumping to a span, a dedupe key of (File, Offset) - would have landed
// elsewhere, so the contract is asserted directly for the three shapes that
// motivated the fix.
func TestInterpSpanOffsetIndexesTheFileItNames(t *testing.T) {
	cases := []struct {
		name string
		src  string
		code diagnostics.Code
		// want is the text the span must point at.
		want string
	}{
		{
			name: "use of moved value inside interpolation",
			src: "struct Point {\n    x: i32,\n    y: i32,\n}\n\n" +
				"fn main() {\n    let p = Point { x: 1, y: 2 }\n    let q = p\n" +
				"    println(f\"x = {p.x}\")\n    let _ = q\n}\n",
			code: diagnostics.EMove,
			want: "p.x",
		},
		{
			name: "undefined name inside interpolation",
			src:  "fn main() {\n    println(f\"n = {nope}\")\n}\n",
			code: diagnostics.EType035,
			want: "nope",
		},
		{
			name: "bad operand type inside interpolation",
			src:  "fn main() {\n    let s = \"x\"\n    println(f\"v = {s + 1}\")\n}\n",
			code: diagnostics.EType009,
			want: "s + 1",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := CompileFail(t, c.src)
			for _, d := range r.Bag.Errors() {
				if d.Code != c.code {
					continue
				}
				if d.Span.Start.File != "<e2e>" {
					t.Fatalf("File = %q, want <e2e>", d.Span.Start.File)
				}
				got := c.src[d.Span.Start.Offset:]
				if !strings.HasPrefix(got, c.want) {
					t.Fatalf("source at Offset %d = %q, want it to start with %q "+
						"(the offset must index the file File names)",
						d.Span.Start.Offset, truncate(got, 20), c.want)
				}
				// Line/Column and Offset must describe the same point.
				if line, col := lineColOf(c.src, d.Span.Start.Offset); line != d.Span.Start.Line || col != d.Span.Start.Column {
					t.Fatalf("Offset %d is %d:%d but the span says %d:%d",
						d.Span.Start.Offset, line, col, d.Span.Start.Line, d.Span.Start.Column)
				}
				return
			}
			t.Fatalf("no %s diagnostic reported: %v", c.code, r.Bag.Errors())
		})
	}
}

// TestPlainSpanOffsetStillIndexesTheFile keeps the re-basing honest in the other
// direction: an ordinary (non-interpolated) span must keep its original offset.
func TestPlainSpanOffsetStillIndexesTheFile(t *testing.T) {
	const src = "fn main() {\n    let s = \"x\"\n    println(s + 1)\n}\n"
	r := CompileFail(t, src)
	for _, d := range r.Bag.Errors() {
		if d.Code != diagnostics.EType009 {
			continue
		}
		if got := src[d.Span.Start.Offset:]; !strings.HasPrefix(got, "s + 1") {
			t.Fatalf("source at Offset %d = %q, want it to start with %q",
				d.Span.Start.Offset, truncate(got, 20), "s + 1")
		}
		return
	}
	t.Fatalf("no %s diagnostic reported: %v", diagnostics.EType009, r.Bag.Errors())
}

// lineColOf resolves a byte offset to a 1-based line and column, independently
// of the compiler's own resolution.
func lineColOf(src string, offset int) (line, col int) {
	line = 1
	last := 0
	for i := 0; i < offset && i < len(src); i++ {
		if src[i] == '\n' {
			line++
			last = i + 1
		}
	}
	return line, offset - last + 1
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
