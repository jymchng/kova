package parser

import (
	"testing"

	"github.com/kova/kova-compiler/pkg/ast"
)

// Tests for the use-tree grammar of PRD p2-01. The parser's job is only to
// record the tree faithfully: groups, aliases, `self`/`super`/`nova` segments
// and globs. pkg/sema expands and resolves it (see pkg/sema/use_tree.go), so
// these tests assert the shape of the tree, not its meaning.

// useDeclOf parses one `use` declaration and returns it.
func useDeclOf(t *testing.T, src string) *ast.UseDecl {
	t.Helper()
	f, bag := parse(t, src)
	requireNoErrors(t, bag)
	if len(f.Items) != 1 {
		t.Fatalf("expected 1 item, got %d", len(f.Items))
	}
	ud, ok := f.Items[0].(*ast.UseDecl)
	if !ok {
		t.Fatalf("expected *ast.UseDecl, got %T", f.Items[0])
	}
	return ud
}

func TestParseGroupedUse(t *testing.T) {
	ud := useDeclOf(t, `use std::{io, fs};`)
	if len(ud.Paths) != 1 {
		t.Fatalf("expected 1 use path, got %d", len(ud.Paths))
	}
	p := ud.Paths[0]
	if len(p.Parts) != 1 || p.Parts[0] != "std" {
		t.Fatalf("prefix parts = %v, want [std]", p.Parts)
	}
	if len(p.Group) != 2 {
		t.Fatalf("group size = %d, want 2", len(p.Group))
	}
	for i, want := range []string{"io", "fs"} {
		if len(p.Group[i].Parts) != 1 || p.Group[i].Parts[0] != want {
			t.Fatalf("group[%d].Parts = %v, want [%s]", i, p.Group[i].Parts, want)
		}
	}
}

func TestParseUseAlias(t *testing.T) {
	ud := useDeclOf(t, `use std::string as str_util;`)
	p := ud.Paths[0]
	if got := p.Parts; len(got) != 2 || got[0] != "std" || got[1] != "string" {
		t.Fatalf("parts = %v, want [std string]", got)
	}
	if p.Alias != "str_util" {
		t.Fatalf("alias = %q, want %q", p.Alias, "str_util")
	}
}

func TestParseNestedUseGroupWithSelf(t *testing.T) {
	// The spelling from PRD p2-01 section 7.
	ud := useDeclOf(t, `use std::{io::{self, Read}, collections::HashMap as Map};`)
	p := ud.Paths[0]
	if len(p.Group) != 2 {
		t.Fatalf("outer group size = %d, want 2", len(p.Group))
	}
	io := p.Group[0]
	if got := io.Parts; len(got) != 1 || got[0] != "io" {
		t.Fatalf("first member parts = %v, want [io]", got)
	}
	if len(io.Group) != 2 {
		t.Fatalf("io group size = %d, want 2", len(io.Group))
	}
	if got := io.Group[0].Parts; len(got) != 1 || got[0] != "self" {
		t.Fatalf("`self` member parts = %v, want [self]", got)
	}
	if got := io.Group[1].Parts; len(got) != 1 || got[0] != "Read" {
		t.Fatalf("second io member parts = %v, want [Read]", got)
	}
	hm := p.Group[1]
	if got := hm.Parts; len(got) != 2 || got[0] != "collections" || got[1] != "HashMap" {
		t.Fatalf("HashMap member parts = %v, want [collections HashMap]", got)
	}
	if hm.Alias != "Map" {
		t.Fatalf("HashMap alias = %q, want Map", hm.Alias)
	}
}

func TestParseUsePathKeywords(t *testing.T) {
	// `nova`, `super` and `self` are all path keywords, and all three are
	// recorded verbatim as segments. `nova` names the root of the path a
	// program lives in; the retired spelling of that root is not a keyword (it
	// stays an identifier so the rejection can name its replacement) and is
	// covered by TestParseRejectsRetiredRootPrefix below.
	for _, tc := range []struct {
		src  string
		want []string
	}{
		{`use nova::config::Config;`, []string{"nova", "config", "Config"}},
		{`use super::io;`, []string{"super", "io"}},
		{`use self::config::Config;`, []string{"self", "config", "Config"}},
		{`use super::super::root_item;`, []string{"super", "super", "root_item"}},
	} {
		ud := useDeclOf(t, tc.src)
		got := ud.Paths[0].Parts
		if len(got) != len(tc.want) {
			t.Fatalf("%s: parts = %v, want %v", tc.src, got, tc.want)
		}
		for i := range tc.want {
			if got[i] != tc.want[i] {
				t.Fatalf("%s: parts = %v, want %v", tc.src, got, tc.want)
			}
		}
	}
}

func TestParseUseGlob(t *testing.T) {
	ud := useDeclOf(t, `use utils::*;`)
	p := ud.Paths[0]
	if !p.Glob {
		t.Fatalf("expected a glob member, got parts %v", p.Parts)
	}
}

func TestParsePubUse(t *testing.T) {
	ud := useDeclOf(t, `pub use nova::api::Client;`)
	if ud.Visibility != ast.VisPub {
		t.Fatalf("visibility = %v, want pub", ud.Visibility)
	}
}
