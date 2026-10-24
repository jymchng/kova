package sema

import (
        "fmt"
        "path/filepath"
        "strings"

        "github.com/kova/kova-compiler/pkg/ast"
        "github.com/kova/kova-compiler/pkg/diagnostics"
        "github.com/kova/kova-compiler/pkg/meta"
)

// resolver walks the AST and registers all top-level declarations into the
// global symbol table. It does NOT type-check function bodies; that is the
// checker's job.
type resolver struct {
        prog    *Program
        current *Module
}

func newResolver(prog *Program) *resolver {
        return &resolver{prog: prog}
}

func (r *resolver) resolveModule(m *Module) {
        r.current = m
        for _, item := range m.Items {
                r.resolveItem(m, item)
        }
}

func (r *resolver) resolveItem(m *Module, item ast.Item) {
        switch v := item.(type) {
        case *ast.FnDecl:
                r.resolveFn(m, v)
        case *ast.StructDecl:
                r.resolveStruct(m, v)
        case *ast.EnumDecl:
                r.resolveEnum(m, v)
        case *ast.TraitDecl:
                r.resolveTrait(m, v)
        case *ast.ImplDecl:
                r.resolveImpl(m, v)
        case *ast.ConstDecl:
                r.resolveConst(m, v)
        case *ast.StaticDecl:
                r.resolveStatic(m, v)
        case *ast.TypeAliasDecl:
                r.resolveTypeAlias(m, v)
        case *ast.ModDecl:
                // Inline module (`mod foo { ... }`). Its body is a module of
                // its own -- pkg/sema's expandInlineModules appends it to
                // prog.Modules before this pass runs, so the body's items are
                // resolved there, under the module path `foo`. Resolving them
                // again here would register every declaration a second time.
                // File modules (`mod foo;`) are loaded by pkg/modloader and
                // likewise resolve in the module that owns the file.
        case *ast.UseDecl:
                // Uses are recorded for later resolution
                for _, up := range v.Paths {
                        m.Uses = append(m.Uses, &Use{
                                Path: strings.Join(up.Parts, "::"),
                                Span: up.Span,
                        })
                }
        case *ast.LetStmt:
                // comptime let at top level - register as a const
                r.resolveComptimeLet(m, v)
        }
}

func moduleBase(path string) string {
        return strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
}

// mangleName produces a unique path-name for an item.
func mangleName(m *Module, name string) string {
        base := moduleBase(m.FullPath)
        if base == "" {
                return name
        }
        return base + "::" + name
}

// mangleLLVM produces a C-safe symbol for the linker.
func mangleLLVM(m *Module, name string) string {
        base := moduleBase(m.FullPath)
        return "kova_" + sanitize(base) + "_" + sanitize(name)
}

func sanitize(s string) string {
        var b strings.Builder
        for _, c := range s {
                if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') {
                        b.WriteRune(c)
                } else {
                        b.WriteByte('_')
                }
        }
        return b.String()
}

func (r *resolver) resolveFn(m *Module, fn *ast.FnDecl) {
        if fn.Name == "" {
                return
        }
        // Skip compile-time-only functions from the runtime symbol table.
        // This includes:
        //   - @proc_macro: legacy proc macros (interpreted at compile time)
        //   - @derive_macro: user-defined derive macros
        //   - @attr_macro: user-defined attribute macros
        //   - @func_macro: user-defined function-like proc macros
        //   - comptime fn: compile-time-only functions
        // These functions are never emitted as runtime code; they live
        // entirely in their respective macro registries.
        for _, attr := range fn.Attrs {
                switch attr.Name {
                case "proc_macro", "derive_macro", "attr_macro", "func_macro", "annotation_processor":
                        return
                }
        }
        if fn.IsComptime {
                return
        }
        if _, exists := r.prog.Symbols.Functions[fn.Name]; exists && fn.Visibility == ast.VisPub {
                // Allow redefinition across modules by mangling path
        }
        path := mangleName(m, fn.Name)
        f := &Function{
                Name:       fn.Name,
                Path:       path,
                Visibility: fn.Visibility,
                IsAsync:    fn.IsAsync,
                IsExtern:   fn.IsExtern,
                IsGeneric:  len(fn.Generics) > 0,
                Attrs:      fn.Attrs,
                Span:       fn.S,
                Decl:       fn,
                LLVMName:   mangleLLVM(m, fn.Name),
        }
        f.GenericParams = append(f.GenericParams, fn.Generics...)
        // Add to module's function list
        m.Functions = append(m.Functions, f)
        // Register in symbol table — short name only for pub items or root module
        // Private items are only registered by full path (module::name)
        if fn.Visibility == ast.VisPub || m.FullPath == "" {
                if _, ok := r.prog.Symbols.Functions[fn.Name]; !ok {
                        r.prog.Symbols.Functions[fn.Name] = f
                }
        }
        // Always register by mangled path for cross-module access
        r.prog.Symbols.Functions[path] = f
}

func (r *resolver) resolveStruct(m *Module, sd *ast.StructDecl) {
        if _, exists := r.prog.Symbols.Types[mangleName(m, sd.Name)]; exists {
                r.prog.Bag.Error(diagnostics.EName003, sd.S, "duplicate type %s", sd.Name)
                return
        }
        // Validate generic-param ordering: required params must precede
        // defaulted params (e.g. `[K, V = i32]` is OK; `[K = i32, V]` is not).
        seenDefault := false
        for _, gp := range sd.Generics {
                if gp.Default != nil {
                        seenDefault = true
                        continue
                }
                if seenDefault {
                        r.prog.Bag.Error(diagnostics.EName004, gp.Span,
                                "generic parameter `%s` has no default, but follows a parameter with a default; required parameters must precede defaulted parameters",
                                gp.Name)
                }
        }
        nt := &NamedType{
                Kind:       NamedStruct,
                Name:       sd.Name,
                Path:       mangleName(m, sd.Name),
                IsAttr:     sd.IsAttribute,
                Visibility: sd.Visibility,
                Span:       sd.S,
        }
        if sd.IsAttribute {
                nt.Kind = NamedAttribute
        }
        // Pre-register generic params (including default type args and
        // comptime value params).
        nt.Generics = r.registerGenerics(sd.Generics)
        // Build fields - types resolved lazily (checker does full resolution)
        for i, f := range sd.Fields {
                nt.Fields = append(nt.Fields, Field{
                        Name:  f.Name,
                        Index: i,
                        IsPub: f.IsPub,
                })
        }
        nt.Symbol = &Symbol{Kind: SymType, Name: sd.Name, Named: nt, Span: sd.S}
        // The bare name is shared with any same-named type in another module,
        // so the first declaration keeps it (the root module, resolved first,
        // wins over a child module); every declaration stays reachable by its
        // mangled path.
        if _, ok := r.prog.Symbols.Types[sd.Name]; !ok {
                r.prog.Symbols.Types[sd.Name] = nt
        }
        r.prog.Symbols.Types[nt.Path] = nt
        r.prog.Types.Named[nt.Path] = nt
        m.Structs = append(m.Structs, &Struct{Named: nt, Decl: sd, Span: sd.S})
}

func (r *resolver) resolveEnum(m *Module, ed *ast.EnumDecl) {
        if _, exists := r.prog.Symbols.Types[mangleName(m, ed.Name)]; exists {
                r.prog.Bag.Error(diagnostics.EName003, ed.S, "duplicate type %s", ed.Name)
                return
        }
        nt := &NamedType{
                Kind:       NamedEnum,
                Name:       ed.Name,
                Path:       mangleName(m, ed.Name),
                Visibility: ed.Visibility,
                Span:       ed.S,
        }
        // Pre-register generic params, exactly like structs: without them a
        // generic enum is indistinguishable from a non-generic one, so
        // `Enum[T]::Variant(...)` and `Enum[T]` type annotations are rejected
        // and variant field types are resolved outside any type environment
        // (reporting bogus "unknown type T" errors).
        nt.Generics = r.registerGenerics(ed.Generics)
        for i, v := range ed.Variants {
                nt.Variants = append(nt.Variants, Variant{
                        Name:    v.Name,
                        IsUnit:  v.IsUnit,
                        IsTuple: v.IsTuple,
                        Disc:    int64(i),
                })
        }
        nt.Symbol = &Symbol{Kind: SymType, Name: ed.Name, Named: nt, Span: ed.S}
        if _, ok := r.prog.Symbols.Types[ed.Name]; !ok {
                r.prog.Symbols.Types[ed.Name] = nt
        }
        r.prog.Symbols.Types[nt.Path] = nt
        r.prog.Types.Named[nt.Path] = nt
        m.Enums = append(m.Enums, &Enum{Named: nt, Decl: ed, Span: ed.S})
}

func (r *resolver) resolveTrait(m *Module, td *ast.TraitDecl) {
        if _, exists := r.prog.Symbols.Types[mangleName(m, td.Name)]; exists {
                r.prog.Bag.Error(diagnostics.EName003, td.S, "duplicate type %s", td.Name)
                return
        }
        nt := &NamedType{
                Kind:       NamedTrait,
                Name:       td.Name,
                Path:       mangleName(m, td.Name),
                Visibility: td.Visibility,
                Span:       td.S,
        }
        // Resolve supertraits
        for _, st := range td.Supertraits {
                if snt, ok := st.(*ast.NamedType); ok {
                        name := snt.Path[len(snt.Path)-1]
                        if superNT, ok := r.prog.Symbols.Types[name]; ok && superNT.Kind == NamedTrait {
                                nt.SuperTraits = append(nt.SuperTraits, superNT)
                        }
                }
        }
        nt.Symbol = &Symbol{Kind: SymType, Name: td.Name, Named: nt, Span: td.S}
        if _, ok := r.prog.Symbols.Types[td.Name]; !ok {
                r.prog.Symbols.Types[td.Name] = nt
        }
        r.prog.Symbols.Types[nt.Path] = nt
        r.prog.Types.Named[nt.Path] = nt
        m.Traits = append(m.Traits, &Trait{Named: nt, Decl: td, Span: td.S})
}

// resolveUses processes `use` declarations in a module and populates the
// module's UseImports map. This enables cross-module symbol resolution
// during type checking.
func (r *resolver) resolveUses(m *Module) {
        for _, u := range m.Uses {
                parts := strings.Split(u.Path, "::")
                if len(parts) == 0 {
                        continue
                }
                // Find the source module by walking the module tree
                var sourceModule *Module
                // Try relative to current module first, then from root
                sourceModule = r.findModule(m, parts[:len(parts)-1])
                if sourceModule == nil {
                        // Try from root
                        sourceModule = r.findModuleFromRoot(parts[:len(parts)-1])
                }
                // For std::* use paths, the modloader registers the module
                // under path "std::<name>". The user-written `use std::string;`
                // has parts=["std", "string"], so parts[:len-1]=["std"].
                // findModuleFromRoot(["std"]) won't find a module path "std"
                // (we don't have a "std" module — only "std::string" etc.).
                // Handle this by also trying the FULL use path as the module path.
                if sourceModule == nil && len(parts) >= 2 && parts[0] == "std" {
                        target := strings.Join(parts, "::")
                        for _, mod := range r.prog.Modules {
                                if mod.FullPath == target {
                                        sourceModule = mod
                                        break
                                }
                        }
                }
                if sourceModule == nil {
                        r.prog.Bag.Error(diagnostics.EName007, u.Span, "unresolved module path: %s", strings.Join(parts[:len(parts)-1], "::"))
                        continue
                }

                // For `use std::string;`, the local name is "string"
                // (the last path segment) and it refers to the std::string
                // module. Cross-module function calls like `string::foo(...)`
                // resolve via mangleName which produces "string::foo".
                lastPart := parts[len(parts)-1]
                if lastPart == "*" {
                        // Glob import: bring all pub symbols from the source module
                        m.UseImports["*"] = &UseImport{
                                LocalName:    "*",
                                SourceModule: sourceModule.FullPath,
                                IsGlob:       true,
                        }
                } else {
                        // Named import
                        localName := lastPart
                        m.UseImports[localName] = &UseImport{
                                LocalName:    localName,
                                SourceModule: sourceModule.FullPath,
                                OriginalName: lastPart,
                        }
                }
        }
}

// findModule walks the module tree from the current module to find a
// submodule by path parts (e.g. ["network", "tcp"]).
func (r *resolver) findModule(start *Module, parts []string) *Module {
        if len(parts) == 0 {
                return start
        }
        // Try as child of current module
        if child, ok := start.SubModules[parts[0]]; ok {
                return r.findModule(child, parts[1:])
        }
        // Try sibling modules (walk up to parent)
        if start.Parent != nil {
                if child, ok := start.Parent.SubModules[parts[0]]; ok {
                        return r.findModule(child, parts[1:])
                }
        }
        return nil
}

// findModuleFromRoot finds a module starting from the crate root.
// Handles absolute paths like "std::string" by looking up the module
// tree (which the modloader populates from the std/ directory).
func (r *resolver) findModuleFromRoot(parts []string) *Module {
        // Find root module
        var root *Module
        for _, m := range r.prog.Modules {
                if m.FullPath == "" {
                        root = m
                        break
                }
        }
        if root == nil && len(r.prog.Modules) > 0 {
                root = r.prog.Modules[0]
        }
        if root == nil {
                return nil
        }
        found := r.findModule(root, parts)
        if found != nil {
                return found
        }
        // For std::* modules: the modloader registers them under path "std::X",
        // but the use path is ["std", "X"]. Walk the module list directly as a
        // fallback so we don't rely on the root's SubUnits containing std.
        if len(parts) > 0 && parts[0] == "std" {
                target := strings.Join(parts, "::")
                for _, m := range r.prog.Modules {
                        if m.FullPath == target {
                                return m
                        }
                }
        }
        return nil
}

func (r *resolver) resolveImpl(m *Module, id *ast.ImplDecl) {
        impl := &Impl{Decl: id, Span: id.S}
        if id.Trait != nil {
                if nt, ok := id.Trait.(*ast.NamedType); ok {
                        if sym := r.prog.Symbols.Types[nt.Path[len(nt.Path)-1]]; sym != nil {
                                impl.Trait = sym
                        }
                }
        }
        if id.Type != nil {
                if nt, ok := id.Type.(*ast.NamedType); ok {
                        if sym := r.prog.Symbols.Types[nt.Path[len(nt.Path)-1]]; sym != nil {
                                impl.Owner = sym
                        }
                }
        }
        // The trait's sanitized spelling (with its type arguments) is appended
        // to each method's LLVM symbol, so distinct impls of one trait for one
        // owner type keep distinct symbols.
        impl.TraitKey = implTraitKey(id)
        // Reject a second implementation of the same trait for the same type.
        // Both blocks would otherwise be registered, the later one silently
        // overwriting the earlier one's methods in Symbols.Functions, and the
        // code generator would then emit a duplicate definition of the mangled
        // method symbol ("llc: invalid redefinition of function ...") instead
        // of saying what is really wrong. The conflict is reported here, at the
        // duplicate declaration, naming the trait and the implementing type.
        // Inherent impls (no trait) may legitimately be split across several
        // blocks, so only trait impls are checked.
        if id.Trait != nil {
                if prev := findConflictingImpl(m.Impls, id); prev != nil {
                        traitName := astTypePretty(id.Trait)
                        ownerName := astTypePretty(id.Type)
                        r.prog.Bag.Error(diagnostics.EName002, id.S,
                                "conflicting implementations of trait `%s` for type `%s`",
                                traitName, ownerName)
                        r.prog.Bag.Note(prev.Span,
                                "first implementation of trait `%s` for type `%s` is here",
                                traitName, ownerName)
                }
        }
        // Methods are resolved in checker pass (need to know receiver type)
        m.Impls = append(m.Impls, impl)
}

// linkImplTraits re-resolves every impl block's trait once all modules have
// been resolved, and reports an impl whose trait reference does not name a
// declared trait.
//
// resolveImpl links the trait during the single resolution pass over the
// modules' items, so an impl written *before* its `trait` declaration - or in a
// module resolved before the module that declares the trait - is left with a
// nil Trait even though the trait is declared perfectly well. Looking the trait
// up again here makes the result independent of declaration order, so the
// diagnostics below are only produced for a trait that really is missing.
//
// The check matters most for error conversion: `impl From<IoErr> for AppErr` in
// a program that never declares `trait From[T]` was accepted silently, the
// conversion was never registered, and the only complaint was a misleading
// `?`-site error saying that no `impl From<IoErr> for AppErr` conversion is
// declared - even though that very impl is written in the same file. The impl
// site is where the real problem is, so that is where it is reported.
func (r *resolver) linkImplTraits() {
	for _, m := range r.prog.Modules {
		if m == nil {
			continue
		}
		for _, im := range m.Impls {
			if im == nil || im.Decl == nil || im.Decl.Trait == nil {
				// Inherent impls (`impl Foo { .. }`) have no trait to resolve.
				continue
			}
			ref, ok := im.Decl.Trait.(*ast.NamedType)
			if !ok || len(ref.Path) == 0 {
				continue
			}
			sym := r.prog.Symbols.Types[ref.Path[len(ref.Path)-1]]
			if im.Trait == nil && sym != nil && sym.Kind == NamedTrait {
				// Out-of-order declaration: the trait exists, it was simply
				// not registered yet when resolveImpl ran.
				im.Trait = sym
			}
			if im.Trait != nil {
				if im.Trait.Kind == NamedTrait {
					continue
				}
				// resolveImpl links whatever the name resolves to, so
				// `impl Circle for Foo` (where `Circle` is a struct) used to
				// leave a struct masquerading as a trait. Drop the link and
				// report it below.
				im.Trait = nil
			}
			if meta.IsBuiltinDerive(ref.Path[len(ref.Path)-1]) {
				// `@derive(Debug)`/`@derive(Clone)`/`@derive(PartialEq)` make
				// the compiler synthesise `impl Debug for X { .. }` itself.
				// Those traits are provided by the compiler and are never
				// declared with a `trait` block, so there is nothing to link
				// to and nothing to report.
				continue
			}
			owner := ""
			if im.Decl.Type != nil {
				owner = " for " + astTypePretty(im.Decl.Type)
			}
			if sym != nil {
				// The name resolves, but not to a trait: `impl Circle for Foo`
				// where `Circle` is a struct.
				r.prog.Bag.Error(diagnostics.EName001, ref.Span(),
					"`%s` is not a trait, so `impl %s%s` cannot be checked",
					strings.Join(ref.Path, "::"), astTypePretty(im.Decl.Trait), owner)
				continue
			}
			if isFromTraitRef(ref) {
				r.prog.Bag.Error(diagnostics.EName005, ref.Span(),
					"the `From` trait is not declared, so `impl %s%s` cannot be used as an error conversion",
					astTypePretty(im.Decl.Trait), owner)
				r.prog.Bag.Note(ref.Span(),
					"declare `trait From[T] { fn from(v: T) -> Self; }` (or import the module that declares `From`) and this `impl` will be used by the `?` operator")
				continue
			}
			r.prog.Bag.Error(diagnostics.EName006, ref.Span(),
				"unknown trait `%s`: no trait named `%s` is declared in this program",
				strings.Join(ref.Path, "::"), ref.Path[len(ref.Path)-1])
		}
	}
}

// isFromTraitRef reports whether a trait reference is spelled `From` (the
// conversion trait the `?` operator looks for), so that its missing declaration
// can be explained in terms of error conversion.
func isFromTraitRef(ref *ast.NamedType) bool {
	return len(ref.Path) > 0 && ref.Path[len(ref.Path)-1] == fromTraitName
}

// astTypePretty renders an AST type for a diagnostic message, using angle
// brackets for generic arguments so the wording matches the other conversion
// diagnostics (e.g. "`impl From<IoErr> for AppErr`"). astTypeKey, used for the
// conflict key itself, keeps its unambiguous bracket syntax.
func astTypePretty(t ast.Type) string {
        nt, ok := t.(*ast.NamedType)
        if !ok {
                return astTypeKey(t, 0)
        }
        s := strings.Join(nt.Path, "::")
        if len(nt.Args) > 0 {
                parts := make([]string, 0, len(nt.Args))
                for _, a := range nt.Args {
                        parts = append(parts, astTypePretty(a))
                }
                s += "<" + strings.Join(parts, ", ") + ">"
        }
        return s
}

// implKey canonically identifies a trait implementation by the trait (with its
// type arguments) and the implementing type. Two impls with the same key
// implement the same trait for the same type and therefore conflict. The key is
// built from the source spelling, and the trait's type arguments are part of
// it, so legitimately distinct impls of one trait for one owner - such as
// `impl From<IoErr> for AppErr` and `impl From<ParseErr> for AppErr` - stay
// distinct. An inherent impl (no trait) has no key: it returns "" and is never
// reported as conflicting, because inherent impl blocks may be split freely.
func implKey(id *ast.ImplDecl) string {
        if id == nil || id.Trait == nil {
                return ""
        }
        return astTypeKey(id.Trait, 0) + " for " + astTypeKey(id.Type, 0)
}

// findConflictingImpl returns the first impl in prevs that already implements
// the same trait for the same type as id, or nil when there is no conflict.
// implKey is only non-empty for trait impls, and this is only consulted for a
// trait impl, so the empty key of an inherent impl can never match.
// implTraitKey returns the sanitized source spelling of an impl's trait,
// including its type arguments (e.g. "From_IoErr_" for `From<IoErr>`). It is
// empty for an inherent impl. resolveImplMethods appends it to the LLVM symbol
// of each method so that two legitimately distinct impls of one trait for one
// owner type - `impl From<IoErr> for AppErr` and `impl From<ParseErr> for
// AppErr`, or `impl Conv<A> for C` and `impl Conv<B> for C` - do not both
// mangle to the same symbol, which used to make llc reject the module with
// "invalid redefinition of function".
func implTraitKey(id *ast.ImplDecl) string {
        if id == nil || id.Trait == nil {
                return ""
        }
        return sanitize(astTypeKey(id.Trait, 0))
}

func findConflictingImpl(prevs []*Impl, id *ast.ImplDecl) *Impl {
        key := implKey(id)
        for _, p := range prevs {
                if p == nil {
                        continue
                }
                if implKey(p.Decl) == key {
                        return p
                }
        }
        return nil
}

func (r *resolver) resolveConst(m *Module, cd *ast.ConstDecl) {
	path := mangleName(m, cd.Name)
	c := &Const{Name: cd.Name, Path: path, Span: cd.S, Decl: cd, Mod: m}
	m.Consts = append(m.Consts, c)
	if cd.IsComptime {
		// Don't expose to runtime
		return
	}
	// Register the constant the same way a function is registered: by short
	// name for a pub item (or any item of the root module) and always by
	// mangled path, so a use folds to the constant's value whether it is
	// written `N` or `shape::N`. The old code registered only a Static that
	// nothing ever read, which is why every use reported `undefined name`.
	if cd.Visibility == ast.VisPub || m.FullPath == "" {
		if _, ok := r.prog.Symbols.Consts[cd.Name]; !ok {
			r.prog.Symbols.Consts[cd.Name] = c
		}
	}
	r.prog.Symbols.Consts[path] = c
}

func (r *resolver) resolveStatic(m *Module, sd *ast.StaticDecl) {
        path := mangleName(m, sd.Name)
        s := &Static{Name: sd.Name, Path: path, IsMut: sd.IsMut, Span: sd.S, Decl: sd}
        m.Statics = append(m.Statics, s)
        r.prog.Symbols.Statics[s.Name] = s
}

func (r *resolver) resolveTypeAlias(m *Module, td *ast.TypeAliasDecl) {
        if _, exists := r.prog.Symbols.Types[mangleName(m, td.Name)]; exists {
                r.prog.Bag.Error(diagnostics.EName003, td.S, "duplicate type %s", td.Name)
                return
        }
        nt := &NamedType{
                Kind:       NamedAlias,
                Name:       td.Name,
                Path:       mangleName(m, td.Name),
                Visibility: td.Visibility,
                Span:       td.S,
                // Remember both the alias's own generic parameters and its
                // (unresolved) right-hand side. Without the target an alias name
                // is an opaque nominal type: nothing can expand it, so
                // `type ShapeAlias = Shape` is rejected as a scrutinee type in a
                // `match` ("pattern `Shape::Circle` is an enum variant, but the
                // scrutinee has type .::ShapeAlias") and even `let a: ShapeAlias
                // = Shape::Circle(2)` fails to assign. The checker substitutes
                // the target in resolveNamed, which makes the alias transparent.
                AliasTarget: td.Type,
                Generics:    r.registerGenerics(td.Generics),
        }
        nt.Symbol = &Symbol{Kind: SymType, Name: td.Name, Named: nt, Span: td.S}
        if _, ok := r.prog.Symbols.Types[td.Name]; !ok {
                r.prog.Symbols.Types[td.Name] = nt
        }
        r.prog.Symbols.Types[nt.Path] = nt
        r.prog.Types.Named[nt.Path] = nt
        m.TypeAliases = append(m.TypeAliases, &TypeAlias{Name: td.Name, Span: td.S})
}

func (r *resolver) resolveComptimeLet(m *Module, ls *ast.LetStmt) {
        // Treat as a comptime const
        name := ""
        if ip, ok := ls.Pattern.(*ast.IdentPattern); ok {
                name = ip.Name
        }
        if name == "" {
                return
        }
        path := mangleName(m, name)
        c := &Const{Name: name, Path: path, Span: ls.S}
        m.Consts = append(m.Consts, c)
}

// ensure Type is used (compiler unused warning otherwise)
var _ = fmt.Sprintf
var _ = diagnostics.Position{}

// resolveDefaultTypeRef resolves a generic-parameter default type
// expression (e.g. `T = String` or `T = i32`) to a *NamedType.
//
// The default may be either a primitive type name (String, i32, bool)
// or a user-defined type name (User, Container). For primitive names,
// we synthesize a NamedType with Kind=NamedStruct and the primitive
// name; the caller (resolveNamed / monomorphizeStructWithEnv) treats
// the NamedType's Name field as the type identifier and dispatches to
// resolvePrimitive through the regular type-resolution path.
//
// If the default references an unknown type, returns nil — the
// caller will then report "missing type argument" when the default
// is applied.
func resolveDefaultTypeRef(t ast.Type, types map[string]*NamedType) *NamedType {
        if t == nil {
                return nil
        }
        switch v := t.(type) {
        case *ast.NamedType:
                if len(v.Path) >= 1 {
                        name := v.Path[len(v.Path)-1]
                        if defNT, ok := types[name]; ok {
                                return defNT
                        }
                        // Primitive name (String, i32, bool, ...) — synthesize.
                        // We return a NamedType with Kind=NamedStruct and the
                        // primitive name. The checker's resolveNamed handles
                        // primitive names via isPrimitiveTypeName.
                        return &NamedType{
                                Kind: NamedStruct,
                                Name: name,
                                Path: name,
                        }
                }
        case *ast.PrimitiveType:
                // Primitive types like i32, String, bool.
                return &NamedType{
                        Kind: NamedStruct,
                        Name: v.Name,
                        Path: v.Name,
                }
        }
        return nil
}

// registerGenerics builds the *TypeParam list for a declaration's generic
// parameters, including defaulted type parameters and comptime value
// parameters. Shared by struct and enum registration so the two cannot drift.
func (r *resolver) registerGenerics(generics []ast.GenericParam) []*TypeParam {
        var out []*TypeParam
        for _, gp := range generics {
                tp := &TypeParam{Name: gp.Name}
                if gp.IsComptimeValue {
                        tp.IsComptimeValue = true
                        // Resolve the declared value type.
                        tp.Type = resolveDefaultTypeRef(gp.ValueType, r.prog.Symbols.Types)
                        // Evaluate the default expression if present.
                        if gp.DefaultExpr != nil {
                                if lit, ok := gp.DefaultExpr.(*ast.IntLit); ok {
                                        v := lit.Value
                                        tp.DefaultValue = &v
                                }
                        }
                } else if gp.Default != nil {
                        // Type parameter with default.
                        tp.Default = resolveDefaultTypeRef(gp.Default, r.prog.Symbols.Types)
                }
                tp.InferOnly = gp.InferOnly
                tp.IsVariadic = gp.IsVariadic
                out = append(out, tp)
        }
        return out
}
