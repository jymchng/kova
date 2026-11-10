package harness

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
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
		"`runtime/kova.h`",
		"a C compiler for the runtime",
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
					"own module (chapter 08 §5.1), so a normative chapter that offers a flag, an "+
					"override or a build step for it documents a build that cannot succeed.", rel, claim)
			}
		}
	}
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
