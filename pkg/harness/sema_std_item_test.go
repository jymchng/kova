// A `use` path that names an item: the module exists, but the name may not.
//
// The analyzer knows which std modules exist, and - through the generated
// std_item_kind table - which items each one declares. A name the module does
// not declare is stage-0's E-USE-UNRESOLVED, and the message is measured, not
// guessed:
//
//	d error E-USE-UNRESOLVED 1:5-1:8@4-7 "use path `std::io::missing` does not
//	resolve: module `std::io` declares no item `missing` and does not
//	re-export one"
//
// The span is the member's own head token, and a group member's path text is
// the member alone (`missing`, not `std::io::missing`). A *private* item is
// E-USE-VIS in stage-0, whose message embeds the importing module, so the
// analyzer refuses that case by name rather than print an approximation.
//
// The two resolving cases are the guard the table needs: E-USE-UNRESOLVED must
// not fire for an item that does exist, and `From` is a trait rather than a
// function, which is exactly what the old flat name union could not tell.

package harness

import (
	"strings"
	"testing"
)

// TestSemaStdUseItemNotFound pins the measured message and span, for a plain
// path and for a group member.
func TestSemaStdUseItemNotFound(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	cases := []struct {
		name string
		src  string
		want string
	}{
		{
			name: "std_use_missing",
			src: `use std::io::missing;

fn main() {
    println(0);
}
`,
			want: "use path `std::io::missing` does not resolve: module `std::io` declares no item `missing` and does not re-export one",
		},
		{
			name: "std_use_group_missing",
			src: `use std::io::{read_line, missing};

fn main() {
    println(0);
}
`,
			want: "use path `missing` does not resolve: module `std::io` declares no item `missing` and does not re-export one",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			want, got := runSemaUseTreeFixture(t, root, driver, tc.name, tc.src)
			if len(want) != 1 || !strings.Contains(want[0], "E-USE-UNRESOLVED") {
				t.Fatalf("stage-0 was expected to report exactly one E-USE-UNRESOLVED, got:\n  %s",
					strings.Join(want, "\n  "))
			}
			if !strings.Contains(got[0], tc.want) {
				t.Fatalf("the analyzer's line is not stage-0's message:\n  got:  %s\n  want: %s",
					got[0], tc.want)
			}
		})
	}
}

// TestSemaStdUseExistingItemsAccepted is the guard: a function and a trait that
// the module does declare resolve on both sides.
func TestSemaStdUseExistingItemsAccepted(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `use std::convert::From;
use std::io::print;

fn main() {
    println(0);
}
`
	want, got := runSemaUseTreeFixture(t, root, driver, "std_use_existing", src)
	if len(want) != 0 || len(got) != 0 {
		t.Fatalf("stage-0 accepts these imports, but diagnostics were reported:\n  want: %s\n  got:  %s",
			strings.Join(want, "\n  "), strings.Join(got, "\n  "))
	}
}

// TestSemaStdUsePrivateItemRefuses pins the guard for the one case the item
// table knows about but this slice cannot report: a private item, whose
// E-USE-VIS message embeds the importing module.
func TestSemaStdUsePrivateItemRefuses(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	path := writeSemaUseTreeFixture(t, "std_use_private.kova", `use std::runtime::format::fmt_newline;

fn main() {
    println(0);
}
`)
	drive := runSemaDriver(root, driver, path)
	if drive.err == nil {
		t.Fatalf("a use of a private std item must refuse, but the driver exited 0:\n%s", drive.stdout)
	}
	if strings.TrimSpace(drive.stdout) != "" {
		t.Fatalf("a refusal must print no block on stdout, got:\n%s", drive.stdout)
	}
	if !strings.Contains(drive.stderr, "compiler/PARITY-SEMA.md") {
		t.Fatalf("a refusal must name compiler/PARITY-SEMA.md, got stderr:\n%s", drive.stderr)
	}
	if !strings.Contains(drive.stderr, "a `use` of a private standard-library item") {
		t.Fatalf("the refusal should name the arm, got stderr:\n%s", drive.stderr)
	}
}
