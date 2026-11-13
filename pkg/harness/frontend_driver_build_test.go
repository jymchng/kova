// The driver has to build before any parity claim means anything.
//
// Goal #45 verified the first parser slice end to end, and goal #56 records how
// that property was then lost: roughly two thousand lines of new grammar landed
// in compiler/parser.kova calling four productions that were never written, so
// `./kova build compiler/main.kova` failed with fifteen E-CALL-114 diagnostics
// and every parity test that needed the driver failed with "building
// compiler/main.kova failed" instead of naming the missing helper. The clearer
// failure was already available from the compiler; nothing was reading it.
//
// The parity tests do build the driver through frontendDriver, so a broken
// driver does turn a parity run red. That is not the same as a guard:
//
//   - frontendDriver's message does not separate "the parser references a helper
//     that does not exist" from "the driver is fine but the corpus moved", so
//     the interesting failure is buried in a parity diff;
//   - the parity tests are the expensive ones, so a parser edited without ever
//     running them could still be committed;
//   - and nothing checks that the driver *runs* after it links, so a build that
//     exits 0 having produced something unusable would pass.
//
// This file is that guard, in two halves. TestFrontendDriverBuilds builds the
// driver exactly as `make build` + the parity harness do, reports every
// E-CALL-114 by name and location when the build fails, checks the artifact is a
// real non-empty executable, and then runs it on one curated fixture to prove it
// produces a complete block. TestParserHelpersAreDefined is the cheap textual
// half: every `parse_*` / `span_of_type` helper compiler/parser.kova calls must
// have a definition in that same file, so the specific regression is caught with
// a message naming the helper even when no compiled artifact is involved.
package harness

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// parserSourcePath is the hand-written parser the driver is built from.
const parserSourcePath = "compiler/parser.kova"

// driverBuildSmokeFixture is the file the freshly built driver is asked to dump.
// It is the smallest program the first slice claims, so a complete block here
// proves the artifact runs rather than merely links.
const driverBuildSmokeFixture = "tests/integration/test_std_hello.kova"

// undefinedHelperRE pulls the helper name out of the compiler's diagnostic, so a
// failure says "not_defined(1) at parser.kova:928" rather than dumping fifteen
// lines of compiler output and leaving the reader to find the names.
var undefinedHelperRE = regexp.MustCompile(`error\[E-CALL-114\]: unknown function ([A-Za-z_][A-Za-z0-9_]*)`)

// TestFrontendDriverBuilds fails when compiler/main.kova does not compile, and
// names the helpers the parser calls but never defines.
func TestFrontendDriverBuilds(t *testing.T) {
	requireTool(t, "go", "gcc", "llc-19")
	if testing.Short() {
		t.Skip("the driver build runs the compiler under test; skipped in -short mode")
	}
	root := repoRoot(t)

	bin := filepath.Join(t.TempDir(), "kova")
	buildCLI(t, bin, true)

	src := filepath.Join(root, parityDriverPath)
	if _, err := os.Stat(src); err != nil {
		t.Fatalf("the front-end driver %s is missing: %v", parityDriverPath, err)
	}
	driver := filepath.Join(t.TempDir(), "kfront")
	out, err := runIn(t, t.TempDir(), cleanEnv("KOVA_STD="), bin, "build", src, "-o", driver)
	if err != nil {
		if missing := undefinedHelpers(out); len(missing) > 0 {
			t.Fatalf("compiler/main.kova does not build: %s calls %d helper(s) it never defines: %s\n"+
				"a parser may only call productions that exist, because an undefined helper fails the "+
				"whole driver and every parity test with it\n%s",
				parserSourcePath, len(missing), strings.Join(missing, ", "), out)
		}
		t.Fatalf("compiler/main.kova does not build: %v\n%s", err, out)
	}

	// A build that exits 0 must have produced a real executable. A zero-length
	// or missing artifact would make every later parity run fail somewhere else.
	info, statErr := os.Stat(driver)
	if statErr != nil {
		t.Fatalf("the build reported success but the driver %s is missing: %v", driver, statErr)
	}
	if info.Size() == 0 {
		t.Fatalf("the build reported success but the driver %s is zero bytes", driver)
	}
	if info.Mode()&0o111 == 0 {
		t.Fatalf("the build reported success but the driver %s is not executable (mode %v)", driver, info.Mode())
	}

	// Linking is not running. Ask the driver for one fixture's block and require
	// the block to be complete, so "builds" cannot stand in for "works".
	abs := filepath.Join(root, driverBuildSmokeFixture)
	if _, err := os.Stat(abs); err != nil {
		t.Fatalf("smoke fixture %s is missing: %v", driverBuildSmokeFixture, err)
	}
	block, runErr := driverBlock(t, driver, root, abs)
	if runErr != nil {
		t.Fatalf("the driver built but could not dump %s: %v\n%s", driverBuildSmokeFixture, runErr, block)
	}
	if !strings.Contains(block, "@@FILE ") || !strings.Contains(block, "@@END") {
		t.Fatalf("the driver built but printed an incomplete block for %s (no @@FILE/@@END):\n%s",
			driverBuildSmokeFixture, block)
	}
	if !strings.Contains(block, "@TOKENS") {
		t.Fatalf("the driver built but printed no @TOKENS section for %s:\n%s", driverBuildSmokeFixture, block)
	}
}

// driverBlock runs the driver in MODE tokens over one path and returns what it
// printed, so the build guard can prove the artifact runs.
func driverBlock(t *testing.T, driver, root, abs string) (string, error) {
	t.Helper()
	cmd := exec.Command(driver)
	cmd.Dir = t.TempDir()
	cmd.Env = cleanEnv("KOVA_STD=" + filepath.Join(root, "std"))
	cmd.Stdin = strings.NewReader("MODE tokens\n" + abs + "\n")
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// undefinedHelpers extracts the E-CALL-114 names from a failed build, sorted and
// deduplicated, so the failure names what is missing instead of pasting output.
func undefinedHelpers(out string) []string {
	seen := map[string]bool{}
	var names []string
	for _, m := range undefinedHelperRE.FindAllStringSubmatch(out, -1) {
		if seen[m[1]] {
			continue
		}
		seen[m[1]] = true
		names = append(names, m[1])
	}
	sort.Strings(names)
	return names
}

// helperCallRE matches a call site of one of the parser's local productions.
var helperCallRE = regexp.MustCompile(`\b(parse_[a-z0-9_]+|span_of_type)\s*\(`)

// helperDefRE matches a definition of one of them at the top level of the file.
// `pub` is optional: parse_file is the module's public entry and the rest are
// internal productions, and both spellings define the helper.
var helperDefRE = regexp.MustCompile(`(?m)^(?:pub )?fn (parse_[a-z0-9_]+|span_of_type)\s*\(`)

// TestParserHelpersAreDefined is the cheap half of the guard: a production the
// parser calls must be defined in compiler/parser.kova. It reads the source, so
// it fails in the same run as the edit that introduced the call, without
// building anything, and its message names the helper.
func TestParserHelpersAreDefined(t *testing.T) {
	root := repoRoot(t)
	path := filepath.Join(root, parserSourcePath)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", parserSourcePath, err)
	}
	code := stripKovaComments(string(data))

	defs := map[string]int{}
	for _, m := range helperDefRE.FindAllStringSubmatch(code, -1) {
		defs[m[1]]++
	}
	calls := map[string]int{}
	for _, m := range helperCallRE.FindAllStringSubmatch(code, -1) {
		calls[m[1]]++
	}

	// The four productions this goal is about must exist and be called; without
	// this the test would pass on a parser that dropped them entirely.
	for _, name := range []string{"parse_expr", "parse_pattern", "parse_block", "span_of_type"} {
		if defs[name] != 1 {
			t.Fatalf("%s: expected exactly one definition of %s, found %d", parserSourcePath, name, defs[name])
		}
		if calls[name] == 0 {
			t.Fatalf("%s: %s is defined but never called; the guard would be vacuous", parserSourcePath, name)
		}
	}

	var undefined []string
	for name := range calls {
		if defs[name] == 0 {
			undefined = append(undefined, name)
		}
	}
	if len(undefined) > 0 {
		sort.Strings(undefined)
		t.Fatalf("%s calls %d helper(s) it never defines: %s\n"+
			"each one is an E-CALL-114 that fails the whole driver; define the production or remove the call",
			parserSourcePath, len(undefined), strings.Join(undefined, ", "))
	}

	duplicated := []string{}
	for name, n := range defs {
		if n > 1 {
			duplicated = append(duplicated, name)
		}
	}
	if len(duplicated) > 0 {
		sort.Strings(duplicated)
		t.Fatalf("%s defines %d helper(s) more than once: %s", parserSourcePath, len(duplicated), strings.Join(duplicated, ", "))
	}
}

// stripKovaComments removes `//` comments so a helper named in prose cannot
// satisfy the definition scan or look like a call site.
func stripKovaComments(src string) string {
	lines := strings.Split(src, "\n")
	for i, line := range lines {
		if idx := strings.Index(line, "//"); idx >= 0 {
			lines[i] = line[:idx]
		}
	}
	return strings.Join(lines, "\n")
}
