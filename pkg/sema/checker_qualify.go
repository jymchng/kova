package sema

import "strings"

// ---- Module-relative qualified name resolution ----
//
// A multi-segment name written in a body (`wrap::shout`, `Point::new`) is
// spelled *relative to the module the body belongs to*, but the symbol table
// stores declarations under a name derived from the declaring module's own
// path. For a module that is a file of the nova the two spellings agree
// (`b::shout` in b.kova is stored as `b::shout`), so the direct lookup worked.
//
// They disagree as soon as the declaring module is *nested inside another one*:
// the body of `mod wrap { .. }` written in a.kova is the module `a::wrap`
// (pkg/sema's expandInlineModules), so its `shout` is stored as
// `a::wrap::shout` while the body of a.kova itself -- the module `a` -- writes
// the call as `wrap::shout`. The direct lookup missed, and the caller then fell
// back to the *last segment* of the path, which in a.kova is the unrelated
// `a::shout`:
//
//	mod wrap { pub fn shout() -> i32 { return 31; } }   // a.kova
//	pub fn shout() -> i32 { return wrap::shout() + 100; }
//
// resolved `wrap::shout()` to a.kova's own `shout`, which called itself: the
// program type-checked and then died of stack overflow at run time.
//
// qualifiedCandidates fixes that by trying the path as the *current* module
// spells it before trying the root-relative spelling: the innermost module
// scope wins, exactly as it does for a single-segment name, and the enclosing
// module's same-named item can no longer shadow a nested module's item.

// qualifiedCandidates lists the spellings under which a multi-segment path can
// be registered, innermost scope first: the path relative to the module
// currently being checked, then relative to each of its ancestors, and finally
// as written (which is the path relative to the nova root). A path with a
// single segment has exactly one spelling and is returned as-is.
func (c *checker) qualifiedCandidates(path []string) []string {
	// `nova::a::b` names `a::b` at the nova root, so the prefix is dropped and
	// the remaining path is looked up root-relative -- *not* against the current
	// module, which a bare multi-segment path would be. Before the rename the
	// old spelling was read as an ordinary first segment, so it matched no
	// symbol at all and only the last-segment fallbacks of the individual
	// callers made it appear to work -- and select the wrong item when two
	// modules declared the same name.
	if len(path) > 1 && path[0] == novaRootHead {
		path = path[1:]
	}
	joined := strings.Join(path, "::")
	if len(path) <= 1 {
		return []string{joined}
	}
	out := make([]string, 0, 5)
	// A path whose first segment is a module this module imported resolves
	// against that module first: `use std::string as str_util;` makes
	// `str_util::is_ascii` name std::string's `is_ascii`.
	if cand, ok := c.importQualifiedCandidate(path); ok {
		out = append(out, cand)
	}
	if c.cur != nil && c.cur.FullPath != "" {
		segs := strings.Split(c.cur.FullPath, "::")
		// Longest prefix first: the current module, then its parent, ...
		for i := len(segs); i >= 1; i-- {
			out = append(out, strings.Join(segs[:i], "::")+"::"+joined)
		}
	}
	// Root-relative last, so a nested module's own declaration wins over a
	// same-named one at the nova root (the shadowing order of every other
	// name lookup in the checker).
	return append(out, joined)
}

// userDeclaresFunction reports whether the module declares a function under
// this path. Built-ins consult it so that a user declaration of the same name
// wins: a name a module declares is that module's name, and a built-in that
// silently replaced it would run code the reader never wrote (see the
// arg_count()/arg(i) built-ins in checkCall).
func (c *checker) userDeclaresFunction(path []string) bool {
	return c.lookupQualifiedFunction(path) != nil
}

// lookupQualifiedFunction resolves a multi-segment function path against the
// spellings qualifiedCandidates produces and returns the first match, or nil
// when the path names no declared function.
func (c *checker) lookupQualifiedFunction(path []string) *Function {
	for _, cand := range c.qualifiedCandidates(path) {
		if f, ok := c.prog.Symbols.Functions[cand]; ok {
			return f
		}
	}
	return nil
}

// qualifiedConstCandidates lists the spellings under which a multi-segment
// constant path can be registered, using the same module-relative order as
// qualifiedCandidates. Constants live in their own table, so they need their
// own lookup.
func (c *checker) lookupQualifiedConst(path []string) *Const {
	for _, cand := range c.qualifiedCandidates(path) {
		if con, ok := c.prog.Symbols.Consts[cand]; ok {
			return con
		}
	}
	return nil
}
