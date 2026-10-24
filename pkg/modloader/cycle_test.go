package modloader

// Tests for import-cycle detection.
//
// These tests double as the regression guard for the compiler *hanging*: before
// the explicit load states and the active import stack were added, every case
// below except the valid ones recursed until the process ran out of memory, so
// a broken implementation does not merely fail here, it never returns (and is
// caught by `go test`'s timeout).

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// loadCrate writes the given files (keyed by relative path) into a fresh temp
// directory, loads entryFile and returns the loader so tests can inspect both
// the diagnostics and the resulting load states.
func loadCrate(t *testing.T, entryFile string, files map[string]string) (*Loader, []*LoadedModule, error) {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		writeFile(t, filepath.Join(dir, name), content)
	}
	bag := diagnostics.NewBag()
	loader := New(dir, bag)
	mods, err := loader.Load(filepath.Join(dir, entryFile))
	return loader, mods, err
}

// messages returns every diagnostic message, in order.
func messages(bag *diagnostics.Bag) []string {
	var out []string
	for _, d := range bag.All() {
		out = append(out, d.Message)
	}
	return out
}

func requireNoErrors(t *testing.T, bag *diagnostics.Bag) {
	t.Helper()
	if bag.HasErrors() {
		t.Fatalf("expected no errors, got: %v", messages(bag))
	}
}

// requireSingleCycleError asserts the bag holds exactly one cycle error and
// returns the chain exactly as it is presented to the user.
func requireSingleCycleError(t *testing.T, bag *diagnostics.Bag, wantChain string) diagnostics.Diagnostic {
	t.Helper()
	errs := bag.Errors()
	if len(errs) != 1 {
		t.Fatalf("expected exactly 1 error, got %d: %v", len(errs), messages(bag))
	}
	d := errs[0]
	want := "import cycle detected: " + wantChain
	if d.Message != want {
		t.Errorf("diagnostic message =\n  %q\nwant\n  %q", d.Message, want)
	}
	if !strings.Contains(d.Message, " -> ") {
		t.Errorf("cycle diagnostic must name the chain, got %q", d.Message)
	}
	return d
}

// TestLoadDirectSelfCycle covers `a.kova` containing `mod a;`, which resolves
// back to a.kova itself.
func TestLoadDirectSelfCycle(t *testing.T) {
	loader, mods, err := loadCrate(t, "main.kova", map[string]string{
		"main.kova": "mod a;\nfn main() { println(\"hi\"); }\n",
		"a.kova":    "mod a;\npub fn fa() -> i32 { return 1; }\n",
	})
	if err != nil {
		t.Fatalf("Load returned error for a reported cycle: %v", err)
	}
	// main + a: the cycle is detected before a.kova is parsed a second time.
	if len(mods) != 2 {
		t.Fatalf("expected 2 modules (root + a), got %d", len(mods))
	}
	d := requireSingleCycleError(t, loader.bag, "a.kova -> a.kova")
	// The diagnostic points at the `mod a;` that closes the cycle.
	if filepath.Base(d.Span.Start.File) != "a.kova" || d.Span.Start.Line != 1 || d.Span.Start.Column != 1 {
		t.Errorf("cycle location = %s:%d:%d, want a.kova:1:1",
			d.Span.Start.File, d.Span.Start.Line, d.Span.Start.Column)
	}
	for _, path := range []string{"", "a"} {
		if got := loader.State(path); got != Failed {
			t.Errorf("State(%q) = %v, want failed (a cycle must not leave a module loaded)", path, got)
		}
	}
}

// TestLoadIndirectTwoModuleCycle covers main -> a -> b -> a.
func TestLoadIndirectTwoModuleCycle(t *testing.T) {
	loader, mods, err := loadCrate(t, "main.kova", map[string]string{
		"main.kova": "mod a;\nfn main() { println(\"hi\"); }\n",
		"a.kova":    "mod b;\npub fn fa() -> i32 { return 1; }\n",
		"b.kova":    "mod a;\npub fn fb() -> i32 { return 2; }\n",
	})
	if err != nil {
		t.Fatalf("Load returned error for a reported cycle: %v", err)
	}
	if len(mods) != 3 {
		t.Fatalf("expected 3 modules (root, a, b), got %d: %+v", len(mods), mods)
	}
	// b.kova is the file that imports the file already on the stack, so its
	// `mod a;` is where the error is reported.
	d := requireSingleCycleError(t, loader.bag, "a.kova -> b.kova -> a.kova")
	if filepath.Base(d.Span.Start.File) != "b.kova" {
		t.Errorf("cycle reported in %s, want b.kova", d.Span.Start.File)
	}
	// Every file lives at the crate root, so each module path is its own name:
	// a.kova is "a", b.kova is "b". The module path is derived from the file's
	// location (see modulePathForFile), not from the importing module, so the
	// cycle is reached at "b" rather than at a declaration-nested "a::b".
	if got := loader.State("b"); got != Failed {
		t.Errorf("State(\"b\") = %v, want failed", got)
	}
}

// TestLoadThreeModuleCycle covers main -> a -> b -> c -> a.
func TestLoadThreeModuleCycle(t *testing.T) {
	loader, mods, err := loadCrate(t, "main.kova", map[string]string{
		"main.kova": "mod a;\nfn main() { println(\"hi\"); }\n",
		"a.kova":    "mod b;\npub fn fa() -> i32 { return 1; }\n",
		"b.kova":    "mod c;\npub fn fb() -> i32 { return 2; }\n",
		"c.kova":    "mod a;\npub fn fc() -> i32 { return 3; }\n",
	})
	if err != nil {
		t.Fatalf("Load returned error for a reported cycle: %v", err)
	}
	if len(mods) != 4 {
		t.Fatalf("expected 4 modules (root, a, b, c), got %d", len(mods))
	}
	requireSingleCycleError(t, loader.bag, "a.kova -> b.kova -> c.kova -> a.kova")
}

// TestLoadSelfCycleInNestedModule covers a self-cycle below a directory module
// (`sub/mod.kova` -> `sub/helper.kova` -> `sub/helper.kova`), which exercises the
// cycle chain rendering for files in subdirectories.
func TestLoadSelfCycleInNestedModule(t *testing.T) {
	loader, mods, err := loadCrate(t, "main.kova", map[string]string{
		"main.kova":       "mod sub;\nfn main() { println(\"hi\"); }\n",
		"sub/mod.kova":    "mod helper;\npub fn sub_fn() -> i32 { return 1; }\n",
		"sub/helper.kova": "mod helper;\npub fn helper() -> i32 { return 2; }\n",
	})
	if err != nil {
		t.Fatalf("Load returned error for a reported cycle: %v", err)
	}
	if len(mods) != 3 {
		t.Fatalf("expected 3 modules (root, sub, sub::helper), got %d", len(mods))
	}
	d := requireSingleCycleError(t, loader.bag, "sub/helper.kova -> sub/helper.kova")
	if !strings.HasSuffix(d.Span.Start.File, filepath.Join("sub", "helper.kova")) {
		t.Errorf("cycle reported in %s, want sub/helper.kova", d.Span.Start.File)
	}
	if got := loader.State("sub"); got != Failed {
		t.Errorf("State(\"sub\") = %v, want failed", got)
	}
	if got := loader.State("sub::helper"); got != Failed {
		t.Errorf("State(\"sub::helper\") = %v, want failed", got)
	}
}

// TestLoadCycleReportsExactlyOnce guards against one diagnostic per importer.
func TestLoadCycleReportsExactlyOnce(t *testing.T) {
	// Two modules import b.kova while a.kova (which b.kova imports back) is
	// still on the stack, so the same cycle is closed twice.
	loader, _, err := loadCrate(t, "main.kova", map[string]string{
		"main.kova": "mod a;\nmod x;\nfn main() { println(\"hi\"); }\n",
		"a.kova":    "mod b;\npub fn fa() -> i32 { return 1; }\n",
		"b.kova":    "mod a;\nmod x;\npub fn fb() -> i32 { return 2; }\n",
		"x.kova":    "pub fn fx() -> i32 { return 3; }\n",
	})
	if err != nil {
		t.Fatalf("Load returned error for a reported cycle: %v", err)
	}
	if errs := loader.bag.Errors(); len(errs) != 1 {
		t.Fatalf("expected 1 cycle error, got %d: %v", len(errs), messages(loader.bag))
	}
}

// TestLoadSharedDependencyIsNotACycle covers a diamond: main imports a and b,
// and both import c. c is reached twice but never while it is still loading, so
// this is valid and must not be reported as a cycle.
func TestLoadSharedDependencyIsNotACycle(t *testing.T) {
	loader, mods, err := loadCrate(t, "main.kova", map[string]string{
		"main.kova": "mod a;\nmod b;\nfn main() { println(\"hi\"); }\n",
		"a.kova":    "mod c;\npub fn fa() -> i32 { return 1; }\n",
		"b.kova":    "mod c;\npub fn fb() -> i32 { return 2; }\n",
		"c.kova":    "pub fn fc() -> i32 { return 3; }\n",
	})
	if err != nil {
		t.Fatalf("Load returned error: %v", err)
	}
	requireNoErrors(t, loader.bag)
	// c.kova is reached through two `mod c;` declarations (from a and from b)
	// but is one file, so it is loaded and registered once -- under the path its
	// location in the crate implies ("c"), not once per importer. It used to be
	// read, parsed and registered twice ("a::c" and "b::c"), which made a
	// diamond whose shared module declares a type (a trait, struct or enum)
	// fail with a spurious "duplicate type".
	if len(mods) != 4 {
		t.Fatalf("expected 4 modules (root, a, b, c), got %d", len(mods))
	}
	for _, path := range []string{"", "a", "b", "c"} {
		if got := loader.State(path); got != Loaded {
			t.Errorf("State(%q) = %v, want loaded", path, got)
		}
	}
}

// TestLoadRepeatedImportIsNotACycle covers `mod utils; mod utils;` and
// `mod utils;` in two sibling modules.
func TestLoadRepeatedImportIsNotACycle(t *testing.T) {
	loader, mods, err := loadCrate(t, "main.kova", map[string]string{
		"main.kova":  "mod utils;\nmod utils;\nmod a;\nfn main() { println(\"hi\"); }\n",
		"utils.kova": "pub fn helper() -> i32 { return 42; }\n",
		"a.kova":     "pub fn fa() -> i32 { return 1; }\n",
	})
	if err != nil {
		t.Fatalf("Load returned error: %v", err)
	}
	requireNoErrors(t, loader.bag)
	if len(mods) != 3 {
		t.Fatalf("expected 3 modules (root, utils, a), got %d", len(mods))
	}
	if got := loader.State("utils"); got != Loaded {
		t.Errorf("State(\"utils\") = %v, want loaded", got)
	}
}

// TestLoadNestedModulesAreAllLoaded is the positive control: a valid module
// tree must end up fully Loaded.
func TestLoadNestedModulesAreAllLoaded(t *testing.T) {
	loader, mods, err := loadCrate(t, "main.kova", map[string]string{
		"main.kova":     "mod a;\nmod math;\nfn main() { println(\"hi\"); }\n",
		"a.kova":        "mod b;\npub fn fa() -> i32 { return 1; }\n",
		"b.kova":        "pub fn fb() -> i32 { return 2; }\n",
		"math/mod.kova": "pub fn add(a: i32, b: i32) -> i32 { return a + b; }\n",
	})
	if err != nil {
		t.Fatalf("Load returned error: %v", err)
	}
	requireNoErrors(t, loader.bag)
	if len(mods) != 4 {
		t.Fatalf("expected 4 modules, got %d", len(mods))
	}
	// a.kova and b.kova are both at the crate root, so their module paths are
	// "a" and "b" (derived from the file location), and math/mod.kova is the
	// directory module "math".
	for _, path := range []string{"", "a", "b", "math"} {
		if got := loader.State(path); got != Loaded {
			t.Errorf("State(%q) = %v, want loaded", path, got)
		}
	}
}

// TestLoadUnreadableChildMarksParentFailed checks the "never mark a partially
// loaded module as Loaded" rule for a failure that is not a cycle: the parent
// finished parsing, but one of its imports is unreadable, so it must not be
// reported as loaded.
func TestLoadUnreadableChildMarksParentFailed(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "main.kova"), "mod a;\nfn main() { println(\"hi\"); }\n")
	writeFile(t, filepath.Join(dir, "a.kova"), "mod bad;\npub fn fa() -> i32 { return 1; }\n")
	// A directory named `bad.kova` passes the existence check but cannot be
	// read as a source file, which is what a real I/O failure looks like.
	if err := os.Mkdir(filepath.Join(dir, "bad.kova"), 0755); err != nil {
		t.Fatal(err)
	}
	bag := diagnostics.NewBag()
	loader := New(dir, bag)
	if _, err := loader.Load(filepath.Join(dir, "main.kova")); err != nil {
		t.Fatalf("Load returned error: %v", err)
	}
	if !bag.HasErrors() {
		t.Fatalf("expected a diagnostic for the unreadable module, got none")
	}
	if got := loader.State("a"); got == Loaded {
		t.Errorf("State(\"a\") = loaded, but its import failed")
	}
	if got := loader.State(""); got == Loaded {
		t.Errorf("State(root) = loaded, but a module it imports failed")
	}
	// The failure is reported once, at the first importer.
	if errs := bag.Errors(); len(errs) != 1 {
		t.Fatalf("expected 1 error, got %d: %v", len(errs), messages(bag))
	}
}

// TestLoadCycleUnwindsActiveStack makes sure the active import stack is empty
// again after a cycle, so a later Load on the same loader behaves normally.
func TestLoadCycleUnwindsActiveStack(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "main.kova"), "mod a;\nfn main() { println(\"hi\"); }\n")
	writeFile(t, filepath.Join(dir, "a.kova"), "mod a;\npub fn fa() -> i32 { return 1; }\n")
	writeFile(t, filepath.Join(dir, "ok.kova"), "pub fn ok() -> i32 { return 7; }\n")
	bag := diagnostics.NewBag()
	loader := New(dir, bag)
	if _, err := loader.Load(filepath.Join(dir, "main.kova")); err != nil {
		t.Fatalf("Load returned error: %v", err)
	}
	if len(loader.stack) != 0 {
		t.Fatalf("active import stack not unwound: %+v", loader.stack)
	}
	// A subsequent, independent load must still work.
	if err := loader.loadModule("ok", filepath.Join(dir, "ok.kova"), diagnostics.Span{}); err != nil {
		t.Fatalf("loading an independent module after a cycle failed: %v", err)
	}
	if got := loader.State("ok"); got != Loaded {
		t.Errorf("State(\"ok\") = %v, want loaded", got)
	}
}

// TestLoadStateString pins the state rendering used in messages.
func TestLoadStateString(t *testing.T) {
	cases := map[LoadState]string{
		Unseen:  "unseen",
		Loading: "loading",
		Loaded:  "loaded",
		Failed:  "failed",
	}
	for state, want := range cases {
		if got := state.String(); got != want {
			t.Errorf("LoadState(%d).String() = %q, want %q", int(state), got, want)
		}
	}
}

// TestCycleChainIsRelativeWithRelativeCrateDir pins the display-path rule: the
// chain must read "a.kova -> a.kova" even when the loader was constructed from a
// relative crate directory, which is what happens when a user runs
// `kova check src/main.kova`. Comparing a relative crate directory against
// absolute file paths used to fail and leak the full absolute paths into the
// diagnostic.
func TestCycleChainIsRelativeWithRelativeCrateDir(t *testing.T) {
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	// The fixture has to live under cwd for a relative crate directory to make
	// sense, so it is created there rather than in t.TempDir().
	root, err := os.MkdirTemp(".", "cycle-rel-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(root) })
	writeFile(t, filepath.Join(root, "main.kova"), "mod a;\nfn main() { println(\"hi\"); }\n")
	writeFile(t, filepath.Join(root, "a.kova"), "mod a;\npub fn fa() -> i32 { return 1; }\n")

	bag := diagnostics.NewBag()
	loader := New(root, bag) // relative crate dir, as the CLI would pass it
	if _, err := loader.Load(filepath.Join(root, "main.kova")); err != nil {
		t.Fatalf("Load returned error: %v", err)
	}
	d := requireSingleCycleError(t, bag, "a.kova -> a.kova")
	// The location may keep whatever spelling the caller used, but the chain
	// must never contain a crate-relative file as an absolute path.
	if strings.Contains(d.Message, cwd) {
		t.Errorf("cycle chain leaked an absolute path: %q", d.Message)
	}
}

// TestDisplayPathKeepsFilesOutsideTheCrate documents that a file outside the
// crate has nothing to be relative to and keeps its own path.
func TestDisplayPathKeepsFilesOutsideTheCrate(t *testing.T) {
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	loader := New("pkg/modloader", diagnostics.NewBag())
	if got := loader.displayPath(filepath.Join(cwd, "pkg", "modloader", "a.kova")); got != "a.kova" {
		t.Errorf("displayPath(inside crate) = %q, want %q", got, "a.kova")
	}
	outside := filepath.Join(cwd, "..", "elsewhere", "b.kova")
	if got := loader.displayPath(outside); got != outside {
		t.Errorf("displayPath(outside crate) = %q, want %q", got, outside)
	}
}
