// An associated call on a meta type refuses by its own name.
//
// The claim under test: `TokenStream::new()` has a head that is neither a
// module nor a type declared by the file, so it used to refuse as the generic
// `a call through a qualified name or a type-argument list`. The head is one of
// the compiler's meta types (pkg/meta/tokentree.go), whose associated functions
// are the macro builder API - rules this slice does not model - so the call now
// refuses as `an associated call on a meta type` instead.
//
// The program is not a valid Kova program for stage-0 (`TokenStream` is only in
// scope inside a macro function), so this pins the analyzer's refusal, not an
// agreement.

package harness

import (
	"strings"
	"testing"
)

func TestSemaAssocCallOnMetaTypeRefuses(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `fn build() -> i32 {
    let ts = TokenStream::new()
    return 1
}

fn main() {
    println(1)
}
`
	path := writeSemaUseTreeFixture(t, "assoc_meta_type.kova", src)
	drive := runSemaDriver(root, driver, path)
	if drive.err == nil {
		t.Fatalf("the meta builder API is outside the slice, so the call must refuse, but the driver exited 0:\n%s", drive.stdout)
	}
	if strings.TrimSpace(drive.stdout) != "" {
		t.Fatalf("a refusal must print no block on stdout, got:\n%s", drive.stdout)
	}
	if !strings.Contains(drive.stderr, "an associated call on a meta type") {
		t.Fatalf("the refusal should name the meta-type arm, got stderr:\n%s", drive.stderr)
	}
}
