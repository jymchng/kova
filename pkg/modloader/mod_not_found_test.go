package modloader

// Tests for the `mod foo;` declaration whose file/directory is absent.
//
// Such a reference used to be *silently ignored*: pkg/parser stored the module
// name in ModDecl.Path (`mod foo;` -> Path = "foo") and the loader interpreted
// any non-empty Path as "this import is resolved elsewhere, skip it", which made
// the `module '%s' not found` branch unreachable for every ordinary `mod`
// declaration. A crate could therefore declare an import that does not exist --
// `mod nope;` in an otherwise empty directory -- and type-check "successfully"
// (`OK: 1 file(s) type-checked`, exit 0); when the ignored module was then used,
// the only diagnostic was an `unknown function f` at the call site, which never
// named the missing module.
//
// The declaration is now reported where it is written, with the same message in
// both entry modes, and the reference is still never *followed* in the walk mode
// (a missing file has no import edge, so it can never be turned into a cycle).

import (
	"path/filepath"
	"testing"

	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// TestLoadMissingModuleUsedLaterNamesTheModule covers the second half of the
// original report: a missing module that is actually used. The declaration is
// what gets the diagnostic, so the user is told which import is broken instead
// of only seeing `unknown function f` further down the file.
func TestLoadMissingModuleUsedLaterNamesTheModule(t *testing.T) {
	dir := t.TempDir()
	entry := filepath.Join(dir, "main.kova")
	writeFile(t, entry, "mod gone;\nuse gone;\n\nfn main() -> i32 {\n    return gone::f();\n}\n")

	bag := diagnostics.NewBag()
	if _, err := New(dir, bag).Load(entry); err != nil {
		t.Fatalf("Load returned error: %v", err)
	}
	errs := bag.Errors()
	if len(errs) != 1 {
		t.Fatalf("expected exactly 1 diagnostic, got %d: %v", len(errs), messages(bag))
	}
	const want = "module 'gone' not found: no gone.kova or gone/mod.kova found"
	if errs[0].Message != want {
		t.Errorf("message = %q, want %q", errs[0].Message, want)
	}
	if errs[0].Span.Start.Line != 1 {
		t.Errorf("diagnostic at line %d, want line 1 (the `mod` declaration)", errs[0].Span.Start.Line)
	}
}

// TestLoadWalkMissingModuleIsReportedOncePerDeclaration pins the walk-mode half
// and the deduplication rule: every `mod` site is a separate broken reference, so
// two walked files declaring the same absent module produce two diagnostics --
// one at each declaration -- and neither is reported as a cycle.
func TestLoadWalkMissingModuleIsReportedOncePerDeclaration(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "a.kova"), "mod nope;\npub fn fa() -> i32 { return 1; }\n")
	writeFile(t, filepath.Join(dir, "b.kova"), "mod nope;\npub fn fb() -> i32 { return 2; }\n")

	bag := diagnostics.NewBag()
	mods, err := LoadDirectory(dir, bag)
	if err != nil {
		t.Fatalf("LoadDirectory returned error: %v", err)
	}
	if len(mods) != 2 {
		t.Fatalf("expected the 2 walked files as modules, got %d: %v", len(mods), modulePaths(mods))
	}
	errs := bag.Errors()
	if len(errs) != 2 {
		t.Fatalf("expected 2 diagnostics (one per `mod` site), got %d: %v", len(errs), messages(bag))
	}
	const want = "module 'nope' not found: no nope.kova or nope/mod.kova found"
	files := map[string]int{}
	for _, e := range errs {
		if e.Message != want {
			t.Errorf("message = %q, want %q", e.Message, want)
		}
		files[filepath.Base(e.Span.Start.File)]++
	}
	if files["a.kova"] != 1 || files["b.kova"] != 1 {
		t.Errorf("diagnostics per site = %v, want one each for a.kova and b.kova", files)
	}
}

// TestLoadMissingModuleDoesNotBreakResolvableNeighbours keeps the fix narrow: a
// module that *does* exist next to the missing one still loads, so the report is
// about the one declaration rather than about the whole file.
func TestLoadMissingModuleDoesNotBreakResolvableNeighbours(t *testing.T) {
	dir := t.TempDir()
	entry := filepath.Join(dir, "main.kova")
	writeFile(t, entry, "mod nope;\nmod ok;\n\nfn main() -> i32 {\n    return ok::f();\n}\n")
	writeFile(t, filepath.Join(dir, "ok.kova"), "pub fn f() -> i32 {\n    return 3;\n}\n")
	// The directory form of a module (`okdir/mod.kova`) must keep working too:
	// the fix must not make findModuleFile stricter than it was.
	writeFile(t, filepath.Join(dir, "okdir", "mod.kova"), "pub fn g() -> i32 {\n    return 4;\n}\n")
	writeFile(t, entry, "mod nope;\nmod ok;\nmod okdir;\n\nfn main() -> i32 {\n    return ok::f();\n}\n")

	bag := diagnostics.NewBag()
	loader := New(dir, bag)
	mods, err := loader.Load(entry)
	if err != nil {
		t.Fatalf("Load returned error: %v", err)
	}
	if len(mods) != 3 {
		t.Fatalf("expected 3 modules (root + ok + okdir), got %d: %v", len(mods), modulePaths(mods))
	}
	if state := loader.State("ok"); state != Loaded {
		t.Errorf(`State("ok") = %v, want loaded`, state)
	}
	if state := loader.State("okdir"); state != Loaded {
		t.Errorf(`State("okdir") = %v, want loaded`, state)
	}
	errs := bag.Errors()
	if len(errs) != 1 || errs[0].Message != "module 'nope' not found: no nope.kova or nope/mod.kova found" {
		t.Errorf("diagnostics = %v, want only the missing-module error", messages(bag))
	}
}
