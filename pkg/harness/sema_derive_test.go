// `@derive(..)` on a struct: modelled for the derives whose generated impls
// this slice can prove silent, refused by name for everything else.
//
// The claim under test: `decl_add_struct` in compiler/sema.kova accepts
// `@derive(Debug, Clone, PartialEq)` when the struct's field types make the
// generated impls diagnostic-free - the Debug method interpolates every field,
// the PartialEq method compares every field - and refuses any other derive,
// naming the arm and printing no block. pkg/meta expands a derive into real
// impl code that stage-0's sema checks, so accepting one without that argument
// would be silently ignoring a piece of the program.
//
// The accepted program below is compared byte for byte against stage-0, so if
// the expansion ever reports something the analyzer would have to as well.

package harness

import (
	"strings"
	"testing"
)

// TestSemaBuiltinDeriveAccepted pins the modelled half: a struct deriving the
// three builtin traits over scalar fields is stage-0's empty body on both sides.
func TestSemaBuiltinDeriveAccepted(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `@derive(Debug, Clone, PartialEq)
struct Point {
    x: i32,
    ok: bool,
}

fn main() {
    println(0);
}
`
	want, got := runSemaUseTreeFixture(t, root, driver, "derive_builtin", src)
	if len(want) != 0 {
		t.Fatalf("stage-0 reports %d diagnostic(s) for a builtin derive, so this is not the accepting shape it is meant to be:\n  %s",
			len(want), strings.Join(want, "\n  "))
	}
	if len(got) != 0 {
		t.Fatalf("the builtin derives are modelled, but the analyzer reports %d diagnostic(s):\n  %s",
			len(got), strings.Join(got, "\n  "))
	}
}

// TestSemaDeriveRefuses pins the guard: an undecidable derive refuses by name.
func TestSemaDeriveRefuses(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	cases := []struct {
		name string
		src  string
		arm  string
	}{
		{
			name: "derive_unknown",
			src: `@derive(NonExistent)
struct Foo {
    x: i32,
}

fn main() {
    println(0);
}
`,
			arm: "a `@derive` of a trait this slice does not model",
		},
		{
			name: "derive_debug_struct_field",
			src: `struct Inner {
    v: i32,
}

@derive(Debug)
struct Outer {
    inner: Inner,
}

fn main() {
    println(0);
}
`,
			arm: "a `@derive(Debug)` whose field has no text form",
		},
		{
			name: "derive_partial_eq_float",
			src: `@derive(PartialEq)
struct F {
    x: f64,
}

fn main() {
    println(0);
}
`,
			arm: "a `@derive(PartialEq)` whose field is not comparable",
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
			arm: "an attributed `struct` declaration",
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
