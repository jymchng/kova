package modloader

// Tests for standard-library resolution in the *directory-walk* entry mode.
//
// The walk (`LoadDirectory` / `LoadWalk`) is what `cmd/kova` falls back to when
// a directory argument has no kova.toml and no main.kova/lib.kova. It only ever
// parsed the files it found, so a `use std.X;` in a walked file was left to the
// type checker, which has no module named `std` in the flat module list: a
// library-style crate compiled as `./kova check <dir>` was rejected with
// `unresolved module path: std` while the identical `use std.X;` inside an
// entry file type-checked. The walk now resolves std through the entry-file
// loader's own machinery (findStdModuleFile + loadModule), and the tests below
// pin both halves of that: a std-using crate is accepted in this mode and gets
// the *same* diagnostics as entry-file mode when the module is unknown, and the
// resolution stays bounded -- a std module that `mod`-imports a name only the
// crate has, or a cyclic pair inside the std directory, must not hang the walk
// or be turned into an invented cycle.

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// stdDir writes a throw-away standard-library tree and points the loader at it
// through $KOVA_STD, so these tests neither depend on the repository's own
// std/ nor on the cwd walk findStdModuleFile also performs.
func stdDir(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		writeFile(t, filepath.Join(dir, name), content)
	}
	t.Setenv("KOVA_STD", dir)
	return dir
}

// crateDir writes an entry-less crate (so the loader uses the walk) and returns
// its directory. Loading is left to the caller, which may use either
// LoadDirectory or LoadWalk on it.
func crateDir(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		writeFile(t, filepath.Join(dir, name), content)
	}
	return dir
}

// modulePaths returns the module paths of mods, in load order.
func modulePaths(mods []*LoadedModule) []string {
	var out []string
	for _, m := range mods {
		out = append(out, m.ModulePath)
	}
	return out
}

// TestLoadWalkResolvesStdUses is the case the goal was filed for: a crate with
// no entry file whose module uses the standard library.
func TestLoadWalkResolvesStdUses(t *testing.T) {
	stdDir(t, map[string]string{
		"io.kova": "pub fn println(s: &str) {\n}\n",
	})
	dir := crateDir(t, map[string]string{
		"x.kova": "use std::io;\n\npub fn shout(s: &str) {\n    io::println(s);\n}\n",
	})

	bag := diagnostics.NewBag()
	mods, err := LoadDirectory(dir, bag)
	if err != nil {
		t.Fatalf("LoadDirectory returned error: %v", err)
	}
	requireNoErrors(t, bag)

	// The flat module list is unchanged -- the walked file keeps its
	// path-derived name -- and the std module is appended to it.
	got := modulePaths(mods)
	want := []string{"x", "std::io"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("module paths = %v, want %v", got, want)
	}
}

// TestLoadWalkLoadsStdModuleOnce checks the load states: two walked files that
// both `use std::io;` must produce one entry for "std::io", complete, not one
// per reference.
func TestLoadWalkLoadsStdModuleOnce(t *testing.T) {
	std := stdDir(t, map[string]string{
		"io.kova": "pub fn println(s: &str) {\n}\n",
	})
	dir := crateDir(t, map[string]string{
		"a.kova": "use std::io;\n\npub fn fa() {\n    io::println(\"a\");\n}\n",
		"b.kova": "use std::io;\n\npub fn fb() {\n    io::println(\"b\");\n}\n",
	})

	bag := diagnostics.NewBag()
	loader := New(dir, bag)
	mods, err := loader.LoadWalk(dir)
	if err != nil {
		t.Fatalf("LoadWalk returned error: %v", err)
	}
	requireNoErrors(t, bag)
	count := 0
	for _, m := range mods {
		if m.ModulePath == "std::io" {
			count++
		}
	}
	if count != 1 {
		t.Errorf(`"std::io" appears %d time(s) in %v, want exactly 1`, count, modulePaths(mods))
	}
	if state := loader.State("std::io"); state != Loaded {
		t.Errorf("State(%q) = %v, want loaded", "std::io", state)
	}
	if state := loader.FileState(filepath.Join(std, "io.kova")); state != Loaded {
		t.Errorf("FileState(std/io.kova) = %v, want loaded", state)
	}
}

// TestLoadWalkUnknownStdModuleMatchesEntryMode pins the diagnostic and proves
// the two entry modes agree: the same crate loaded as a directory and through
// an entry file must report the identical message.
func TestLoadWalkUnknownStdModuleMatchesEntryMode(t *testing.T) {
	stdDir(t, map[string]string{
		"io.kova": "pub fn println(s: &str) {\n}\n",
	})
	dir := crateDir(t, map[string]string{
		"x.kova": "use std::nope;\n\npub fn f() -> i32 {\n    return 0;\n}\n",
	})

	walkBag := diagnostics.NewBag()
	if _, err := LoadDirectory(dir, walkBag); err != nil {
		t.Fatalf("LoadDirectory returned error: %v", err)
	}
	// The message names the spelling and then lists every candidate path the
	// search tried, so the two entry modes are compared on the whole text below.
	const wantPrefix = "standard-library module 'std::nope' not found: no std/nope.kova or std/nope/mod.kova found"
	walkErrs := walkBag.Errors()
	if len(walkErrs) != 1 {
		t.Fatalf("expected exactly 1 diagnostic, got %d: %v", len(walkErrs), messages(walkBag))
	}
	walkMsg := walkErrs[0].Message
	if !strings.HasPrefix(walkMsg, wantPrefix) {
		t.Errorf("walk-mode message =\n  %q\nwant it to start with\n  %q", walkMsg, wantPrefix)
	}
	if !strings.Contains(walkMsg, "searched:") {
		t.Errorf("walk-mode message does not list the searched paths:\n%s", walkMsg)
	}
	// The `use` is what carries the location, so the user is pointed at the
	// offending import rather than at a file with no span.
	if filepath.Base(walkErrs[0].Span.Start.File) != "x.kova" || walkErrs[0].Span.Start.Line != 1 {
		t.Errorf("diagnostic location = %s:%d, want x.kova:1",
			walkErrs[0].Span.Start.File, walkErrs[0].Span.Start.Line)
	}

	// Same crate, same file as an entry file: identical message.
	entryBag := diagnostics.NewBag()
	entryLoader := New(dir, entryBag)
	if _, err := entryLoader.Load(filepath.Join(dir, "x.kova")); err != nil {
		t.Fatalf("Load returned error: %v", err)
	}
	entryMsgs := messages(entryBag)
	if len(entryMsgs) != 1 || entryMsgs[0] != walkMsg {
		t.Errorf("entry-file mode messages = %v, want exactly [%q]", entryMsgs, walkMsg)
	}
}

// TestLoadWalkStdModuleImportingACrateOnlyNameStaysBounded covers the case the
// goal calls out: the walked crate's `use std.X` reaches a std module that
// itself `mod`-imports a name. That name is resolved next to the *std* file, so
// a same-named file in the crate is not pulled into the std module and no cycle
// is invented; the walk terminates and the crate's own file keeps its own
// module.
func TestLoadWalkStdModuleImportingACrateOnlyNameStaysBounded(t *testing.T) {
	// The std module declares `mod helper;` and the *std* directory holds that
	// file: an unresolvable `mod` is a real diagnostic now, so the fake std tree
	// has to be complete for this test to be about name collision only.
	stdDir(t, map[string]string{
		"back.kova":   "mod helper;\n\npub fn h() -> i32 {\n    return 1;\n}\n",
		"helper.kova": "pub fn sh() -> i32 {\n    return 2;\n}\n",
	})
	dir := crateDir(t, map[string]string{
		// The crate has a module named exactly like the std module's `mod`,
		// but the two are unrelated: `mod helper;` inside std/back.kova looks
		// for std/helper.kova.
		"helper.kova": "pub fn v() -> i32 {\n    return 7;\n}\n",
		"x.kova":      "use std::back;\n\npub fn f() -> i32 {\n    return back::h();\n}\n",
	})

	bag := diagnostics.NewBag()
	loader := New(dir, bag)
	mods, err := loader.LoadWalk(dir)
	if err != nil {
		t.Fatalf("LoadWalk returned error: %v", err)
	}
	requireNoErrors(t, bag)
	got := strings.Join(modulePaths(mods), ",")
	for _, want := range []string{"helper", "x", "std::back"} {
		if !strings.Contains(got, want) {
			t.Errorf("module paths = %v, missing %q", modulePaths(mods), want)
		}
	}
	// The unresolved `mod helper;` in the std file must not be reported as a
	// cycle, and the crate's own helper.kova must still be its own module.
	if state := loader.FileState(filepath.Join(dir, "helper.kova")); state != Loaded {
		t.Errorf("FileState(crate helper.kova) = %v, want loaded", state)
	}
}

// TestLoadWalkRejectsCyclicStdModules keeps the std path bounded from the other
// side: a cyclic pair *inside* the std directory is reported with the ordinary
// cycle diagnostic instead of being followed forever, exactly as entry-file
// mode reports it. The time limit makes the "bounded" part of the claim fail
// the test rather than hang it.
func TestLoadWalkRejectsCyclicStdModules(t *testing.T) {
	stdDir(t, map[string]string{
		"cyc.kova":  "mod cyc2;\n\npub fn f() -> i32 {\n    return 1;\n}\n",
		"cyc2.kova": "mod cyc;\n\npub fn g() -> i32 {\n    return 2;\n}\n",
	})
	dir := crateDir(t, map[string]string{
		"x.kova": "use std::cyc;\n\npub fn f() -> i32 {\n    return cyc::f();\n}\n",
	})

	bag := diagnostics.NewBag()
	loader := New(dir, bag)
	type result struct {
		mods []*LoadedModule
		err  error
	}
	done := make(chan result, 1)
	go func() {
		mods, err := loader.LoadWalk(dir)
		done <- result{mods, err}
	}()
	var res result
	select {
	case res = <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("LoadWalk did not terminate for a cyclic std directory (unbounded std resolution)")
	}
	if res.err != nil {
		t.Fatalf("LoadWalk returned error for a reported cycle: %v", res.err)
	}
	errs := bag.Errors()
	if len(errs) != 1 {
		t.Fatalf("expected exactly 1 cycle diagnostic, got %d: %v", len(errs), messages(bag))
	}
	msg := errs[0].Message
	if !strings.HasPrefix(msg, "import cycle detected: ") {
		t.Errorf("message = %q, want an import cycle diagnostic", msg)
	}
	for _, name := range []string{"cyc.kova", "cyc2.kova"} {
		if !strings.Contains(msg, name) {
			t.Errorf("cycle diagnostic %q does not name %s", msg, name)
		}
	}
	// A std module that did not load completely is not reported as Loaded.
	if state := loader.State("std::cyc"); state == Loaded {
		t.Errorf("State(%q) = loaded, want not loaded for a cyclic std directory", "std::cyc")
	}
}
