// A struct literal written through a type alias.
//
// The card asked for the alias to be resolved to the struct it names, on the
// assumption that an alias "names a type the analyzer already resolves in type
// position". Measured against stage-0, that assumption holds for `use`-imported
// names only: a `type T = P` alias is *not* followed at a construction site.
// stage-0's lookupNamedType returns the alias's own NamedType, whose kind is
// not a struct, so it reports E-CALL-002 "<written name> is not a struct" at the
// literal and never reads the fields - `T { x: 1 }` is "T is not a struct" even
// though `P` is one. This test pins that measured rule byte for byte.
//
// The `use m::Thing; Thing { .. }` spelling the card describes is a different
// binding (the import resolves to the struct's own NamedType) and is reached
// only once sibling-module `use` paths resolve - card #189, which is not in
// this branch. No corpus fixture spells a literal through a `type` alias, so
// the corpus counts do not move either way.

package harness

import (
	"strings"
	"testing"
)

// TestSemaTypeAliasLiteralIsNotAStruct pins stage-0's E-CALL-002 for a literal
// through a `type` alias to a struct.
func TestSemaTypeAliasLiteralIsNotAStruct(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `struct P {
    x: i32,
    y: i32,
}

type T = P

fn main() {
    let p = T { x: 1, y: 2 };
    println(0);
}
`
	want, got := runSemaUseTreeFixture(t, root, driver, "alias_to_struct", src)
	if len(want) != 1 || !strings.Contains(want[0], "E-CALL-002") {
		t.Fatalf("stage-0 was expected to report exactly one E-CALL-002 for a literal through an alias, got:\n  %s",
			strings.Join(want, "\n  "))
	}
	if !strings.Contains(got[0], "T is not a struct") {
		t.Fatalf("the analyzer's line is not stage-0's message:\n  %s", got[0])
	}
}

// TestSemaTypeAliasLiteralToPrimitiveRefuses pins the guard: an alias for a
// primitive has a stage-0 answer this slice has not measured, so it refuses by
// name rather than emit a code that might be the wrong one.
func TestSemaTypeAliasLiteralToPrimitiveRefuses(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	path := writeSemaUseTreeFixture(t, "alias_to_primitive.kova", `type T = i32

fn main() {
    let p = T { z: 1 };
    println(0);
}
`)
	drive := runSemaDriver(root, driver, path)
	if drive.err == nil {
		t.Fatalf("a literal through an alias for i32 must refuse, but the driver exited 0:\n%s", drive.stdout)
	}
	if strings.TrimSpace(drive.stdout) != "" {
		t.Fatalf("a refusal must print no block on stdout, got:\n%s", drive.stdout)
	}
	if !strings.Contains(drive.stderr, "compiler/PARITY-SEMA.md") {
		t.Fatalf("a refusal must name compiler/PARITY-SEMA.md, got stderr:\n%s", drive.stderr)
	}
	if !strings.Contains(drive.stderr, "an alias that does not name a struct") {
		t.Fatalf("the refusal should name the arm, got stderr:\n%s", drive.stderr)
	}
}
