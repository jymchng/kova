// A `use` declaration is resolved against the standard library, or refused -
// never skipped.
//
// The claim under test: before this landing both `ast::Item::UseDecl` arms in
// compiler/sema.kova were empty, so `MODE sema` accepted every import without
// looking at it and a program naming a standard-library module that does not
// exist produced an empty `@DIAG` body where stage-0 reports `E-MOD-NOTFOUND`.
// That is the silent accept the parity contract forbids, and it covered 81 of
// the 870 fixtures.
//
// The analyzer now applies pkg/modloader's rule to the one namespace it can see
// without a project loader: the longest prefix of the path whose `/`-joined
// segments are a module in the tree - `std::io` -> `io`, `std::net::tcp` ->
// `net/tcp`, `std::convert::From` -> `convert` - checked against
// compiler/sema_names.kova's generated `std_module_exists`, which cmd/semagen
// derives from the same std files (one entry per file, so a directory that
// holds no `mod.kova` is not a module).
//
// A use tree is a tree, not a list, and the resolver reads it as one: a group's
// members inherit its prefix and are each resolved (`use std::{io, string};`
// is `use std::io; use std::string;`), a nested group inherits the
// concatenation, a `self` member names the module the prefix reached, and an
// alias binds the name after `as`. The bound names are collected in item order
// and seed every body walked after them, so a qualified path through an import
// resolves - `use std::io as i; i::println(..)`.
//
// Measured at the commit that landed it, with both sides built from the tree
// (`go build -o kova ./cmd/kova`, `kova build compiler/main.kova -o kfront`,
// `go build -o semadump ./cmd/semadump`, KOVA_STD pointing at the repository's
// std) and one file per shape:
//
//   - `use std::io;` and `use std::net::tcp;`: driver exit 0, empty `@DIAG`;
//     stage-0's body is empty too, so the two agree.
//   - `use std::net;`: driver exit 2 naming compiler/PARITY-SEMA.md; stage-0
//     reports `E-MOD-NOTFOUND` ("no std/net.kova or std/net/mod.kova found"),
//     i.e. the refusal stands in for a rejection this slice cannot reproduce
//     byte for byte, because the message embeds the searched-path list cmd/kova
//     derives from its own directory.
//   - `use std::{io, string};` and `use std::io as i;`: both resolve, and a
//     path through either (`string::is_ascii(..)`, `i::println(..)`) analyses to
//     the same empty body stage-0 prints.
//   - `use super::x;`: driver exit 2; stage-0 reports `E-NAME-007`
//     ("unresolved module path: super ..."), which needs the project loader.
//
// The third test is the one that keeps the first from being vacuous: a resolved
// `use` must not short-circuit the walk, so a program that imports std::io and
// then reads an undefined name still reports exactly the `E-TYPE-035` line
// stage-0 reports.

package harness

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/semadump"
)

// TestSemaUseTreeResolvesStandardLibraryModules pins the accepting half: each
// import shape the analyzer claims to resolve must analyse to the same (empty)
// `@DIAG` body stage-0 produces, rather than to a block it never earned.
func TestSemaUseTreeResolvesStandardLibraryModules(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	for _, path := range []string{"std::io", "std::string", "std::net::tcp", "std::convert::From"} {
		path := path
		t.Run(strings.NewReplacer("::", "_").Replace(path), func(t *testing.T) {
			src := fmt.Sprintf("use %s;\n\nfn main() {\n    let x = 1;\n    println(x);\n}\n", path)
			want, got := runSemaUseTreeFixture(t, root, driver, path, src)
			if len(want) != 0 {
				t.Fatalf("stage-0 reports %d diagnostic(s) for `use %s;`, so this is not the accepting shape it is meant to be:\n  %s",
					len(want), path, strings.Join(want, "\n  "))
			}
			if len(got) != 0 {
				t.Fatalf("`use %s;` names a module the std tree holds, but the analyzer reports %d diagnostic(s):\n  %s",
					path, len(got), strings.Join(got, "\n  "))
			}
		})
	}
}

// TestSemaUseTreeRefusesWhatItCannotSettle pins the refusing half, one arm at a
// time: every shape outside the slice must exit 2 with no block on stdout and a
// message naming the contract, so a `use` can never again be accepted unread.
func TestSemaUseTreeRefusesWhatItCannotSettle(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	cases := []struct {
		name string
		path string
		arm  string
		// stageZero is the code stage-0 reports for the shape, or "" when
		// stage-0 accepts it: the analyzer refuses either way, and the column
		// records which of the two reasons applies.
		stageZero string
	}{
		{"unknown_module", "std::nope", "a `use` of a standard-library module that is not there", "E-MOD-NOTFOUND"},
		{"directory_is_not_a_module", "std::net", "a `use` of a standard-library module that is not there", "E-MOD-NOTFOUND"},
		{"group_unknown_member", "std::{io, nope}", "a `use` of a standard-library module that is not there", "E-MOD-NOTFOUND"},
		{"alias_unknown_module", "std::nope as x", "a `use` of a standard-library module that is not there", "E-MOD-NOTFOUND"},
		{"glob", "std::io::*", "a `use` glob", "E-USE-GLOB"},
		{"not_rooted_at_std", "super::x", "a `use` path that is not rooted at `std`", "E-NAME-007"},
		{"bare_std", "std", "a `use` of the `std` module itself", "E-USE-UNRESOLVED"},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			src := fmt.Sprintf("use %s;\n\nfn main() {\n    let y = 1;\n    println(y);\n}\n", tc.path)
			path := writeSemaUseTreeFixture(t, fmt.Sprintf("use_%s.kova", tc.name), src)

			// Stage-0's verdict is the reason the refusal is honest: either it
			// rejects the import (and the analyzer refuses to guess at a
			// message it cannot reproduce) or it accepts it (and the analyzer
			// refuses to claim an import whose bindings it does not track).
			reference, err := semadump.Block(path)
			if err != nil && tc.stageZero == "" {
				t.Fatalf("stage-0 cannot analyze `use %s;`, so this shape is not the one the case describes: %v", tc.path, err)
			}
			switch {
			case tc.stageZero == "" && !strings.Contains(reference, "@DIAG\n@@END"):
				t.Fatalf("stage-0 was expected to accept `use %s;`, but its block is not an empty @DIAG body:\n%s", tc.path, reference)
			case tc.stageZero != "" && !strings.Contains(reference, tc.stageZero):
				t.Fatalf("stage-0 was expected to report %s for `use %s;`, but its block does not:\n%s", tc.stageZero, tc.path, reference)
			}

			drive := runSemaDriver(root, driver, path)
			if drive.err == nil {
				t.Fatalf("`use %s;` is outside the analyzer's slice, but it exited 0 with:\n%s", tc.path, drive.stdout)
			}
			var exitErr *exec.ExitError
			if !errors.As(drive.err, &exitErr) || exitErr.ExitCode() != 2 {
				t.Fatalf("`use %s;` must refuse with exit 2, got %v (stderr: %s)", tc.path, drive.err, drive.stderr)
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

// TestSemaUseTreeResolvesGroupsAndAliases pins the other half of a use tree:
// a group is resolved member by member and an alias binds its own name. Each
// case analyses to the same body stage-0 prints, through
// runSemaUseTreeFixture's byte-for-byte comparison, and each body *uses* the
// bound name so a resolver that accepted the declaration without binding
// anything would fail on the call instead of passing quietly.
func TestSemaUseTreeResolvesGroupsAndAliases(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	cases := []struct {
		name string
		why  string
		src  string
	}{
		{
			name: "group",
			why:  "a group member binds like the plain declaration it stands for",
			src: `use std::{io, string};

fn main() {
    io::println("grouped");
    println(string::is_ascii("abc"));
}
`,
		},
		{
			name: "nested_group_with_self",
			why:  "a nested group inherits the prefix and `self` names the module reached so far",
			src: `use std::{io::{self, print}, string};

fn main() {
    io::println("nested");
    print("x");
    println(string::byte_len("abcd"));
}
`,
		},
		{
			name: "alias_module",
			why:  "`as` binds the alias, not the module's own last segment",
			src: `use std::io as i;

fn main() {
    i::println("aliased");
}
`,
		},
		{
			name: "alias_item",
			why:  "an aliased item is callable under its alias",
			src: `use std::io::print as p;

fn main() {
    p("aliased item");
}
`,
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			runSemaUseTreeFixture(t, root, driver, tc.name, tc.src)
		})
	}
}

// TestSemaUseTreeGroupMatchesPlainList pins the acceptance criterion literally:
// a group resolves like the equivalent list of plain `use` declarations. Both
// files are analysed (each byte-identical to stage-0) and the two driver bodies
// are then compared with each other, so "equivalent" is an observation about
// the analyzer rather than a claim about two separate runs.
func TestSemaUseTreeGroupMatchesPlainList(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	group := `use std::{io, string};

fn main() {
    io::println("grouped");
    println(string::is_ascii("abc"));
}
`
	plain := `use std::io;
use std::string;

fn main() {
    io::println("grouped");
    println(string::is_ascii("abc"));
}
`
	_, gotGroup := runSemaUseTreeFixture(t, root, driver, "group_matches_plain", group)
	_, gotPlain := runSemaUseTreeFixture(t, root, driver, "plain_matches_group", plain)
	if !semaLinesEqual(gotGroup, gotPlain) {
		t.Fatalf("the group and the equivalent plain list analyse differently\n  group: %s\n  plain: %s",
			strings.Join(gotGroup, "\n  "), strings.Join(gotPlain, "\n  "))
	}
}

// TestSemaUseTreeRefusesUnknownModuleMember pins the boundary of the qualified
// resolution: a member of an imported module that the std and builtin surfaces
// do not declare is refused rather than accepted, because this slice has no
// per-module item table to decide it. stage-0 reports E-CALL-114 for the same
// file, which is the diagnostic the refusal stands in for.
func TestSemaUseTreeRefusesUnknownModuleMember(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `use std::io as i;

fn main() {
    i::nonexistent_member();
}
`
	path := writeSemaUseTreeFixture(t, "use_unknown_member.kova", src)

	reference, err := semadump.Block(path)
	if err != nil {
		t.Fatalf("stage-0 cannot analyze the unknown-member fixture: %v", err)
	}
	if !strings.Contains(reference, "E-CALL-114") {
		t.Fatalf("stage-0 was expected to report E-CALL-114 for `i::nonexistent_member()`, its block does not:\n%s", reference)
	}

	drive := runSemaDriver(root, driver, path)
	var exitErr *exec.ExitError
	if !errors.As(drive.err, &exitErr) || exitErr.ExitCode() != 2 {
		t.Fatalf("an unknown member of an imported module must refuse with exit 2, got %v (stdout: %s)", drive.err, drive.stdout)
	}
	if strings.TrimSpace(drive.stdout) != "" {
		t.Fatalf("a refusal must print no block on stdout, got:\n%s", drive.stdout)
	}
	for _, want := range []string{"compiler/PARITY-SEMA.md", "a member of an imported module that this slice cannot resolve"} {
		if !strings.Contains(drive.stderr, want) {
			t.Fatalf("the refusal should name %q, got stderr:\n%s", want, drive.stderr)
		}
	}
}

// TestSemaUseTreeKeepsAnalyzingTheBody is the control the accepting test needs:
// a resolved import must not end the walk, so a program that imports std::io and
// then reads an undefined name still reports stage-0's own line.
func TestSemaUseTreeKeepsAnalyzingTheBody(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `use std::io;

fn main() {
    let x = 1;
    println(x);
    println(missing);
}
`
	want, got := runSemaUseTreeFixture(t, root, driver, "std::io", src)
	if len(want) != 1 {
		t.Fatalf("stage-0 reports %d diagnostic(s) for a resolved import followed by one undefined name, so this is not the one-diagnostic shape it is meant to be:\n  %s",
			len(want), strings.Join(want, "\n  "))
	}
	if len(got) != 1 {
		t.Fatalf("the analyzer reports %d diagnostic(s) where stage-0 reports 1 - a resolved `use` must not stop the walk:\n  %s",
			len(got), strings.Join(got, "\n  "))
	}
	if !strings.Contains(got[0], "E-TYPE-035") || !strings.Contains(got[0], "undefined name missing") {
		t.Fatalf("the surviving diagnostic is not the undefined name:\n  %s", got[0])
	}
}

// runSemaUseTreeFixture writes src, analyzes it with stage-0 and with the
// driver, and returns both `@DIAG` bodies after checking that the driver exited
// 0 with a well-formed block and that the two agree byte for byte.
func runSemaUseTreeFixture(t *testing.T, root, driver, name, src string) (want, got []string) {
	t.Helper()

	path := writeSemaUseTreeFixture(t, fmt.Sprintf("use_%s.kova", strings.NewReplacer("::", "_").Replace(name)), src)

	reference, err := semadump.Block(path)
	if err != nil {
		t.Fatalf("stage-0 cannot analyze the `use %s;` fixture: %v\n%s", name, err, src)
	}
	wantBody, ok := semaDiagBody(reference, path)
	if !ok {
		t.Fatalf("stage-0's block for `use %s;` is not @@FILE/@DIAG/@@END around a body:\n%s", name, reference)
	}

	drive := runSemaDriver(root, driver, path)
	if drive.err != nil {
		t.Fatalf("`use %s;` did not analyze: %v\nstderr:\n%s\nsource:\n%s", name, drive.err, drive.stderr, src)
	}
	gotBody, ok := semaDiagBody(drive.stdout, path)
	if !ok {
		t.Fatalf("the driver exited 0 without a well-formed @@FILE/@DIAG/@@END block for `use %s;`:\n%s", name, drive.stdout)
	}
	if !semaLinesEqual(wantBody, gotBody) {
		failSemaDivergence(t, "use "+name, wantBody, gotBody)
	}
	return wantBody, gotBody
}

// writeSemaUseTreeFixture writes src to a scratch file and returns the path.
//
// KOVA_TEST_TMPDIR redirects the scratch base when the suite sets it (this
// host's /tmp is a full tmpfs), and a write failure is reported as the
// environment fault it is rather than as an import defect.
func writeSemaUseTreeFixture(t *testing.T, name, src string) string {
	t.Helper()

	dir := os.Getenv("KOVA_TEST_TMPDIR")
	if dir == "" {
		dir = t.TempDir()
	} else {
		if err := os.MkdirAll(dir, 0o777); err != nil {
			t.Fatalf("create KOVA_TEST_TMPDIR=%q: %v", dir, err)
		}
		var err error
		dir, err = os.MkdirTemp(dir, "sema-use-")
		if err != nil {
			t.Fatalf("create a scratch directory under KOVA_TEST_TMPDIR=%q: %v", os.Getenv("KOVA_TEST_TMPDIR"), err)
		}
		t.Cleanup(func() { os.RemoveAll(dir) })
	}

	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatalf("write %s: %v\nTMPDIR=%q; the suite needs a writable scratch base and KOVA_TEST_TMPDIR redirects it",
			path, err, os.Getenv("TMPDIR"))
	}
	return path
}

// TestSemaUseTreeFollowsProjectReexports pins the `pub use` half of a use
// path: a module republishes an item, and importing it through the façade
// resolves to the original declaration. The analyzer reads the module files
// the loader would read (as it already does for qualified types), so the
// re-export chain is followed instead of refused.
func TestSemaUseTreeFollowsProjectReexports(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	dir := t.TempDir()
	write := func(name, src string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	write("utils.kova", "pub fn plus(a: i32, b: i32) -> i32 {\n    return a + b;\n}\n")
	write("facade.kova", "pub use nova::utils::plus as increment;\n")
	path := filepath.Join(dir, "main.kova")
	write("main.kova", `mod facade;
mod utils;

use nova::facade::increment;

fn main() {
    let t = increment(1, 2);
    println(t);
}
`)

	reference, err := semadump.Block(path)
	if err != nil {
		t.Fatalf("stage-0 cannot analyze the re-export fixture: %v", err)
	}
	wantBody, ok := semaDiagBody(reference, path)
	if !ok {
		t.Fatalf("stage-0's block for the re-export fixture is not @@FILE/@DIAG/@@END around a body:\n%s", reference)
	}

	drive := runSemaDriver(root, driver, path)
	if drive.err != nil {
		t.Fatalf("the re-export fixture did not analyze: %v\nstderr:\n%s", drive.err, drive.stderr)
	}
	gotBody, ok := semaDiagBody(drive.stdout, path)
	if !ok {
		t.Fatalf("the driver exited 0 without a well-formed @@FILE/@DIAG/@@END block:\n%s", drive.stdout)
	}
	if !semaLinesEqual(wantBody, gotBody) {
		failSemaDivergence(t, "pub use re-export", wantBody, gotBody)
	}
}

// TestSemaUseTreeRefusesPrivateReexport pins the measured boundary: stage-0
// reports E-USE-VIS ("`plus` is private, so importing it into module `facade`
// is not allowed"), and the analyzer refuses the same shape by name rather
// than binding a name it is not allowed to bind.
func TestSemaUseTreeRefusesPrivateReexport(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	dir := t.TempDir()
	write := func(name, src string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	write("utils.kova", "fn plus(a: i32, b: i32) -> i32 {\n    return a + b;\n}\n")
	write("facade.kova", "pub use nova::utils::plus as increment;\n")
	path := filepath.Join(dir, "main.kova")
	write("main.kova", `mod facade;
mod utils;

use nova::facade::increment;

fn main() {
    let t = increment(1, 2);
    println(t);
}
`)

	reference, err := semadump.Block(path)
	if err != nil {
		t.Fatalf("stage-0 cannot analyze the private re-export fixture: %v", err)
	}
	if !strings.Contains(reference, "E-USE-VIS") {
		t.Fatalf("stage-0 was expected to report E-USE-VIS for a private re-export, its block does not:\n%s", reference)
	}

	drive := runSemaDriver(root, driver, path)
	var exitErr *exec.ExitError
	if !errors.As(drive.err, &exitErr) || exitErr.ExitCode() != 2 {
		t.Fatalf("a private re-export must refuse with exit 2, got %v (stdout: %s)", drive.err, drive.stdout)
	}
	if strings.TrimSpace(drive.stdout) != "" {
		t.Fatalf("a refusal must print no block on stdout, got:\n%s", drive.stdout)
	}
	for _, want := range []string{"compiler/PARITY-SEMA.md", "a `use` of a private item"} {
		if !strings.Contains(drive.stderr, want) {
			t.Fatalf("the refusal should name %q, got stderr:\n%s", want, drive.stderr)
		}
	}
}

// writeSemaProject writes a multi-file project and returns main.kova's path.
func writeSemaProject(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	if base := os.Getenv("KOVA_TEST_TMPDIR"); base != "" {
		if err := os.MkdirAll(base, 0o777); err != nil {
			t.Fatalf("create KOVA_TEST_TMPDIR=%q: %v", base, err)
		}
		var err error
		dir, err = os.MkdirTemp(base, "sema-project-")
		if err != nil {
			t.Fatalf("create a scratch directory under KOVA_TEST_TMPDIR=%q: %v", base, err)
		}
		t.Cleanup(func() { os.RemoveAll(dir) })
	}
	for name, src := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	return filepath.Join(dir, "main.kova")
}

// TestSemaUseTreeChecksImportedStructLiterals pins the construction site of an
// imported struct: the literal's type is reached through a resolved `use`, so
// the declaration is read from that module's file and the local field rules
// (unknown, duplicate, missing) apply to it unchanged. A name that resolves to
// something that is no struct is stage-0's own E-CALL-002, message included.
func TestSemaUseTreeChecksImportedStructLiterals(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	utils := `pub struct Widget {
    pub w: i32,
}

pub enum Color {
    Red,
}

pub type Alias = Widget;

pub fn helper() -> i32 {
    return 1;
}
`
	cases := []struct {
		name string
		main string
	}{
		{
			name: "accepted",
			main: `mod utils;

use nova::utils::Widget;

fn main() {
    let a = Widget { w: 1 };
    println(1);
}
`,
		},
		{
			name: "fields",
			main: `mod utils;

use nova::utils::Widget;

fn main() {
    let a = Widget { nope: 1 };
    let b = Widget { w: 1, w: 2 };
    let c = Widget {};
    println(1);
}
`,
		},
		{
			name: "not_a_struct",
			main: `mod utils;

use nova::utils::{Color, Alias};

fn main() {
    let a = Color { w: 1 };
    let b = Alias { w: 2 };
    println(1);
}
`,
		},
		{
			name: "typed_direct",
			main: `mod utils;

use nova::utils::Widget;

fn main() {
    let a: Widget = Widget { w: 1 };
    println(1);
}
`,
		},
		{
			name: "typed_reexport",
			main: `mod facade;
mod utils;

use nova::facade::W;

fn main() {
    let a: W = W { w: 1 };
    println(1);
}
`,
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			checkSemaProject(t, root, driver, tc.name, map[string]string{
				"utils.kova":  utils,
				"facade.kova": "pub use nova::utils::Widget as W;\n",
				"main.kova":   tc.main,
			})
		})
	}

	// A `use` of something that is no type is stage-0's E-TYPE-039 in type
	// position; its message carries the type-environment depth, which this
	// slice does not model, so the analyzer refuses by name.
	t.Run("not_a_type", func(t *testing.T) {
		path := writeSemaProject(t, map[string]string{
			"utils.kova": utils,
			"main.kova": `mod utils;

use nova::utils::helper;

fn main() {
    let a: helper = 1;
    println(1);
}
`,
		})
		drive := runSemaDriver(root, driver, path)
		var exitErr *exec.ExitError
		if !errors.As(drive.err, &exitErr) || exitErr.ExitCode() != 2 {
			t.Fatalf("a non-type in type position must refuse with exit 2, got %v (stdout: %s)", drive.err, drive.stdout)
		}
		for _, want := range []string{"compiler/PARITY-SEMA.md", "a `use` of something that is not a type"} {
			if !strings.Contains(drive.stderr, want) {
				t.Fatalf("the refusal should name %q, got stderr:\n%s", want, drive.stderr)
			}
		}
	})
}

// checkSemaProject writes files, analyzes main.kova with stage-0 and with the
// driver and compares the two `@DIAG` bodies byte for byte.
func checkSemaProject(t *testing.T, root, driver, label string, files map[string]string) {
	t.Helper()
	path := writeSemaProject(t, files)
	reference, err := semadump.Block(path)
	if err != nil {
		t.Fatalf("stage-0 cannot analyze the %s fixture: %v", label, err)
	}
	wantBody, ok := semaDiagBody(reference, path)
	if !ok {
		t.Fatalf("stage-0's block for %s is not @@FILE/@DIAG/@@END around a body:\n%s", label, reference)
	}
	drive := runSemaDriver(root, driver, path)
	if drive.err != nil {
		t.Fatalf("%s did not analyze: %v\nstderr:\n%s", label, drive.err, drive.stderr)
	}
	gotBody, ok := semaDiagBody(drive.stdout, path)
	if !ok {
		t.Fatalf("the driver exited 0 without a well-formed block for %s:\n%s", label, drive.stdout)
	}
	if !semaLinesEqual(wantBody, gotBody) {
		failSemaDivergence(t, label, wantBody, gotBody)
	}
}
