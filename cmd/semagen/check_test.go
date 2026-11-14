// The freshness guard for the generated name tables.
//
// compiler/sema_names.kova holds the two answers compiler/sema.kova cannot
// derive from the file it is reading: is this bare name stage-0's builtin
// dispatch, and is it in the standard library's public surface. The tables it
// replaced were hand-written and had drifted in both directions at once -- it
// listed 33 std names while missing about a hundred real ones (malloc,
// kova_str_concat, gc_alloc, __read, __errno_location, ...) and still carried
// `len_bytes`, which no std file declares. Its comment pointed at a
// pkg/harness/sema_std_surface_test.go that does not exist, so nothing was
// watching.
//
// These tests are the watcher. `go test ./...` (what `make test` and CI run)
// fails if the committed table is not byte-identical to what the generator
// derives from the tree, and the drift tests below pin the two halves that
// actually rotted so a future refactor cannot quietly drop either one again.
package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/modloader"
)

// repoRoot returns the directory holding go.mod, which is the working directory
// the generator's relative source paths (pkg/sema/checker_calls.go, compiler/)
// assume.
func repoRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	return filepath.Dir(filepath.Dir(filepath.Dir(file)))
}

// generatedAt runs the generator in-process from the repository root and
// returns the content it would write, keyed by base name.
func generatedAt(t *testing.T) map[string]string {
	t.Helper()
	t.Chdir(repoRoot(t))
	files, _, err := outputFiles()
	if err != nil {
		t.Fatalf("generating from the current tree: %v", err)
	}
	if len(files) != len(generatedFiles) {
		t.Fatalf("generator produced %d files, want %d", len(files), len(generatedFiles))
	}
	return files
}

// tableNames extracts the names one generated function compares against. It
// reads the generated text rather than the generator's internal sets, so the
// assertions below describe the file the Kova compiler actually compiles.
func tableNames(t *testing.T, content, fn string) map[string]bool {
	t.Helper()
	sig := "pub fn " + fn + "(n: &str) -> bool {"
	start := strings.Index(content, sig)
	if start < 0 {
		t.Fatalf("the generated file has no %q", sig)
	}
	rest := content[start+len(sig):]
	if end := strings.Index(rest, "\n}\n"); end >= 0 {
		rest = rest[:end]
	} else {
		t.Fatalf("%s is not closed by a top-level `}`", fn)
	}
	out := map[string]bool{}
	for _, m := range regexp.MustCompile(`same\(n, "([^"]+)"\)`).FindAllStringSubmatch(rest, -1) {
		out[m[1]] = true
	}
	if len(out) == 0 {
		t.Fatalf("%s compares no names; the generated table is empty", fn)
	}
	return out
}

// TestCommittedTableIsUpToDate is the guard: the committed table in compiler/
// must be exactly what the generator derives from stage-0's dispatch and the
// std tree.
func TestCommittedTableIsUpToDate(t *testing.T) {
	files := generatedAt(t)
	report := checkStale(filepath.Join(repoRoot(t), "compiler"), files)
	if report != "" {
		t.Fatalf("the committed name table is out of date with the sources it is generated from:\n%s", report)
	}
}

// TestStaleReportNamesTheEntry pins the message itself, because a guard that
// fails without saying which entry moved only relocates the investigation.
func TestStaleReportNamesTheEntry(t *testing.T) {
	files := generatedAt(t)

	// The shape of every real drift: the committed file has one name the tree
	// no longer produces (or an old name it has since renamed).
	dir := t.TempDir()
	stale := strings.Replace(files[generatedFile],
		`    if same(n, "gc_alloc") {`, `    if same(n, "gc_alloc_old") {`, 1)
	if stale == files[generatedFile] {
		t.Fatal("the mutation did not change the generated text; the test is no longer testing anything")
	}
	if err := os.WriteFile(filepath.Join(dir, generatedFile), []byte(stale), 0o644); err != nil {
		t.Fatal(err)
	}

	report := checkStale(dir, files)
	if report == "" {
		t.Fatal("a stale table was reported as up to date")
	}
	if !strings.Contains(report, "gc_alloc") {
		t.Fatalf("the staleness report does not name the drifted entry:\n%s", report)
	}
	if !strings.Contains(report, "go run ./cmd/semagen") {
		t.Fatalf("the staleness report does not say how to fix it:\n%s", report)
	}
}

// TestMissingTableIsReported covers the other half of the guard: a table that
// is absent entirely must fail too, since that is what "the generator was never
// wired up" looks like.
func TestMissingTableIsReported(t *testing.T) {
	files := generatedAt(t)
	report := checkStale(t.TempDir(), files)
	if !strings.Contains(report, "missing") {
		t.Fatalf("an absent table was not reported as missing:\n%s", report)
	}
}

// TestStdSurfaceIncludesTheRuntimePrelude pins the half of the surface the
// hand-written table never had. std/runtime/*.kova is the prelude pkg/sema
// analyzes alongside the user's program, so its names resolve bare; a generator
// that only walked std/ one level deep, or skipped the embedded runtime
// sources, would silently lose them -- which is precisely the historical bug.
func TestStdSurfaceIncludesTheRuntimePrelude(t *testing.T) {
	names := tableNames(t, generatedAt(t)[generatedFile], "is_std")
	for _, want := range []string{
		"malloc",          // allocator, declared in the runtime prelude
		"gc_alloc",        // GC entry point
		"kova_str_concat", // the ABI helper the std string ops call
		"__read",          // a libc extern the runtime declares
		"__errno_location",
	} {
		if !names[want] {
			t.Errorf("is_std does not accept %q, which the runtime prelude declares; "+
				"the std surface was derived without std/runtime", want)
		}
	}
}

// TestStdSurfaceDropsUndeclaredNames pins the other direction: the old table
// carried `len_bytes`, which no std file declares (the real name is byte_len),
// so accepting it meant a call to a function that does not exist analyzed
// cleanly.
func TestStdSurfaceDropsUndeclaredNames(t *testing.T) {
	names := tableNames(t, generatedAt(t)[generatedFile], "is_std")
	if names["len_bytes"] {
		t.Error("is_std accepts \"len_bytes\", which no std file declares")
	}
}

// TestEveryStdNameIsDeclared re-derives the surface by a method the generator
// does not use: a textual scan for `pub fn` declarations across the std tree.
// Two independent extractions agreeing is the check the deleted comment
// promised, and it catches a generator that parses but mis-collects.
func TestEveryStdNameIsDeclared(t *testing.T) {
	names := tableNames(t, generatedAt(t)[generatedFile], "is_std")
	declared := declaredStdFunctions(t)

	var missing []string
	for name := range names {
		if !declared[name] {
			missing = append(missing, name)
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Fatalf("is_std accepts %d name(s) no std file declares: %s",
			len(missing), strings.Join(missing, ", "))
	}
}

// declaredStdFunctions textually collects every `pub fn` name under the std
// tree the compiler analyzes.
func declaredStdFunctions(t *testing.T) map[string]bool {
	t.Helper()
	runtimePaths, err := modloader.RuntimeSources()
	if err != nil {
		t.Fatalf("locating the Kova runtime sources: %v", err)
	}
	root := filepath.Dir(filepath.Dir(runtimePaths[0]))

	decl := regexp.MustCompile(`^pub (?:extern "C" )?fn ([A-Za-z_][A-Za-z0-9_]*)`)
	out := map[string]bool{}
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(p, ".kova") {
			return nil
		}
		body, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		for _, line := range strings.Split(string(body), "\n") {
			if m := decl.FindStringSubmatch(line); m != nil {
				out[m[1]] = true
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("reading the std tree at %s: %v", root, err)
	}
	if len(out) == 0 {
		t.Fatalf("no `pub fn` found under %s; the std tree moved", root)
	}
	return out
}

// TestBuiltinSurfaceCoversBothDispatchShapes pins that the extraction reads both
// shapes stage-0's checkCall uses: `switch name` case labels and
// `if name == "..."` comparisons. A generator that understood only one would
// drop half the builtins without failing, so the two are asserted separately.
func TestBuiltinSurfaceCoversBothDispatchShapes(t *testing.T) {
	names := tableNames(t, generatedAt(t)[generatedFile], "is_builtin")

	fromSwitch := []string{"print", "println", "eprint", "eprintln", "panic", "assert"}
	for _, want := range fromSwitch {
		if !names[want] {
			t.Errorf("is_builtin does not accept %q, a `switch name` case label in checkCall", want)
		}
	}
	fromComparison := []string{"len", "block_on", "spawn", "arg", "arg_count"}
	for _, want := range fromComparison {
		if !names[want] {
			t.Errorf("is_builtin does not accept %q, an `if name == ...` arm in checkCall", want)
		}
	}
}

// TestGuardedComparisonsStayOutOfTheTable pins the two comparisons the generator
// deliberately does not classify as builtins. Both are method names reached
// through a receiver (`String::new`, `from_utf8`), so a bare call to them is not
// a builtin and accepting them would hide a real typo. The generator reports
// them as notes; this test is what makes the decision durable.
func TestGuardedComparisonsStayOutOfTheTable(t *testing.T) {
	names := tableNames(t, generatedAt(t)[generatedFile], "is_builtin")
	for _, want := range []string{"new", "from_utf8"} {
		if names[want] {
			t.Errorf("is_builtin accepts %q, whose comparison in checkCall is guarded "+
				"by another condition and so is not a bare builtin", want)
		}
	}
}
