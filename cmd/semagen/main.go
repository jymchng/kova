// Command semagen generates compiler/sema_names.kova, the two name tables the
// Kova analyzer consults before it reports a name as unknown.
//
// The analyzer needs to answer one question that it cannot answer from the file
// it is reading: is this bare name something stage-0 would resolve? Two
// different authorities make a name resolvable without a local declaration, and
// neither of them is a list anyone can keep in their head:
//
//   - stage-0's free-function builtin dispatch, in
//     pkg/sema/checker_calls.go's checkCall. It is the set of names a program
//     may call without declaring anything: print/println/eprint/eprintln,
//     panic, assert, debug_assert, arg, arg_count, len, block_on, spawn,
//     gc_collect, the gc_* counters and the fs_*/str_*/io_*/bytes_* families.
//   - the `pub fn` surface of the Kova standard library. Every `pub fn` of
//     every std/**/*.kova is nameable, and the runtime sources pkg/rtsrc
//     embeds (std/runtime/*.kova) are the prelude pkg/sema analyzes alongside
//     the user's program, so their names resolve even bare - malloc, gc_alloc,
//     kova_str_concat and the libc externs such as __read.
//
// Hand-writing that list is what compiler/sema.kova did, and it had drifted in
// both directions: 33 std names, missing roughly a hundred real ones (malloc,
// kova_str_concat, write_bytes, primitive_name, ...), while its comment cited a
// pkg/harness/sema_std_surface_test.go that does not exist, so nothing could
// have caught the drift. This command derives the tables from the authorities
// themselves, and cmd/semagen/check_test.go makes `go test ./...` fail when the
// committed file stops matching what the tree says.
//
// Every arm is either mapped or a hard error: a `case` label that is not a
// string literal, or a `name == "..."` comparison the extraction does not
// classify, aborts the generator instead of quietly leaving a name out of the
// table. Comparisons that are guarded by another condition (today only
// `name == "new"`, which means `String::new` and is not a bare builtin) are
// reported as notes and pinned by a test, so the decision stays visible.
//
// Usage:
//
//	go run ./cmd/semagen            # write compiler/sema_names.kova
//	go run ./cmd/semagen -check     # verify the committed file is up to date
package main

import (
	"flag"
	"fmt"
	goast "go/ast"
	goparser "go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/kova/kova-compiler/pkg/ast"
	"github.com/kova/kova-compiler/pkg/diagnostics"
	"github.com/kova/kova-compiler/pkg/modloader"
	"github.com/kova/kova-compiler/pkg/parser"
	"github.com/kova/kova-compiler/pkg/source"
)

const (
	// generatedFile is the one file this command owns. It sits beside
	// compiler/sema.kova, which calls into it and no longer carries a table
	// of its own.
	generatedFile = "sema_names.kova"

	// builtinSource is stage-0's call checker. The builtin dispatch lives in
	// checkCall, which is the only place a free function name is recognised
	// without a declaration.
	builtinSource = "pkg/sema/checker_calls.go"

	// callChecker is the function in builtinSource that holds that dispatch.
	callChecker = "checkCall"
)

// generatedFiles is the set this command writes, in the order it writes them.
var generatedFiles = []string{generatedFile}

// ---------------------------------------------------------------------------
// stage-0's builtin dispatch
// ---------------------------------------------------------------------------

// builtinSurface is what checkCall says a bare call name may be.
type builtinSurface struct {
	// Names is every name the dispatch recognises on its own, sorted and
	// deduplicated.
	Names []string
	// Guarded is every name that appears in a `name == "..."` comparison
	// that is not the whole condition, so the name alone is not a builtin.
	// Today that is only "new", which is `String::new`; the generator
	// reports it and cmp/semagen's test pins it.
	Guarded []string
	// Switches and Comparisons count the arms that were seen, so the
	// generator can prove it accounted for all of them instead of
	// trusting that it collected every shape.
	Switches    int
	Comparisons int
	// Results is the result type each builtin's arm returns, when every
	// return in the arm agrees on one this generator can spell from the Go
	// source (`c.prog.Types.I32`, `c.prog.Types.makeVec(c.prog.Types.Unit)`).
	// An arm whose result depends on its arguments (`recv.Type().Elem`) is
	// absent: it is generic, and a rule reading it refuses by name.
	Results map[string]string
}

// builtinSurfaceFrom extracts the dispatch from one Go source file.
func builtinSurfaceFrom(path string) (*builtinSurface, error) {
	fset := token.NewFileSet()
	f, err := goparser.ParseFile(fset, path, nil, 0)
	if err != nil {
		return nil, err
	}
	fn := findFunc(f, callChecker)
	if fn == nil {
		return nil, fmt.Errorf("%s: no %s function; stage-0's builtin dispatch moved, "+
			"so the table this generator writes would be empty", path, callChecker)
	}

	out := &builtinSurface{Results: map[string]string{}}
	names := map[string]bool{}
	guarded := map[string]bool{}
	var problems []string

	// 1. `switch name { case "a", "b": ... }`.
	goast.Inspect(fn, func(n goast.Node) bool {
		sw, ok := n.(*goast.SwitchStmt)
		if !ok || !isNameTag(sw.Tag) {
			return true
		}
		out.Switches++
		for _, clause := range sw.Body.List {
			cc, ok := clause.(*goast.CaseClause)
			if !ok {
				continue
			}
			var clauseNames []string
			for _, e := range cc.List {
				s, ok := stringLit(e)
				if !ok {
					problems = append(problems,
						fmt.Sprintf("line %d: a `case` label in `switch name` that is not a string literal",
							fset.Position(e.Pos()).Line))
					continue
				}
				names[s] = true
				clauseNames = append(clauseNames, s)
			}
			rt := returnsType(cc.Body)
			for _, nm := range clauseNames {
				recordResult(out.Results, nm, rt)
			}
		}
		return true
	})

	// 2. `if name == "a" { ... }`, and `if name == "a" || name == "b" { ... }`.
	//    A comparison inside a larger condition is recorded separately: the
	//    name on its own is then not a builtin, and saying so is the point.
	collected, guardedArms := 0, 0
	goast.Inspect(fn, func(n goast.Node) bool {
		ifs, ok := n.(*goast.IfStmt)
		if !ok {
			return true
		}
		if got := conditionNames(ifs.Cond); len(got) > 0 {
			rt := returnsType(ifs.Body.List)
			for _, s := range got {
				names[s] = true
				recordResult(out.Results, s, rt)
			}
			collected += len(got)
			return true
		}
		for _, s := range nameComparisons(ifs.Cond) {
			guarded[s] = true
			guardedArms++
		}
		return true
	})

	// 3. Prove the two passes above accounted for every comparison in the
	//    checker. A new shape (say, `name == "x"` inside a `switch` tag a
	//    future refactor introduces) then fails here instead of silently
	//    dropping a name from the table.
	out.Comparisons = 0
	goast.Inspect(fn, func(n goast.Node) bool {
		if b, ok := n.(*goast.BinaryExpr); ok && b.Op == token.EQL && isNameIdent(b.X) {
			if _, ok := stringLit(b.Y); ok {
				out.Comparisons++
			}
		}
		return true
	})
	if out.Comparisons != collected+guardedArms {
		problems = append(problems, fmt.Sprintf(
			"%d `name == \"...\"` comparisons in %s but %d were classified (%d as builtins, %d as guarded); "+
				"the extraction does not understand one of the shapes it met",
			out.Comparisons, callChecker, collected+guardedArms, collected, guardedArms))
	}
	if out.Switches == 0 {
		problems = append(problems, fmt.Sprintf(
			"no `switch name` in %s; the builtin dispatch moved out of %s", callChecker, callChecker))
	}
	if len(problems) > 0 {
		return nil, fmt.Errorf("%s:%s:\n  %s", path, callChecker, strings.Join(problems, "\n  "))
	}
	if len(names) == 0 {
		return nil, fmt.Errorf("%s:%s: no builtin names found", path, callChecker)
	}

	out.Names = sorted(names)
	out.Guarded = sorted(guarded)
	return out, nil
}

// findFunc returns the top-level function called name, or nil.
func findFunc(f *goast.File, name string) *goast.FuncDecl {
	for _, d := range f.Decls {
		if fn, ok := d.(*goast.FuncDecl); ok && fn.Name.Name == name {
			return fn
		}
	}
	return nil
}

// isNameTag reports whether a switch tag is the callee name the dispatch keys
// on, written either as `name` or as `x.name`.
func isNameTag(tag goast.Expr) bool {
	if isNameIdent(tag) {
		return true
	}
	if sel, ok := tag.(*goast.SelectorExpr); ok {
		return sel.Sel.Name == "name"
	}
	return false
}

// isNameIdent reports whether e is the identifier `name`.
func isNameIdent(e goast.Expr) bool {
	id, ok := e.(*goast.Ident)
	return ok && id.Name == "name"
}

// stringLit returns the value of a string literal expression.
func stringLit(e goast.Expr) (string, bool) {
	lit, ok := e.(*goast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return "", false
	}
	s, err := strconv.Unquote(lit.Value)
	if err != nil {
		return "", false
	}
	return s, true
}

// recordResult merges one arm's result type into the table. A name seen twice
// with different types has no result the table can trust, so it becomes "".
func recordResult(m map[string]string, name, ty string) {
	if prev, ok := m[name]; ok && prev != ty {
		m[name] = ""
		return
	}
	m[name] = ty
}

// returnsType is the one result type every return in an arm agrees on, or ""
// when they disagree or one of them cannot be spelled.
func returnsType(body []goast.Stmt) string {
	found := ""
	first := true
	goast.Inspect(&goast.BlockStmt{List: body}, func(n goast.Node) bool {
		ret, ok := n.(*goast.ReturnStmt)
		if !ok || len(ret.Results) != 1 {
			return true
		}
		ty := returnedTy(ret.Results[0])
		if first {
			found, first = ty, false
		} else if found != ty {
			found = ""
		}
		return true
	})
	return found
}

// returnedTy reads the `Ty:` field of a returned expression, e.g.
// `&BuiltinExpr{..., Ty: c.prog.Types.I32}`.
func returnedTy(e goast.Expr) string {
	if u, ok := e.(*goast.UnaryExpr); ok && u.Op == token.AND {
		e = u.X
	}
	cl, ok := e.(*goast.CompositeLit)
	if !ok {
		return ""
	}
	for _, el := range cl.Elts {
		kv, ok := el.(*goast.KeyValueExpr)
		if !ok {
			continue
		}
		key, ok := kv.Key.(*goast.Ident)
		if !ok || key.Name != "Ty" {
			continue
		}
		return renderGoType(kv.Value)
	}
	return ""
}

// renderGoType spells a `Ty:` expression this generator can evaluate statically:
// `c.prog.Types.X` for a named type and `c.prog.Types.makeX(...)` applied to
// those. Anything reading a variable or an argument is "" (generic).
func renderGoType(e goast.Expr) string {
	switch v := e.(type) {
	case *goast.SelectorExpr:
		if baseIdent(v.X) != "c" {
			return ""
		}
		return goScalarType(v.Sel.Name)
	case *goast.CallExpr:
		sel, ok := v.Fun.(*goast.SelectorExpr)
		if !ok {
			return ""
		}
		args := make([]string, 0, len(v.Args))
		for _, a := range v.Args {
			r := renderGoType(a)
			if r == "" {
				return ""
			}
			args = append(args, r)
		}
		switch sel.Sel.Name {
		case "makeVec":
			if len(args) == 1 {
				return "Vec<" + args[0] + ">"
			}
		case "makeSet":
			if len(args) == 1 {
				return "Set<" + args[0] + ">"
			}
		case "makeOption":
			if len(args) == 1 {
				return "Option<" + args[0] + ">"
			}
		case "makeResult":
			if len(args) == 2 {
				return "Result<" + args[0] + ", " + args[1] + ">"
			}
		case "makeHashMap":
			if len(args) == 2 {
				return "HashMap<" + args[0] + ", " + args[1] + ">"
			}
		}
	}
	return ""
}

// baseIdent is the leftmost identifier of a selector chain.
func baseIdent(e goast.Expr) string {
	for {
		switch v := e.(type) {
		case *goast.Ident:
			return v.Name
		case *goast.SelectorExpr:
			e = v.X
		default:
			return ""
		}
	}
}

// goScalarType maps pkg/sema's type fields to the names stage-0 prints. A field
// this table does not name is not known, not guessed.
func goScalarType(field string) string {
	switch field {
	case "Unit":
		return "()"
	case "String":
		return "String"
	case "Str":
		return "&str"
	case "Bool":
		return "bool"
	case "Char":
		return "char"
	case "I8":
		return "i8"
	case "I16":
		return "i16"
	case "I32":
		return "i32"
	case "I64":
		return "i64"
	case "U8":
		return "u8"
	case "U16":
		return "u16"
	case "U32":
		return "u32"
	case "U64":
		return "u64"
	case "USize":
		return "usize"
	case "ISize":
		return "isize"
	case "F16":
		return "f16"
	case "F32":
		return "f32"
	case "F64":
		return "f64"
	}
	return ""
}

// conditionNames returns the names a whole if-condition recognises: either
// `name == "x"` or a `||` chain of those. Anything else returns nil, because a
// comparison that is only part of the condition does not make the name a
// builtin on its own.
func conditionNames(cond goast.Expr) []string {
	if b, ok := cond.(*goast.BinaryExpr); ok && b.Op == token.LOR {
		left := conditionNames(b.X)
		if len(left) == 0 {
			return nil
		}
		right := conditionNames(b.Y)
		if len(right) == 0 {
			return nil
		}
		return append(left, right...)
	}
	if s, ok := nameEquality(cond); ok {
		return []string{s}
	}
	return nil
}

// nameComparisons returns every `name == "x"` sub-expression of e, whatever
// shape e has.
func nameComparisons(e goast.Expr) []string {
	var out []string
	goast.Inspect(e, func(n goast.Node) bool {
		if s, ok := nameEquality(n); ok {
			out = append(out, s)
		}
		return true
	})
	return out
}

// nameEquality returns the literal in `name == "lit"`.
func nameEquality(e goast.Node) (string, bool) {
	b, ok := e.(*goast.BinaryExpr)
	if !ok || b.Op != token.EQL || !isNameIdent(b.X) {
		return "", false
	}
	return stringLit(b.Y)
}

// ---------------------------------------------------------------------------
// the standard library's public function surface
// ---------------------------------------------------------------------------

// stdSurface is what the standard library exports as a function, and which
// modules it holds.
type stdSurface struct {
	// Names is every `pub fn` name declared at the top level of a std file,
	// sorted and deduplicated.
	Names []string
	// Modules is every module path the std tree holds, in pkg/modloader's
	// spelling: `io`, `net/tcp`, `crypto/hash/sha256`. A `use` declaration
	// names one of these, so the analyzer needs the list to answer "does this
	// module exist" without a filesystem of its own.
	Modules []string
	// Root is the std tree the names were read from, for the header.
	Root string
	// Files is how many std files were parsed, and Fns how many `pub fn`
	// declarations those files held before deduplication. Both are for the
	// header: a reader comparing the count with `grep -c '^pub fn'` should
	// see the two agree.
	Files int
	Fns   int
	// Types is every public top-level `struct`, `enum` and `type` alias name
	// under the std tree, and Traits every public `trait` name. They are the
	// std half of type-name resolution: a bare type name is either one of
	// these (a type) or a trait (not a type, only reachable through `dyn`),
	// and the two must not be one table.
	Types   []string
	Traits  []string
	NTypes  int
	NTraits int
	// Results is each public function's rendered return type, when it has
	// exactly one and that type is one this generator can spell. A name
	// declared twice with different types, or a return type outside the
	// renderer, is absent: its result is not known, so a rule reading it
	// refuses by name instead of guessing.
	Results map[string]string
}

// stdSurfaceFrom reads every std/**/*.kova, plus the runtime sources pkg/rtsrc
// embeds, and collects the public top-level function names.
func stdSurfaceFrom() (*stdSurface, error) {
	// The runtime sources are found through the same search pkg/modloader and
	// pkg/rtsrc use, so this cannot disagree with what the compiler analyzes.
	runtimePaths, err := modloader.RuntimeSources()
	if err != nil {
		return nil, fmt.Errorf("locating the Kova runtime sources: %w", err)
	}
	// std/runtime/x.kova sits one level under the std tree, so the tree is two
	// directories up. Deriving it this way instead of re-implementing the
	// search means a KOVA_STD override moves both the same amount.
	root := filepath.Dir(filepath.Dir(runtimePaths[0]))

	seen := map[string]bool{}
	var paths []string
	add := func(p string) {
		if !seen[p] {
			seen[p] = true
			paths = append(paths, p)
		}
	}
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(p, ".kova") {
			return nil
		}
		add(p)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("reading the std tree at %s: %w", root, err)
	}
	for _, p := range runtimePaths {
		add(p)
	}
	sort.Strings(paths)

	out := &stdSurface{Root: root, Files: len(paths)}
	names := map[string]bool{}
	types := map[string]bool{}
	traits := map[string]bool{}
	results := map[string]string{}
	for _, p := range paths {
		sf, err := source.Read(p)
		if err != nil {
			return nil, err
		}
		bag := diagnostics.NewBag()
		file := parser.New(sf, bag).ParseFile()
		if bag.HasErrors() {
			// A std file that does not parse would silently contribute no
			// names, which is exactly the drift this generator exists to
			// stop. Fail, naming the file and the first diagnostic.
			var first string
			if errs := bag.Errors(); len(errs) > 0 {
				first = errs[0].Message
			}
			return nil, fmt.Errorf("%s does not parse, so its public surface is unknown: %s", p, first)
		}
		for _, item := range file.Items {
			switch v := item.(type) {
			case *ast.FnDecl:
				if v.Visibility != ast.VisPub {
					continue
				}
				out.Fns++
				names[v.Name] = true
				rendered := ""
				if v.RetType != nil {
					rendered = renderType(v.RetType)
				}
				if prev, ok := results[v.Name]; ok && prev != rendered {
					// overloaded with different result types: unknown
					results[v.Name] = ""
				} else {
					results[v.Name] = rendered
				}
			case *ast.StructDecl:
				if v.Visibility == ast.VisPub {
					out.NTypes++
					types[v.Name] = true
				}
			case *ast.EnumDecl:
				if v.Visibility == ast.VisPub {
					out.NTypes++
					types[v.Name] = true
				}
			case *ast.TypeAliasDecl:
				if v.Visibility == ast.VisPub {
					out.NTypes++
					types[v.Name] = true
				}
			case *ast.TraitDecl:
				if v.Visibility == ast.VisPub {
					out.NTraits++
					traits[v.Name] = true
				}
			}
		}
	}
	if len(names) == 0 {
		return nil, fmt.Errorf("no `pub fn` found under %s; the std tree moved", root)
	}
	out.Names = sorted(names)
	out.Types = sorted(types)
	out.Traits = sorted(traits)
	modules, err := moduleNames(root, paths)
	if err != nil {
		return nil, err
	}
	out.Modules = modules
	out.Results = results
	return out, nil
}

// renderType spells a written type the way stage-0's Type.String() does for
// the forms the analyzer resolves: primitives by name, `Vec<T>` as
// `Vec<T>`, `&T`/`&mut T`, `(A, B)` and `()`. Anything else -- an array with
// a length expression, a function type, `Self`, a projection -- is "" so the
// name's result stays unknown rather than being approximated.
func renderType(t ast.Type) string {
	switch v := t.(type) {
	case *ast.PrimitiveType:
		return v.Name
	case *ast.UnitType:
		return "()"
	case *ast.NamedType:
		if len(v.Path) == 0 {
			return ""
		}
		head := v.Path[len(v.Path)-1]
		if len(v.Args) == 0 {
			return head
		}
		args := make([]string, 0, len(v.Args))
		for _, a := range v.Args {
			r := renderType(a)
			if r == "" {
				return ""
			}
			args = append(args, r)
		}
		return head + "<" + strings.Join(args, ", ") + ">"
	case *ast.RefType:
		inner := renderType(v.Inner)
		if inner == "" {
			return ""
		}
		if v.IsMut {
			return "&mut " + inner
		}
		return "&" + inner
	case *ast.PtrType:
		inner := renderType(v.Inner)
		if inner == "" {
			return ""
		}
		if v.IsMut {
			return "*mut " + inner
		}
		return "*" + inner
	case *ast.SliceType:
		inner := renderType(v.Elem)
		if inner == "" {
			return ""
		}
		return "&[" + inner + "]"
	case *ast.TupleType:
		if len(v.Members) == 0 {
			return "()"
		}
		parts := make([]string, 0, len(v.Members))
		for _, m := range v.Members {
			r := renderType(m)
			if r == "" {
				return ""
			}
			parts = append(parts, r)
		}
		return "(" + strings.Join(parts, ", ") + ")"
	case *ast.GenericTypeParam:
		return v.Name
	}
	return ""
}

// moduleNames maps the std files to the module paths they name.
//
// The spelling is pkg/modloader's, not this generator's invention: a module on
// disk is `<rel>.kova` or `<rel>/mod.kova`, and the module it names is `<rel>`
// either way, while a *directory* that holds no mod.kova names nothing at all
// (modloader's TestStdSearchIgnoresDirectoryNamedLikeAModule pins that, because
// std/net/ is a directory and `use std::net` must fail). Re-implementing that
// rule here would let the analyzer and the loader drift, which is the drift
// every table in this file exists to prevent; deriving it from the same file
// list the function surface comes from is the closest a generator can get.
func moduleNames(root string, paths []string) ([]string, error) {
	set := map[string]bool{}
	for _, p := range paths {
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return nil, fmt.Errorf("locating %s under the std tree at %s: %w", p, root, err)
		}
		rel = filepath.ToSlash(strings.TrimSuffix(rel, ".kova"))
		rel = strings.TrimSuffix(rel, "/mod")
		if rel == "" || rel == "." || strings.HasPrefix(rel, "..") {
			// A std file at or above the tree root is not a `use`-able module:
			// pkg/modloader only resolves a non-empty sub-path.
			continue
		}
		set[rel] = true
	}
	if len(set) == 0 {
		return nil, fmt.Errorf("no standard-library module found under %s; the std tree moved", root)
	}
	return sorted(set), nil
}

// sorted returns the keys of set in order.
func sorted(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// ---------------------------------------------------------------------------
// generation
// ---------------------------------------------------------------------------

// generate renders compiler/sema_names.kova.
func generate(b *builtinSurface, s *stdSurface) string {
	var sb strings.Builder

	sb.WriteString("// Code generated by cmd/semagen. DO NOT EDIT.\n")
	sb.WriteString("//\n")
	sb.WriteString("// The three name tables compiler/sema.kova consults: the two it uses to decide\n")
	sb.WriteString("// whether a bare name is known, and the one it uses to resolve a `use` path.\n")
	sb.WriteString("// They are generated because all three are surfaces of something else in the\n")
	sb.WriteString("// tree, and a hand-written copy of a surface drifts: the table this replaces\n")
	sb.WriteString("// listed 33 std names, missed about a hundred real ones, and cited a guard\n")
	sb.WriteString("// test that did not exist.\n")
	sb.WriteString("//\n")
	sb.WriteString("// is_builtin is stage-0's free-function builtin dispatch from\n")
	sb.WriteString("// pkg/sema/checker_calls.go's checkCall: every `case` label of a\n")
	sb.WriteString("// `switch name` and every `if name == \"...\"` arm, which together are the\n")
	sb.WriteString("// names a program may call without declaring anything.\n")
	sb.WriteString("//\n")
	sb.WriteString("// is_std is the `pub fn` surface of the standard library: every public\n")
	sb.WriteString("// top-level function of every std/**/*.kova, unioned with the runtime\n")
	sb.WriteString("// sources pkg/rtsrc embeds (std/runtime/*.kova, the prelude pkg/sema\n")
	sb.WriteString("// analyzes alongside the user's program, which is why malloc, gc_alloc,\n")
	sb.WriteString("// kova_str_concat and the libc externs resolve bare).\n")
	sb.WriteString("//\n")
	sb.WriteString("// std_module_exists is the set of module paths the std tree holds, spelled\n")
	sb.WriteString("// the way pkg/modloader's findStdModuleFile tries them: `io` for both\n")
	sb.WriteString("// std/io.kova and std/io/mod.kova, `net/tcp` for std/net/tcp.kova. A\n")
	sb.WriteString("// directory on its own is not a module, so `std::net` is absent. This is\n")
	sb.WriteString("// what lets `use std::io;` be resolved instead of refused, and what keeps\n")
	sb.WriteString("// the analyzer from claiming an import it never checked.\n")
	sb.WriteString("//\n")
	fmt.Fprintf(&sb, "// %d builtin names, from %d `switch name` statements and %d\n",
		len(b.Names), b.Switches, b.Comparisons-len(b.Guarded))
	sb.WriteString("// whole-condition `if name == \"...\"` comparisons.\n")
	if len(b.Guarded) > 0 {
		fmt.Fprintf(&sb, "// (not counted: %s, whose comparison is guarded by another condition, so the\n"+
			"// name alone is not a builtin).\n", quoteList(b.Guarded))
	}
	fmt.Fprintf(&sb, "// %d std names from %d public function declarations across %d files under\n",
		len(s.Names), s.Fns, s.Files)
	sb.WriteString("// the std tree.\n")
	fmt.Fprintf(&sb, "// %d std type names from %d public `struct`/`enum`/`type` declarations and\n", len(s.Types), s.NTypes)
	fmt.Fprintf(&sb, "// %d trait names from %d public `trait` declarations (a trait is not a type:\n", len(s.Traits), s.NTraits)
	sb.WriteString("// a bare one refuses, exactly as a file-declared trait does).\n")
	fmt.Fprintf(&sb, "// %d module paths, from the same file list (one entry per file, so a\n", len(s.Modules))
	sb.WriteString("// directory that holds no `mod.kova` is not a module and does not appear).\n")
	sb.WriteString("//\n")
	sb.WriteString("// Regenerate with `go run ./cmd/semagen`; `go test ./cmd/semagen` fails when\n")
	sb.WriteString("// this file is not what the tree produces.\n")
	sb.WriteString("\n")
	sb.WriteString("mod lexer;\n")
	sb.WriteString("\n")
	sb.WriteString("// same compares a name with a literal without allocating. A generated table is\n")
	sb.WriteString("// a long chain of these, so it has to be the cheap comparison, not `==` on two\n")
	sb.WriteString("// owned strings.\n")
	sb.WriteString("fn same(a: &str, b: &str) -> bool {\n")
	sb.WriteString("    return lexer::span_eq_text(a, 0, byte_len(a), b)\n")
	sb.WriteString("}\n")
	sb.WriteString("\n")
	sb.WriteString("// is_builtin reports whether stage-0's builtin dispatch recognises n on its\n")
	sb.WriteString("// own, so a call to it needs no declaration.\n")
	writeNames(&sb, "is_builtin", b.Names)
	sb.WriteString("\n")
	sb.WriteString("// is_std reports whether n is a public function of the standard library or of\n")
	sb.WriteString("// the runtime prelude, so a program that names it is not making a name up.\n")
	writeNames(&sb, "is_std", s.Names)
	sb.WriteString("\n")
	sb.WriteString("// builtin_result is the result type of a builtin call, or \"\"\" when the arm's\n")
	sb.WriteString("// answer depends on its arguments (a generic, e.g. Vec::get) or on a type\n")
	sb.WriteString("// this generator cannot spell. A rule that reads the call's type refuses on\n")
	sb.WriteString("// \"\", never guesses.\n")
	writeResults(&sb, "builtin_result", b.Results)
	sb.WriteString("\n")
	sb.WriteString("// std_result is the declared result type of a public std function, or \"\"\n")
	sb.WriteString("// when it has none this generator can spell (a generic result, two\n")
	sb.WriteString("// declarations with different types, or a type outside the renderer). A\n")
	sb.WriteString("// rule that reads a call's type refuses on \"\", never guesses.\n")
	writeResults(&sb, "std_result", s.Results)
	sb.WriteString("\n")
	sb.WriteString("// std_module_exists reports whether name - a `/`-separated path below the std\n")
	sb.WriteString("// tree, e.g. `io` or `net/tcp` - names a standard-library module, so a `use`\n")
	sb.WriteString("// declaration reaching it can be resolved instead of refused.\n")
	writeNames(&sb, "std_module_exists", s.Modules)
	sb.WriteString("\n")
	sb.WriteString("// std_type_exists reports whether n is a public type the standard library\n")
	sb.WriteString("// declares (a `struct`, `enum` or `type` alias), so a bare type name is not\n")
	sb.WriteString("// refused as a name that declares nothing.\n")
	writeNames(&sb, "std_type_exists", s.Types)
	sb.WriteString("\n")
	sb.WriteString("// std_trait_exists reports whether n is a public trait of the standard\n")
	sb.WriteString("// library. A trait is not a type (only `dyn Trait`, an `impl` or a bound\n")
	sb.WriteString("// reaches it), so this table is what keeps a bare `From` from resolving.\n")
	writeNames(&sb, "std_trait_exists", s.Traits)

	return sb.String()
}

// writeResults writes one result table: an arm per name whose result type is
// known, sorted by name.
func writeResults(sb *strings.Builder, fn string, results map[string]string) {
	fmt.Fprintf(sb, "pub fn %s(n: &str) -> &str {\n", fn)
	names := make([]string, 0, len(results))
	for name, ty := range results {
		if ty != "" {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	for _, name := range names {
		fmt.Fprintf(sb, "    if same(n, %q) {\n", name)
		fmt.Fprintf(sb, "        return %q\n", results[name])
		sb.WriteString("    }\n")
	}
	sb.WriteString("    return \"\"\n")
	sb.WriteString("}\n")
}

// writeNames writes one table function.
func writeNames(sb *strings.Builder, fn string, names []string) {
	fmt.Fprintf(sb, "pub fn %s(n: &str) -> bool {\n", fn)
	for _, name := range names {
		fmt.Fprintf(sb, "    if same(n, %q) {\n", name)
		sb.WriteString("        return true\n")
		sb.WriteString("    }\n")
	}
	sb.WriteString("    return false\n")
	sb.WriteString("}\n")
}

// quoteList renders names as `"a", "b"` for the header prose.
func quoteList(names []string) string {
	parts := make([]string, len(names))
	for i, n := range names {
		parts[i] = strconv.Quote(n)
	}
	return strings.Join(parts, ", ")
}

// ---------------------------------------------------------------------------
// input and output
// ---------------------------------------------------------------------------

// outputFiles produces the generated content. It is the in-process entry point
// the freshness guard calls, so the guard exercises the same code the command
// does instead of shelling out to a binary that may be stale.
func outputFiles() (map[string]string, []string, error) {
	builtins, err := builtinSurfaceFrom(builtinSource)
	if err != nil {
		return nil, nil, err
	}
	std, err := stdSurfaceFrom()
	if err != nil {
		return nil, nil, err
	}
	var warnings []string
	for _, g := range builtins.Guarded {
		warnings = append(warnings, fmt.Sprintf(
			"`name == %q` is guarded by another condition, so it is not in is_builtin", g))
	}
	return map[string]string{
		generatedFile: generate(builtins, std),
	}, warnings, nil
}

// checkStale reports every generated file in dir that is not byte-identical to
// what outputFiles produced, naming the first stale line.
func checkStale(dir string, files map[string]string) string {
	var b strings.Builder
	for _, name := range generatedFiles {
		want, ok := files[name]
		if !ok {
			continue
		}
		path := filepath.Join(dir, name)
		got, err := os.ReadFile(path)
		if err != nil {
			fmt.Fprintf(&b, "%s: missing; regenerate with `go run ./cmd/semagen`\n", path)
			continue
		}
		if string(got) == want {
			continue
		}
		fmt.Fprintf(&b, "%s: stale; regenerate with `go run ./cmd/semagen`\n", path)
		b.WriteString(firstDifference(string(got), want))
	}
	return b.String()
}

// firstDifference renders the first line on which the committed text and the
// generated text disagree, labelled with the table entry that line carries when
// it carries one.
func firstDifference(committed, generated string) string {
	got := strings.Split(committed, "\n")
	want := strings.Split(generated, "\n")
	n := len(got)
	if len(want) > n {
		n = len(want)
	}
	for i := 0; i < n; i++ {
		var g, w string
		if i < len(got) {
			g = got[i]
		}
		if i < len(want) {
			w = want[i]
		}
		if g == w {
			continue
		}
		var b strings.Builder
		switch name := nameOf(g); {
		case name != "":
			fmt.Fprintf(&b, "  name %q, line %d:\n", name, i+1)
		case nameOf(w) != "":
			fmt.Fprintf(&b, "  name %q, line %d:\n", nameOf(w), i+1)
		default:
			fmt.Fprintf(&b, "  line %d:\n", i+1)
		}
		fmt.Fprintf(&b, "  - committed: %s\n", g)
		fmt.Fprintf(&b, "  + generated: %s\n", w)
		return b.String()
	}
	return ""
}

// nameOf reports the name a generated table line compares against, so a stale
// report says *which entry* moved rather than only which line. It returns ""
// for a line that names nothing.
func nameOf(line string) string {
	const open = `same(n, "`
	i := strings.Index(line, open)
	if i < 0 {
		return ""
	}
	rest := line[i+len(open):]
	j := strings.IndexByte(rest, '"')
	if j < 0 {
		return ""
	}
	return rest[:j]
}

// writeFiles installs the generated content in dir.
func writeFiles(dir string, files map[string]string) error {
	for _, name := range generatedFiles {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(path, []byte(files[name]), 0o644); err != nil {
			return err
		}
	}
	return nil
}

// ---------------------------------------------------------------------------
// main
// ---------------------------------------------------------------------------

func main() {
	var (
		check = flag.Bool("check", false, "verify the generated files are up to date")
		out   = flag.String("out", "compiler", "output directory")
	)
	flag.Parse()

	files, warnings, err := outputFiles()
	for _, w := range warnings {
		fmt.Fprintf(os.Stderr, "semagen: note: %s\n", w)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "semagen: %v\n", err)
		os.Exit(1)
	}

	if *check {
		report := checkStale(*out, files)
		if report != "" {
			fmt.Fprint(os.Stderr, report)
			os.Exit(1)
		}
		fmt.Println("semagen: generated files are up to date")
		return
	}

	if err := writeFiles(*out, files); err != nil {
		fmt.Fprintf(os.Stderr, "semagen: %v\n", err)
		os.Exit(1)
	}
	for _, name := range generatedFiles {
		fmt.Printf("semagen: wrote %s\n", filepath.Join(*out, name))
	}
}
