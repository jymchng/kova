// A const generic parameter is a compile-time value parameter.
//
// compiler/sema.kova refused every declaration with generic parameters ("a
// generic function"), which is the arm that hid this one - nine fixtures at
// this tree, all of them carrying `comptime N: i32` or `const N: i32`. stage-0
// registers the declaration and checks its body only per instantiation
// (checkFunction returns for IsGeneric), so the declaration itself is what this
// slice can decide.
//
// The slice now accepts a const generic parameter of integer type (no bound, no
// default), does not walk the declaration's body - stage-0 emits nothing from a
// generic body at the declaration - and refuses by name what it cannot decide:
// a non-integer const type (stage-0: E-CONST-TYPE), a default, and a call to a
// generic function (stage-0 infers const arguments there: E-CONST-EVAL when it
// cannot). The accepting program below pins the body-skip decision with a body
// stage-0 is silent about and which the analyzer must also be silent about (an
// undefined name).
package harness

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/semadump"
)

const constGenericProgram = `fn f[comptime N: i32]() -> i32 {
    return undefined_name
}

fn main() {
    println(1)
}
`

// TestSemaConstGenericAgrees: the declaration is accepted and the body is not
// walked, exactly as stage-0 skips it. A diagnostic on either side is the
// failure - on the analyzer's it would mean the body was checked.
func TestSemaConstGenericAgrees(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)
	want, got := runSemaScopeFixture(t, root, driver, "const_generic.kova", constGenericProgram)
	if len(want) != 0 {
		t.Fatalf("stage-0 reports %d diagnostic(s) for the const generic program, so it is not the accepting shape this test needs:\n  %s",
			len(want), strings.Join(want, "\n  "))
	}
	if len(got) != 0 {
		t.Fatalf("the analyzer reports %d diagnostic(s) where stage-0 accepts the const generic declaration:\n  %s",
			len(got), strings.Join(got, "\n  "))
	}
}

// TestSemaConstGenericRefusals pins the shapes the slice names instead of
// deciding, each against the diagnostic stage-0 prints for it.
func TestSemaConstGenericRefusals(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)
	dir := semaScopeTempDir(t)

	cases := []struct {
		name       string
		src        string
		wantSays   string
		stage0Code string
	}{
		{
			name: "non_integer_value_type",
			src: `fn g[const N: bool](x: i32) -> i32 {
    return x
}
`,
			// stage-0 accepts the declaration on its own; the E-CONST-TYPE line
			// appears once the function is instantiated, so this refusal is the
			// conservative answer for a shape no call can use.
			wantSays: "a const generic parameter that is not an integer",
		},
		{
			name: "default_value",
			src: `fn scale[comptime factor: i32 = 3](value: i32) -> i32 {
    return value * factor
}
`,
			wantSays: "a generic parameter with a default",
		},
		{
			name: "call_needing_inference",
			src: `fn g[const N: i32](x: i32) -> i32 {
    return x + N
}

fn main() {
    println(g(1))
}
`,
			wantSays:   "a call to a generic function",
			stage0Code: "E-CONST-EVAL",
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
