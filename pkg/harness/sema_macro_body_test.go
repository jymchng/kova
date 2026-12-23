// A macro function's signature sees the compiler's meta types.
//
// The claim under test: `collect_fns` resolved every parameter type with an
// empty scope, so `input: DeriveInput` in a `@derive_macro` function refused as
// `a type name that names no declaration in the file` - while stage-0 has
// `DeriveInput`, `TokenStream` and their parts in scope inside a macro function
// (pkg/meta/tokentree.go). The meta types are now in scope for a function
// carrying a macro marker, so the refusal moves to the attribute (which this
// slice still does not decide, see compiler/PARITY-SEMA.md).
//
// Note the two constructs: an `ast::Item::MacroDef`'s body is a token tree, not
// typed expressions, while the body stage-0 checks is the one of an attributed
// `@proc_macro`/`@derive_macro` function. This pins the latter.

package harness

import (
	"strings"
	"testing"
)

// TestSemaMacroFunctionSignatureResolves pins that a meta type is a known name
// inside a macro function: the refusal is the attribute, never the type.
func TestSemaMacroFunctionSignatureResolves(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `@derive_macro
fn derive_Greet(input: DeriveInput) -> TokenStream {
    return TokenStream::new()
}

fn main() {
    println(1)
}
`
	path := writeSemaUseTreeFixture(t, "macro_meta_types.kova", src)
	drive := runSemaDriver(root, driver, path)
	if drive.err == nil {
		t.Fatalf("the attribute rules are outside the slice, so the run must refuse, but the driver exited 0:\n%s", drive.stdout)
	}
	if strings.TrimSpace(drive.stdout) != "" {
		t.Fatalf("a refusal must print no block on stdout, got:\n%s", drive.stdout)
	}
	if strings.Contains(drive.stderr, "a type name that names nothing") {
		t.Fatalf("DeriveInput is in scope in a macro function and must not refuse as a type name; got stderr:\n%s", drive.stderr)
	}
	if !strings.Contains(drive.stderr, "an attributed function") {
		t.Fatalf("the refusal should be the attribute arm, got stderr:\n%s", drive.stderr)
	}
}
