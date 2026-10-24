package modloader

// Tests for inline module bodies (`mod foo { ... }`).
//
// An inline module has no file behind it: the body is written in the declaring
// file, so there is nothing for the loader to resolve. It used to be resolved
// anyway -- every `*ast.ModDecl` was handed to findModuleFile -- which reported
// `module 'inner' not found: no inner.kova or inner/mod.kova found` for a body
// that was right there in the source (the parser also read the body as a block
// of statements, so the same file produced three "expected expression" errors on
// top of it).
//
// The loader must therefore skip an inline module entirely. pkg/sema is what
// turns the body into a module of its own (see expandInlineModules), so the
// loader's module list stays one entry per file.

import (
	"path/filepath"
	"testing"

	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// TestLoadInlineModuleIsNotLookedUpAsAFile pins the entry-file path: an inline
// body in an otherwise empty directory loads without a diagnostic and without
// inventing a module, because no file is involved.
func TestLoadInlineModuleIsNotLookedUpAsAFile(t *testing.T) {
	dir := t.TempDir()
	entry := filepath.Join(dir, "main.kova")
	writeFile(t, entry, "mod inner {\n"+
		"    pub fn helper() -> i32 { return 7; }\n"+
		"}\n"+
		"\n"+
		"fn main() -> i32 {\n"+
		"    return inner::helper();\n"+
		"}\n")

	bag := diagnostics.NewBag()
	loader := New(dir, bag)
	mods, err := loader.Load(entry)
	if err != nil {
		t.Fatalf("Load returned error: %v", err)
	}
	if len(mods) != 1 {
		t.Fatalf("expected only the entry file as a module, got %d: %v", len(mods), modulePaths(mods))
	}
	if errs := bag.Errors(); len(errs) != 0 {
		t.Errorf("inline module produced diagnostics: %v", messages(bag))
	}
	// The loader must not claim the module: nothing was read from disk, so
	// State("inner") stays Unseen and pkg/sema owns the body.
	if state := loader.State("inner"); state != Unseen {
		t.Errorf(`State("inner") = %v, want unseen (an inline body is not a file)`, state)
	}
}

// TestLoadWalkInlineModuleIsNotLookedUpAsAFile pins the same rule for the flat
// directory walk, which validates `mod` declarations separately.
func TestLoadWalkInlineModuleIsNotLookedUpAsAFile(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "lib.kova"),
		"mod inner {\n    pub fn helper() -> i32 { return 7; }\n}\n\npub fn shout() -> i32 { return inner::helper(); }\n")

	bag := diagnostics.NewBag()
	mods, err := LoadDirectory(dir, bag)
	if err != nil {
		t.Fatalf("LoadDirectory returned error: %v", err)
	}
	if len(mods) != 1 {
		t.Fatalf("expected only the walked file as a module, got %d: %v", len(mods), modulePaths(mods))
	}
	if errs := bag.Errors(); len(errs) != 0 {
		t.Errorf("inline module produced diagnostics in walk mode: %v", messages(bag))
	}
}

// TestLoadInlineModuleKeepsFileModuleResolutionWorking keeps the skip narrow: a
// file module declared next to an inline one still resolves, and a genuinely
// absent file module is still reported.
func TestLoadInlineModuleKeepsFileModuleResolutionWorking(t *testing.T) {
	dir := t.TempDir()
	entry := filepath.Join(dir, "main.kova")
	writeFile(t, entry, "mod inner {\n    pub fn helper() -> i32 { return 7; }\n}\n"+
		"mod ok;\n"+
		"mod nope;\n"+
		"\nfn main() -> i32 { return inner::helper() + ok::f(); }\n")
	writeFile(t, filepath.Join(dir, "ok.kova"), "pub fn f() -> i32 {\n    return 3;\n}\n")

	bag := diagnostics.NewBag()
	loader := New(dir, bag)
	mods, err := loader.Load(entry)
	if err != nil {
		t.Fatalf("Load returned error: %v", err)
	}
	if len(mods) != 2 {
		t.Fatalf("expected root + ok as modules, got %d: %v", len(mods), modulePaths(mods))
	}
	if state := loader.State("ok"); state != Loaded {
		t.Errorf(`State("ok") = %v, want loaded`, state)
	}
	errs := bag.Errors()
	if len(errs) != 1 || errs[0].Message != "module 'nope' not found: no nope.kova or nope/mod.kova found" {
		t.Errorf("diagnostics = %v, want only the missing `nope` module", messages(bag))
	}
}
