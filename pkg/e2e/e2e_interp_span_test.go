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
