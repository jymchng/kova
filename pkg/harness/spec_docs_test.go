package harness

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// The pivot's documentation claims are cheap to write and impossible to check by
// eye: a page has no compiler. README.md had two `#anchor` links into sections
// that were never written (the self-hosting chapter named in the introduction was
// simply absent), and spec/10-standard-library.md described every shipped module
// except `std::primitives`, which existed on disk and in no chapter.
//
// Both classes of defect are mechanical, so they are checked mechanically here:
// a link has to land on a heading, a chapter that lists the shipped standard
// library has to list what ships, and the retired C-runtime spellings have to be
// gone from the normative chapters, not only from the README.

// TestReadmeLinksResolve fails when README.md links to an anchor no heading
// defines. The anchor set is computed the way GitHub slugifies headings
// (lowercase, punctuation dropped, spaces to hyphens), which is exactly what a
// reader's browser does -- so a link that fails here is a dead link on the page.
func TestReadmeLinksResolve(t *testing.T) {
	readme := readREADME(t)
	headings := map[string]bool{}
	// Fenced code blocks may contain '#' lines; they are not headings.
	inFence := false
	for _, line := range strings.Split(readme, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") {
			inFence = !inFence
			continue
		}
		if inFence || !strings.HasPrefix(trimmed, "#") {
			continue
		}
		text := strings.TrimSpace(strings.TrimLeft(trimmed, "#"))
		headings[slug(text)] = true
	}
	if len(headings) < 20 {
		t.Fatalf("found only %d headings in README.md: the parse is wrong, so this test proves nothing", len(headings))
	}

	link := regexp.MustCompile(`\]\(#([^)]+)\)`)
	var dead []string
	for _, m := range link.FindAllStringSubmatch(readme, -1) {
		if !headings[m[1]] {
			dead = append(dead, m[1])
		}
	}
	for _, anchor := range dead {
		t.Errorf("README.md links to #%s, but no heading slugifies to that: the link is dead on the page.\n"+
			"Either write the section the link promises or point the link at one that exists.", anchor)
	}
}

// TestSpecTenListsEveryShippedStdModule compares the module table in chapter 10
// with the files under std/. The chapter says "the modules currently shipped
// are", so the table is a claim about the tree: a module that ships and is not
// listed is documentation a reader cannot find, and a listed module that does not
// exist is an import that fails.
func TestSpecTenListsEveryShippedStdModule(t *testing.T) {
	root := repoRoot(t)
	onDisk := map[string]bool{}
	err := filepath.WalkDir(filepath.Join(root, "std"), func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".kova") {
			return nil
		}
		rel, err := filepath.Rel(filepath.Join(root, "std"), path)
		if err != nil {
			return err
		}
		rel = strings.TrimSuffix(filepath.ToSlash(rel), ".kova")
		// <dir>/mod.kova is the module <dir>, not a module named "mod".
		if rel == "mod" {
			return nil
		}
		rel = strings.TrimSuffix(rel, "/mod")
		onDisk["std::"+strings.ReplaceAll(rel, "/", "::")] = true
		return nil
	})
	if err != nil {
		t.Fatalf("walk std/: %v", err)
	}
	// The runtime is compiled into programs, it is not imported by name.
	for name := range onDisk {
		if strings.HasPrefix(name, "std::runtime::") {
			delete(onDisk, name)
		}
	}
	if len(onDisk) == 0 {
		t.Fatal("no standard-library modules found under std/")
	}

	spec, err := os.ReadFile(filepath.Join(root, "spec", "10-standard-library.md"))
	if err != nil {
		t.Fatalf("read spec/10-standard-library.md: %v", err)
	}
	// Only the "modules currently shipped" table is compared. Prose elsewhere
	// names modules that deliberately do NOT ship (`std::env`, `std::process`,
	// `std::time`, `std::math` -- §9), and a reader relies on finding those
	// there, so those mentions must not be read as table rows.
	table := specTableAfter(t, string(spec), "The modules currently shipped are:")
	listed := map[string]bool{}
	for _, m := range regexp.MustCompile("`(std::[a-z0-9_:]+)`").FindAllStringSubmatch(table, -1) {
		listed[m[1]] = true
	}
	if len(listed) == 0 {
		t.Fatal("chapter 10's shipped-module table names no modules: the parse is wrong, so this test proves nothing")
	}

	var missing, phantom []string
	for name := range onDisk {
		if !listed[name] {
			missing = append(missing, name)
		}
	}
	for name := range listed {
		if !onDisk[name] {
			phantom = append(phantom, name)
		}
	}
	sort.Strings(missing)
	sort.Strings(phantom)
	for _, name := range missing {
		t.Errorf("spec/10-standard-library.md never mentions %s, which ships under std/.\n"+
			"A shipped module that no chapter describes is a module a reader cannot find.", name)
	}
	for _, name := range phantom {
		t.Errorf("spec/10-standard-library.md mentions %s, which is not a module under std/.", name)
	}
}

// TestSpecHasNoRetiredCRuntimeSpellings closes the other half of the README guard
// across the normative chapters. The runtime is Kova source in std/runtime/ and
// the C runtime is deleted, so a chapter that still offers `--no-runtime`, still
// documents `$KOVA_RUNTIME` / `$KOVA_RUNTIME_DIR`, still compiles
// `runtime/kova.c`, or still points at `runtime/kova.h` describes a compiler that
// does not exist. Chapters 07 and 09 are allowed to *name* the retired borrow
// codes and the retired runtime in order to record that they are gone, which is
// why the banned strings are the ones that present these things as present.
//
// The list is what the first version of this test got wrong: it banned the
// *flags and steps* of the C runtime but not the file itself, so chapter 07 went
// on attributing the collector to `runtime/kova.c` and chapter 00 went on drawing
// the C runtime in its pipeline, both green. A claim about which file implements
// what is a spelling like any other.
func TestSpecHasNoRetiredCRuntimeSpellings(t *testing.T) {
	root := repoRoot(t)
	chapters, err := filepath.Glob(filepath.Join(root, "spec", "*.md"))
	if err != nil {
		t.Fatalf("glob spec/: %v", err)
	}
	if len(chapters) < 12 {
		t.Fatalf("found %d spec chapters, expected at least 12", len(chapters))
	}
	banned := []string{
		"`--no-runtime`",
		"| `KOVA_RUNTIME` |",
		"| `KOVA_RUNTIME_DIR` |",
		"Compile the C runtime",
		"`runtime/kova.c`",
		"`runtime/kova.h`",
		"`libkova.a`",
		"a C compiler for the runtime",
		"+ C runtime", // the pipeline ends at libc, not at a C archive
		// The memory model is reference counting plus a cycle collector, and the
		// collector is exact: no chapter may tell a reader it scans the stack.
		"conservatively scans the stack",
		"is conservative",
	}
	for _, path := range chapters {
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		text := string(body)
		rel, _ := filepath.Rel(root, path)
		for _, claim := range banned {
			if strings.Contains(text, claim) {
				t.Errorf("%s still contains %q.\n\n"+
					"The C runtime was ported to std/runtime/*.kova and is emitted into the program's "+
					"own module (chapter 08 §5.1), and reclamation is reference counting with an exact "+
					"cycle collector (chapter 07 §7), so a normative chapter that offers a flag, an "+
					"override, a build step or a file for the C runtime -- or that describes a "+
					"conservative scan -- describes a compiler that cannot exist.", rel, claim)
			}
		}
	}
}

// TestSpecSevenStatesReclamationIsExact is the positive half of the ban above. A
// guard that only forbids the wrong sentence passes just as happily on a chapter
// that has been emptied of the right one, and the exactness of reclamation is the
// property a reader has to be able to rely on: the old "the collector is
// conservative, so unreachable objects may survive" limit contradicted it, and
// deleting the contradiction is not the same as stating the rule.
func TestSpecSevenStatesReclamationIsExact(t *testing.T) {
	root := repoRoot(t)
	body, err := os.ReadFile(filepath.Join(root, "spec", "07-memory.md"))
	if err != nil {
		t.Fatalf("read spec/07-memory.md: %v", err)
	}
	text := string(body)
	for _, need := range []string{
		"Reclamation is **reference counting**",
		"exact, not conservative",
		"`kova_retain`",
		"`kova_release`",
		"Trial deletion",
	} {
		if !strings.Contains(text, need) {
			t.Errorf("spec/07-memory.md never states %q.\n\n"+
				"Chapter 07 is where the memory model is defined; it has to say that an object is "+
				"freed at its last owner, that the collector is a cycle collector rather than a "+
				"conservative one, and which calls move the count.", need)
		}
	}
}

// TestSpecChaptersDoNotCiteMissingPaths fails when a chapter cites a repository
// path that is not there. Both defects that motivated this file were of that
// kind -- chapter 07's evidence list pointed at `runtime/kova.c` for a month
// after the file was deleted, and chapter 11's toolchain row named a test file
// that never existed -- and neither is visible to a reader who does not go
// looking. Wildcards (`std/runtime/*.kova`) and ellipses are skipped because they
// deliberately name a family rather than a file, and `scripts/bootstrap.sh` is
// allowed because chapter 11 explicitly records it as not written yet.
func TestSpecChaptersDoNotCiteMissingPaths(t *testing.T) {
	root := repoRoot(t)
	chapters, err := filepath.Glob(filepath.Join(root, "spec", "*.md"))
	if err != nil {
		t.Fatalf("glob spec/: %v", err)
	}
	// Cited as absent on purpose: the bootstrap script the hosted stages need.
	absentByDesign := map[string]bool{"scripts/bootstrap.sh": true}
	// `runtime/` is cited only to say it no longer exists (chapter 08 §5.1).
	absentByDesign["runtime/"] = true

	cite := regexp.MustCompile("`((?:pkg|cmd|std|tests|scripts|compiler|examples|runtime|spec)/[A-Za-z0-9_./-]*)`")
	checked := 0
	for _, path := range chapters {
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		text := string(body)
		rel, _ := filepath.Rel(root, path)
		for _, m := range cite.FindAllStringSubmatch(text, -1) {
			cited := m[1]
			if strings.ContainsAny(cited, "*") || strings.Contains(cited, "...") || absentByDesign[cited] {
				continue
			}
			checked++
			if pathExists(root, cited) {
				continue
			}
			line := strings.Count(text[:strings.Index(text, "`"+cited+"`")], "\n") + 1
			t.Errorf("%s:%d cites `%s`, which does not exist in the tree.\n\n"+
				"A citation is a claim about where something is; if the file moved, name where it "+
				"moved to, and if it was deleted, say so rather than pointing at the hole.", rel, line, cited)
		}
	}
	if checked < 20 {
		t.Fatalf("only %d path citations parsed from spec/: the parse is wrong, so this test proves nothing", checked)
	}
}

// TestSpecNineRegistryTablesMatchTheCodeRegistry compares chapter 09's two count
// tables with the registry itself. The chapter is the one page a user reads to
// find out whether a code exists, and both of its tables were wrong in the same
// way: they still counted the seven retired `E-BORROW-*` codes, so the appendix
// claimed 349 codes / 342 errors while `pkg/diagnostics/codes.go` declares 342
// codes / 335 errors. An area that has been retired is exactly the case a count
// table cannot get right by hand, so the counts are derived from the source here
// instead.
func TestSpecNineRegistryTablesMatchTheCodeRegistry(t *testing.T) {
	root := repoRoot(t)
	src, err := os.ReadFile(filepath.Join(root, "pkg", "diagnostics", "codes.go"))
	if err != nil {
		t.Fatalf("read pkg/diagnostics/codes.go: %v", err)
	}
	// One line per declared code: `<Name> Code = "E-AREA-..."`.
	decl := regexp.MustCompile(`(?m)^\s*[A-Za-z0-9_]+\s+Code = "([EW])-([A-Z0-9]+)-`)
	errs := map[string]int{}
	warns := map[string]int{}
	for _, m := range decl.FindAllStringSubmatch(string(src), -1) {
		if m[1] == "E" {
			errs[m[2]]++
		} else {
			warns[m[2]]++
		}
	}
	totalErr, totalWarn := 0, 0
	for _, n := range errs {
		totalErr += n
	}
	for _, n := range warns {
		totalWarn += n
	}
	if totalErr < 100 {
		t.Fatalf("parsed only %d error codes from codes.go: the parse is wrong, so this test proves nothing", totalErr)
	}

	body, err := os.ReadFile(filepath.Join(root, "spec", "09-diagnostics.md"))
	if err != nil {
		t.Fatalf("read spec/09-diagnostics.md: %v", err)
	}
	doc := string(body)

	// §5.3: | `AREA` | scope | codes |
	areaRow := regexp.MustCompile("(?m)^\\| `([A-Z0-9]+)` \\| [^|]*\\| (\\d+) \\|$")
	listed := map[string]bool{}
	for _, m := range areaRow.FindAllStringSubmatch(doc, -1) {
		area := m[1]
		want := 0
		if n, err := strconv.Atoi(m[2]); err == nil {
			want = n
		}
		listed[area] = true
		if got := errs[area] + warns[area]; got != want {
			t.Errorf("chapter 09 §5.3 says area %s has %d code(s); pkg/diagnostics/codes.go declares %d.\n"+
				"A count in the areas table is a claim about the registry, and a retired area has none.",
				area, want, got)
		}
	}
	for area := range errs {
		if !listed[area] {
			t.Errorf("chapter 09 §5.3 has no row for area %s, which the registry declares.", area)
		}
	}
	if len(listed) < 20 {
		t.Fatalf("parsed only %d area rows from §5.3: the parse is wrong, so this test proves nothing", len(listed))
	}

	// Appendix A: | AREA — title | codes | errors | warnings |
	appendixRow := regexp.MustCompile("(?m)^\\| ([A-Z0-9]+) — [^|]*\\| (\\d+) \\| (\\d+) \\| (\\d+) \\|$")
	for _, m := range appendixRow.FindAllStringSubmatch(doc, -1) {
		area := m[1]
		var want [3]int
		for i := range want {
			want[i], _ = strconv.Atoi(m[i+2])
		}
		got := [3]int{errs[area] + warns[area], errs[area], warns[area]}
		if got != want {
			t.Errorf("appendix A says %s has %d codes (%d error, %d warning); pkg/diagnostics/codes.go declares %d (%d error, %d warning).",
				area, want[0], want[1], want[2], got[0], got[1], got[2])
		}
	}
	totalRow := regexp.MustCompile(`\*\*Total\*\* \| \*\*(\d+)\*\* \| \*\*(\d+)\*\* \| \*\*(\d+)\*\*`)
	m := totalRow.FindStringSubmatch(doc)
	if m == nil {
		t.Fatal("appendix A has no **Total** row; the chapter's registry claim cannot be checked")
	}
	var want [3]int
	for i := range want {
		want[i], _ = strconv.Atoi(m[i+1])
	}
	got := [3]int{totalErr + totalWarn, totalErr, totalWarn}
	if got != want {
		t.Errorf("appendix A's total is %d codes (%d error, %d warning); pkg/diagnostics/codes.go declares %d (%d error, %d warning).",
			want[0], want[1], want[2], got[0], got[1], got[2])
	}

	// The counts above are necessary and not sufficient. A per-area summary row
	// and the section that lists the area's codes are written independently, so a
	// section can be one row short while its count is right -- which is how
	// `E-TYPE-046` shipped: registered in pkg/diagnostics/codes.go, counted in
	// A.30's summary row (TYPE 45) and in the total (350), and absent from A.30
	// itself, whose last row was `E-TYPE-045`. A reader who looked the new code up
	// in what the appendix calls "the complete set of registered codes" found
	// nothing, and every count in the chapter still matched. So compare the names
	// in both directions: a registered code with no row, and a row that names no
	// registered code.
	//
	// The retired `E-BORROW-*` numbers are the one legitimate exception, and they
	// are structurally distinct: A.4 lists them in a two-column table
	// (`| Retired code | Former condition |`) with no severity, because they are
	// reserved rather than registered. A retired number that reappeared as an
	// active row, or a registered code that somehow landed in A.4, is an error in
	// either direction.
	registered := map[string]bool{}
	codeName := regexp.MustCompile(`Code = "([EW]-[A-Z0-9]+-[A-Z0-9]+(?:-[A-Z0-9]+)*)"`)
	for _, m := range codeName.FindAllStringSubmatch(string(src), -1) {
		registered[m[1]] = true
	}
	if len(registered) < 100 {
		t.Fatalf("parsed only %d code names from codes.go: the parse is wrong, so this test proves nothing", len(registered))
	}
	appendixAt := strings.Index(doc, "## Appendix A.")
	if appendixAt < 0 {
		t.Fatal("spec/09-diagnostics.md has no `## Appendix A.` heading, so the appendix's completeness claim cannot be checked")
	}
	appendix := doc[appendixAt:]
	// A row's code is the first cell of a table line: `| `E-CALL-001` | error | ...`.
	appendixRowCode := regexp.MustCompile("(?m)^\\| `([EW]-[A-Z0-9]+-[A-Z0-9]+(?:-[A-Z0-9]+)*)` \\|")
	listedByName := map[string]bool{}
	for _, m := range appendixRowCode.FindAllStringSubmatch(appendix, -1) {
		listedByName[m[1]] = true
	}
	if len(listedByName) < 100 {
		t.Fatalf("parsed only %d code rows from appendix A: the parse is wrong, so this test proves nothing", len(listedByName))
	}
	retired := map[string]bool{}
	retiredAt := strings.Index(appendix, "### A.4 ")
	if retiredAt < 0 {
		t.Fatal("appendix A has no `### A.4` retired-codes section; the one exemption this check allows cannot be read")
	}
	retiredSection := appendix[retiredAt:]
	if end := strings.Index(retiredSection[1:], "\n### A.5 "); end >= 0 {
		retiredSection = retiredSection[:end+1]
	}
	for _, m := range appendixRowCode.FindAllStringSubmatch(retiredSection, -1) {
		retired[m[1]] = true
	}
	if len(retired) == 0 {
		t.Fatal("A.4 lists no retired codes: the parse is wrong, so the exemption this check allows is unchecked")
	}

	var missing, extra []string
	for code := range registered {
		if !listedByName[code] {
			missing = append(missing, code)
		}
	}
	for code := range listedByName {
		if !registered[code] && !retired[code] {
			extra = append(extra, code)
		}
	}
	sort.Strings(missing)
	sort.Strings(extra)
	if len(missing) > 0 {
		t.Errorf("appendix A does not list %d registered code(s): %s.\n\n"+
			"Appendix A is the chapter's complete registry, and its summary rows are written "+
			"separately from the per-area sections, so a count can agree while a section is a row "+
			"short. Add the missing row (with the registered summary as its condition), or retire "+
			"the code in A.4 if it is no longer emitted.",
			len(missing), strings.Join(missing, ", "))
	}
	if len(extra) > 0 {
		t.Errorf("appendix A lists %d code(s) that pkg/diagnostics/codes.go does not declare: %s.\n\n"+
			"Either the code was removed from the registry and its row outlived it, or the row's "+
			"spelling drifted from the registry's. A retired number belongs in A.4, in the "+
			"two-column form that carries no severity.",
			len(extra), strings.Join(extra, ", "))
	}
	for code := range retired {
		if registered[code] {
			t.Errorf("%s is listed as retired in A.4 but pkg/diagnostics/codes.go still declares it.\n\n"+
				"A retired code is never reused (chapter 00), so a code cannot be both reserved and live.",
				code)
		}
	}
}

// pathExists accepts the three spellings a chapter uses for a fixture: the path
// itself, the path with the .kova suffix a fixture file carries, and a fixture
// directory's main.kova.
func pathExists(root, cited string) bool {
	base := filepath.Join(root, filepath.FromSlash(cited))
	if _, err := os.Stat(base); err == nil {
		return true
	}
	if _, err := os.Stat(base + ".kova"); err == nil {
		return true
	}
	if _, err := os.Stat(filepath.Join(base, "main.kova")); err == nil {
		return true
	}
	return false
}

// TestSpecElevenRecordsStageZeroAsBootstrap pins chapter 11's statement about the
// compiler it describes: every conformance table in it is measured against the Go
// compiler, which is a bootstrap, so the chapter has to say so -- including that
// the hosted stages do not exist yet. Without that, a reader takes "the reference
// implementation" to mean a self-hosted compiler, and every "Complete" in §5 for
// a self-hosting claim.
func TestSpecElevenRecordsStageZeroAsBootstrap(t *testing.T) {
	root := repoRoot(t)
	body, err := os.ReadFile(filepath.Join(root, "spec", "11-conformance.md"))
	if err != nil {
		t.Fatalf("read spec/11-conformance.md: %v", err)
	}
	text := string(body)
	for _, need := range []string{
		"stage-0", // the Go compiler is named
		"stage-1", // and the hosted stages it will produce
		"stage-2",
		"bootstrap",            // and that stage-0 is one, not the goal
		"scripts/bootstrap.sh", // and what does not exist yet
		"compiler/PARITY.md",
		"compiler/PARITY-SEMA.md",
	} {
		if !strings.Contains(text, need) {
			t.Errorf("spec/11-conformance.md never mentions %q.\n\n"+
				"The chapter describes the Go compiler as *the* reference implementation; it has to "+
				"record that stage-0 is a bootstrap, name the parity contracts that govern a hosted "+
				"compiler, and say which parts of the bootstrap do not exist yet.", need)
		}
	}
}

// specTableAfter returns the markdown table that follows the paragraph starting
// with marker, up to the first blank line after it. It is how a chapter's
// "the modules currently shipped are:" claim is read as a set of rows rather
// than as a bag of mentions.
func specTableAfter(t *testing.T, spec, marker string) string {
	t.Helper()
	i := strings.Index(spec, marker)
	if i < 0 {
		t.Fatalf("spec chapter has no %q paragraph", marker)
	}
	var b strings.Builder
	started := false
	for _, line := range strings.Split(spec[i+len(marker):], "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "|") {
			started = true
			b.WriteString(line)
			b.WriteString("\n")
			continue
		}
		if started {
			break
		}
	}
	if !started {
		t.Fatalf("no table follows the %q paragraph", marker)
	}
	return b.String()
}

// slug mirrors GitHub's heading anchor: lowercase, punctuation and inline markup
// dropped, spaces to hyphens. It is deliberately the simple version -- README's
// headings use no duplicate names and no manual `{#id}` anchors, so a simpler
// rule would agree anyway, and a wrong rule fails loudly above rather than
// silently passing.
func slug(heading string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(heading) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		case r == ' ':
			b.WriteRune('-')
		}
	}
	return b.String()
}
