// A type name is resolved against the standard library and the module tree,
// and a name that declares nothing refuses.
//
// The claim under test: `resolve_type` refused every bare type name the file
// itself did not declare (`a type name that names no declaration in the file`,
// 12 fixtures on this tree). The standard library's own type surface is now a
// generated table (`std_type_exists`, with `std_trait_exists` kept apart
// because a trait is not a type), and a name a local `use` brings in from a
// module of the file resolves through the module tree.
//
// The probes below pin both directions: `Primitive` (a std type behind
// `use std::primitives`) agrees with stage-0, `Shape` (imported from a local
// module) resolves far enough that the refusal moves to the `use` itself, and
// an unknown name refuses by name.

package harness

import (
	"strings"
	"testing"
)

// TestSemaStdTypeNameAgrees pins the std surface: the enum's name resolves and
// both analyzers accept the program.
func TestSemaStdTypeNameAgrees(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `use std::primitives

fn tag(p: Primitive) -> i32 {
    return 1
}

fn main() {
    println(1)
}
`
	want, got := runSemaUseTreeFixture(t, root, driver, "type_std_name", src)
	if len(want) != 0 || len(got) != 0 {
		t.Fatalf("stage-0 and the analyzer should both accept a std type name, got %d and %d diagnostic(s):\n  %s",
			len(want), len(got), strings.Join(append(want, got...), "\n  "))
	}
}

// TestSemaUnknownTypeNameRefuses pins the other direction: a name no table
// declares is a refusal that names the arm.
func TestSemaUnknownTypeNameRefuses(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `fn f(x: Nope) -> i32 {
    return 1
}

fn main() {
    println(1)
}
`
	path := writeSemaUseTreeFixture(t, "type_unknown.kova", src)
	drive := runSemaDriver(root, driver, path)
	if drive.err == nil {
		t.Fatalf("`Nope` declares nothing, so it must refuse, but the driver exited 0:\n%s", drive.stdout)
	}
	if strings.TrimSpace(drive.stdout) != "" {
		t.Fatalf("a refusal must print no block on stdout, got:\n%s", drive.stdout)
	}
	if !strings.Contains(drive.stderr, "a type name that names nothing") {
		t.Fatalf("the refusal should name the arm, got stderr:\n%s", drive.stderr)
	}
}

// TestSemaStdTraitIsNotAType pins the table split: `From` is a std trait, and a
// bare trait is not a type.
func TestSemaStdTraitIsNotAType(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `fn conv(x: From) -> i32 {
    return 1
}

fn main() {
    println(1)
}
`
	path := writeSemaUseTreeFixture(t, "type_std_trait.kova", src)
	drive := runSemaDriver(root, driver, path)
	if drive.err == nil {
		t.Fatalf("a bare trait name is not a type, but the driver exited 0:\n%s", drive.stdout)
	}
	if !strings.Contains(drive.stderr, "a trait name as a type") {
		t.Fatalf("the refusal should name the trait arm, got stderr:\n%s", drive.stderr)
	}
}

// TestSemaImportedTypeNameResolvesFromTheModule pins the module-tree half: the
// type imported from the sibling module is resolved, so the run stops at the
// `use` (which this slice refuses) rather than at the type name.
func TestSemaImportedTypeNameResolvesFromTheModule(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	path := writeSemaModuleTree(t, map[string]string{
		"main.kova": `mod shapes;

use shapes::Shape;

fn area(s: Shape) -> i32 {
    return 1
}

fn main() {
    println(1)
}
`,
		"shapes.kova": `pub enum Shape {
    Circle(i32),
    Point,
}
`,
	})
	drive := runSemaDriver(root, driver, path)
	if drive.err == nil {
		t.Fatalf("a non-std `use` is outside the slice, but the driver exited 0:\n%s", drive.stdout)
	}
	if !strings.Contains(drive.stderr, "a `use` path that is not rooted at `std`") {
		t.Fatalf("the imported type should resolve, leaving the `use` as the refusal; got stderr:\n%s", drive.stderr)
	}
	if strings.Contains(drive.stderr, "a type name that names nothing") {
		t.Fatalf("`Shape` is declared by the imported module and must not refuse as a type name; got stderr:\n%s", drive.stderr)
	}
}
