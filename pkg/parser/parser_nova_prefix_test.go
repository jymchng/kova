package parser

import (
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// Tests for the retired root prefix.
//
// `nova` is a keyword and the head of `nova::path`. The spelling it replaced is
// deliberately *not* kept as an alias: it stays an ordinary identifier so that
// the parser can meet it and answer with E-NAME-008, whose message names the
// replacement. Every path parser rejects it at the head, so a program cannot
// keep the old spelling in a `use` while the same spelling is refused in a
// type or an expression.

// parseWithBag parses src and returns the diagnostics it produced.
func parseWithBag(t *testing.T, src string) *diagnostics.Bag {
	t.Helper()
	_, bag := parse(t, src)
	return bag
}

// hasCodeIn reports whether the bag holds a diagnostic with the given code.
func hasCodeIn(bag *diagnostics.Bag, code diagnostics.Code) bool {
	for _, d := range bag.All() {
		if d.Code == code {
			return true
		}
	}
	return false
}

func TestParseNovaIsAPathKeyword(t *testing.T) {
	// `nova` is a keyword token, not an identifier: it is the head of a path,
	// and the parser accepts it in every position a path may start.
	for _, src := range []string{
		"use nova::config::Config;",
		"pub use nova::{a, b as c};",
		"fn f() -> i32 { return nova::utils::add(1, 2); }",
		"fn f() { let x: nova::utils::Widget = nova::utils::Widget { w: 1 }; }",
		"enum E { V(i32) }\nfn f(e: E) { match e { nova::E::V(x) => { let _ = x; }, } }",
	} {
		bag := parseWithBag(t, src)
		if bag.HasErrors() {
			t.Errorf("%q must parse, got: %v", src, bag.All())
		}
	}
}

func TestParseRejectsRetiredRootPrefix(t *testing.T) {
	for _, tc := range []struct{ name, src string }{
		{"use path", "use crate::utils::add;"},
		{"pub use", "pub use crate::api::Client;"},
		{"group member", "use crate::{a, b};"},
		{"expression", "fn f() -> i32 { return crate::utils::add(1, 2); }"},
		{"type", "fn f() { let x: crate::utils::Widget = 0; }"},
		{"pattern", "enum E { V(i32) }\nfn f(e: E) { match e { crate::E::V(x) => { let _ = x; }, } }"},
	} {
		bag := parseWithBag(t, tc.src)
		if !hasCodeIn(bag, diagnostics.EName008) {
			t.Errorf("%s: %q must report E-NAME-008, got: %v", tc.name, tc.src, bag.All())
		}
	}
}

// TestParseRetiredRootPrefixNamesTheReplacement pins the half of the message a
// reader acts on. A code alone tells them *that* something is wrong; only the
// message tells them what to write instead.
func TestParseRetiredRootPrefixNamesTheReplacement(t *testing.T) {
	bag := parseWithBag(t, "use crate::utils::add;")
	for _, d := range bag.All() {
		if d.Code != diagnostics.EName008 {
			continue
		}
		if !strings.Contains(d.Message, "nova::") {
			t.Fatalf("E-NAME-008 must name `nova::`, got %q", d.Message)
		}
		if strings.Contains(d.Message, "expected") {
			t.Fatalf("E-NAME-008 must not fall back to a generic parse message, got %q", d.Message)
		}
		return
	}
	t.Fatalf("no E-NAME-008 was produced: %v", bag.All())
}

// TestParseRetiredPrefixOnlyAtTheHead keeps the rule narrow: a later segment
// spells one module or item inside a path, so `utils::crate` is an ordinary
// unresolved name rather than a root prefix, and must not claim E-NAME-008.
func TestParseRetiredPrefixOnlyAtTheHead(t *testing.T) {
	bag := parseWithBag(t, "use utils::crate::add;")
	if hasCodeIn(bag, diagnostics.EName008) {
		t.Fatalf("a non-head `crate` segment must not be read as a root prefix: %v", bag.All())
	}
}
