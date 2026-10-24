package modloader

// Tests for import-cycle detection in the *directory-walk* entry mode.
//
// `LoadDirectory` is what `cmd/kova` falls back to when a directory argument
// has no kova.toml and no main.kova/lib.kova, and it deliberately walks the
// directory flat: it never follows a `mod` declaration. That makes it immune to
// the unbounded recursion the entry-file loader used to suffer, but it also
// meant a `mod` cycle written in this layout was accepted silently --
// `a.kova: mod b;` + `b.kova: mod a;` type-checked "successfully" while the
// same two files reached through an entry file were rejected. The tests below
// pin the fix from both sides: a cyclic walk is rejected with the same chain
// and location as entry-file mode, and the acyclic shapes that made the flat
// walk useful (a diamond, a repeated `mod`, nested directories) stay accepted.
// A `mod` whose target is outside (or missing from) the walked set is still
// never *followed* -- nothing about it is loaded -- but it is no longer ignored
// either: see TestLoadDirectoryReportsMissingModsWithoutInventingCycles.

import (
	"path/filepath"
	"testing"

	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// walkCrate writes files (keyed by path relative to the crate root) into a
// fresh temp directory and loads that directory with LoadDirectory.
func walkCrate(t *testing.T, files map[string]string) (*Loader, []*LoadedModule, error) {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		writeFile(t, filepath.Join(dir, name), content)
	}
	bag := diagnostics.NewBag()
	loader := New(dir, bag)
	mods, err := loader.LoadWalk(dir)
	return loader, mods, err
}

// TestLoadDirectoryRejectsMutualCycle is the case the goal was filed for: the
// directory holds only a.kova (`mod b;`) and b.kova (`mod a;`), so there is no
// entry file at all and the walk is the only loader involved.
func TestLoadDirectoryRejectsMutualCycle(t *testing.T) {
	loader, mods, err := walkCrate(t, map[string]string{
		"a.kova": "mod b;\npub fn fa() -> i32 { return b::fb(); }\n",
		"b.kova": "mod a;\npub fn fb() -> i32 { return 2; }\n",
	})
	if err != nil {
		t.Fatalf("LoadWalk returned error for a reported cycle: %v", err)
	}
	// The walk still reports the flat module list: both files, loaded once,
	// under their path-derived names. Cyclic or not, this mode does not
	// restructure the crate.
	if len(mods) != 2 {
		t.Fatalf("expected 2 modules (flat walk), got %d", len(mods))
	}
	paths := map[string]bool{}
	for _, m := range mods {
		paths[m.ModulePath] = true
	}
	if !paths["a"] || !paths["b"] {
		t.Errorf("module paths = %v, want the flat names \"a\" and \"b\"", paths)
	}
	d := requireSingleCycleError(t, loader.bag, "a.kova -> b.kova -> a.kova")
	// Same location as entry-file mode: the `mod a;` in b.kova that closes the
	// cycle.
	if filepath.Base(d.Span.Start.File) != "b.kova" || d.Span.Start.Line != 1 || d.Span.Start.Column != 1 {
		t.Errorf("cycle location = %s:%d:%d, want b.kova:1:1",
			d.Span.Start.File, d.Span.Start.Line, d.Span.Start.Column)
	}
	// Nothing that takes part in the cycle may be left Loaded: the crate did
	// not load successfully, it was rejected.
	for _, name := range []string{"a.kova", "b.kova"} {
		if got := loader.FileState(filepath.Join(loader.crateDir, name)); got != Failed {
			t.Errorf("FileState(%s) = %v, want failed", name, got)
		}
	}
}

// TestLoadDirectoryRejectsSelfCycle covers `a.kova` containing `mod a;`, which
// resolves back to a.kova itself.
func TestLoadDirectoryRejectsSelfCycle(t *testing.T) {
	loader, mods, err := walkCrate(t, map[string]string{
		"a.kova": "mod a;\npub fn fa() -> i32 { return a::fa(); }\n",
	})
	if err != nil {
		t.Fatalf("LoadWalk returned error for a reported cycle: %v", err)
	}
	if len(mods) != 1 {
		t.Fatalf("expected 1 module, got %d", len(mods))
	}
	d := requireSingleCycleError(t, loader.bag, "a.kova -> a.kova")
	if filepath.Base(d.Span.Start.File) != "a.kova" {
		t.Errorf("cycle reported in %s, want a.kova", d.Span.Start.File)
	}
}

// TestLoadDirectoryRejectsThreeModuleCycle covers a -> b -> c -> a.
func TestLoadDirectoryRejectsThreeModuleCycle(t *testing.T) {
	loader, _, err := walkCrate(t, map[string]string{
		"a.kova": "mod b;\npub fn fa() -> i32 { return 1; }\n",
		"b.kova": "mod c;\npub fn fb() -> i32 { return 2; }\n",
		"c.kova": "mod a;\npub fn fc() -> i32 { return 3; }\n",
	})
	if err != nil {
		t.Fatalf("LoadWalk returned error for a reported cycle: %v", err)
	}
	requireSingleCycleError(t, loader.bag, "a.kova -> b.kova -> c.kova -> a.kova")
}

// TestLoadDirectoryReportsEachCycleOnce checks the dedupe: several walked files
// reach the same cycle (a and b are the cycle; c imports b, d imports a), and
// two *disjoint* cycles must each be named exactly once.
func TestLoadDirectoryReportsEachCycleOnce(t *testing.T) {
	loader, _, err := walkCrate(t, map[string]string{
		"a.kova": "mod b;\npub fn fa() -> i32 { return 1; }\n",
		"b.kova": "mod a;\npub fn fb() -> i32 { return 2; }\n",
		"c.kova": "mod b;\npub fn fc() -> i32 { return 3; }\n",
		"d.kova": "mod a;\npub fn fd() -> i32 { return 4; }\n",
		"e.kova": "mod f;\npub fn fe() -> i32 { return 5; }\n",
		"f.kova": "mod e;\npub fn ff() -> i32 { return 6; }\n",
	})
	if err != nil {
		t.Fatalf("LoadWalk returned error for a reported cycle: %v", err)
	}
	errs := loader.bag.Errors()
	if len(errs) != 2 {
		t.Fatalf("expected exactly 2 cycle diagnostics (one per cycle), got %d: %v",
			len(errs), messages(loader.bag))
	}
	got := map[string]int{}
	for _, d := range errs {
		got[d.Message]++
	}
	for _, chain := range []string{
		"import cycle detected: a.kova -> b.kova -> a.kova",
		"import cycle detected: e.kova -> f.kova -> e.kova",
	} {
		if got[chain] != 1 {
			t.Errorf("diagnostic %q reported %d time(s), want exactly 1 (all: %v)",
				chain, got[chain], messages(loader.bag))
		}
	}
}

// TestLoadDirectoryKeepsAcyclicGraphsValid is the false-positive guard. Every
// shape here is legal and must stay legal: a diamond (a -> c, b -> c), a
// repeated `mod` declaration, a deeper chain, and a nested directory module.
func TestLoadDirectoryKeepsAcyclicGraphsValid(t *testing.T) {
	loader, mods, err := walkCrate(t, map[string]string{
		"a.kova":          "mod c;\nmod c;\npub fn fa() -> i32 { return c::fc(); }\n",
		"b.kova":          "mod c;\npub fn fb() -> i32 { return c::fc(); }\n",
		"c.kova":          "mod d;\npub fn fc() -> i32 { return d::fd(); }\n",
		"d.kova":          "pub fn fd() -> i32 { return 4; }\n",
		"sub/mod.kova":    "pub fn sub_fn() -> i32 { return 5; }\n",
		"sub/helper.kova": "pub fn helper() -> i32 { return 6; }\n",
	})
	if err != nil {
		t.Fatalf("LoadWalk returned an error for an acyclic directory: %v", err)
	}
	requireNoErrors(t, loader.bag)
	if len(mods) != 6 {
		t.Fatalf("expected 6 modules, got %d: %+v", len(mods), mods)
	}
	// Every file loaded completely, so every file state is Loaded.
	for _, rel := range []string{"a.kova", "b.kova", "c.kova", "d.kova", "sub/mod.kova", "sub/helper.kova"} {
		if got := loader.FileState(filepath.Join(loader.crateDir, rel)); got != Loaded {
			t.Errorf("FileState(%s) = %v, want loaded", rel, got)
		}
	}
}

// TestLoadDirectoryReportsMissingModsWithoutInventingCycles covers the two
// halves of the walk-mode boundary: the walk compiles exactly the files it
// found, so a `mod` that cannot be resolved is never *followed* (the walk does
// not load such a file, and it is never turned into a cycle) -- but it is still
// a broken reference, so it is reported at the `mod` declaration with the same
// "module 'x' not found" message entry-file mode produces. Before that the
// reference was silently ignored and the crate type-checked "successfully"
// (exit 0).
func TestLoadDirectoryReportsMissingModsWithoutInventingCycles(t *testing.T) {
	loader, mods, err := walkCrate(t, map[string]string{
		"a.kova": "mod nonexistent;\npub fn fa() -> i32 { return 1; }\n",
	})
	if err != nil {
		t.Fatalf("LoadWalk returned error: %v", err)
	}
	// The walked file is still a module of the crate: the walk did not follow
	// the broken import, it only reported it.
	if len(mods) != 1 {
		t.Fatalf("expected 1 module, got %d", len(mods))
	}
	errs := loader.bag.Errors()
	if len(errs) != 1 {
		t.Fatalf("expected exactly 1 diagnostic, got %d: %v", len(errs), messages(loader.bag))
	}
	const want = "module 'nonexistent' not found: no nonexistent.kova or nonexistent/mod.kova found"
	if errs[0].Message != want {
		t.Errorf("message = %q, want %q", errs[0].Message, want)
	}
	// The span points at the `mod` declaration, which is line 1 here.
	if filepath.Base(errs[0].Span.Start.File) != "a.kova" || errs[0].Span.Start.Line != 1 {
		t.Errorf("diagnostic at %s:%d, want a.kova:1",
			errs[0].Span.Start.File, errs[0].Span.Start.Line)
	}
	// Nothing here is a cycle: the file simply does not exist.
	const cyclePrefix = "import cycle detected"
	for _, msg := range messages(loader.bag) {
		if len(msg) >= len(cyclePrefix) && msg[:len(cyclePrefix)] == cyclePrefix {
			t.Errorf("unexpected cycle diagnostic: %q", msg)
		}
	}
	// A file whose import did not resolve is not reported as Loaded either.
	if state := loader.FileState(filepath.Join(loader.crateDir, "a.kova")); state == Loaded {
		t.Errorf("FileState(a.kova) = loaded, want not loaded with a missing module")
	}
}

// TestLoadDirectoryMissingDirectoryStillErrors keeps the I/O contract: a
// directory that does not exist is a Go error, not a diagnostic.
func TestLoadDirectoryMissingDirectoryStillErrors(t *testing.T) {
	bag := diagnostics.NewBag()
	if _, err := LoadDirectory(filepath.Join(t.TempDir(), "nope"), bag); err == nil {
		t.Fatal("LoadDirectory should return an error for a non-existent directory")
	}
	if bag.HasErrors() {
		t.Errorf("a missing directory is not a source-level diagnostic, got: %v", messages(bag))
	}
}
