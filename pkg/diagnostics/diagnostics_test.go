package diagnostics

import (
        "bytes"
        "strings"
        "testing"
)

// newBagWithErrors returns a Bag containing n error-severity diagnostics.
func newBagWithErrors(t *testing.T, n int) *Bag {
        t.Helper()
        b := NewBag()
        for i := 0; i < n; i++ {
                b.Error(EDiagUnreg, Span{}, "error %d", i)
        }
        return b
}

func TestSeverityString(t *testing.T) {
        tests := []struct {
                s    Severity
                want string
        }{
                {SeverityError, "error"},
                {SeverityWarning, "warning"},
                {SeverityNote, "note"},
                {Severity(99), "unknown"},
        }
        for _, tt := range tests {
                if got := tt.s.String(); got != tt.want {
                        t.Errorf("Severity(%d).String() = %q, want %q", tt.s, got, tt.want)
                }
        }
}

func TestBagAddAndAll(t *testing.T) {
        b := NewBag()
        b.Add(Diagnostic{Severity: SeverityError, Message: "err1"})
        b.Add(Diagnostic{Severity: SeverityWarning, Message: "warn1"})
        b.Add(Diagnostic{Severity: SeverityNote, Message: "note1"})
        all := b.All()
        if len(all) != 3 {
                t.Fatalf("expected 3 diagnostics, got %d", len(all))
        }
        if all[0].Message != "err1" || all[1].Message != "warn1" || all[2].Message != "note1" {
                t.Fatalf("order wrong: %v", all)
        }
}

func TestBagErrorWarningNote(t *testing.T) {
        b := NewBag()
        if b.HasErrors() {
                t.Fatal("empty bag should have no errors")
        }
        b.Error(EDiagUnreg, Span{}, "error msg")
        if !b.HasErrors() {
                t.Fatal("bag should have errors after Error()")
        }
        b.Warning(WDiagUnused, Span{}, "warn msg")
        b.Note(Span{}, "note msg")
        all := b.All()
        if len(all) != 3 {
                t.Fatalf("expected 3 diagnostics, got %d", len(all))
        }
}

func TestBagErrors(t *testing.T) {
        b := NewBag()
        b.Error(EDiagUnreg, Span{}, "err1")
        b.Warning(WDiagUnused, Span{}, "warn1")
        b.Error(EDiagUnreg, Span{}, "err2")
        b.Note(Span{}, "note1")
        errs := b.Errors()
        if len(errs) != 2 {
                t.Fatalf("expected 2 errors, got %d", len(errs))
        }
}

func TestBagHasErrorsEmpty(t *testing.T) {
        b := NewBag()
        if b.HasErrors() {
                t.Fatal("empty bag should not have errors")
        }
        // Warning-only bag still has no errors
        b.Warning(WDiagUnused, Span{}, "w")
        if b.HasErrors() {
                t.Fatal("warning-only bag should not have errors")
        }
        // Note-only bag still has no errors
        b.Note(Span{}, "n")
        if b.HasErrors() {
                t.Fatal("note-only bag should not have errors")
        }
}

func TestBagExtend(t *testing.T) {
        b1 := NewBag()
        b1.Error(EDiagUnreg, Span{}, "err1")
        b2 := NewBag()
        b2.Warning(WDiagUnused, Span{}, "warn1")
        b1.Extend(b2)
        if len(b1.All()) != 2 {
                t.Fatalf("expected 2 diagnostics after Extend, got %d", len(b1.All()))
        }
        // Extending with nil should be a no-op
        b1.Extend(nil)
        if len(b1.All()) != 2 {
                t.Fatalf("Extend(nil) should be no-op, got %d diagnostics", len(b1.All()))
        }
}

func TestBagDiscardAfter(t *testing.T) {
        b := NewBag()
        b.Error(EDiagUnreg, Span{}, "kept")
        snap := len(b.All())
        b.Error(EDiagUnreg, Span{}, "discarded1")
        b.Error(EDiagUnreg, Span{}, "discarded2")
        b.DiscardAfter(snap)
        if len(b.All()) != snap {
                t.Fatalf("expected %d diagnostics after DiscardAfter, got %d", snap, len(b.All()))
        }
        // DiscardAfter(0) clears everything
        b.DiscardAfter(0)
        if len(b.All()) != 0 {
                t.Fatalf("expected 0 diagnostics after DiscardAfter(0), got %d", len(b.All()))
        }
}

func TestBagDiscardAfterNoop(t *testing.T) {
        // DiscardAfter with index >= len should be a no-op
        b := newBagWithErrors(t, 3)
        b.DiscardAfter(10)
        if len(b.All()) != 3 {
                t.Fatalf("expected 3 diagnostics, got %d", len(b.All()))
        }
        // Negative index should clamp to 0
        b.DiscardAfter(-5)
        if len(b.All()) != 0 {
                t.Fatalf("expected 0 diagnostics after DiscardAfter(-5), got %d", len(b.All()))
        }
}

func TestBagRender(t *testing.T) {
        b := NewBag()
        b.Error(EDiagUnreg, Span{
                Start: Position{File: "foo.kova", Line: 2, Column: 6},
                End:   Position{File: "foo.kova", Line: 2, Column: 10},
        }, "expected ';' but got '}'")
        var buf bytes.Buffer
        b.Render(&buf, func(path string) (string, error) {
                if path == "foo.kova" {
                        return "fn main() {\n  let x = 1\n}\n", nil
                }
                return "", nil
        })
        out := buf.String()
        if !strings.Contains(out, "foo.kova:2:6") {
                t.Errorf("expected file:line:col in output, got: %s", out)
        }
        if !strings.Contains(out, "expected ';'") {
                t.Errorf("expected error message in output, got: %s", out)
        }
        // Line 2 of the source is "  let x = 1"
        if !strings.Contains(out, "let x = 1") {
                t.Errorf("expected source line in output, got: %s", out)
        }
}

func TestBagRenderWithNotes(t *testing.T) {
        b := NewBag()
        d := Diagnostic{
                Severity: SeverityError,
                Span:     Span{Start: Position{File: "test.kova", Line: 1, Column: 1}},
                Message:  "outer error",
                Notes:    []string{"see also: other location"},
        }
        b.Add(d)
        var buf bytes.Buffer
        b.Render(&buf, nil)
        out := buf.String()
        if !strings.Contains(out, "note: see also: other location") {
                t.Errorf("expected note in output, got: %s", out)
        }
}

func TestBagRenderNoSourceFetcher(t *testing.T) {
        // Render with nil source fetcher should still produce file:line:col
        b := NewBag()
        b.Error(EDiagUnreg, Span{Start: Position{File: "x.kova", Line: 2, Column: 3}}, "err")
        var buf bytes.Buffer
        b.Render(&buf, nil)
        if !strings.Contains(buf.String(), "x.kova:2:3") {
                t.Errorf("expected position in output, got: %s", buf.String())
        }
}

func TestPositionAndSpanFields(t *testing.T) {
        p := Position{File: "f", Line: 1, Column: 2, Offset: 3}
        if p.File != "f" || p.Line != 1 || p.Column != 2 || p.Offset != 3 {
                t.Fatalf("Position fields wrong: %+v", p)
        }
        s := Span{Start: p, End: Position{File: "f", Line: 1, Column: 4, Offset: 5}}
        if s.Start != p || s.End.File != "f" {
                t.Fatalf("Span fields wrong: %+v", s)
        }
}
