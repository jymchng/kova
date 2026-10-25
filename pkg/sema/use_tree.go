package sema

import (
	"strings"

	"github.com/kova/kova-compiler/pkg/ast"
	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// ---- Use-tree expansion and import resolution ----
//
// A `use` declaration is a *tree*, not a list. `use std::{io::{self, Read},
// collections::HashMap as Map}` names three imports, and the three of them are
// written at three different depths of one declaration. The resolver used to
// read only the first `Parts` list of each top-level member, so every grouped
// import was silently dropped: `use std::{string, io};` parsed without a
// complaint and bound nothing, and the body that relied on it failed later with
// `unknown function is_ascii` -- a message that never mentions the import that
// did not happen.
//
// This file turns one `use` tree into a flat, canonical import list
// (expandUseTree) and then resolves that list against the module tree
// (resolver.bindUse). Grouping, aliases and `self` are decided here, once, so
// every consumer of an import sees the same bindings.

// flatImport is one canonical import produced by expanding a `use` tree.
type flatImport struct {
	// Parts is the full segment list the import names after group expansion.
	// `use nova::config::{Config, load as load_config}` expands to
	// {Parts: [nova config Config]} and {Parts: [nova config load],
	// Alias: "load_config"}.
	Parts []string
	// Alias is the local name written after `as`, if any.
	Alias string
	// Glob records a `*` member. Glob imports are not enabled in this
	// version (PRD p2-01 section 5), so the resolver reports one instead of
	// binding everything the source module happens to declare.
	Glob bool
	// IsModule records that the path names a module rather than an item
	// inside one: the `self` member of a group, or `use foo::bar` where bar
	// is a module.
	IsModule bool
	// Span is the span of the member as written.
	Span diagnostics.Span
	// Written is the member as it was written, for diagnostics.
	Written string
}

// expandUseTree flattens a list of use paths into individual imports.
//
// A group member inherits the prefix of the path it is written in, so
// `use std::{io, fs}` yields `std::io` and `std::fs`. A `self` member names
// the prefix module itself: `use std::{io, self}` imports `std`. Nested groups
// work because expansion is recursive: `use std::{io::{self, Read}}` yields
// `std::io` (the `self` member) and `std::io::Read`.
//
// A *leading* `self::` denotes the module the `use` is written in and is folded
// away; the resolver then treats the remaining path as relative, which resolves
// against that same module first. `super` and `nova` are kept verbatim because
// only the resolver knows the module tree.
func expandUseTree(paths []ast.UsePath) []flatImport {
	var out []flatImport

	var walk func(prefix []string, up ast.UsePath)
	walk = func(prefix []string, up ast.UsePath) {
		segs := up.Parts
		selfHead := false
		for len(segs) > 0 && segs[0] == "self" {
			segs = segs[1:]
			selfHead = true
		}
		full := append(append([]string{}, prefix...), segs...)
		written := strings.Join(up.Parts, "::")
		if up.Glob {
			written += "::*"
		}
		if len(up.Group) > 0 {
			for _, g := range up.Group {
				walk(full, g)
			}
			return
		}
		if selfHead && len(segs) == 0 {
			// `self` names the module reached so far, not an item in it.
			// `use self;` on its own names the current module, which has no
			// name of its own to bind, so it expands to nothing.
			if len(prefix) == 0 {
				return
			}
			out = append(out, flatImport{Parts: full, IsModule: true, Span: up.Span, Written: written})
			return
		}
		out = append(out, flatImport{
			Parts:   full,
			Alias:   up.Alias,
			Glob:    up.Glob,
			Span:    up.Span,
			Written: written,
		})
	}

	for _, p := range paths {
		walk(nil, p)
	}
	return out
}

// novaRoot returns the module whose FullPath is "" (the nova root), falling
// back to the first module the way findModuleFromRoot does.
func (r *resolver) novaRoot() *Module {
	for _, m := range r.prog.Modules {
		if m.FullPath == "" {
			return m
		}
	}
	if len(r.prog.Modules) > 0 {
		return r.prog.Modules[0]
	}
	return nil
}

// walkModules follows child modules as far as the segments allow, returning
// the module it reached and the segments that are not module names.
//
// A segment may also name a module the current module *re-exports*
// (`pub use nova::io;`), which is how a facade republishes a module instead of
// an item: without the Reexports check, `use facade::io::shout` stopped at
// `facade` and reported `facade::io` as an unresolved module path.
func (r *resolver) walkModules(start *Module, parts []string) (*Module, []string) {
	if start == nil {
		return nil, nil
	}
	if len(parts) == 0 {
		// Nothing left to name: the prefix itself is the module, as in
		// `super::root_item` (the parent module) and `nova::x` where x is
		// reached after the root.
		return start, nil
	}
	cur := start
	i := 0
	for i < len(parts) {
		next := cur.SubModules[parts[i]]
		if next == nil {
			if re, ok := cur.Reexports[parts[i]]; ok && re.IsModule {
				next = r.moduleByPath(re.SourceModule)
			}
		}
		if next == nil {
			break
		}
		cur = next
		i++
	}
	if i == 0 {
		return nil, parts
	}
	return cur, parts[i:]
}

// findModuleBySegments resolves a module by exact prefix of its registered
// full path. It covers the modules the modloader registers without a complete
// parent chain -- the standard library's `std::string` in particular, which the
// root's SubModules does not necessarily list -- and any deeper module whose
// full path is spelled out in the import.
func (r *resolver) findModuleBySegments(parts []string) (*Module, []string) {
	var best *Module
	bestLen := 0
	for _, mod := range r.prog.Modules {
		if mod.FullPath == "" {
			continue
		}
		segs := strings.Split(mod.FullPath, "::")
		if len(segs) > len(parts) || len(segs) <= bestLen {
			continue
		}
		match := true
		for i := range segs {
			if segs[i] != parts[i] {
				match = false
				break
			}
		}
		if match {
			best = mod
			bestLen = len(segs)
		}
	}
	if best == nil {
		return nil, nil
	}
	return best, parts[bestLen:]
}

// novaRootHead is the path prefix that names the nova root: `nova::a::b` is
// `a::b` resolved from the root module rather than from the importing module.
// It is the only root prefix; the older spelling is rejected by pkg/parser with
// E-NAME-008, so nothing here has to consider it.
const novaRootHead = "nova"

// lookupUseModule resolves the longest module prefix of parts. The spelling
// rules are the ones PRD p2-01 section 8 asks for: `nova::` is the nova root,
// each leading `super` climbs one parent, and an unprefixed path is relative to
// the module the `use` is written in -- tried against that module first, then
// each of its ancestors, then the nova root, so an inner module shadows an
// outer one exactly as every other name lookup in the checker does.
//
// It returns the module reached and the segments that name something inside it
// (the item path), or nil when no module prefix resolves at all.
func (r *resolver) lookupUseModule(m *Module, parts []string) (*Module, []string) {
	parts = append([]string{}, parts...)
	if len(parts) == 0 {
		// The whole path was consumed by the item: it is declared in the
		// module the `use` is written in (`use Shape;` beside `enum Shape`).
		return m, nil
	}

	if len(parts) > 0 && parts[0] == novaRootHead {
		if mod, rest := r.walkModules(r.novaRoot(), parts[1:]); mod != nil {
			return mod, rest
		}
		return r.findModuleBySegments(parts[1:])
	}

	base := m
	i := 0
	for i < len(parts) && parts[i] == "super" {
		if base == nil || base.Parent == nil {
			return nil, nil
		}
		base = base.Parent
		i++
	}
	if i > 0 {
		if mod, rest := r.walkModules(base, parts[i:]); mod != nil {
			return mod, rest
		}
		return r.findModuleBySegments(parts[i:])
	}

	if len(parts) > 0 && parts[0] == "self" {
		if mod, rest := r.walkModules(m, parts[1:]); mod != nil {
			return mod, rest
		}
		return r.findModuleBySegments(parts[1:])
	}

	for cur := m; cur != nil; cur = cur.Parent {
		if mod, rest := r.walkModules(cur, parts); mod != nil {
			return mod, rest
		}
	}
	// The standard library and other modules registered under a full path that
	// the tree walk cannot reach.
	if mod, rest := r.findModuleBySegments(parts); mod != nil {
		return mod, rest
	}
	return nil, nil
}

// lookupExport reports whether src declares item, and with what visibility.
// The declaration lists are scanned rather than the symbol table because the
// symbol table is keyed by a mangled spelling that shortens nested module paths
// (see mangleName), and an import has to match the declaration itself.
func (r *resolver) lookupExport(src *Module, item string) (ast.Visibility, bool) {
	if src == nil {
		return ast.VisPrivate, false
	}
	for _, f := range src.Functions {
		if f.Name == item && !f.IsMethod {
			return f.Visibility, true
		}
	}
	for _, s := range src.Structs {
		if s.Named != nil && s.Named.Name == item {
			return s.Named.Visibility, true
		}
	}
	for _, e := range src.Enums {
		if e.Named != nil && e.Named.Name == item {
			return e.Named.Visibility, true
		}
	}
	for _, t := range src.Traits {
		if t.Named != nil && t.Named.Name == item {
			return t.Named.Visibility, true
		}
	}
	for _, c := range src.Consts {
		if c.Name == item {
			if c.Decl != nil {
				return c.Decl.Visibility, true
			}
			return ast.VisPrivate, true
		}
	}
	for _, s := range src.Statics {
		if s.Name == item {
			if s.Decl != nil {
				return s.Decl.Visibility, true
			}
			return ast.VisPrivate, true
		}
	}
	for _, ta := range src.TypeAliases {
		if ta.Name == item {
			return ast.VisPub, true
		}
	}
	if _, ok := src.SubModules[item]; ok {
		return ast.VisPub, true
	}
	return ast.VisPrivate, false
}

// collectReexports records the items m republishes with `pub use`, before any
// import is resolved. Doing it in a pass of its own keeps the result
// independent of the order pkg/sema happens to visit modules in: a module that
// imports through a facade must not care whether the facade came first.
func (r *resolver) collectReexports(m *Module) {
	for _, item := range m.Items {
		ud, ok := item.(*ast.UseDecl)
		if !ok || ud.Visibility != ast.VisPub {
			continue
		}
		for _, fi := range expandUseTree(ud.Paths) {
			if fi.Glob || len(fi.Parts) == 0 {
				continue
			}
			src, rest := r.lookupUseModule(m, fi.Parts)
			if src == nil {
				continue
			}
			local := fi.Alias
			orig := ""
			isModule := fi.IsModule
			if fi.IsModule {
				if len(rest) != 0 {
					continue
				}
				orig = local
				if orig == "" {
					segs := strings.Split(src.FullPath, "::")
					orig = segs[len(segs)-1]
				}
			} else {
				if len(rest) != 1 {
					// The path did not consume exactly one trailing item, so
					// this member does not name something the facade can
					// republish. bindUse reports it in the resolving pass.
					continue
				}
				orig = rest[0]
				if _, ok := src.SubModules[orig]; ok {
					isModule = true
				}
			}
			if local == "" {
				local = orig
			}
			m.Reexports[local] = &UseImport{
				LocalName:    local,
				SourceModule: src.FullPath,
				OriginalName: orig,
				IsModule:     isModule,
				IsReexport:   true,
			}
		}
	}
}

// reexportResult is the outcome of walking a re-export chain.
type reexportResult struct {
	Module *Module
	Item   string
	Vis    ast.Visibility
	Found  bool
	// Cyclic says the chain ran back into a link it had already walked. It is
	// reported separately from a chain that simply ends nowhere: the two are
	// different programs and deserve different diagnostics (PRD p2-01
	// section 12).
	Cyclic bool
}

// followReexport resolves item through the `pub use` bindings of src, and
// through the re-exports those lead to. A chain that revisits a link it has
// already walked is a cycle; PRD p2-01 section 16 requires it to be reported
// deterministically rather than recursing until the stack runs out.
func (r *resolver) followReexport(src *Module, item string, seen map[string]bool) reexportResult {
	key := src.FullPath + "::" + item
	if seen[key] {
		return reexportResult{Cyclic: true}
	}
	seen[key] = true
	re, ok := src.Reexports[item]
	if !ok {
		return reexportResult{}
	}
	target := r.moduleByPath(re.SourceModule)
	if target == nil {
		return reexportResult{}
	}
	if vis, ok := r.lookupExport(target, re.OriginalName); ok {
		return reexportResult{Module: target, Item: re.OriginalName, Vis: vis, Found: true}
	}
	return r.followReexport(target, re.OriginalName, seen)
}

// findExportedItem searches the whole nova for a public item of the given
// name, in module order so the result is deterministic. It is the import-side
// twin of the short-name slot the symbol table keeps for `pub` declarations.
func (r *resolver) findExportedItem(item string) (*Module, ast.Visibility, bool) {
	for _, mod := range r.prog.Modules {
		if vis, ok := r.lookupExport(mod, item); ok && vis == ast.VisPub {
			return mod, vis, true
		}
	}
	return nil, ast.VisPrivate, false
}

// moduleByPath finds a module by its registered full path.
func (r *resolver) moduleByPath(path string) *Module {
	for _, m := range r.prog.Modules {
		if m.FullPath == path {
			return m
		}
	}
	return nil
}

// resolveUses resolves every `use` declaration of m into bindings in
// m.UseImports. Grouped imports, aliases, `self` members, re-exports and the
// path prefixes are all handled here; diagnostics name both the member as it
// was written and the path it expanded to, which is what makes a bad member of
// a nested group findable (PRD p2-01 section 10).
func (r *resolver) resolveUses(m *Module) {
	for _, item := range m.Items {
		ud, ok := item.(*ast.UseDecl)
		if !ok {
			continue
		}
		for _, fi := range expandUseTree(ud.Paths) {
			r.bindUse(m, ud, fi)
		}
	}
}

// bindUse resolves one expanded import and records it in m.UseImports.
func (r *resolver) bindUse(m *Module, ud *ast.UseDecl, fi flatImport) {
	if fi.Glob {
		r.prog.Bag.Error(diagnostics.EUseGlob, fi.Span,
			"glob import `%s` is not enabled; name the imported items explicitly", fi.Written)
		return
	}
	if len(fi.Parts) == 0 {
		return
	}

	// A path the module tree consumes completely names the module itself:
	// `use std::io`, `use nova::utils`, and the `self` member of a group.
	// This is tried first because the last segment of such a path is part of
	// the module name, not an item in it.
	if mod, rest := r.lookupUseModule(m, fi.Parts); mod != nil && len(rest) == 0 {
		segs := strings.Split(mod.FullPath, "::")
		orig := segs[len(segs)-1]
		local := fi.Alias
		if local == "" {
			local = orig
		}
		r.bindName(m, fi, local, mod, orig, true)
		return
	}
	if fi.IsModule {
		r.reportUnresolvedModule(m, fi, strings.Join(fi.Parts, "::"))
		return
	}

	item := fi.Parts[len(fi.Parts)-1]
	modParts := fi.Parts[:len(fi.Parts)-1]
	src, rest := r.lookupUseModule(m, modParts)
	if src == nil || len(rest) != 0 {
		r.reportUnresolvedModule(m, fi, strings.Join(modParts, "::"))
		return
	}

	if _, ok := src.SubModules[item]; ok {
		child := src.SubModules[item]
		local := fi.Alias
		if local == "" {
			local = item
		}
		r.bindName(m, fi, local, child, item, true)
		return
	}

	vis, ok := r.lookupExport(src, item)
	resolvedItem := item
	resolvedSrc := src
	if !ok {
		// The name may be republished by src with `pub use`.
		re := r.followReexport(src, item, make(map[string]bool))
		switch {
		case re.Found:
			resolvedSrc, resolvedItem, vis, ok = re.Module, re.Item, re.Vis, true
		case re.Cyclic:
			r.prog.Bag.Error(diagnostics.EUseCycle, fi.Span,
				"re-export cycle: `%s` in module `%s` re-exports itself", item, src.FullPath)
			return
		}
	}
	if !ok && len(modParts) == 0 {
		// A bare `use Name` has no module to be relative to. Fall back to the
		// nova-wide short-name reach the rest of the checker already gives a
		// `pub` item, so `use Shape;` beside a `shape::Shape` declaration
		// keeps working; a name nothing declares still fails below.
		if target, vis2, found := r.findExportedItem(item); found {
			resolvedSrc, resolvedItem, vis, ok = target, item, vis2, true
		}
	}
	if !ok {
		r.reportUnresolvedItem(m, src, fi, item)
		return
	}
	if vis == ast.VisPrivate && resolvedSrc != m {
		r.prog.Bag.Error(diagnostics.EUseVis, fi.Span,
			"`%s` is private, so importing it into module `%s` is not allowed",
			item, moduleDisplayName(m))
		return
	}

	local := fi.Alias
	if local == "" {
		local = item
	}
	r.bindName(m, fi, local, resolvedSrc, resolvedItem, false)
}

// reportUnresolvedModule reports an import whose *module* part names nothing.
// The expanded path is printed, plus the member as it was written when the two
// differ, so a bad member of a nested group is identifiable from the message:
// `use std::{io, nope::Thing}` says which member failed, not just that the
// declaration did.
func (r *resolver) reportUnresolvedModule(m *Module, fi flatImport, expanded string) {
	if fi.Written == "" || fi.Written == expanded {
		r.prog.Bag.Error(diagnostics.EName007, fi.Span,
			"unresolved module path: %s (written in module %s)", expanded, moduleDisplayName(m))
		return
	}
	r.prog.Bag.Error(diagnostics.EName007, fi.Span,
		"unresolved module path: %s (member `%s`, written in module %s)",
		expanded, fi.Written, moduleDisplayName(m))
}

// reportUnresolvedItem reports an import whose module resolves but which names
// no item that module declares or re-exports.
func (r *resolver) reportUnresolvedItem(m, src *Module, fi flatImport, item string) {
	where := moduleDisplayName(src)
	if m == src {
		where = moduleDisplayName(m)
	}
	r.prog.Bag.Error(diagnostics.EUseUnresolved, fi.Span,
		"use path `%s` does not resolve: module `%s` declares no item `%s` and does not re-export one",
		fi.Written, where, item)
}

// bindName records one local binding, rejecting a second, different import of
// the same name (PRD p2-01 section 8: "duplicate imports with different aliases
// are allowed; duplicate names are not" -- the same import twice is fine).
func (r *resolver) bindName(m *Module, fi flatImport, local string, src *Module, orig string, isModule bool) {
	if prev, exists := m.UseImports[local]; exists {
		if prev.SourceModule == src.FullPath && prev.OriginalName == orig && prev.IsModule == isModule {
			return
		}
		r.prog.Bag.Error(diagnostics.EUseDup, fi.Span,
			"duplicate imported name `%s`: already bound to `%s::%s`", local, prev.SourceModule, prev.OriginalName)
		return
	}
	m.UseImports[local] = &UseImport{
		LocalName:    local,
		SourceModule: src.FullPath,
		OriginalName: orig,
		IsModule:     isModule,
	}
}

// moduleDisplayName is the name a diagnostic uses for a module. The nova root
// has the empty full path, which reads badly in a message.
func moduleDisplayName(m *Module) string {
	if m == nil {
		return ""
	}
	if m.FullPath == "" {
		return "<nova root>"
	}
	return m.FullPath
}
