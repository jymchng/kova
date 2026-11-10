package semadump

import (
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/diagnostics"
)

func TestSeverityNames(t *testing.T) {
	cases := []struct {
		in   diagnostics.Severity
		want string
	}{
		{diagnostics.SeverityError, "error"},
		{diagnostics.SeverityWarning, "warning"},
		{diagnostics.SeverityNote, "note"},
	}
	for _, c := range cases {
		if got := SeverityName(c.in); got != c.want {
			t.Errorf("SeverityName(%v) = %q, want %q", c.in, got, c.want)
		}
	}
}

// TestDumpKeepsBagOrderAndSpans pins the line shape: severity, code and span
// have to survive verbatim, because the Kova analyzer is compared on exactly
// these bytes.
func TestDumpKeepsBagOrderAndSpans(t *testing.T) {
	at := func(line, col, off int) diagnostics.Position {
		return diagnostics.Position{File: "f.kova", Line: line, Column: col, Offset: off}
	}
	bag := diagnostics.NewBag()
	bag.Add(diagnostics.Diagnostic{
		Severity: diagnostics.SeverityError,
		Code:     diagnostics.EType027,
		Span:     diagnostics.Span{Start: at(14, 5, 649), End: at(14, 9, 653)},
		Message:  "recursive struct `Node` has \"infinite\" size\n(even on one line)",
	})
	bag.Add(diagnostics.Diagnostic{
		Severity: diagnostics.SeverityNote,
		Span:     diagnostics.Span{Start: at(2, 1, 10), End: at(2, 4, 13)},
		Message:  "note text",
	})

	got := Dump(bag)
	want := "d error E-TYPE-027 14:5-14:9@649-653 \"recursive struct `Node` has \\\"infinite\\\" size\\n(even on one line)\"\n" +
		"d note  2:1-2:4@10-13 \"note text\"\n"
	if got != want {
		t.Fatalf("Dump mismatch\n got: %q\nwant: %q", got, want)
	}
	if strings.Contains(got, "\t") {
		t.Fatalf("Dump contains a tab: %q", got)
	}
}
