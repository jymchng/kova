package modloader

// Tests for loading the standard-library modules a *use tree* names.
//
// Only the first `Parts` list of a `use` declaration used to be consulted, so
// the members of a group were never loaded: `use std::{string, io};` loaded
// nothing, and the type checker -- which does see the group -- then had no
// `std::string` or `std::io` module to bind the members against, and reported
// the whole group as `unresolved module path: std`. The expansion below is the
// loader's half of the use tree; pkg/sema expands the same syntax to decide what
// is *bound*, and the two have to agree on which members exist.

import (
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/ast"
	"github.com/kova/kova-compiler/pkg/diagnostics"
	"github.com/kova/kova-compiler/pkg/parser"
	"github.com/kova/kova-compiler/pkg/source"
)

// stdUsePaths parses one `use` declaration and returns the leaf paths the
// loader's expansion produces, each slash-free and joined with "::".
func stdUsePaths(t *testing.T, src string) []string {
	t.Helper()
	bag := diagnostics.NewBag()
	f := parser.New(source.New("t.kova", src), bag).ParseFile()
	requireNoErrors(t, bag)
	if len(f.Items) == 0 {
		t.Fatalf("no items parsed from %q", src)
	}
	ud, ok := f.Items[0].(*ast.UseDecl)
	if !ok {
		t.Fatalf("expected *ast.UseDecl, got %T", f.Items[0])
	}
	out := make([]string, 0, 4)
	for _, leaf := range expandStdUseTree(ud.Paths) {
		out = append(out, strings.Join(leaf.Parts, "::"))
	}
	return out
}

// sortedPaths returns sorted module paths, so an assertion does not depend on
// the order the loader happens to visit modules in.
func sortedPaths(mods []*LoadedModule) []string {
	out := make([]string, 0, len(mods))
	for _, m := range mods {
		out = append(out, m.ModulePath)
	}
	sort.Strings(out)
	return out
}

func TestExpandStdUseTreeGroupPrefix(t *testing.T) {
	got := stdUsePaths(t, `use std::{io, string};`)
	want := []string{"std::io", "std::string"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("leaves = %v, want %v", got, want)
	}
}

func TestExpandStdUseTreeNestedWithSelf(t *testing.T) {
	// `self` names the module the group is written in, so `std::io` is a leaf
	// in its own right beside `std::io::Read`.
	got := stdUsePaths(t, `use std::{io::{self, Read}, collections::HashMap as Map};`)
	want := []string{"std::io", "std::io::Read", "std::collections::HashMap"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("leaves = %v, want %v", got, want)
	}
}

// TestLoadStdUseLoadsEveryGroupMember is the case the loader could not do: a
// grouped standard-library import has to load each member.
func TestLoadStdUseLoadsEveryGroupMember(t *testing.T) {
	stdDir(t, map[string]string{
		"io.kova":     "pub fn println(s: &str) {\n}\n",
		"string.kova": "pub fn is_ascii(s: &str) -> bool {\n    return true;\n}\n",
	})
	dir := crateDir(t, map[string]string{
		"main.kova": "use std::{string, io};\n\nfn main() {\n    io::println(\"x\");\n}\n",
	})

	bag := diagnostics.NewBag()
	mods, err := New(dir, bag).Load(filepath.Join(dir, "main.kova"))
	if err != nil {
		t.Fatalf("LoadEntry returned error: %v", err)
	}
	requireNoErrors(t, bag)
	got := sortedPaths(mods)
	want := []string{"", "std::io", "std::string"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("module paths = %v, want %v", got, want)
	}
}

// TestLoadStdUseNestedSelfMemberLoadsOnce checks that the `self` member of a
// nested group and its sibling item do not load the enclosing module twice,
// and that both resolve through one load.
func TestLoadStdUseNestedSelfMemberLoadsOnce(t *testing.T) {
	stdDir(t, map[string]string{
		"io.kova": "pub trait Read {\n}\n\npub fn println(s: &str) {\n}\n",
	})
	dir := crateDir(t, map[string]string{
		"main.kova": "use std::io::{self, Read};\n\nfn main() {\n    io::println(\"x\");\n}\n",
	})

	bag := diagnostics.NewBag()
	mods, err := New(dir, bag).Load(filepath.Join(dir, "main.kova"))
	if err != nil {
		t.Fatalf("LoadEntry returned error: %v", err)
	}
	requireNoErrors(t, bag)
	count := 0
	for _, m := range mods {
		if m.ModulePath == "std::io" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("std::io loaded %d times, want 1 (paths: %v)", count, sortedPaths(mods))
	}
}

// TestLoadStdUseItemSuffixLoadsEnclosingModule pins the longest-existing-prefix
// rule: the item at the end of a path is not part of the module name, so
// `use std::collections::sum;` loads std/collections.kova instead of failing to
// find a module called `collections/sum`.
func TestLoadStdUseItemSuffixLoadsEnclosingModule(t *testing.T) {
	stdDir(t, map[string]string{
		"collections.kova": "pub fn sum(v: Vec<i32>) -> i32 {\n    return 0;\n}\n",
	})
	dir := crateDir(t, map[string]string{
		"main.kova": "use std::collections::sum;\n\nfn main() {\n    println(sum(Vec[i32]::new()));\n}\n",
	})

	bag := diagnostics.NewBag()
	mods, err := New(dir, bag).Load(filepath.Join(dir, "main.kova"))
	if err != nil {
		t.Fatalf("LoadEntry returned error: %v", err)
	}
	requireNoErrors(t, bag)
	found := false
	for _, m := range mods {
		if m.ModulePath == "std::collections" {
			found = true
		}
	}
	if !found {
		t.Fatalf("std::collections was not loaded (paths: %v)", sortedPaths(mods))
	}
}

// TestLoadStdUseUnknownMemberStillNamesTheModule keeps the negative case: a
// member that names no standard-library module is reported at the member, with
// the module it failed to find.
func TestLoadStdUseUnknownMemberStillNamesTheModule(t *testing.T) {
	stdDir(t, map[string]string{
		"io.kova": "pub fn println(s: &str) {\n}\n",
	})
	dir := crateDir(t, map[string]string{
		"main.kova": "use std::{io, nope};\n\nfn main() {\n    io::println(\"x\");\n}\n",
	})

	bag := diagnostics.NewBag()
	if _, err := New(dir, bag).Load(filepath.Join(dir, "main.kova")); err != nil {
		t.Fatalf("LoadEntry returned error: %v", err)
	}
	if !bag.HasErrors() {
		t.Fatalf("expected a diagnostic for `std::nope`, got none (io still had to load)")
	}
	var msg string
	for _, d := range bag.All() {
		if d.Code == diagnostics.EModNotFound {
			msg = d.Message
		}
	}
	if !strings.Contains(msg, "std::nope") {
		t.Fatalf("diagnostic = %q, want it to name `std::nope`", msg)
	}
}
