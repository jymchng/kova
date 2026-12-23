// A `struct` declaration with attributes: `@annotation` is modelled, every
// other attribute refuses by name.
//
// The claim under test: `decl_add_struct` in compiler/sema.kova accepts a
// struct marked `@annotation` - the attribute marks the type as an annotation
// schema, generates nothing and reports nothing at the declaration, so
// accepting it ignores nothing - while a `@derive` (which generates impls) and
// a decorator (which wraps the declaration) refuse, naming the arm and printing
// no block.
//
// The annotation's *use* (`@Deprecated(since: 2025)` on a function) is checked
// by stage-0 against the schema and is not modelled here; those fixtures now
// stop at the attributed-item arm instead of at the declaration. The reason
// `same` cannot rise from this change alone is that every fixture in the arm
// reaches one of those later productions.

package harness

import (
	"strings"
	"testing"
)

// TestSemaAnnotationStructAccepted pins the modelled half: an `@annotation`
// struct declaration, with the rest of the program analyzable, is stage-0's
// empty body on both sides.
func TestSemaAnnotationStructAccepted(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `@annotation
struct Deprecated {
    since: i32,
    reason: &str,
}

fn main() {
    println(0);
}
`
	want, got := runSemaUseTreeFixture(t, root, driver, "annotation_struct", src)
	if len(want) != 0 {
		t.Fatalf("stage-0 reports %d diagnostic(s) for an annotation declaration, so this is not the accepting shape it is meant to be:\n  %s",
			len(want), strings.Join(want, "\n  "))
	}
	if len(got) != 0 {
		t.Fatalf("an annotation struct is modelled, but the analyzer reports %d diagnostic(s):\n  %s",
			len(got), strings.Join(got, "\n  "))
	}
}

// TestSemaStructAttributeRefuses pins the guard: an attribute this slice does
// not model refuses by name rather than being silently ignored.
func TestSemaStructAttributeRefuses(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	cases := []struct {
		name string
		src  string
		arm  string
	}{
		{
			// `@derive` is modelled by the derive landing (pkg/harness/
			// sema_derive_test.go pins it), so the unmodelled attribute this
			// case guards is any other one.
			name: "unknown_attribute",
			src: `@unknown_attr
struct Point {
    x: i32,
}

fn main() {
    println(0);
}
`,
			arm: "a struct attribute other than `@annotation`",
		},
		{
			name: "decorated_struct",
			src: `fn logged(f: fn(i32) -> i32) -> fn(i32) -> i32 {
    return f
}

@logged
struct S {
    v: i32,
}

fn main() {
    println(0);
}
`,
			arm: "a struct attribute other than `@annotation`",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := writeSemaUseTreeFixture(t, tc.name+".kova", tc.src)
			drive := runSemaDriver(root, driver, path)
			if drive.err == nil {
				t.Fatalf("%s must refuse, but the driver exited 0:\n%s", tc.arm, drive.stdout)
			}
			if strings.TrimSpace(drive.stdout) != "" {
				t.Fatalf("a refusal must print no block on stdout, got:\n%s", drive.stdout)
			}
			if !strings.Contains(drive.stderr, "compiler/PARITY-SEMA.md") {
				t.Fatalf("a refusal must name compiler/PARITY-SEMA.md, got stderr:\n%s", drive.stderr)
			}
			if !strings.Contains(drive.stderr, tc.arm) {
				t.Fatalf("the refusal should name the arm %q, got stderr:\n%s", tc.arm, drive.stderr)
			}
		})
	}
}
