// A trait `impl` block is modelled as far as the slice can decide it.
//
// compiler/sema.kova refused every `impl Trait for T` with "an `impl` block for
// a trait" - 24 fixtures at this tree. stage-0 resolves the trait by its last
// path segment, resolves the owner type, and then validates the block against
// the trait: every declared method implemented (E-TRAIT-METHOD), every
// implemented method keeping the declared signature (E-TRAIT-IMPL), and no
// second impl of one trait for one type (E-NAME-002).
//
// The slice now resolves a trait the file declares, walks the methods with
// `self` bound to the owner, and refuses - rather than printing - the shapes it
// cannot answer exactly: a missing method, a signature that differs, a
// duplicate impl, or a trait that is not declared in the file (which is also an
// imported or standard-library trait, so the refusal names that rather than
// guessing). The accepting case below must be byte-identical to stage-0; each
// refusing case must be a refusal naming PARITY-SEMA.md, and its stage-0 block
// must carry the diagnostic that proves the refusal is honest.
package harness

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/semadump"
)

const traitImplProgram = `trait Shape {
    fn area(self) -> i32;
    fn label(&self) -> &str;
}

struct Circle { r: i32 }

impl Shape for Circle {
    fn area(self) -> i32 { return 7 }
    fn label(&self) -> &str { return "circle" }
}

fn main() {
    println(1)
}
`

// TestSemaTraitImplAgrees holds a well-formed trait impl to stage-0: both sides
// accept the program, so a diagnostic on either is the failure.
func TestSemaTraitImplAgrees(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)
	want, got := runSemaScopeFixture(t, root, driver, "trait_impl.kova", traitImplProgram)
	if len(want) != 0 {
		t.Fatalf("stage-0 reports %d diagnostic(s) for the trait impl program, so it is not the accepting shape this test needs:\n  %s",
			len(want), strings.Join(want, "\n  "))
	}
	if len(got) != 0 {
		t.Fatalf("the analyzer reports %d diagnostic(s) where stage-0 accepts the trait impl program:\n  %s",
			len(got), strings.Join(got, "\n  "))
	}
}

// TestSemaTraitImplRefusals pins the boundary: each program is one stage-0
// rejects, so the analyzer must refuse it by name instead of printing an empty
// @DIAG body.
func TestSemaTraitImplRefusals(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)
	dir := semaScopeTempDir(t)

	cases := []struct {
		name     string
		src      string
		wantCode string
		wantSays string
	}{
		{
			name: "missing_method",
			src: `trait Shape {
    fn area(self) -> i32;
    fn name(self) -> i32;
}

struct Circle { r: i32 }

impl Shape for Circle {
    fn area(self) -> i32 { return 1 }
}
`,
			wantCode: "E-TRAIT-METHOD",
			wantSays: "does not implement every method",
		},
		{
			name: "bad_signature",
			src: `trait Shape {
    fn area(self) -> i32;
}

struct Circle { r: i32 }

impl Shape for Circle {
    fn area(self) -> String { return "wrong" }
}
`,
			wantCode: "E-TRAIT-IMPL",
			wantSays: "return type differs",
		},
		{
			name: "duplicate_impl",
			src: `trait Drawable {
    fn draw(self) -> i32;
}

struct Circle { r: i32 }

impl Drawable for Circle {
    fn draw(self) -> i32 { return 1 }
}

impl Drawable for Circle {
    fn draw(self) -> i32 { return 2 }
}
`,
			wantCode: "E-NAME-002",
			wantSays: "duplicate `impl`",
		},
		{
			name: "trait_not_declared_here",
			src: `struct S { x: i32 }

impl Missing for S {
    fn m(self) { }
}
`,
			wantCode: "E-NAME-006",
			wantSays: "trait this file does not declare",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(dir, tc.name+".kova")
			if err := os.WriteFile(path, []byte(tc.src), 0o644); err != nil {
				t.Fatalf("write the fixture: %v", err)
			}
			reference, err := semadump.Block(path)
			if err != nil {
				t.Fatalf("stage-0 cannot analyze the fixture: %v", err)
			}
			wantBody, ok := semaDiagBody(reference, path)
			if !ok {
				t.Fatalf("stage-0's block is not @@FILE/@DIAG/@@END around a body:\n%s", reference)
			}
			if !strings.Contains(strings.Join(wantBody, "\n"), tc.wantCode) {
				t.Fatalf("stage-0 should reject this program with %s, its block says:\n%s", tc.wantCode, reference)
			}
			drive := runSemaDriver(root, driver, path)
			if drive.err == nil {
				t.Fatalf("the analyzer accepted an impl stage-0 rejects (%s); a refusal is the only honest answer. stdout:\n%s",
					tc.wantCode, drive.stdout)
			}
			if !strings.Contains(drive.stderr, tc.wantSays) {
				t.Fatalf("the refusal should name %q, said:\n%s", tc.wantSays, drive.stderr)
			}
			if !strings.Contains(drive.stderr, "PARITY-SEMA.md") {
				t.Fatalf("the refusal should name compiler/PARITY-SEMA.md, said:\n%s", drive.stderr)
			}
		})
	}
}
