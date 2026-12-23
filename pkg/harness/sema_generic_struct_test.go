// A generic `struct` declaration is modelled: its type parameters are in scope
// for its fields.
//
// The claim under test: `decl_add_struct` in compiler/sema.kova refused every
// struct with generics (`a generic `struct` declaration`, 21 corpus fixtures),
// so `struct Pair[T, U] { first: T, second: U }` was never analyzed. It now
// records the parameters and resolves each field against them, while the
// shapes that carry their own rules - bounds, defaults, comptime and variadic
// parameters - keep refusing by name.
//
// The two programs below are the two outcomes:
//
//   - a plain generic declaration: both sides accept it;
//   - a bounded parameter: the analyzer refuses (stage-0 accepts this one, and
//     a refusal is the honest answer when the bound's trait rules are not
//     modelled).

package harness

import (
	"strings"
	"testing"
)

// TestSemaGenericStructDeclarationAgrees pins the accepting half.
func TestSemaGenericStructDeclarationAgrees(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `struct Pair[T, U] {
    first: T,
    second: U,
}

struct Nested[T] {
    items: Vec[T],
}

fn main() {
    println(1);
}
`
	want, got := runSemaUseTreeFixture(t, root, driver, "generic_struct", src)
	if len(want) != 0 {
		t.Fatalf("stage-0 reports %d diagnostic(s) for a generic struct declaration, so this is not the accepting shape it is meant to be:\n  %s",
			len(want), strings.Join(want, "\n  "))
	}
	if len(got) != 0 {
		t.Fatalf("a generic struct declaration is modelled, but the analyzer reports %d diagnostic(s):\n  %s",
			len(got), strings.Join(got, "\n  "))
	}
}

// TestSemaGenericStructBoundedParamRefused pins the limit: a bound carries
// trait-resolution rules the slice does not model, so it refuses by name.
func TestSemaGenericStructBoundedParamRefused(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `struct Bounded[T: Clone] {
    x: T,
}

fn main() {
    println(1);
}
`
	path := writeSemaUseTreeFixture(t, "generic_struct_bounded.kova", src)
	drive := runSemaDriver(root, driver, path)
	if drive.err == nil {
		t.Fatalf("a bound's trait rules are not modelled, so it must refuse, but the driver exited 0:\n%s", drive.stdout)
	}
	if strings.TrimSpace(drive.stdout) != "" {
		t.Fatalf("a refusal must print no block on stdout, got:\n%s", drive.stdout)
	}
	if !strings.Contains(drive.stderr, "a generic parameter with a bound") {
		t.Fatalf("the refusal should name the arm, got stderr:\n%s", drive.stderr)
	}
}
