package sema

// Regression tests for the *location* of the "unknown type" diagnostic.
//
// E-TYPE-039 used to be reported with `diagnostics.Span{}` - an empty span - so
// an unknown type name in a type-argument list was printed at `:0:0`:
//
//	:0:0: error[E-TYPE-039]: unknown type Bogus (env depth=0)
//
// which points at nothing a reader can look at. The type's own span is now
// threaded into resolveNamed, so the diagnostic underlines the name. These
// tests pin the span rather than only the message, because the message was
// already correct before.

import (
	"testing"

	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// firstErrorWithCode returns the first error carrying code, or nil.
func firstErrorWithCode(bag *diagnostics.Bag, code diagnostics.Code) *diagnostics.Diagnostic {
	errs := bag.Errors()
	for i := range errs {
		if errs[i].Code == code {
			return &errs[i]
		}
	}
	return nil
}

// TestUnknownTypeDiagnosticCarriesASpan covers the three spellings that reach
// resolveNamed: a bare annotation, a type argument list, and a qualified path.
func TestUnknownTypeDiagnosticCarriesASpan(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{"annotation", `fn main() { let x: Bogus = 1; }`},
		{"type argument", `fn main() { let x: Result<i32, String> = Ok::<i32, Bogus>(1); }`},
		{"bracket type argument", `fn main() { let x: Option<Bogus> = None; }`},
		{"return type", `fn f() -> Bogus { return 1; }`},
		{"parameter type", `fn f(a: Bogus) { } fn main() { }`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bag := checkCtorSrc(t, tc.src)
			d := firstErrorWithCode(bag, diagnostics.EType039)
			if d == nil {
				t.Fatalf("no E-TYPE-039 diagnostic; got %v", bag.Errors())
			}
			if d.Span.Start.Line == 0 {
				t.Fatalf("E-TYPE-039 has no source location (%q at :0:0); the diagnostic must point at the unknown type name", d.Message)
			}
			if d.Span.Start.Offset >= d.Span.End.Offset {
				t.Fatalf("E-TYPE-039 has an empty span %v; it must underline the name", d.Span)
			}
		})
	}
}

// TestUnknownTypeDiagnosticSpanPointsAtTheName checks the span really covers the
// name the message quotes, not merely "somewhere" on the line: the source text
// under the span must be the unknown name.
func TestUnknownTypeDiagnosticSpanPointsAtTheName(t *testing.T) {
	const src = `fn main() { let x: Result<i32, String> = Ok::<i32, Missing>(1); }`
	bag := checkCtorSrc(t, src)
	d := firstErrorWithCode(bag, diagnostics.EType039)
	if d == nil {
		t.Fatalf("no E-TYPE-039 diagnostic; got %v", bag.Errors())
	}
	got := src[d.Span.Start.Offset:d.Span.End.Offset]
	if got != "Missing" {
		t.Fatalf("E-TYPE-039 underlines %q, want %q (span %v)", got, "Missing", d.Span)
	}
}
