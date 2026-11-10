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
//
// Code carries the diagnostic's identity (see Code); Message is the prose that
// explains it. Every error and warning names a registered code, so a test can
// assert the code and a user can cite it. Notes carry no code: a note is an
// annotation on the diagnostic above it, not a condition of its own.
type Diagnostic struct {
	Severity Severity
	Code     Code
	Span     Span
	Message  string
	Notes    []string
	// Related, when non-nil, is a second source location the diagnostic points
	// at, and RelatedNote says what the reader will find there. A diagnostic that
	// names a conflict needs two: the use that broke the rule, and the
	// declaration that established it. One span alone leaves the reader to find the other
	// themselves, which is exactly the burden the diagnostic exists to remove.
	Related     *Span
	RelatedNote string
}

// Bag collects diagnostics emitted during a compilation phase.
type Bag struct {
	diagnostics []Diagnostic
}

// NewBag returns an empty diagnostic bag.
func NewBag() *Bag { return &Bag{} }

// Add records a diagnostic.
func (b *Bag) Add(d Diagnostic) { b.diagnostics = append(b.diagnostics, d) }

// Error reports an error at the given span under the given code.
//
// The code is a required argument rather than an optional field so that a
// code-less diagnostic is a compile error instead of a review comment. A code
// that is not in the registry is itself a compiler bug, and is reported as
// E-DIAG-UNREG rather than silently printed: an unregistered code would leave
// the output claiming an identity that no test or document can look up.
func (b *Bag) Error(code Code, span Span, format string, args ...any) {
	b.add(SeverityError, code, span, fmt.Sprintf(format, args...))
}

// Warning reports a warning at the given span under the given code.
func (b *Bag) Warning(code Code, span Span, format string, args ...any) {
	b.add(SeverityWarning, code, span, fmt.Sprintf(format, args...))
}

// ErrorRelated reports an error at span that also points at a second source
// location. relatedNote is rendered next to the second location, so it should
// say what happened there ("`p` was moved here"), not repeat the message.
func (b *Bag) ErrorRelated(code Code, span Span, related Span, relatedNote string, format string, args ...any) {
	b.addAt(SeverityError, code, span, fmt.Sprintf(format, args...), &related, relatedNote)
}

// add records one diagnostic, checking the code against the registry first.
func (b *Bag) add(sev Severity, code Code, span Span, msg string) {
	b.addAt(sev, code, span, msg, nil, "")
}

// addAt is add with an optional second span.
func (b *Bag) addAt(sev Severity, code Code, span Span, msg string, related *Span, relatedNote string) {
	if _, ok := Lookup(code); !ok {
		b.Add(Diagnostic{
			Severity: SeverityError,
			Code:     EDiagUnreg,
			Span:     span,
			Message:  fmt.Sprintf("diagnostic %q was constructed with code %s, which is not in the registry", msg, string(code)),
		})
		return
	}
	b.Add(Diagnostic{Severity: sev, Code: code, Span: span, Message: msg, Related: related, RelatedNote: relatedNote})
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
		// The severity word carries the code: `error[E-CALL-001]: ...`. The
		// code goes *before* the message so the identity is what a reader (and
		// a grep) sees first, and so `grep -o 'error\[[^]]*\]'` extracts every
		// distinct condition from a build log without parsing prose.
		fmt.Fprintf(w, "%s:%d:%d: %s: %s\n",
			d.Span.Start.File, d.Span.Start.Line, d.Span.Start.Column,
			severityLabel(d), d.Message)
		if sourceFetcher != nil {
			renderSnippet(w, d.Span, sourceFetcher)
		}
		for _, n := range d.Notes {
			fmt.Fprintf(w, "  note: %s\n", n)
		}
		if d.Related != nil {
			note := d.RelatedNote
			if note == "" {
				note = "related location"
			}
			fmt.Fprintf(w, "  note: %s\n", note)
			if sourceFetcher != nil {
				renderSnippet(w, *d.Related, sourceFetcher)
			}
		}
	}
}

// renderSnippet prints the source line a span starts on, with a caret under the
// span's first column. A source file that cannot be fetched, or a line that
// does not exist, is skipped rather than reported: the location on the header
// line already identifies the span, and a diagnostic must never fail because
// the source it describes moved.
func renderSnippet(w io.Writer, span Span, sourceFetcher func(string) (string, error)) {
	src, err := sourceFetcher(span.Start.File)
	if err != nil {
		return
	}
	lines := strings.Split(src, "\n")
	if span.Start.Line < 1 || span.Start.Line > len(lines) {
		return
	}
	fmt.Fprintf(w, "  | %s\n", lines[span.Start.Line-1])
	fmt.Fprintf(w, "  | %s^\n", strings.Repeat(" ", span.Start.Column-1))
}

// severityLabel renders the severity word with the code attached, e.g.
// "error[E-CALL-001]". A note has no code, so it keeps the bare word.
func severityLabel(d Diagnostic) string {
	if d.Code == "" || d.Severity == SeverityNote {
		return d.Severity.String()
	}
	return fmt.Sprintf("%s[%s]", d.Severity, string(d.Code))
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
