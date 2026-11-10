package harness

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The C runtime is gone (see no_c_runtime_test.go, which guards the source tree
// and the Makefile). README.md is the other half of the removal: it is where a
// new contributor learns what to run, so a page that still says "gcc compiles
// runtime/kova.c", still documents `$KOVA_RUNTIME` / `KOVA_RUNTIME_DIR`, still
// offers `--no-runtime`, or still lists a `make runtime` target is not a stale
// comment -- it is instructions that fail, and the failure looks like a broken
// checkout rather than a broken page.
//
// That is not hypothetical. The port landed in the compiler and in the
// Makefile while the README kept its C-runtime prose: the environment table
// documented two overrides for a file that no longer existed, the flag table
// documented a flag that had been deleted, the file table listed
// `runtime/kova.c, runtime/kova.h` as a component, and the Makefile row still
// advertised `runtime` and did not mention `vet`/`fmt`. Nothing failed, because
// no test read the page.
//
// So these tests read it, and they read it as *claims about this tree*: the
// targets the page lists have to be targets the Makefile defines, the runtime
// sources it lists have to be the files in std/runtime/, and the retired
// spellings have to be absent (or explicitly marked as retired).

// retiredReadmeClaims are strings that only appear on the page when it is
// still describing a C runtime that has to be built or found. They are exact
// spellings, not keywords, because the retirement paragraphs deliberately name
// `runtime/kova.c`, `libkova.a` and `$KOVA_RUNTIME` in order to say they are
// gone -- a keyword ban would forbid explaining the removal at all.
var retiredReadmeClaims = []string{
	// The old build description: object + runtime archive, linked by gcc.
	"link .o + runtime/libkova.a",
	// The old missing-runtime diagnostic and its hint.
	"cannot find the Kova C runtime",
	"hint: set KOVA_RUNTIME=",
	// The old failure mode of `make test`.
	"aborts if the C runtime fails to compile",
	// The retired build-time variable, spelled as the ldflag that set it.
	"main.buildRuntimeDir",
	// Retired environment overrides and the retired opt-out flag, as table rows.
	"| `KOVA_RUNTIME` |",
	"| `KOVA_RUNTIME_DIR` |",
	"| `--no-runtime` |",
	// `make runtime` as a target a reader can run. The one place it may appear
	// is the checklist row that lists it among the things that are gone, which
	// TestReadmeMentionsMakeRuntimeOnlyAsRetired pins.
	"make runtime\n",
}

func TestReadmeDropsRetiredCRuntimeInstructions(t *testing.T) {
	readme := readREADME(t)
	for _, claim := range retiredReadmeClaims {
		if strings.Contains(readme, claim) {
			t.Errorf("README.md still contains %q.\n\n"+
				"The C runtime was ported to std/runtime/*.kova and is emitted into the "+
				"program's own module, so a page that tells a reader to build, link, find "+
				"or opt out of it is documenting a build that cannot succeed. Describe what "+
				"exists: one object, libc, and `std/`.", claim)
		}
	}
}

// TestReadmeMentionsMakeRuntimeOnlyAsRetired allows `make runtime` exactly once,
// inside a line that says the target was removed. A page that lists it as a
// command, or a page that drops the mention altogether (losing the record of
// what happened to it), both fail.
func TestReadmeMentionsMakeRuntimeOnlyAsRetired(t *testing.T) {
	readme := readREADME(t)
	const want = "`make runtime`"
	if n := strings.Count(readme, want); n != 1 {
		t.Fatalf("README.md mentions %s %d time(s), want exactly 1 -- the checklist row "+
			"that records the removal. Either the page has grown a `make runtime` "+
			"instruction (the target does not exist) or the removal record is gone.", want, n)
	}
	for i, line := range strings.Split(readme, "\n") {
		if !strings.Contains(line, want) {
			continue
		}
		if !strings.Contains(line, "are all gone") {
			t.Errorf("README.md:%d mentions %s outside a removal record:\n\t%s", i+1, want, line)
		}
	}
}

// TestReadmeEnvironmentTableHasNoRuntimeOverride pins the environment table: the
// two overrides that located `runtime/kova.c` are gone, so the table must not
// offer them. It also insists `KOVA_STD` stays documented, because the runtime
// is found through `std/` now and dropping that row would leave the table empty
// and the check vacuous.
func TestReadmeEnvironmentTableHasNoRuntimeOverride(t *testing.T) {
	rows := readmeTableRows(t, "### Environment variables")
	if len(rows) == 0 {
		t.Fatal("README.md's Environment variables table has no rows")
	}
	var keys []string
	for _, cells := range rows {
		key := strings.TrimSpace(cells[0])
		keys = append(keys, key)
		if strings.Contains(key, "RUNTIME") {
			t.Errorf("Environment variables table still documents %s: nothing reads it, "+
				"so setting it silently does nothing", key)
		}
	}
	if !strings.Contains(strings.Join(keys, " "), "`KOVA_STD`") {
		t.Errorf("Environment variables table does not document `KOVA_STD` (rows: %v): the "+
			"standard library *and* the runtime are found through std/, so this is the one "+
			"override a user may need", keys)
	}
}

// TestReadmeFlagsTableHasNoNoRuntimeFlag pins the flag table. `--no-runtime` was
// deleted together with the runtime archive it skipped; a table row for it is a
// flag the CLI now rejects.
func TestReadmeFlagsTableHasNoNoRuntimeFlag(t *testing.T) {
	rows := readmeTableRows(t, "Common flags accepted by every command:")
	if len(rows) == 0 {
		t.Fatal("README.md's flag table has no rows")
	}
	var flags []string
	for _, cells := range rows {
		flag := strings.TrimSpace(cells[0])
		flags = append(flags, flag)
		if flag == "`--no-runtime`" {
			t.Errorf("flag table still documents `--no-runtime`, which no longer exists: " +
				"the runtime is part of every build")
		}
	}
	if !strings.Contains(strings.Join(flags, " "), "`--keep-ll`") {
		t.Errorf("flag table lost `--keep-ll` (rows: %v) -- is the section still a table?", flags)
	}
}

// TestReadmeMakefileRowNamesRealTargets makes the "| `Makefile` | ... |" row
// answerable: every target it lists must be defined in the Makefile, and the
// row must not list `runtime`. When the C runtime was ported, `runtime` stayed
// in this row long after the target was deleted -- and `vet` and `fmt`, which
// the Makefile does define, were never added. Only a test that reads both files
// can see that.
func TestReadmeMakefileRowNamesRealTargets(t *testing.T) {
	root := repoRoot(t)
	makefile, err := os.ReadFile(filepath.Join(root, "Makefile"))
	if err != nil {
		t.Fatalf("read Makefile: %v", err)
	}
	defined := map[string]bool{}
	for _, m := range regexp.MustCompile(`(?m)^([A-Za-z][A-Za-z0-9_.-]*):`).FindAllStringSubmatch(string(makefile), -1) {
		defined[m[1]] = true
	}
	if !defined["build"] || !defined["test"] {
		t.Fatalf("parsed no build/test targets out of the Makefile (got %v)", defined)
	}

	row := readmeTableRowStarting(t, "| `Makefile` |")
	listed := backticked(strings.SplitN(row, "|", 4)[2])
	if len(listed) == 0 {
		t.Fatalf("the Makefile row lists no targets: %s", row)
	}
	for _, target := range listed {
		if target == "runtime" {
			t.Errorf("the Makefile row lists `runtime`, which the Makefile does not define: "+
				"the runtime is Kova source under std/runtime/, compiled into the program")
			continue
		}
		if !defined[target] {
			t.Errorf("the Makefile row lists `%s`, but the Makefile defines no such target "+
				"(defined: %v)", target, sortedKeys(defined))
		}
	}
}

// TestReadmeRuntimeRowListsEveryRuntimeSource closes the other direction: the
// file table's runtime row has to name the runtime sources that exist. A new
// std/runtime/*.kova file that the page does not list is a component a reader
// cannot find; a listed file that no longer exists is a component that is not
// there.
func TestReadmeRuntimeRowListsEveryRuntimeSource(t *testing.T) {
	root := repoRoot(t)
	dir := filepath.Join(root, "std", "runtime")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read std/runtime: %v", err)
	}
	onDisk := map[string]bool{}
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".kova") {
			onDisk["std/runtime/"+e.Name()] = true
		}
	}
	if len(onDisk) == 0 {
		t.Fatal("std/runtime holds no *.kova sources: the runtime cannot be where the README says it is")
	}

	row := readmeTableRowStarting(t, "| `std/runtime/runtime.kova`")
	listed := map[string]bool{}
	// SplitN(row, "|", 4)[1] is the row's *first* column: the row opens with
	// "|", so element 0 is the empty string before it.
	for _, item := range backticked(strings.SplitN(row, "|", 4)[1]) {
		if strings.HasPrefix(item, "std/runtime/") {
			listed[item] = true
		}
	}
	for path := range onDisk {
		if !listed[path] {
			t.Errorf("README.md's runtime row does not list %s, which exists in std/runtime/", path)
		}
	}
	for path := range listed {
		if !onDisk[path] {
			t.Errorf("README.md's runtime row lists %s, which is not in std/runtime/", path)
		}
	}
}

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

func readREADME(t *testing.T) string {
	t.Helper()
	readme, err := os.ReadFile(filepath.Join(repoRoot(t), "README.md"))
	if err != nil {
		t.Fatalf("read README.md: %v", err)
	}
	return string(readme)
}

// readmeTableRows returns the body cells of the first markdown table in the
// section that starts at marker, skipping the header and the `| --- |` rule.
func readmeTableRows(t *testing.T, marker string) [][]string {
	t.Helper()
	section := sectionAfter(t, readREADME(t), marker)
	var rows [][]string
	for _, line := range strings.Split(section, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "|") {
			if len(rows) > 0 {
				break // the table ended
			}
			continue
		}
		cells := strings.Split(strings.Trim(line, "|"), "|")
		if len(cells) < 2 {
			continue
		}
		if strings.HasPrefix(strings.TrimSpace(cells[0]), "---") ||
			strings.TrimSpace(cells[0]) == "Variable" ||
			strings.TrimSpace(cells[0]) == "Flag" {
			continue // header or rule
		}
		rows = append(rows, cells)
	}
	return rows
}

// readmeTableRowStarting returns the single README line whose first cell starts
// with prefix, failing when the row is missing or duplicated.
func readmeTableRowStarting(t *testing.T, prefix string) string {
	t.Helper()
	var found []string
	for i, line := range strings.Split(readREADME(t), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), prefix) {
			found = append(found, line)
			_ = i
		}
	}
	if len(found) != 1 {
		t.Fatalf("README.md has %d rows starting with %q, want exactly 1", len(found), prefix)
	}
	return found[0]
}

// backticked returns every `code` span in s, without the backticks.
func backticked(s string) []string {
	var out []string
	parts := strings.Split(s, "`")
	for i := 1; i < len(parts); i += 2 {
		out = append(out, parts[i])
	}
	return out
}

