// A call to a generic function is resolved when its type arguments can be
// inferred from the argument types the slice can see.
//
// The claim under test: `walk_fn` refused every generic function (`a generic
// function`) and `collect_fns` could not resolve a parameter written as `T`,
// so `fn id[T](x: T) -> T` was opaque and every call to it refused. The type
// parameters are now opaque named types bound in the body's scope, and a call
// infers each one from a parameter written as that bare parameter - the same
// exact-match inference stage-0's unifyTypes does for a TypeTypeParam - then
// substitutes them into the parameter and return types.
//
// What still refuses by name, and is pinned here: a turbofish call
// (`id[i32](1)`), and a call where a parameter cannot be inferred because it
// only appears nested (`Vec[T]`) or receives two different types.

package harness

import (
	"strings"
	"testing"
)

// TestSemaGenericCallAgrees pins the accepting half: inference from a bare
// parameter, two instances, and the substituted return type flowing into a
// binding.
func TestSemaGenericCallAgrees(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `fn id[T](x: T) -> T {
    return x
}

fn add[T](a: T, b: T) -> T {
    return a
}

fn main() {
    let a = id(42)
    let b = id("s")
    let c = add(10, 20)
    println(a)
    println(b)
    println(c)
}
`
	want, got := runSemaUseTreeFixture(t, root, driver, "generic_call", src)
	if len(want) != 0 {
		t.Fatalf("stage-0 reports %d diagnostic(s) for these generic calls, so this is not the accepting shape it is meant to be:\n  %s",
			len(want), strings.Join(want, "\n  "))
	}
	if len(got) != 0 {
		t.Fatalf("generic calls are inferred, but the analyzer reports %d diagnostic(s):\n  %s",
			len(got), strings.Join(got, "\n  "))
	}
}

// TestSemaGenericCallTurbofishAgrees pins the explicit type-argument form:
// the turbofish rule resolves it against the declaration, so both sides accept
// `id[i32](1)`. (The earlier slice refused it; the turbofish landing in this
// train supersedes that expectation.)
func TestSemaGenericCallTurbofishAgrees(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `fn id[T](x: T) -> T {
    return x
}

fn main() {
    let a = id[i32](1)
    println(a)
}
`
	want, got := runSemaScopeFixture(t, root, driver, "generic_call_turbofish.kova", src)
	if len(want) != 0 {
		t.Fatalf("stage-0 reports %d diagnostic(s) for the turbofish call, so it is not the accepting shape this test needs:\n  %s",
			len(want), strings.Join(want, "\n  "))
	}
	if len(got) != 0 {
		t.Fatalf("the analyzer reports %d diagnostic(s) where stage-0 accepts the turbofish call:\n  %s",
			len(got), strings.Join(got, "\n  "))
	}
}

// TestSemaGenericCallCannotInferRefuses pins the other limit: `Vec[T]` is not
// a bare parameter, so T is not inferred from it and the call refuses instead
// of guessing (stage-0's own unify does not descend into Vec either, but its
// ref/pointer cases would, which is why this is a refusal and not E-CALL-080).
func TestSemaGenericCallCannotInferRefuses(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `fn each[T](xs: Vec[T]) -> i32 {
    return 1
}

fn go(v: Vec[i32]) -> i32 {
    return each(v)
}

fn main() {
    println(1)
}
`
	path := writeSemaUseTreeFixture(t, "generic_call_nested.kova", src)
	drive := runSemaDriver(root, driver, path)
	if drive.err == nil {
		t.Fatalf("T is not inferable from Vec[T] by exact match, so the call must refuse, but the driver exited 0:\n%s", drive.stdout)
	}
	if strings.TrimSpace(drive.stdout) != "" {
		t.Fatalf("a refusal must print no block on stdout, got:\n%s", drive.stdout)
	}
	if !strings.Contains(drive.stderr, "a generic argument this slice cannot infer") {
		t.Fatalf("the refusal should name the inference arm, got stderr:\n%s", drive.stderr)
	}
}
