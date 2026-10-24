// Package diagnostics provides structured error, warning, and note reporting
// with source location context. All compiler stages report through a single
// DiagnosticBag, which is eventually rendered for the user.
package diagnostics

import (
	"fmt"
	"io"
	"strings"
)

// Severity classifies a diagnostic.
type Severity int

const (
	SeverityError Severity = iota
	SeverityWarning
	SeverityNote
)

func (s Severity) String() string {
	switch s {
	case SeverityError:
		return "error"
	case SeverityWarning:
		return "warning"
	case SeverityNote:
		return "note"
	default:
		return "unknown"
	}
}

// Position identifies a single point in a source file.
type Position struct {
	File   string
	Line   int // 1-indexed
	Column int // 1-indexed
	Offset int // 0-indexed byte offset
}

// Span identifies a contiguous region of source.
type Span struct {
	Start Position
	End   Position
}

// Diagnostic is a single compiler message.
type Diagnostic struct {
	Severity Severity
	Span     Span
	Message  string
	Notes    []string
}

// Bag collects diagnostics emitted during a compilation phase.
type Bag struct {
	diagnostics []Diagnostic
}

// NewBag returns an empty diagnostic bag.
func NewBag() *Bag { return &Bag{} }

// Add records a diagnostic.
func (b *Bag) Add(d Diagnostic) { b.diagnostics = append(b.diagnostics, d) }

// Error reports an error at the given span.
func (b *Bag) Error(span Span, format string, args ...any) {
	b.Add(Diagnostic{Severity: SeverityError, Span: span, Message: fmt.Sprintf(format, args...)})
}

// Warning reports a warning at the given span.
func (b *Bag) Warning(span Span, format string, args ...any) {
	b.Add(Diagnostic{Severity: SeverityWarning, Span: span, Message: fmt.Sprintf(format, args...)})
}

// Note adds a note to the most recent diagnostic.
func (b *Bag) Note(span Span, format string, args ...any) {
	b.Add(Diagnostic{Severity: SeverityNote, Span: span, Message: fmt.Sprintf(format, args...)})
}

// HasErrors returns true if any error was reported.
func (b *Bag) HasErrors() bool {
	for _, d := range b.diagnostics {
		if d.Severity == SeverityError {
			return true
		}
	}
	return false
}

// Errors returns only error-severity diagnostics.
func (b *Bag) Errors() []Diagnostic {
	var out []Diagnostic
	for _, d := range b.diagnostics {
		if d.Severity == SeverityError {
			out = append(out, d)
		}
	}
	return out
}

// HasWarnings returns true if any warning was reported.
func (b *Bag) HasWarnings() bool {
	for _, d := range b.diagnostics {
		if d.Severity == SeverityWarning {
			return true
		}
	}
	return false
}

// Warnings returns only warning-severity diagnostics.
func (b *Bag) Warnings() []Diagnostic {
	var out []Diagnostic
	for _, d := range b.diagnostics {
		if d.Severity == SeverityWarning {
			out = append(out, d)
		}
	}
	return out
}

// All returns every diagnostic in insertion order.
func (b *Bag) All() []Diagnostic { return b.diagnostics }

// Render writes human-readable diagnostics to w.
func (b *Bag) Render(w io.Writer, sourceFetcher func(string) (string, error)) {
	for _, d := range b.diagnostics {
		fmt.Fprintf(w, "%s:%d:%d: %s: %s\n",
			d.Span.Start.File, d.Span.Start.Line, d.Span.Start.Column,
			d.Severity, d.Message)
		if sourceFetcher != nil {
			if src, err := sourceFetcher(d.Span.Start.File); err == nil {
				lines := strings.Split(src, "\n")
				if d.Span.Start.Line >= 1 && d.Span.Start.Line <= len(lines) {
					line := lines[d.Span.Start.Line-1]
					fmt.Fprintf(w, "  | %s\n", line)
					pad := strings.Repeat(" ", d.Span.Start.Column-1)
					fmt.Fprintf(w, "  | %s^\n", pad)
				}
			}
		}
		for _, n := range d.Notes {
			fmt.Fprintf(w, "  note: %s\n", n)
		}
	}
}

// Extend appends all diagnostics from another bag.
func (b *Bag) Extend(other *Bag) {
	if other == nil {
		return
	}
	b.diagnostics = append(b.diagnostics, other.diagnostics...)
}

// DiscardAfter removes all diagnostics whose index in the underlying slice
// is >= n. This is used by the parser to undo speculative error messages
// produced during a lookahead that was subsequently abandoned (e.g. trying
// to parse `[i32]` as turbofish type args and then backtracking because
// the construct turned out to be array indexing instead).
func (b *Bag) DiscardAfter(n int) {
	if n < 0 {
		n = 0
	}
	if n >= len(b.diagnostics) {
		return
	}
	b.diagnostics = b.diagnostics[:n]
}
