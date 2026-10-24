package e2e

import (
	"testing"
	"time"
)

// TestKeywordItemNameIsRejectedNotHung runs the whole front end (lex -> parse
// -> sema) over a file whose item name is a reserved keyword.
//
// The end-to-end shape matters for two reasons. First, this is the level the
// bug was reported at: `kova check` on `fn use() -> i32 { .. }` never returned.
// Second, the fix has to hold for the stages *after* the parser as well -- a
// rejected declaration returns a nil *ast.FnDecl, and if that typed-nil pointer
// reaches the AST the type checker dereferences it and the compiler crashes
// instead of reporting the syntax error. Compiling in a goroutine with a
// deadline turns either failure mode (hang, or a panic that would otherwise
// abort the test binary) into a readable failure.
func TestKeywordItemNameIsRejectedNotHung(t *testing.T) {
	const src = "fn use() -> i32 { return 1; }\n\nfn main() -> i32 { return 0; }\n"

	done := make(chan Result, 1)
	go func() { done <- Compile(src, true) }()

	select {
	case r := <-done:
		if !r.Bag.HasErrors() {
			t.Fatalf("expected the keyword item name to be rejected, got no errors")
		}
		if !HasErrorContaining(r.Bag, "keyword `use`") {
			t.Fatalf("expected a diagnostic naming the keyword, got: %v", r.Bag.All())
		}
		if r.HasIR {
			t.Fatalf("LLVM IR must not be emitted for a rejected program")
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("compiling `fn use() -> i32 { .. }` did not terminate within 10s (hang)")
	}
}

// TestRejectedKeywordItemKeepsRestOfProgramParsable is the companion check for
// the recovery path: the rejected item must be dropped from the AST while the
// declarations around it still reach the later stages, so the only diagnostic
// is the syntax error itself rather than a nil-dereference or a cascade of
// follow-on errors.
func TestRejectedKeywordItemKeepsRestOfProgramParsable(t *testing.T) {
	const src = "struct S { v: i32 }\n\nfn use() -> i32 { return 1; }\n\nfn main() -> i32 { return 0; }\n"

	done := make(chan Result, 1)
	go func() { done <- Compile(src, false) }()

	select {
	case r := <-done:
		if !r.Bag.HasErrors() {
			t.Fatalf("expected the keyword item name to be rejected, got no errors")
		}
		if n := len(r.Bag.Errors()); n > 2 {
			t.Fatalf("expected a single syntax error (plus its note at most), got %d: %v", n, r.Bag.All())
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("compiling a file with a rejected item did not terminate within 10s (hang)")
	}
}
