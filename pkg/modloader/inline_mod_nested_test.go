package modloader

// Tests for `mod foo;` and `use std::X;` written *inside* an inline module body.
//
// An inline module (`mod foo { ... }`) has no file of its own, but its body may
// itself declare imports: a `mod bar;` that names a sibling file, and a
// `use std::X;` that names a standard-library module. The loader never looked
// inside the body -- loadModule and LoadWalk iterated only a file's top-level
// Items and skipped every inline ModDecl, and loadStdUses walked only
// m.File.Items -- so a nested declaration was invisible. The symptoms were a
// body whose `mod util;` was silently ignored (`util::v()` was then reported as
// `unknown function v`, and the `module 'util' not found` diagnostic the
// top-level spelling produces was never emitted for the nested one either) and a
// body whose `use std::io;` was rejected with `unresolved module path: std`,
// although the identical `use std::io;` at the top level of the same file
// compiled and ran.
//
// The loader now descends into inline bodies in all three traversals
// (loadModule's loadChildren, loadStdUses' loadStdUsesIn and checkWalkImports'
// walkChildren), resolving a nested declaration relative to the declaring file
// exactly as the top-level spelling is resolved. These tests pin both entry
// modes, the missing-module diagnostic, the standard-library resolution and the
// fact that a body's sibling file keeps its crate-relative module name.

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// TestLoadInlineBodyNestedModResolvesSiblingFile is the entry-file half of the
// first reported symptom: a `mod util;` inside a body must load the sibling
// util.kova and give it the crate-relative module name, so the body's
// `util::v()` resolves.
func TestLoadInlineBodyNestedModResolvesSiblingFile(t *testing.T) {
	dir := t.TempDir()
	entry := filepath.Join(dir, "main.kova")
	writeFile(t, entry, "mod wrap {\n"+
		"    mod util;\n"+
		"    pub fn shout() -> i32 { return util::v(); }\n"+
		"}\n\n"+
		"fn main() -> i32 { return wrap::shout(); }\n")
	writeFile(t, filepath.Join(dir, "util.kova"), "pub fn v() -> i32 { return 11; }\n")

	bag := diagnostics.NewBag()
	loader := New(dir, bag)
	mods, err := loader.Load(entry)
	if err != nil {
		t.Fatalf("Load returned error: %v", err)
	}
	requireNoErrors(t, bag)
	if got := strings.Join(modulePaths(mods), ","); got != ",util" {
		t.Errorf("module paths = %q, want the root and the crate-relative \"util\"", got)
	}
	if state := loader.State("util"); state != Loaded {
		t.Errorf(`State("util") = %v, want loaded (a nested `+"`mod util;`"+` must load the sibling file)`, state)
	}
	if state := loader.State(""); state != Loaded {
		t.Errorf(`State("") = %v, want loaded`, state)
	}
}

// TestLoadInlineBodyNestedInlineModResolves covers a body inside a body: the
// nested `mod util;` in `mod outer { mod inner { ... } }` is followed and its
// `util::v()` resolves just like the one-level spelling.
func TestLoadInlineBodyNestedInlineModResolves(t *testing.T) {
	dir := t.TempDir()
	entry := filepath.Join(dir, "main.kova")
	writeFile(t, entry, "mod outer {\n"+
		"    mod inner {\n"+
		"        mod util;\n"+
		"        pub fn deeper() -> i32 { return util::v(); }\n"+
		"    }\n"+
		"    pub fn g() -> i32 { return inner::deeper(); }\n"+
		"}\n\n"+
		"fn main() -> i32 { return outer::g(); }\n")
	writeFile(t, filepath.Join(dir, "util.kova"), "pub fn v() -> i32 { return 21; }\n")

	bag := diagnostics.NewBag()
	loader := New(dir, bag)
	mods, err := loader.Load(entry)
	if err != nil {
		t.Fatalf("Load returned error: %v", err)
	}
	requireNoErrors(t, bag)
	if got := strings.Join(modulePaths(mods), ","); got != ",util" {
		t.Errorf("module paths = %q, want the root and \"util\" (loaded once, however deep the body)", got)
	}
	if state := loader.State("util"); state != Loaded {
		t.Errorf(`State("util") = %v, want loaded`, state)
	}
}

// TestLoadInlineBodyMissingNestedModIsReported pins the diagnostic for a nested
// `mod` whose file is absent: it is reported at the nested declaration with the
// same message the top-level spelling produces, instead of being ignored.
func TestLoadInlineBodyMissingNestedModIsReported(t *testing.T) {
	dir := t.TempDir()
	entry := filepath.Join(dir, "main.kova")
	writeFile(t, entry, "mod wrap {\n"+
		"    mod missing;\n"+
		"    pub fn f() -> i32 { return 1; }\n"+
		"}\n\n"+
		"fn main() -> i32 { return wrap::f(); }\n")

	bag := diagnostics.NewBag()
	loader := New(dir, bag)
	if _, err := loader.Load(entry); err != nil {
		t.Fatalf("Load returned error: %v", err)
	}
	errs := bag.Errors()
	if len(errs) != 1 {
		t.Fatalf("expected exactly 1 diagnostic, got %d: %v", len(errs), messages(bag))
	}
	const want = "module 'missing' not found: no missing.kova or missing/mod.kova found"
	if errs[0].Message != want {
		t.Errorf("message = %q, want %q", errs[0].Message, want)
	}
	// The span is the nested `mod` declaration (line 2), so the user is pointed
	// at the broken import inside the body.
	if filepath.Base(errs[0].Span.Start.File) != "main.kova" || errs[0].Span.Start.Line != 2 {
		t.Errorf("diagnostic at %s:%d, want main.kova:2",
			errs[0].Span.Start.File, errs[0].Span.Start.Line)
	}
}

// TestLoadInlineBodyStdUseLoadsStdModule is the entry-file half of the second
// symptom: a `use std::io;` inside a body must load std::io exactly as the
// top-level spelling does.
func TestLoadInlineBodyStdUseLoadsStdModule(t *testing.T) {
	stdDir(t, map[string]string{
		"io.kova": "pub fn println(s: &str) {\n}\n",
	})
	dir := t.TempDir()
	entry := filepath.Join(dir, "main.kova")
	writeFile(t, entry, "mod helper {\n"+
		"    use std::io;\n"+
		"    pub fn shout(s: &str) { io::println(s); }\n"+
		"}\n\n"+
		"fn main() -> i32 { helper::shout(\"hi\"); return 0; }\n")

	bag := diagnostics.NewBag()
	loader := New(dir, bag)
	mods, err := loader.Load(entry)
	if err != nil {
		t.Fatalf("Load returned error: %v", err)
	}
	requireNoErrors(t, bag)
	if got := strings.Join(modulePaths(mods), ","); got != ",std::io" {
		t.Errorf("module paths = %q, want the root and \"std::io\"", got)
	}
	if state := loader.State("std::io"); state != Loaded {
		t.Errorf(`State("std::io") = %v, want loaded (a nested `+"`use std::io;`"+` must load std)`, state)
	}
}

// TestLoadWalkInlineBodyNestedModClosesACycle is the directory-walk half of the
// first symptom, in the shape that only a descent into the body can catch: a
// cycle whose closing edge is written inside a body.
//
// The walk validates the import graph from every walked file, so a cycle among
// the walked files themselves is found with no descent at all. Here x.kova's
// `mod a;` sits inside an inline body, and before checkWalkImports descended
// into bodies it never saw that edge: the walk loaded both files, reported
// nothing and the crate type-checked "successfully", while the same crate
// reached through an entry file was rejected. The cycle is reported at the
// nested declaration, with the same chain and location entry-file mode uses.
func TestLoadWalkInlineBodyNestedModClosesACycle(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "a.kova"), "mod x;\n"+
		"pub fn fa() -> i32 { return x::fx(); }\n")
	writeFile(t, filepath.Join(dir, "x.kova"), "mod wrap {\n"+
		"    mod a;\n"+
		"    pub fn f() -> i32 { return 1; }\n"+
		"}\n\n"+
		"pub fn fx() -> i32 { return wrap::f(); }\n")

	bag := diagnostics.NewBag()
	if _, err := LoadDirectory(dir, bag); err != nil {
		t.Fatalf("LoadDirectory returned error: %v", err)
	}
	errs := bag.Errors()
	if len(errs) != 1 {
		t.Fatalf("expected exactly 1 diagnostic, got %d: %v", len(errs), messages(bag))
	}
	const want = "import cycle detected: a.kova -> x.kova -> a.kova"
	if errs[0].Message != want {
		t.Errorf("message = %q, want %q", errs[0].Message, want)
	}
	// The span is the nested `mod a;` declaration (line 2 of x.kova), so the
	// user is pointed at the edge inside the body that closes the cycle.
	if filepath.Base(errs[0].Span.Start.File) != "x.kova" || errs[0].Span.Start.Line != 2 {
		t.Errorf("diagnostic at %s:%d, want x.kova:2 (the nested declaration)",
			errs[0].Span.Start.File, errs[0].Span.Start.Line)
	}
}

// TestLoadWalkInlineBodyMissingNestedModIsReported pins the walk-mode
// diagnostic: a nested `mod` whose file is absent is a broken reference and is
// reported at the nested declaration (and is not turned into an invented cycle).
func TestLoadWalkInlineBodyMissingNestedModIsReported(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "x.kova"), "mod wrap {\n"+
		"    mod missing;\n"+
		"    pub fn f() -> i32 { return 1; }\n"+
		"}\n\n"+
		"pub fn run() -> i32 { return wrap::f(); }\n")

	bag := diagnostics.NewBag()
	if _, err := LoadDirectory(dir, bag); err != nil {
		t.Fatalf("LoadDirectory returned error: %v", err)
	}
	errs := bag.Errors()
	if len(errs) != 1 {
		t.Fatalf("expected exactly 1 diagnostic, got %d: %v", len(errs), messages(bag))
	}
	const want = "module 'missing' not found: no missing.kova or missing/mod.kova found"
	if errs[0].Message != want {
		t.Errorf("message = %q, want %q", errs[0].Message, want)
	}
	if filepath.Base(errs[0].Span.Start.File) != "x.kova" || errs[0].Span.Start.Line != 2 {
		t.Errorf("diagnostic at %s:%d, want x.kova:2",
			errs[0].Span.Start.File, errs[0].Span.Start.Line)
	}
}

// TestLoadWalkInlineBodyStdUseLoadsStdModule is the directory-walk half of the
// second symptom (loadStdUses must descend into bodies too).
func TestLoadWalkInlineBodyStdUseLoadsStdModule(t *testing.T) {
	stdDir(t, map[string]string{
		"io.kova": "pub fn println(s: &str) {\n}\n",
	})
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "x.kova"), "mod wrap {\n"+
		"    use std::io;\n"+
		"    pub fn shout(s: &str) { io::println(s); }\n"+
		"}\n\n"+
		"pub fn run(s: &str) { wrap::shout(s); }\n")

	bag := diagnostics.NewBag()
	loader := New(dir, bag)
	mods, err := loader.LoadWalk(dir)
	if err != nil {
		t.Fatalf("LoadWalk returned error: %v", err)
	}
	requireNoErrors(t, bag)
	if got := strings.Join(modulePaths(mods), ","); got != "x,std::io" {
		t.Errorf("module paths = %q, want the walked x and \"std::io\"", got)
	}
	if state := loader.State("std::io"); state != Loaded {
		t.Errorf(`State("std::io") = %v, want loaded in walk mode`, state)
	}
}
