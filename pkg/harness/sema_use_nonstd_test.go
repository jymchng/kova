// A `use` path into a sibling module: `nova::`, `self::`, `super::` and a bare
// module name resolve through the module tree the `mod` declarations load.
//
// The claim under test: `resolve_local_use` in compiler/sema.kova follows the
// loader's search from the root a path is written with - the crate root for
// `nova::`, the current module for `self::` (and for a bare `a::T`), the parent
// for `super::` - accepts a path that names a module or a declaration inside
// one, and binds the local name for groups and aliases exactly as the `std`
// half already did. Before this landing the whole class refused with "a `use`
// path that is not rooted at `std`".
//
// The accepted programs below are compared byte for byte against stage-0: a
// path the slice resolved but the loader would not have would show up as a
// missing E-MOD-NOTFOUND line, and the refusals pin the cases the walk cannot
// settle (a module nothing declares, a name no module declares).

package harness

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/semadump"
)

// semaUseUtilsModule is the sibling module the use paths below reach.
const semaUseUtilsModule = `pub fn add(a: i32, b: i32) -> i32 {
    return a + b;
}

pub fn scale(v: i32, k: i32) -> i32 {
    return v * k;
}
`

// writeUseFixture writes `src` as the root file and the utils module beside it,
// so one call sets up a whole multi-file program.
func writeUseFixture(t *testing.T, name, src string) string {
	t.Helper()
	path := writeSemaUseTreeFixture(t, name, src)
	dir := filepath.Dir(path)
	if err := os.WriteFile(filepath.Join(dir, "utils.kova"),
		[]byte(semaUseUtilsModule), 0o644); err != nil {
		t.Fatalf("write the utils module: %v", err)
	}
	return path
}

// compareUseFixture compares the driver's block for `path` with stage-0's.
func compareUseFixture(t *testing.T, root, driver, path string) (want, got []string) {
	t.Helper()
	reference, err := semadump.Block(path)
	if err != nil {
		t.Fatalf("stage-0 cannot analyze %s: %v", path, err)
	}
	wantBody, ok := semaDiagBody(reference, path)
	if !ok {
		t.Fatalf("stage-0's block for %s is not @@FILE/@DIAG/@@END around a body:\n%s", path, reference)
	}
	drive := runSemaDriver(root, driver, path)
	if drive.err != nil {
		t.Fatalf("%s did not analyze: %v\nstderr:\n%s", path, drive.err, drive.stderr)
	}
	gotBody, ok := semaDiagBody(drive.stdout, path)
	if !ok {
		t.Fatalf("the driver exited 0 without a well-formed block for %s:\n%s", path, drive.stdout)
	}
	if !semaLinesEqual(wantBody, gotBody) {
		failSemaDivergence(t, path, wantBody, gotBody)
	}
	return wantBody, gotBody
}

// TestSemaUseResolvesSiblingModule pins the resolving half.
func TestSemaUseResolvesSiblingModule(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	cases := []struct {
		name string
		src  string
	}{
		{
			name: "use_nova_item.kova",
			src: `mod utils;

use nova::utils::add;

fn main() {
    println(add(1, 2));
}
`,
		},
		{
			name: "use_self_group_alias.kova",
			src: `mod utils;

use self::utils::{add as f, scale as g};

fn main() {
    println(f(1, 2));
    println(g(3, 4));
}
`,
		},
		{
			name: "use_bare_module.kova",
			src: `mod utils;

use utils::add;

fn main() {
    println(add(1, 2));
}
`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := writeUseFixture(t, tc.name, tc.src)
			want, got := compareUseFixture(t, root, driver, path)
			if len(want) != 0 || len(got) != 0 {
				t.Fatalf("stage-0 accepts this program, but diagnostics were reported:\n  want: %s\n  got:  %s",
					strings.Join(want, "\n  "), strings.Join(got, "\n  "))
			}
		})
	}
}

// TestSemaUseRefusesUnresolvableModule pins the guard: a module nothing
// declares, and a name no module declares, refuse by name with no block.
func TestSemaUseRefusesUnresolvableModule(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	cases := []struct {
		name string
		src  string
		arm  string
	}{
		{
			name: "use_undeclared_module.kova",
			src: `mod utils;

use nova::missing::add;

fn main() {
    println(0);
}
`,
			arm: "a `use` path with more than one name after its module",
		},
		{
			name: "use_unknown_item.kova",
			src: `mod utils;

use nova::utils::nope;

fn main() {
    println(0);
}
`,
			arm: "a `use` path that names no declaration in its module",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := writeUseFixture(t, tc.name, tc.src)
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
