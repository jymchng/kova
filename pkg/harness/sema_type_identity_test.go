// A type is compared by the declaration it names, not by its spelling.
//
// The claim under test: a struct literal's field type comes from the module
// that declares the struct (`Vec[Item]`, resolved inside the module) while the
// value comes from the file that writes the literal (`Vec<ast::Item>`), and the
// two used to be compared as strings - so the same type under two spellings
// refused as "a struct field value this slice cannot type". `ty_same` now
// compares the structure (head, arguments recursively, then the declaration a
// leaf names through each side's own Decls).
//
// Both directions are pinned: the same declaration under two spellings is
// accepted, while two different declarations that share a short name in
// different modules - and a genuinely different type - still refuse.

package harness

import (
	"strings"
	"testing"
)

const typeIdentityModule = `pub struct Holder {
    pub items: Vec[Item],
}

pub struct Item {
    pub v: i32,
}
`

// TestSemaTypeIdentityAcceptsQualifiedSpelling pins the accepting direction.
func TestSemaTypeIdentityAcceptsQualifiedSpelling(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	path := writeSemaModuleTree(t, map[string]string{
		"main.kova": `mod ast;

fn main() {
    let h = ast::Holder { items: Vec::new[ast::Item]() };
    println(0);
}
`,
		"ast.kova": typeIdentityModule,
	})
	drive := runSemaDriver(root, driver, path)
	if drive.err != nil {
		t.Fatalf("`Vec[Item]` and `Vec<ast::Item>` are the same type, but the analyzer refused: %v\nstderr:\n%s",
			drive.err, drive.stderr)
	}
	if strings.TrimSpace(drive.stdout) != "" && !strings.Contains(drive.stdout, "@DIAG\n@@END") {
		t.Fatalf("expected an empty @DIAG body, got:\n%s", drive.stdout)
	}
}

// TestSemaTypeIdentityRejectsSameShortName pins the other direction: `a::T`
// and `b::T` share a short name and are different declarations.
func TestSemaTypeIdentityRejectsSameShortName(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	path := writeSemaModuleTree(t, map[string]string{
		"main.kova": `mod a;
mod b;

fn main() {
    let p = a::P { t: b::T { x: 1 } };
    println(0);
}
`,
		"a.kova": `pub struct T {
    pub x: i32,
}

pub struct P {
    pub t: T,
}
`,
		"b.kova": `pub struct T {
    pub x: i32,
}
`,
	})
	drive := runSemaDriver(root, driver, path)
	if drive.err == nil {
		t.Fatalf("`b::T` is not `a::T`, but the analyzer accepted it:\n%s",
			drive.stdout)
	}
	if strings.TrimSpace(drive.stdout) != "" {
		t.Fatalf("a refusal must print no block on stdout, got:\n%s", drive.stdout)
	}
	if !strings.Contains(drive.stderr, "a struct field value this slice cannot type") {
		t.Fatalf("the refusal should name the arm, got stderr:\n%s", drive.stderr)
	}
}

// TestSemaTypeIdentityRejectsADifferentType pins the plain case: `Vec<i32>`
// is not `Vec[Item]`.
func TestSemaTypeIdentityRejectsADifferentType(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	path := writeSemaModuleTree(t, map[string]string{
		"main.kova": `mod ast;

fn main() {
    let h = ast::Holder { items: Vec::new[i32]() };
    println(0);
}
`,
		"ast.kova": typeIdentityModule,
	})
	drive := runSemaDriver(root, driver, path)
	if drive.err == nil {
		t.Fatalf("`Vec<i32>` is not `Vec[Item]`, but the analyzer accepted it:\n%s",
			drive.stdout)
	}
	if !strings.Contains(drive.stderr, "a struct field value this slice cannot type") {
		t.Fatalf("the refusal should name the arm, got stderr:\n%s", drive.stderr)
	}
}
