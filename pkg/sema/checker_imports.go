package sema

import "strings"

// ---- Reading imports back in the checker ----
//
// resolveUses (pkg/sema/use_tree.go) records what a module imported, but a
// binding is only worth recording if the name lookups read it. These helpers
// are the read side: they turn a local name the current module imported into
// the declaration it denotes, so that
//
//	mod utils; use utils::{add, Widget as W};
//
// lets the body of the importing module call `add(..)` and name the type `W`.
// Without them the import was accepted and then ignored: the call reported
// `E-CALL-114 unknown function add`, which blames the call for a binding the
// compiler never made.

// moduleByPath finds a module by its registered full path.
func (c *checker) moduleByPath(path string) *Module {
	for _, m := range c.prog.Modules {
		if m.FullPath == path {
			return m
		}
	}
	return nil
}

// importedItem resolves a single-segment name the current module imported with
// `use` to the module that declares it and the declaring name. It reports ok
// only for a binding that names an *item*: a binding that names a module is
// handled by importedModule instead, since a module is not a value.
func (c *checker) importedItem(local string) (*Module, string, bool) {
	if c.cur == nil {
		return nil, "", false
	}
	ui, ok := c.cur.UseImports[local]
	if !ok || ui.IsModule {
		return nil, "", false
	}
	src := c.moduleByPath(ui.SourceModule)
	if src == nil {
		return nil, "", false
	}
	return src, ui.OriginalName, true
}

// importedModule resolves a single-segment name that denotes a module the
// current module imported, either as `use a::b` or as the `self` member of a
// group (`use a::{b, self}`).
func (c *checker) importedModule(local string) *Module {
	if c.cur == nil {
		return nil
	}
	ui, ok := c.cur.UseImports[local]
	if !ok || !ui.IsModule {
		return nil
	}
	return c.moduleByPath(ui.SourceModule)
}

// importedFunction resolves a bare function name through the importing module's
// bindings.
func (c *checker) importedFunction(local string) *Function {
	src, orig, ok := c.importedItem(local)
	if !ok {
		return nil
	}
	for _, f := range src.Functions {
		if f.Name == orig && !f.IsMethod {
			return f
		}
	}
	return nil
}

// importedType resolves a bare type name through the importing module's
// bindings. This is what makes an alias usable in type position:
// `use utils::Widget as W;` then `fn f(w: W)`.
func (c *checker) importedType(local string) *NamedType {
	src, orig, ok := c.importedItem(local)
	if !ok {
		return nil
	}
	for _, s := range src.Structs {
		if s.Named != nil && s.Named.Name == orig {
			return s.Named
		}
	}
	for _, e := range src.Enums {
		if e.Named != nil && e.Named.Name == orig {
			return e.Named
		}
	}
	for _, t := range src.Traits {
		if t.Named != nil && t.Named.Name == orig {
			return t.Named
		}
	}
	return nil
}

// importedConst resolves a bare constant name through the importing module's
// bindings.
func (c *checker) importedConst(local string) *Const {
	src, orig, ok := c.importedItem(local)
	if !ok {
		return nil
	}
	for _, con := range src.Consts {
		if con != nil && con.Name == orig {
			return con
		}
	}
	return nil
}

// importQualifiedCandidate rewrites a multi-segment path whose first segment is
// a module alias into the path the alias stands for, so an aliased call,
// constant, type or associated item resolves as if the module had been spelled
// out: `use std::string as str_util;` then `str_util::is_ascii(s)`.
func (c *checker) importQualifiedCandidate(path []string) (string, bool) {
	if c.cur == nil || len(path) < 2 {
		return "", false
	}
	mod := c.importedModule(path[0])
	if mod == nil || mod.FullPath == "" {
		return "", false
	}
	segs := append(strings.Split(mod.FullPath, "::"), path[1:]...)
	return strings.Join(segs, "::"), true
}

// qualifierIsImported reports whether path[0] names a module this module
// imported. It is used to decide whether a failed qualified lookup should
// mention the import rather than blame the callee.
func (c *checker) qualifierIsImported(path []string) bool {
	return len(path) >= 2 && c.importedModule(path[0]) != nil
}
