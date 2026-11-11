// Package sema implements Kova's static analysis: name resolution, type
// checking, and lowering of the AST into a typed high-level intermediate
// representation (HIR). The HIR is the bridge between the parser's lossless
// surface syntax and the LLVM code generator. Memory management is handled
// entirely at run time by the garbage collector; there is no borrow checker
// and values are never moved.
//
// The package is organized as:
//   - types.go      : Type representation and a small type-inference engine
//   - scope.go      : Lexical scope & symbol table
//   - resolver.go   : Top-level declaration pass (builds the global symbol table)
//   - checker.go    : Per-item type checking + HIR lowering
//   - hir.go        : The HIR data types themselves
package sema

import (
	"strings"

	"github.com/kova/kova-compiler/pkg/ast"
	"github.com/kova/kova-compiler/pkg/diagnostics"
	"github.com/kova/kova-compiler/pkg/meta"
)

// Program is the result of semantic analysis over a set of source files.
type Program struct {
	Modules     []*Module
	Bag         *diagnostics.Bag
	Types       *TypeTable
	Symbols     *SymbolTable
	Strings     []*StringLit // deduplicated string constants for codegen
	Macros      *meta.MacroTable
	Annotations *meta.AnnotationTable
	ProcMacros  *meta.ProcMacroTable
	// UserMacros holds user-defined derive/attr/func macros
	// collected from @derive_macro/@attr_macro/@func_macro
	// declarations. Lookups against this registry take precedence
	// over built-in derives so that libraries can extend the
	// macro set without modifying the compiler.
	UserMacros *meta.UserMacroRegistry
	// Processors holds annotation processors collected from
	// @annotation_processor fn declarations. Each processor handles
	// applications of a specific user-declared @annotation and
	// generates additional declarations alongside the annotated
	// item (without replacing it).
	Processors *meta.ProcessorRegistry
}

// Module groups the items from one source file (or inline mod).
type Module struct {
	Name        string // short name (e.g. "network")
	FullPath    string // dotted path (e.g. "" for root, "network" for child)
	SourcePath  string // filesystem path to the .kova file
	Items       []ast.Item
	Functions   []*Function
	Structs     []*Struct
	Enums       []*Enum
	Traits      []*Trait
	Impls       []*Impl
	Statics     []*Static
	Consts      []*Const
	TypeAliases []*TypeAlias
	Uses        []*Use
	// SubModules maps child module names to their *Module.
	SubModules map[string]*Module
	// Parent points to the parent module (nil for root).
	Parent *Module
	// UseImports tracks which symbols were brought into scope via `use`.
	// Maps local name -> (source module path, original name).
	UseImports map[string]*UseImport
	// Reexports records the items this module republishes with `pub use`,
	// keyed by the name the re-export makes visible. A downstream module that
	// writes `use facade::add` where facade.kova says `pub use nova::utils::add`
	// resolves `add` through this map (see resolver.followReexport).
	Reexports map[string]*UseImport
}

// UseImport records a single `use` import binding.
type UseImport struct {
	LocalName    string // name visible in this module
	SourceModule string // full path of the source module
	OriginalName string // name in the source module
	IsGlob       bool   // `use foo::*` brings everything
	// IsModule records that the imported name denotes the source *module*
	// itself rather than an item declared in it. `use std::io` and the `self`
	// member of a group (`use std::io::{self, Read}`) both bind a module name,
	// so `io::println_str(..)` resolves against the module, not against an
	// item called `io`.
	IsModule bool
	// IsReexport records that the binding came from a `pub use`, so other
	// modules may reach the item through this module.
	IsReexport bool
}

// SymbolTable is the global symbol table across modules.
type SymbolTable struct {
	Types     map[string]*NamedType
	Functions map[string]*Function
	// MethodImpls records every impl method registered under an
	// `Owner::method` key (keyed the same way as Functions). Functions is a
	// single slot, so when several impls of one trait for one owner type
	// declare a method of the same name the last one wins there; this slice
	// keeps every candidate so a static call site can select the one whose
	// parameter types accept the argument types (see
	// checker_static_overload.go).
	MethodImpls map[string][]*Function
	Statics     map[string]*Static
	// Consts holds the program's `const` items, keyed the same way as
	// Functions: by short name (for a pub item, or any item of the root
	// module) and always by mangled path, so `N` and `shape::N` both resolve.
	// The checker reads it in checkIdent to fold a use of a constant into the
	// literal it stands for.
	Consts      map[string]*Const
	Strings     []*StringLit
	// FnTraits caches synthetic NamedType objects for the built-in
	// callable trait types Fn, FnMut, FnOnce. These are not user-declared
	// but created on demand by the checker when a FnTraitType is resolved.
	// The key is "Fn"/"FnMut"/"FnOnce" (the trait kind).
	FnTraits map[string]*NamedType
}

// NewSymbolTable constructs an empty symbol table.
func NewSymbolTable() *SymbolTable {
	return &SymbolTable{
		Types:       make(map[string]*NamedType),
		Functions:   make(map[string]*Function),
		MethodImpls: make(map[string][]*Function),
		Statics:     make(map[string]*Static),
		Consts:      make(map[string]*Const),
		FnTraits:    make(map[string]*NamedType),
	}
}

// Analyze runs the full pipeline over a list of files and returns a Program.
func Analyze(files []*ast.File, bag *diagnostics.Bag) *Program {
	return AnalyzeModules(files, nil, bag)
}

// AnalyzeModules is like Analyze but also accepts module path information
// for cross-module resolution. modulePaths[i] is the dotted path for files[i]
// (empty string for root). If modulePaths is nil, all files are treated as root.
func AnalyzeModules(files []*ast.File, modulePaths []string, bag *diagnostics.Bag) *Program {
	prog := &Program{
		Bag:         bag,
		Types:       NewTypeTable(),
		Symbols:     NewSymbolTable(),
		Macros:      meta.NewMacroTable(),
		Annotations: meta.NewAnnotationTable(),
		ProcMacros:  meta.NewProcMacroTable(),
		UserMacros:  meta.NewUserMacroRegistry(),
		Processors:  meta.NewProcessorRegistry(),
	}

	// 0.4. Inline modules (`mod foo { ... }`) become modules of their own, so
	// `foo::helper()` resolves and the body is checked and emitted like the
	// items of any other module. Expanding them before the
	// macro passes means a derive or an attribute inside an inline body is
	// expanded exactly as it would be in a file. The `mod` item itself stays in
	// the declaring file's item list, where the resolver ignores it: the body's
	// items belong to the module the body declares, and resolving them in the
	// enclosing module as well would register every declaration twice.
	files, modulePaths = expandInlineModules(files, modulePaths, bag)
	if bag.HasErrors() {
		return prog
	}

	// 0.5. Collect user-defined macros (derive/attr/func) BEFORE
	// expanding derives or applying attr macros, so they are
	// available for dispatch.
	meta.CollectUserMacros(files, modulePaths, prog.UserMacros)

	// 0.6. Apply user-defined attribute macros. Each @attr_macro_name(...)
	// annotation on a top-level item causes the corresponding macro to
	// run; the annotated item is REPLACED by the macro's output.
	applyUserAttrMacros(files, prog, bag)

	// 0.7. Expand @derive(Trait) attributes. User-defined derives
	// (registered above) take precedence over built-in derives.
	meta.ExpandDerivesWithUser(files, modulePaths, prog.UserMacros, prog.ProcMacros, bag)

	// 0.75. Collect and run annotation processors. Processors are
	// collected AFTER derive expansion (so processors can themselves
	// be generated by derives). Processors inspect @annotation
	// applications and emit additional declarations.
	meta.CollectProcessors(files, modulePaths, prog.Processors, bag)
	meta.RunProcessors(files, modulePaths, prog.Processors, prog.ProcMacros, bag)

	// 1. Build modules from AST files.
	for i, f := range files {
		m := &Module{
			Items:      f.Items,
			SubModules: make(map[string]*Module),
			UseImports: make(map[string]*UseImport),
			Reexports:  make(map[string]*UseImport),
		}
		if modulePaths != nil && i < len(modulePaths) {
			m.FullPath = modulePaths[i]
			parts := strings.Split(modulePaths[i], "::")
			m.Name = parts[len(parts)-1]
		}
		prog.Modules = append(prog.Modules, m)
	}

	// Build module tree (parent-child relationships)
	buildModuleTree(prog)

	// 1.5. Collect macro definitions and annotation schemas.
	meta.CollectMacros(files, prog.Macros)
	meta.CollectAnnotations(files, prog.Annotations)
	meta.CollectProcMacros(files, prog.ProcMacros)

	// 1.6. Expand `@decorator` applications (PRD p3-10). Decoration is a
	// rewrite of the declaration into an explicit wrapper function, so it runs
	// after the macro passes (a generated function may be decorated) and before
	// the resolver (the wrapper is resolved and checked like hand-written
	// code). It reads the annotation and macro tables collected above, which is
	// what lets an `@annotation` or a user macro on the same declaration keep
	// its meaning instead of being mistaken for a decorator.
	applyDecorators(files, prog, bag)

	// 2. Register top-level declarations into the global symbol table.
	r := newResolver(prog)
	for _, m := range prog.Modules {
		r.resolveModule(m)
	}
	if r.prog.Bag.HasErrors() {
		return prog
	}

	// 2.4. Record `pub use` re-exports for every module before any import is
	// resolved, so that an import reaching an item through a facade does not
	// depend on the order the modules happen to be visited in.
	for _, m := range prog.Modules {
		r.collectReexports(m)
	}

	// 2.5. Process `use` declarations to bring symbols into scope: expand each
	// use tree (groups, aliases, `self`) and bind the result. See
	// pkg/sema/use_tree.go.
	for _, m := range prog.Modules {
		r.resolveUses(m)
	}

	// 2.52. Re-link each impl's trait reference now that every module has
	// been resolved, and report an impl whose trait is not declared at all.
	// `impl From<X> for Y` used to be silently accepted when `trait
	// From[T]` was missing: the conversion was never registered and the
	// only complaint was a misleading `?`-site error. The impl site is the
	// real problem, so the program stops here with a precise diagnostic
	// instead of cascading into that message.
	r.linkImplTraits()
	if prog.Bag.HasErrors() {
		return prog
	}

	// 2.55. Reject declarations whose layout cannot be finite because they
	// store themselves inline, directly or through another declaration:
	// `enum Expr { Lit(i32), Neg(Expr) }` has no finite size. This must run
	// before any layout is instantiated, because the size computation would
	// otherwise read a half-resolved variant list (producing conflicting
	// sizes and invalid LLVM IR), and a recursive *generic* enum would make
	// monomorphization recurse without bound.
	c := newChecker(prog)
	c.checkInlineRecursiveTypes()

	// 2.6. Process attributes: validate annotations, resolve built-in attrs.
	meta.ProcessAttributes(files, prog.Annotations, bag)

	// 2.7. Pre-resolve function signatures across ALL modules so that
	// cross-module calls can resolve types before any body is checked.
	// The same pass registers every impl's methods (idempotently), which
	// is what the user-defined `From` registry below inspects.
	for _, m := range prog.Modules {
		c.prepareModuleTypes(m)
	}

	// 2.8. Build the registry of user-defined error conversions
	// (`impl From<X> for Y { fn from(v: X) -> Self }`). The `?` operator
	// consults it to convert the inner error into the enclosing function's
	// error type; a malformed impl is rejected here, once, whether or not
	// any `?` operator ends up using it.
	c.buildFromImpls()

	// 2.9. Lower every `const` item before any function body. A body folds a
	// use of a constant into the literal it stands for, so the value has to be
	// known first - and known regardless of which module declares it, since
	// the module containing `main` may be checked before the module that
	// declares the constant.
	c.checkModuleConsts()

	// 2.95. Resolve every static's declared type before any function body. A
	// static's type is part of its declaration: a body may read another
	// module's static by qualified name (`a::x`) before that module is checked,
	// and the read lowers to a load whose LLVM type comes from Static.Type. Left
	// until checkStatic, the read had no type at all - `println(a::x)` printed an
	// empty line because printArg drops a nil-typed argument, and a nil type in a
	// branch condition reached codegen as `void`, which llc rejected. See
	// checker.resolveStaticDeclaredType.
	c.prepareStatics()

	// 3. Lower each item into HIR with type checking.
	for _, m := range prog.Modules {
		c.checkModule(m)
	}
	// 4. Semantic analysis is complete. Memory is managed by the garbage
	// collector at run time, so there is no ownership or borrow pass.
	return prog
}

// applyUserAttrMacros walks each file's top-level items. For each item
// carrying an attribute whose name matches a registered user-defined
// attribute macro, the macro is invoked and the item is REPLACED by
// the macro's generated output. Multiple attr macros on the same item
// are applied in order.
//
// The replacement is done in-place on the file's Items slice so the
// rest of the pipeline sees only the post-expansion items.
func applyUserAttrMacros(files []*ast.File, prog *Program, bag *diagnostics.Bag) {
	for _, f := range files {
		var newItems []ast.Item
		for _, item := range f.Items {
			processed := processItemAttrMacros(item, prog, bag)
			newItems = append(newItems, processed...)
		}
		f.Items = newItems
	}
}

// processItemAttrMacros applies any attribute macros attached to the
// given item. Returns the resulting item(s) — either the original
// item (if no attr macros applied) or the macro's generated output.
func processItemAttrMacros(item ast.Item, prog *Program, bag *diagnostics.Bag) []ast.Item {
	attrs := getItemAttrs(item)
	if len(attrs) == 0 {
		return []ast.Item{item}
	}
	var appliedAttrs []string
	current := []ast.Item{item}
	for _, attr := range attrs {
		// Look up the attribute name (without namespace) in the
		// user-defined attr macro registry.
		lookupName := attr.Name
		if attr.Namespace != "" {
			lookupName = attr.Name // namespace is metadata; lookup uses just Name
		}
		am := prog.UserMacros.LookupAttr(lookupName)
		if am == nil {
			continue
		}
		// Render the attribute args as source text.
		argsText := renderAttrArgs(attr)
		// Render the current item as source text. We use a simple
		// approach: reconstruct the source by re-printing the AST
		// node. For v1 we only support FnDecl and StructDecl.
		inputText := renderItemSource(current[0])
		if inputText == "" {
			bag.Error(diagnostics.EType006, attr.Span, "attr macro %s: cannot serialize item of type %T", lookupName, item)
			continue
		}
		generated, errMsg := meta.InvokeUserAttrMacro(prog.UserMacros, prog.ProcMacros, lookupName, argsText, inputText, bag)
		if errMsg != "" {
			bag.Error(diagnostics.EType001, attr.Span, "%s", errMsg)
			continue
		}
		if generated == nil {
			// Macro returned empty output: drop the item.
			current = nil
		} else {
			current = generated
		}
		appliedAttrs = append(appliedAttrs, lookupName)
	}
	if len(appliedAttrs) == 0 {
		return current
	}
	return current
}

// renderAttrArgs renders the attribute arguments as a comma-separated
// string of "key: value" pairs (or positional values).
func renderAttrArgs(attr ast.Attribute) string {
	var parts []string
	for _, kv := range attr.Args {
		parts = append(parts, kv.Key+": "+renderExprSource(kv.Value))
	}
	for _, p := range attr.PosArgs {
		parts = append(parts, renderExprSource(p))
	}
	return strings.Join(parts, ", ")
}

// renderExprSource renders a single expression as Kova source text.
// For literals, this is straightforward; for compound expressions we
// do a best-effort reconstruction.
func renderExprSource(e ast.Expr) string {
	if e == nil {
		return ""
	}
	switch v := e.(type) {
	case *ast.IntLit:
		return v.Raw
	case *ast.FloatLit:
		return v.Raw
	case *ast.StringLit:
		return `"` + v.Value + `"`
	case *ast.BoolLit:
		if v.Value {
			return "true"
		}
		return "false"
	case *ast.Ident:
		if len(v.Path) > 0 {
			return strings.Join(v.Path, "::")
		}
	case *ast.BinaryExpr:
		return renderExprSource(v.L) + " " + v.Op + " " + renderExprSource(v.R)
	case *ast.UnaryExpr:
		return v.Op + renderExprSource(v.X)
	case *ast.CallExpr:
		var args []string
		for _, a := range v.Args {
			args = append(args, renderExprSource(a))
		}
		return renderExprSource(v.Callee) + "(" + strings.Join(args, ", ") + ")"
	case *ast.MethodCallExpr:
		var args []string
		for _, a := range v.Args {
			args = append(args, renderExprSource(a))
		}
		return renderExprSource(v.Recv) + "." + v.Method + "(" + strings.Join(args, ", ") + ")"
	case *ast.FieldExpr:
		return renderExprSource(v.Recv) + "." + v.Field
	case *ast.MacroCallExpr:
		var args []string
		for _, a := range v.Args {
			args = append(args, renderExprSource(a))
		}
		return v.Name + "(" + strings.Join(args, ", ") + ")"
	case *ast.InterpString:
		// Render f"..." — we don't preserve the original raw text,
		// so we reconstruct from parts. Each expr part is wrapped
		// in {expr}.
		var sb strings.Builder
		sb.WriteString("f\"")
		for _, part := range v.Parts {
			if part.IsExpr {
				sb.WriteString("{")
				sb.WriteString(renderExprSource(part.Expr))
				sb.WriteString("}")
			} else {
				sb.WriteString(part.Text)
			}
		}
		sb.WriteString("\"")
		return sb.String()
	}
	return ""
}

// renderItemSource renders a top-level item as Kova source text.
// Used to pass the annotated declaration to an attribute macro.
// In v1 we support FnDecl and StructDecl; other items return "".
func renderItemSource(item ast.Item) string {
	switch v := item.(type) {
	case *ast.FnDecl:
		var sb strings.Builder
		for _, a := range v.Attrs {
			sb.WriteString(renderAttrSource(a))
			sb.WriteString("\n")
		}
		if v.Visibility == ast.VisPub {
			sb.WriteString("pub ")
		}
		if v.IsAsync {
			sb.WriteString("async ")
		}
		if v.IsExtern {
			sb.WriteString("extern ")
		}
		sb.WriteString("fn ")
		sb.WriteString(v.Name)
		sb.WriteString("(")
		for i, p := range v.Params {
			if i > 0 {
				sb.WriteString(", ")
			}
			if p.IsSelf {
				sb.WriteString("self")
			} else if p.IsRefSelf {
				sb.WriteString("&self")
			} else {
				sb.WriteString(p.Name)
				sb.WriteString(": ")
				sb.WriteString(renderTypeSource(p.Type))
			}
		}
		sb.WriteString(")")
		if v.RetType != nil {
			sb.WriteString(" -> ")
			sb.WriteString(renderTypeSource(v.RetType))
		}
		if v.Body != nil {
			sb.WriteString(" ")
			sb.WriteString(renderBlockSource(v.Body))
		} else {
			sb.WriteString(";")
		}
		return sb.String()
	case *ast.StructDecl:
		var sb strings.Builder
		for _, a := range v.Attrs {
			sb.WriteString(renderAttrSource(a))
			sb.WriteString("\n")
		}
		if v.Visibility == ast.VisPub {
			sb.WriteString("pub ")
		}
		sb.WriteString("struct ")
		sb.WriteString(v.Name)
		sb.WriteString(" {")
		for i, f := range v.Fields {
			if i > 0 {
				sb.WriteString(",")
			}
			sb.WriteString("\n  ")
			sb.WriteString(f.Name)
			sb.WriteString(": ")
			sb.WriteString(renderTypeSource(f.Type))
		}
		sb.WriteString("\n}")
		return sb.String()
	}
	return ""
}

func renderAttrSource(a ast.Attribute) string {
	var sb strings.Builder
	sb.WriteString("@")
	if a.Namespace != "" {
		sb.WriteString(a.Namespace)
		sb.WriteString(".")
	}
	sb.WriteString(a.Name)
	if a.Parsed {
		sb.WriteString("(")
		sb.WriteString(renderAttrArgs(a))
		sb.WriteString(")")
	}
	return sb.String()
}

func renderTypeSource(t ast.Type) string {
	if t == nil {
		return ""
	}
	switch v := t.(type) {
	case *ast.PrimitiveType:
		return v.Name
	case *ast.NamedType:
		return strings.Join(v.Path, "::")
	case *ast.RefType:
		s := "&"
		if v.IsMut {
			s = "&mut "
		}
		return s + renderTypeSource(v.Inner)
	}
	return ""
}

func renderBlockSource(b *ast.Block) string {
	if b == nil {
		return "{}"
	}
	var sb strings.Builder
	sb.WriteString("{\n")
	for _, s := range b.Stmts {
		sb.WriteString("  ")
		sb.WriteString(renderStmtSource(s))
		sb.WriteString("\n")
	}
	sb.WriteString("}")
	return sb.String()
}

func renderStmtSource(s ast.Stmt) string {
	switch v := s.(type) {
	case *ast.LetStmt:
		mut := ""
		if v.IsMut {
			mut = "mut "
		}
		init := ""
		if v.Init != nil {
			init = " = " + renderExprSource(v.Init)
		}
		return "let " + mut + patternSource(v.Pattern) + init + ";"
	case *ast.ReturnStmt:
		if v.Value != nil {
			return "return " + renderExprSource(v.Value) + ";"
		}
		return "return;"
	case *ast.ExprStmt:
		if v.Semi {
			return renderExprSource(v.X) + ";"
		}
		return renderExprSource(v.X)
	}
	return ""
}

func patternSource(p ast.Pattern) string {
	if ip, ok := p.(*ast.IdentPattern); ok {
		return ip.Name
	}
	return "_"
}

// getItemAttrs returns the attributes attached to a top-level item.
func getItemAttrs(item ast.Item) []ast.Attribute {
	switch v := item.(type) {
	case *ast.FnDecl:
		return v.Attrs
	case *ast.StructDecl:
		return v.Attrs
	case *ast.EnumDecl:
		return v.Attrs
	case *ast.TraitDecl:
		return v.Attrs
	case *ast.ImplDecl:
		return v.Attrs
	case *ast.ConstDecl:
		return v.Attrs
	case *ast.StaticDecl:
		return v.Attrs
	}
	return nil
}

// expandInlineModules returns the file list the rest of the pipeline works on:
// the given files plus one synthetic entry per inline module body
// (`mod foo { ... }`).
//
// An inline module is a module with no file behind it, so it is modelled as a
// file with no path: the synthetic entry carries the body's items and the
// dotted module path the module builder and the macro passes need, and nothing
// ever reads or writes a file for it. Nested inline modules are expanded too,
// depth first, so `mod outer { mod inner { .. } }` produces both `outer` and
// `outer::inner` and the module tree links them in the usual way.
//
// The body items remain reachable through the declaring `ModDecl` as well; the
// resolver ignores that copy deliberately (see resolveItem's *ast.ModDecl case)
// so no declaration is registered twice.
func expandInlineModules(files []*ast.File, modulePaths []string, bag *diagnostics.Bag) ([]*ast.File, []string) {
	outFiles := make([]*ast.File, 0, len(files))
	outPaths := make([]string, 0, len(modulePaths))
	seen := make(map[string]bool, len(modulePaths))
	pathOf := func(i int) string {
		if i < len(modulePaths) {
			return modulePaths[i]
		}
		return ""
	}
	for i, f := range files {
		p := pathOf(i)
		seen[p] = true
		outFiles = append(outFiles, f)
		outPaths = append(outPaths, p)
	}
	for i, f := range files {
		parent := pathOf(i)
		var walk func(items []ast.Item, prefix string)
		walk = func(items []ast.Item, prefix string) {
			for _, item := range items {
				md, ok := item.(*ast.ModDecl)
				if !ok || !md.Inline {
					continue
				}
				full := md.Name
				if prefix != "" {
					full = prefix + "::" + md.Name
				}
				// A name that is already taken would make two modules share one
				// dotted path, and the second one's declarations would collide
				// with the first's. Report it at the `mod` declaration instead.
				if seen[full] {
					bag.Error(diagnostics.EModDup, md.S, "duplicate module %q: a module of that name is already declared", md.Name)
					continue
				}
				seen[full] = true
				outFiles = append(outFiles, &ast.File{Path: f.Path, Items: md.Items})
				outPaths = append(outPaths, full)
				walk(md.Items, full)
			}
		}
		walk(f.Items, parent)
	}
	return outFiles, outPaths
}

// buildModuleTree establishes parent-child links between modules based on
// their FullPath values. A module with FullPath "network::tcp" is a child
// of the module with FullPath "network", which is a child of "" (root).
func buildModuleTree(prog *Program) {
	// Find root module (FullPath == "")
	var root *Module
	for _, m := range prog.Modules {
		if m.FullPath == "" {
			root = m
			break
		}
	}
	if root == nil && len(prog.Modules) > 0 {
		root = prog.Modules[0]
		root.FullPath = ""
	}
	if root == nil {
		return
	}
	// Link children to parents
	for _, m := range prog.Modules {
		if m == root {
			continue
		}
		parts := strings.Split(m.FullPath, "::")
		if len(parts) <= 1 {
			// Direct child of root
			m.Parent = root
			root.SubModules[parts[0]] = m
		} else {
			// Find parent by walking the path
			parent := root
			for i := 0; i < len(parts)-1; i++ {
				if child, ok := parent.SubModules[parts[i]]; ok {
					parent = child
				} else {
					break
				}
			}
			m.Parent = parent
			parent.SubModules[parts[len(parts)-1]] = m
		}
	}
}

// ---- Built-in types ----

// TypeTable owns all type objects so we can use pointer identity for
// equality checks. Two types are the same iff their pointers are the same.
type TypeTable struct {
	Unit   *Type
	Bool   *Type
	I8     *Type
	I16    *Type
	I32    *Type
	I64    *Type
	ISize  *Type
	U8     *Type
	U16    *Type
	U32    *Type
	U64    *Type
	USize  *Type
	F16    *Type
	F32    *Type
	F64    *Type
	Char   *Type
	Str    *Type // &str (immutable string slice)
	String *Type // owned String (heap allocated, GC'd)
	// Never is the bottom type representing computations that do
	// not return normally (panic, infinite loops, exit()). It
	// unifies with any other type in type-inference positions
	// (if/match branches, return values), allowing code like
	// `if cond { 42 } else { panic("...") }` to type-check as i32.
	Never *Type
	Named map[string]*NamedType
}

// NewTypeTable constructs the type table with primitive types pre-registered.
func NewTypeTable() *TypeTable {
	tt := &TypeTable{Named: make(map[string]*NamedType)}
	mk := func(k TypeKind) *Type { return &Type{Kind: k, Size: 8, Align: 8} }
	tt.Unit = mk(TypeUnit)
	tt.Unit.Size = 0
	tt.Unit.Align = 1
	tt.Bool = mk(TypeBool)
	tt.Bool.Size = 1
	tt.Bool.Align = 1
	tt.I8 = mk(TypeI8)
	tt.I8.Size = 1
	tt.I8.Align = 1
	tt.I16 = mk(TypeI16)
	tt.I16.Size = 2
	tt.I16.Align = 2
	tt.I32 = mk(TypeI32)
	tt.I32.Size = 4
	tt.I32.Align = 4
	tt.I64 = mk(TypeI64)
	tt.I64.Size = 8
	tt.I64.Align = 8
	tt.ISize = mk(TypeISize)
	tt.ISize.Size = 8
	tt.ISize.Align = 8
	tt.U8 = mk(TypeU8)
	tt.U8.Size = 1
	tt.U8.Align = 1
	tt.U16 = mk(TypeU16)
	tt.U16.Size = 2
	tt.U16.Align = 2
	tt.U32 = mk(TypeU32)
	tt.U32.Size = 4
	tt.U32.Align = 4
	tt.U64 = mk(TypeU64)
	tt.U64.Size = 8
	tt.U64.Align = 8
	tt.USize = mk(TypeUSize)
	tt.USize.Size = 8
	tt.USize.Align = 8
	tt.F16 = mk(TypeF16)
	tt.F16.Size = 2
	tt.F16.Align = 2
	tt.F32 = mk(TypeF32)
	tt.F32.Size = 4
	tt.F32.Align = 4
	tt.F64 = mk(TypeF64)
	tt.F64.Size = 8
	tt.F64.Align = 8
	tt.Char = mk(TypeChar)
	tt.Char.Size = 4
	tt.Char.Align = 4
	tt.Str = &Type{Kind: TypeStrRef, Size: 16, Align: 8}
	tt.String = &Type{Kind: TypeString, Size: 24, Align: 8}
	// Never has no size (it represents non-returning computations).
	// Size 0 / Align 1 matches the LLVM 'void'-ish representation
	// we use for Never in codegen.
	tt.Never = &Type{Kind: TypeNever, Size: 0, Align: 1}
	return tt
}
