// A generic function declaration is a template, not a body to check.
//
// compiler/sema.kova refused every declaration with generic parameters ("a
// generic function") - nine fixtures at this tree, six of them accepted by
// stage-0. stage-0 registers the declaration and delays the body: checkFunction
// returns for IsGeneric, and each instantiation is checked at its call site.
//
// The slice now resolves type parameters through the declaration's own signature
// (collect_fns passes the type-parameter names to resolve_type, so `x: T` is a
// known type instead of an unknown name), accepts a declaration whose generic
// parameters are plain type parameters, and does NOT walk its body - walking it
// would let a rule print a diagnostic stage-0 never prints at the declaration.
// The accepting program below pins exactly that with a body stage-0 is silent
// about and which the analyzer must also be silent about (an undefined name).
//
// The rest refuses by name: a bound, a default, a const/comptime value parameter
// (`comptime N: i32`, whose declaration rules - E-CONST-TYPE, E-CONST-EVAL - the
// slice does not model), an infer-only or variadic parameter, a where clause, and
// a call to a generic function (monomorphized at the call site, which this slice
// cannot do). The last refusal is checked against a program stage-0 rejects with
// E-CONST-EVAL, so it is a refusal where agreement is impossible rather than a
// gap.
package harness

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/semadump"
)

const genericFnProgram = `fn id[T](x: T) -> T {
    return x
}

fn ignore[T](x: T) -> i32 {
    return undefined_name
}

fn main() {
    println(1)
}
`

// TestSemaGenericFnAgrees: the declaration is accepted and the body is not
// walked, exactly as stage-0 skips it. A diagnostic on either side is the
// failure - on the analyzer's it would mean the body was checked.
func TestSemaGenericFnAgrees(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)
	want, got := runSemaScopeFixture(t, root, driver, "generic_fn.kova", genericFnProgram)
	if len(want) != 0 {
		t.Fatalf("stage-0 reports %d diagnostic(s) for the generic function program, so it is not the accepting shape this test needs:\n  %s",
			len(want), strings.Join(want, "\n  "))
	}
	if len(got) != 0 {
		t.Fatalf("the analyzer reports %d diagnostic(s) where stage-0 accepts the generic declaration:\n  %s",
			len(got), strings.Join(got, "\n  "))
	}
}

// TestSemaGenericFnRefusals pins the shapes the slice names instead of deciding.
func TestSemaGenericFnRefusals(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)
	dir := semaScopeTempDir(t)

	cases := []struct {
		name     string
		src      string
		wantSays string
		// stage0Code, when set, must appear in stage-0's block: the refusal
		// stands where stage-0 reports something, not where it agrees.
		stage0Code string
	}{
		{
			// A const generic parameter of integer type is modelled by the
			// const-generic landing (pkg/harness/sema_const_generic_test.go
			// pins its acceptance), so the shape that stays undecided here is
			// the non-integer value type.
			name: "const_generic_parameter",
			src: `fn f[comptime N: bool]() -> i32 {
    return 1
}
`,
			wantSays: "a const generic parameter that is not an integer",
		},
		{
			name: "generic_parameter_default",
			src: `fn scale[comptime factor: i32 = 3](value: i32) -> i32 {
    return value * factor
}
`,
			wantSays: "a generic parameter with a default",
		},
		{
			name: "generic_parameter_bound",
			src: `trait Read {}

fn read[T: Read](x: T) -> i32 {
    return 1
}
`,
			wantSays: "a generic parameter with a bound",
		},
		{
			name: "call_to_a_generic_function",
			src: `fn same[T](a: T, b: T) -> T {
    return a
}

fn main() {
    println(same(1, "x"))
}
`,
			wantSays:   "a call to a generic function",
			stage0Code: "E-CALL-112",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(dir, tc.name+".kova")
			if err := os.WriteFile(path, []byte(tc.src), 0o644); err != nil {
				t.Fatalf("write the fixture: %v", err)
			}
			if tc.stage0Code != "" {
				reference, err := semadump.Block(path)
				if err != nil {
					t.Fatalf("stage-0 cannot analyze the fixture: %v", err)
				}
				if !strings.Contains(reference, tc.stage0Code) {
					t.Fatalf("stage-0 should reject this program with %s, its block says:\n%s",
						tc.stage0Code, reference)
				}
			}
			drive := runSemaDriver(root, driver, path)
			if drive.err == nil {
				t.Fatalf("the analyzer accepted a declaration the slice cannot decide; a refusal is the only honest answer. stdout:\n%s", drive.stdout)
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
