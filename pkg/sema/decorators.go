// PRD p3-10 - python-style decorators.
//
// A decorator in Kova is an ordinary function whose *last* parameter is a
// function type and whose return type is that same function type:
//
//	fn logged(f: fn(i32) -> i32) -> fn(i32) -> i32 {
//	    return move |x: i32| {
//	        println(f"call with {x}")
//	        return f(x)
//	    }
//	}
//
// Writing `@logged` above a function is sugar for "wrap this function", which
// is what Python spells `f = logged(f)` at definition time. The pass below
// performs that rewrite on the AST, before name resolution, so the wrapper is
// an ordinary Kova function that the resolver, checker, borrow checker and
// emitter handle like any other - there is no new HIR node, no new type rule
// and no new call path. Call sites are untouched: they still call `f`, and `f`
// is now the wrapper.
//
// Four consequences are choices rather than accidents, and each is recorded as
// a deviation in the PRD:
//
//  1. The wrapper *applies* the decorator on each call instead of storing the
//     result at start-up. Kova has no module-level mutable storage to hold a
//     decorated value: a `static` is neither readable nor callable in an
//     expression, and `static mut` is rejected (both measured on this tree).
//     A stateless decorator - logging, timing, validation, retry - behaves
//     identically either way; a decorator whose wrapper accumulates state
//     between calls cannot, because each call builds a fresh wrapper.
//  2. Decorators resolve by name across the program instead of through the
//     `use` tree, because this pass runs before imports are resolved.
//  3. A decorated declaration must not be generic: the wrapped value's type
//     would have to name the type parameters, and a `fn` type cannot.
//  4. Decorators are checked on functions and impl methods. An attribute on
//     any other item kind keeps the metaprogramming surface's existing,
//     permissive behaviour, which is a gap recorded in the PRD.
package sema

import (
	"fmt"
	"sort"
	"strings"

	"github.com/kova/kova-compiler/pkg/ast"
	"github.com/kova/kova-compiler/pkg/diagnostics"
	"github.com/kova/kova-compiler/pkg/meta"
)

// applyDecorators expands every `@decorator` application on a function or an
// impl method into an explicit wrapper function. It runs after the macro passes
// (so a decorator may be applied to a generated function) and before the
// resolver (so the wrapper is resolved, checked and emitted like hand-written
// code).
func applyDecorators(files []*ast.File, prog *Program, bag *diagnostics.Bag) {
	p := &decPass{
		prog:    prog,
		bag:     bag,
		fns:     make(map[string]*ast.FnDecl),
		methods: make(map[string]*ast.FnDecl),
	}
	p.index(files)
	p.run(files)
	// The module records were built from these files earlier in the pipeline and
	// each holds a *copy* of the item slice, so a declaration this pass added
	// (or renamed) would otherwise be invisible to the resolver. Re-point them
	// in file order, which is the order the modules were created in.
	for i := range files {
		if i < len(prog.Modules) {
			prog.Modules[i].Items = files[i].Items
		}
	}
}

// decSite is one declaration a decorator can be applied to: a free function
// (owner == "") or a method of an impl block (owner + ownerTy set).
type decSite struct {
	decl    *ast.FnDecl
	owner   string
	ownerTy ast.Type
}

// decPass carries the lookups one program needs plus the diagnostics bag.
type decPass struct {
	prog    *Program
	bag     *diagnostics.Bag
	fns     map[string]*ast.FnDecl // free functions, by bare name
	methods map[string]*ast.FnDecl // impl methods, by "Owner::method"
}

// decApplication is one resolved `@decorator` on a declaration.
type decApplication struct {
	attr ast.Attribute
	dec  *ast.FnDecl
	key  string // the node name the decoration graph uses for this decorator
}

// index records every declaration a decorator name can resolve to. Free
// functions are keyed by their bare name and methods by "Owner::method", which
// is the spelling a decorator reference uses (`@Owner.retry`).
func (p *decPass) index(files []*ast.File) {
	for _, f := range files {
		for _, item := range f.Items {
			switch v := item.(type) {
			case *ast.FnDecl:
				if _, ok := p.fns[v.Name]; !ok {
					p.fns[v.Name] = v
				}
			case *ast.ImplDecl:
				owner := decImplOwnerName(v)
				if owner == "" {
					continue
				}
				for _, m := range v.Methods {
					key := owner + "::" + m.Name
					if _, ok := p.methods[key]; !ok {
						p.methods[key] = m
					}
				}
			}
		}
	}
}

// implOwnerName returns the dotted name of an impl block's owner type, or ""
// when the owner is not a plain named type (a primitive, a reference, or a
// generic application), because a decorator reference has to spell it.
func decImplOwnerName(im *ast.ImplDecl) string {
	nt, ok := im.Type.(*ast.NamedType)
	if !ok {
		return ""
	}
	return strings.Join(nt.Path, "::")
}

// run performs the rewrite in four steps: collect the sites, reject decorator
// names that do not resolve, reject cyclic decoration, then expand the rest.
// Every check runs before anything is mutated, so one mistake produces one
// diagnostic instead of a half-rewritten declaration.
func (p *decPass) run(files []*ast.File) {
	sites := p.collectSites(files)
	if len(sites) == 0 {
		return
	}

	applied := make(map[*ast.FnDecl][]decApplication)
	for _, s := range sites {
		for _, attr := range s.decl.Attrs {
			if !p.isDecoratorName(attr) {
				continue
			}
			dec := p.resolve(attr)
			if dec == nil {
				p.bag.Error(diagnostics.EDecUnknown, attr.Span,
					"unknown decorator `%s`: no function of that name is declared, and it is not a builtin attribute, an `@annotation` type or a macro",
					decoratorSpelling(attr))
				continue
			}
			applied[s.decl] = append(applied[s.decl], decApplication{attr: attr, dec: dec, key: decoratorKey(attr)})
		}
	}

	cyclic := findDecorationCycles(p.decorationGraph(sites, applied))

	repl := make(map[*ast.FnDecl][]*ast.FnDecl)
	for _, s := range sites {
		apps := applied[s.decl]
		if len(apps) == 0 {
			continue
		}
		if closer, isCycle := cyclic[siteKey(s)]; isCycle {
			p.bag.Error(diagnostics.EDecCycle, apps[0].attr.Span,
				"cyclic decoration: `%s` is decorated with `%s`, which is itself decorated (directly or transitively) by `%s`",
				s.decl.Name, apps[0].dec.Name, closer)
			continue
		}
		if out, ok := p.expand(s, apps); ok {
			repl[s.decl] = out
		}
	}
	p.rebuild(files, repl)
}

// collectSites returns every declaration decoration can target, and reports a
// decorator written on a trait method signature, which has no body to wrap.
func (p *decPass) collectSites(files []*ast.File) []*decSite {
	var sites []*decSite
	for _, f := range files {
		for _, item := range f.Items {
			switch v := item.(type) {
			case *ast.FnDecl:
				sites = append(sites, &decSite{decl: v})
			case *ast.TraitDecl:
				p.rejectTypeDecorators(v.Attrs, "a trait", v.Name, "decorate the impl methods instead")
				for _, m := range v.Members {
					fn, ok := m.Node.(*ast.FnDecl)
					if !ok {
						continue
					}
					for _, attr := range fn.Attrs {
						if !p.isDecoratorName(attr) || p.resolve(attr) == nil {
							continue
						}
						p.bag.Error(diagnostics.EDecSig, attr.Span,
							"`%s` cannot be decorated: a trait method declares no body, so there is nothing to wrap; decorate the impl method instead",
							fn.Name)
					}
				}
			case *ast.ImplDecl:
				owner := decImplOwnerName(v)
				for _, m := range v.Methods {
					sites = append(sites, &decSite{decl: m, owner: owner, ownerTy: v.Type})
				}
			case *ast.StructDecl:
				p.rejectTypeDecorators(v.Attrs, "a struct", v.Name, fmt.Sprintf("decorate the functions that produce or consume `%s` instead", v.Name))
			case *ast.EnumDecl:
				p.rejectTypeDecorators(v.Attrs, "an enum", v.Name, fmt.Sprintf("decorate the functions that produce or consume `%s` instead", v.Name))
			case *ast.ConstDecl:
				p.rejectTypeDecorators(v.Attrs, "a const", v.Name, fmt.Sprintf("decorate the functions that read `%s` instead", v.Name))
			case *ast.StaticDecl:
				p.rejectTypeDecorators(v.Attrs, "a static", v.Name, fmt.Sprintf("decorate the functions that read `%s` instead", v.Name))
			}
		}
	}
	return sites
}

// rejectTypeDecorators reports a decorator attached to something that is not a
// function, instead of ignoring it.
//
// A decorator is a function from a declaration to a replacement declaration,
// and in Kova the declaration it can replace is a function: the wrapper the
// pass synthesizes has the wrapped function's parameter list, and a struct
// declares fields rather than a body. Before this check an `@logged struct S`
// type-checked with no diagnostic and did nothing, which is the worst of the
// three possible answers - the attribute looks applied in the source and the
// program silently disagrees. The message names what the author can do instead,
// and PRD p3-10 section 21 records that decorating a type is an open question
// (section 20) rather than a shipped feature.
func (p *decPass) rejectTypeDecorators(attrs []ast.Attribute, kind, name, hint string) {
	for _, attr := range attrs {
		if !p.isDecoratorName(attr) {
			continue
		}
		p.bag.Error(diagnostics.EDecSig, attr.Span,
			"`@%s` cannot decorate %s `%s`: only a function has the body a decorator wraps, so the attribute would do nothing; %s",
			decoratorSpelling(attr), kind, name, hint)
	}
}

// isDecoratorName reports whether an attribute should be treated as a
// decorator reference. Builtin attributes (`@inline`, `@derive`, the macro
// markers), `@annotation` types and user macro names belong to the
// metaprogramming surface, which runs earlier in the pipeline; anything else
// on a function is a decorator, and an unknown one is an error rather than a
// silently ignored annotation (which is what an undeclared attribute used to
// be).
func (p *decPass) isDecoratorName(a ast.Attribute) bool {
	if meta.IsBuiltinAttr(a.Name) {
		return false
	}
	if p.prog.Annotations != nil && p.prog.Annotations.Has(a.Name) {
		return false
	}
	if p.prog.UserMacros != nil && p.prog.UserMacros.LookupAttr(a.Name) != nil {
		return false
	}
	// A namespaced attribute names a decorator only when that decorator
	// exists: `@Web.Route(path: "/users")` on a program that declares no
	// `Web` impl is a foreign annotation, and Kova has always carried such
	// attributes through to the annotation table without complaint, so
	// treating it as an unresolvable decorator would turn a working program
	// into a compile error. An unqualified name has no such reading - it
	// names something the program declared, or it names nothing - so that is
	// the case E-DEC-UNKNOWN reports (PRD p3-10 section 12).
	if a.Namespace != "" {
		return p.resolve(a) != nil
	}
	return true
}

// resolve maps a decorator reference to its declaration: `@name` looks among
// free functions and `@Owner.name` among impl methods.
func (p *decPass) resolve(a ast.Attribute) *ast.FnDecl {
	if a.Namespace != "" {
		return p.methods[a.Namespace+"::"+a.Name]
	}
	return p.fns[a.Name]
}

// decoratorSpelling renders a decorator reference for a diagnostic.
func decoratorSpelling(a ast.Attribute) string {
	if a.Namespace != "" {
		return a.Namespace + "." + a.Name
	}
	return a.Name
}

// decorationGraph maps each site to the nodes its decorators occupy, so a
// decoration that would expand forever is a cycle in this graph.
func (p *decPass) decorationGraph(sites []*decSite, applied map[*ast.FnDecl][]decApplication) map[string][]string {
	graph := make(map[string][]string, len(sites))
	for _, s := range sites {
		key := siteKey(s)
		for _, app := range applied[s.decl] {
			graph[key] = append(graph[key], app.key)
		}
	}
	return graph
}

// siteKey names a site the same way a decorator reference names its target, so
// the graph's nodes and its edges share one namespace.
func siteKey(s *decSite) string {
	if s.owner != "" {
		return s.owner + "::" + s.decl.Name
	}
	return s.decl.Name
}

// decoratorKey names a resolved decorator reference.
func decoratorKey(a ast.Attribute) string {
	if a.Namespace != "" {
		return a.Namespace + "::" + a.Name
	}
	return a.Name
}

// findDecorationCycles reports, for every declaration inside a cycle, the name
// of the declaration that closes it.
//
// The graph is a function of the source text, so a depth-first search with
// colour marking decides it: a grey node reached from a grey node is a back
// edge, and every node from the target to the top of the stack is part of that
// cycle. Nodes are visited in sorted order so the report does not depend on Go
// map iteration.
func findDecorationCycles(graph map[string][]string) map[string]string {
	const (
		white = iota
		grey
		black
	)
	color := make(map[string]int, len(graph))
	closing := make(map[string]string)
	var stack []string
	var visit func(node string)
	visit = func(node string) {
		color[node] = grey
		stack = append(stack, node)
		for _, next := range graph[node] {
			switch color[next] {
			case white:
				visit(next)
			case grey:
				for i := len(stack) - 1; i >= 0; i-- {
					closing[stack[i]] = next
					if stack[i] == next {
						break
					}
				}
			}
		}
		stack = stack[:len(stack)-1]
		color[node] = black
	}
	nodes := make([]string, 0, len(graph))
	for n := range graph {
		nodes = append(nodes, n)
	}
	sort.Strings(nodes)
	for _, n := range nodes {
		if color[n] == white {
			visit(n)
		}
	}
	return closing
}

// expand rewrites one declaration into its chain of wrapper functions. It
// returns the declarations to emit in order (innermost first) and whether the
// rewrite happened; a shape or argument error leaves the declaration alone, so
// the checker still sees the body it can see.
func (p *decPass) expand(s *decSite, apps []decApplication) ([]*ast.FnDecl, bool) {
	orig := s.decl
	if msg := decorationTargetProblem(orig, s.owner, s.ownerTy); msg != "" {
		p.bag.Error(diagnostics.EDecSig, orig.S, "%s", msg)
		return nil, false
	}
	sigParams, sigRet := decoratedSignature(orig, s.ownerTy)
	if msg := wrapperTypeProblem(orig.Name, sigParams, sigRet); msg != "" {
		p.bag.Error(diagnostics.EDecSig, apps[0].attr.Span, "%s", msg)
		return nil, false
	}

	// Validate every application before mutating anything: a failing decorator
	// in the middle of a chain must not leave the declaration renamed but
	// unwrapped.
	type prepared struct {
		app  decApplication
		args []ast.Expr
	}
	chain := make([]prepared, 0, len(apps))
	for i := len(apps) - 1; i >= 0; i-- {
		app := apps[i]
		shape, msg := decoratorShape(app.dec)
		if msg != "" {
			p.bag.Error(diagnostics.EDecSig, app.attr.Span, "%s", msg)
			return nil, false
		}
		if !fnTypeMatches(shape, sigParams, sigRet) {
			p.bag.Error(diagnostics.EDecSig, app.attr.Span,
				"decorator `%s` takes `%s`, but `%s` has type `%s`: a decorator must preserve the signature it wraps",
				app.dec.Name, renderFnSig(shape.fnParams, shape.fnRet),
				orig.Name, renderFnSig(sigParams, sigRet))
			return nil, false
		}
		args, msg := p.bindDecoratorArgs(app)
		if msg != "" {
			p.bag.Error(diagnostics.EDecArg, app.attr.Span, "%s", msg)
			return nil, false
		}
		chain = append(chain, prepared{app: app, args: args})
	}

	// Bottom-up: the last decorator listed is the one closest to the function,
	// exactly as Python applies them. `@a @b fn f` therefore becomes a(b(f)).
	publicName := orig.Name
	nonDecorators := nonDecoratorAttrs(orig.Attrs, p)
	out := []*ast.FnDecl{orig}
	cur := orig
	for i, step := range chain {
		innerName := fmt.Sprintf("__dec_%d_%s", i, publicName)
		cur.Name = innerName
		cur.Attrs = nil
		inner := &ast.Ident{Base: ast.Base{S: step.app.attr.Span}, Path: []string{innerName}}
		if s.owner != "" {
			inner.Path = []string{s.owner, innerName}
		}
		wrapper := p.synthesizeWrapper(orig, publicName, step.app, step.args, inner)
		out = append(out, wrapper)
		cur = wrapper
	}
	cur.Attrs = nonDecorators
	return out, true
}

// wrapperTypeProblem reports the one pre-existing limit this feature inherits:
// the wrapper a decorator returns is a closure, and this compiler cannot coerce
// a closure to a `fn` type when a parameter or the result is a user-defined
// type (measured on this tree: `fn(&S) -> i32 { return |s: &S| .. }` and
// `fn(i32) -> S { return |x: i32| .. }` both fail with E-TYPE-015, while
// scalars, `bool`, `char`, `f64`, `&str` and `String` coerce). Reporting it at
// the decoration site names the thing the author can change; without this check
// the failure surfaces inside the decorator's own `return move |..|` line, where
// it reads as a mistake in code that is correct.
//
// This must be deleted when the coercion is fixed: the test
// TestDecoratorRejectsUserTypedParametersUntilClosuresCoerce fails loudly at
// that point so the restriction cannot outlive its cause.
func wrapperTypeProblem(name string, params []ast.Type, ret ast.Type) string {
	for _, t := range append(append([]ast.Type{}, params...), ret) {
		if closureTypeSupported(t) {
			continue
		}
		return fmt.Sprintf("`%s` cannot be decorated yet: the wrapper a decorator returns is a closure, and a closure parameter or result of type `%s` cannot be coerced to a `fn` type; decorate a function whose types are scalars, `String` or `&str` until that is fixed",
			name, renderTypeSource(t))
	}
	return ""
}

// closureTypeSupported reports whether a closure can name this type in its
// parameter list and still coerce to a `fn` type today. The set is deliberately
// narrow and measured, not guessed: every type it admits has a passing case in
// the test that guards it.
func closureTypeSupported(t ast.Type) bool {
	switch v := t.(type) {
	case nil:
		return true
	case *ast.UnitType:
		return true
	case *ast.PrimitiveType:
		return true
	case *ast.RefType:
		return closureTypeSupported(v.Inner)
	case *ast.FnType:
		return true
	case *ast.NamedType:
		if len(v.Path) != 1 || len(v.Args) != 0 {
			return false
		}
		switch v.Path[0] {
		case "String", "str":
			return true
		}
		return false
	}
	return false
}

// decorationTargetProblem reports why a declaration cannot be wrapped at all.
func decorationTargetProblem(decl *ast.FnDecl, owner string, ownerTy ast.Type) string {
	if decl.Body == nil {
		return fmt.Sprintf("`%s` cannot be decorated: a declaration without a body has nothing to wrap", decl.Name)
	}
	if owner == "" && decl.Name == "main" {
		return "`main` cannot be decorated: the runtime calls it directly, so the wrapper would never run"
	}
	if len(decl.Generics) > 0 {
		return fmt.Sprintf("`%s` cannot be decorated: a generic function's value type would have to name its type parameters, and a `fn` type cannot", decl.Name)
	}
	if decl.IsAsync {
		return fmt.Sprintf("`%s` cannot be decorated: an `async` function is a task, not a callable value", decl.Name)
	}
	if decl.IsComptime {
		return fmt.Sprintf("`%s` cannot be decorated: a `comptime` function runs in the compiler, so it has no run-time value to wrap", decl.Name)
	}
	if owner != "" && ownerTy == nil {
		return fmt.Sprintf("`%s` cannot be decorated: its impl block has no named owner type", decl.Name)
	}
	return ""
}

// decShape is the part of a decorator's signature that matters: the parameters
// before the wrapped function, and the function type it accepts and returns.
type decShape struct {
	argParams []ast.Param
	fnParams  []ast.Type
	fnRet     ast.Type
}

// decoratorShape accepts only functions that receive a callable and give one
// back with the same signature. The message names the requirement that failed,
// because "this is not a decorator" alone leaves a reader guessing.
func decoratorShape(dec *ast.FnDecl) (*decShape, string) {
	if len(dec.Params) == 0 {
		return nil, fmt.Sprintf("`%s` is not a decorator: its last parameter must be a function type, so it can receive the function it wraps", dec.Name)
	}
	last := dec.Params[len(dec.Params)-1]
	fnTy, ok := last.Type.(*ast.FnType)
	if !ok {
		return nil, fmt.Sprintf("`%s` is not a decorator: its last parameter `%s` has type `%s`, which is not a function type, so it cannot receive the function it wraps",
			dec.Name, last.Name, renderTypeSource(last.Type))
	}
	if fnTy.IsAsync {
		return nil, fmt.Sprintf("`%s` is not a decorator: its parameter type `%s` is an async function type, which is not a callable value", dec.Name, renderTypeSource(fnTy))
	}
	retTy, ok := dec.RetType.(*ast.FnType)
	if !ok {
		return nil, fmt.Sprintf("`%s` is not a decorator: it returns `%s`, but a decorator must return the same function type it receives",
			dec.Name, renderTypeSource(dec.RetType))
	}
	if !sameFnType(fnTy, retTy) {
		return nil, fmt.Sprintf("`%s` is not a decorator: it receives `%s` but returns `%s`; a decorator must return the signature it wraps",
			dec.Name, renderTypeSource(fnTy), renderTypeSource(retTy))
	}
	return &decShape{argParams: dec.Params[:len(dec.Params)-1], fnParams: fnTy.Params, fnRet: fnTy.Ret}, ""
}

// decoratedSignature returns the type of the value the decorator receives: the
// declaration's own parameters (with a receiver typed as the impl's owner) and
// its return type.
func decoratedSignature(decl *ast.FnDecl, ownerTy ast.Type) ([]ast.Type, ast.Type) {
	params := make([]ast.Type, 0, len(decl.Params))
	for _, prm := range decl.Params {
		switch {
		case prm.IsMutSelf:
			params = append(params, &ast.RefType{Inner: ownerTy, IsMut: true})
		case prm.IsRefSelf:
			params = append(params, &ast.RefType{Inner: ownerTy})
		case prm.IsSelf:
			params = append(params, ownerTy)
		default:
			params = append(params, prm.Type)
		}
	}
	return params, decl.RetType
}

// fnTypeMatches reports whether a decorator's function type is the decorated
// declaration's own type.
func fnTypeMatches(shape *decShape, params []ast.Type, ret ast.Type) bool {
	if len(shape.fnParams) != len(params) {
		return false
	}
	for i := range params {
		if !astTypesEqual(shape.fnParams[i], params[i]) {
			return false
		}
	}
	return astTypesEqual(shape.fnRet, ret)
}

// sameFnType compares a decorator's parameter and return function types.
func sameFnType(a, b *ast.FnType) bool {
	if len(a.Params) != len(b.Params) {
		return false
	}
	for i := range a.Params {
		if !astTypesEqual(a.Params[i], b.Params[i]) {
			return false
		}
	}
	return astTypesEqual(a.Ret, b.Ret)
}

// astTypesEqual compares two surface type expressions structurally. It is
// deliberately narrow: the shapes a decorator signature can name are the ones
// handled here, and an unrecognised shape falls back to comparing rendered
// source, so an exotic type produces a mismatch rather than a false match.
func astTypesEqual(a, b ast.Type) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	switch x := a.(type) {
	case *ast.PrimitiveType:
		y, ok := b.(*ast.PrimitiveType)
		return ok && x.Name == y.Name
	case *ast.UnitType:
		_, ok := b.(*ast.UnitType)
		return ok
	case *ast.NamedType:
		y, ok := b.(*ast.NamedType)
		if !ok || len(x.Path) != len(y.Path) || len(x.Args) != len(y.Args) {
			return false
		}
		for i := range x.Path {
			if x.Path[i] != y.Path[i] {
				return false
			}
		}
		for i := range x.Args {
			if !astTypesEqual(x.Args[i], y.Args[i]) {
				return false
			}
		}
		return true
	case *ast.RefType:
		y, ok := b.(*ast.RefType)
		return ok && x.IsMut == y.IsMut && astTypesEqual(x.Inner, y.Inner)
	case *ast.FnType:
		y, ok := b.(*ast.FnType)
		return ok && sameFnType(x, y)
	case *ast.TupleType:
		y, ok := b.(*ast.TupleType)
		if !ok || len(x.Members) != len(y.Members) {
			return false
		}
		for i := range x.Members {
			if !astTypesEqual(x.Members[i], y.Members[i]) {
				return false
			}
		}
		return true
	}
	ra, rb := renderTypeSource(a), renderTypeSource(b)
	return ra != "" && ra == rb
}

// renderFnSig renders a parameter/return pair for a diagnostic: `fn(i32) -> i32`.
func renderFnSig(params []ast.Type, ret ast.Type) string {
	var sb strings.Builder
	sb.WriteString("fn(")
	for i, t := range params {
		if i > 0 {
			sb.WriteString(", ")
		}
		sb.WriteString(renderTypeSource(t))
	}
	sb.WriteString(") -> ")
	sb.WriteString(renderTypeSource(ret))
	return sb.String()
}

// bindDecoratorArgs places `@d(a, k: v)` arguments into the decorator's
// parameter order (the wrapped function is the last parameter and is filled by
// this pass). It reports the first binding problem it finds: too many
// arguments, an unknown name, a duplicate, a missing required argument, or a
// literal whose type cannot be the parameter's type.
func (p *decPass) bindDecoratorArgs(app decApplication) ([]ast.Expr, string) {
	shape, _ := decoratorShape(app.dec)
	if shape == nil {
		return nil, ""
	}
	params := shape.argParams
	out := make([]ast.Expr, len(params))
	filled := make([]bool, len(params))
	for _, kv := range app.attr.Args {
		idx := -1
		for i, prm := range params {
			if prm.Name == kv.Key {
				idx = i
				break
			}
		}
		if idx < 0 {
			return nil, fmt.Sprintf("decorator `%s` has no parameter `%s`", app.dec.Name, kv.Key)
		}
		if filled[idx] {
			return nil, fmt.Sprintf("decorator `%s` parameter `%s` was supplied twice", app.dec.Name, kv.Key)
		}
		filled[idx] = true
		out[idx] = kv.Value
	}
	nextPos := 0
	for _, pos := range app.attr.PosArgs {
		for nextPos < len(params) && filled[nextPos] {
			nextPos++
		}
		if nextPos >= len(params) {
			return nil, fmt.Sprintf("decorator `%s` takes %d argument(s) before the wrapped function, but more were supplied",
				app.dec.Name, len(params))
		}
		filled[nextPos] = true
		out[nextPos] = pos
		nextPos++
	}
	for i, prm := range params {
		if filled[i] {
			if msg := decoratorArgTypeProblem(app.dec.Name, prm, out[i]); msg != "" {
				return nil, msg
			}
			continue
		}
		if prm.Default != nil {
			out[i] = prm.Default
			continue
		}
		return nil, fmt.Sprintf("decorator `%s` requires an argument for `%s`", app.dec.Name, prm.Name)
	}
	return out, ""
}

// decoratorArgTypeProblem compares a literal argument against a parameter's
// declared type, mirroring the annotation validator. A non-literal argument is
// left to the ordinary call checker, which sees the synthesized call and can
// type an arbitrary expression where this pass cannot.
func decoratorArgTypeProblem(decName string, prm ast.Param, arg ast.Expr) string {
	want := decoratorTypeKind(prm.Type)
	got := decoratorLitKind(arg)
	if want == "" || got == "" || want == got {
		return ""
	}
	if isIntegerKind(want) && isIntegerKind(got) {
		return ""
	}
	if (want == "str" || want == "String") && (got == "str" || got == "String") {
		return ""
	}
	return fmt.Sprintf("decorator `%s` argument `%s` has type %s, but the parameter has type %s",
		decName, prm.Name, decoratorValueKindName(got), renderTypeSource(prm.Type))
}

func isIntegerKind(k string) bool {
	switch k {
	case "i8", "i16", "i32", "i64", "isize", "u8", "u16", "u32", "u64", "usize":
		return true
	}
	return false
}

// decoratorTypeKind names the primitive a parameter type denotes, or "" when
// this pass should not judge it.
func decoratorTypeKind(t ast.Type) string {
	switch v := t.(type) {
	case *ast.PrimitiveType:
		return v.Name
	case *ast.NamedType:
		if len(v.Path) == 1 {
			return v.Path[0]
		}
	}
	return ""
}

// decoratorLitKind names the primitive a literal argument denotes.
func decoratorLitKind(e ast.Expr) string {
	switch v := e.(type) {
	case *ast.IntLit:
		_ = v
		return "i32" // a narrower integer target is the checker's business
	case *ast.FloatLit:
		return "f64"
	case *ast.StringLit:
		return "str"
	case *ast.BoolLit:
		return "bool"
	case *ast.CharLit:
		return "char"
	}
	return ""
}

func decoratorValueKindName(k string) string {
	if isIntegerKind(k) {
		return "an integer"
	}
	switch k {
	case "str", "String":
		return "a string"
	case "bool":
		return "a bool"
	case "char":
		return "a char"
	}
	return k
}

// synthesizeWrapper builds the function that replaces the decorated one: it
// applies the decorator to the inner declaration, then forwards the call.
//
//	fn f(a: i32) -> i32 {
//	    let __dec_wrapped = logged(1, __dec_0_f)
//	    return __dec_wrapped(a)
//	}
//
// The decorator application is bound to a local rather than called inline so
// the emitter never has to call a call result.
func (p *decPass) synthesizeWrapper(orig *ast.FnDecl, publicName string, app decApplication, args []ast.Expr, inner ast.Expr) *ast.FnDecl {
	sp := orig.S
	callArgs := make([]ast.Expr, 0, len(args)+1)
	callArgs = append(callArgs, args...)
	callArgs = append(callArgs, inner)
	apply := &ast.CallExpr{
		Base:   ast.Base{S: app.attr.Span},
		Callee: &ast.Ident{Base: ast.Base{S: app.attr.Span}, Path: []string{app.dec.Name}},
		Args:   callArgs,
	}
	let := &ast.LetStmt{
		Base:    ast.Base{S: sp},
		Pattern: &ast.IdentPattern{Base: ast.Base{S: sp}, Name: "__dec_wrapped"},
		Init:    apply,
	}
	var forward []ast.Expr
	for _, prm := range orig.Params {
		if prm.IsSelf || prm.IsRefSelf || prm.IsMutSelf {
			forward = append(forward, &ast.Ident{Base: ast.Base{S: sp}, Path: []string{"self"}})
			continue
		}
		forward = append(forward, &ast.Ident{Base: ast.Base{S: sp}, Path: []string{prm.Name}})
	}
	call := &ast.CallExpr{
		Base:   ast.Base{S: sp},
		Callee: &ast.Ident{Base: ast.Base{S: sp}, Path: []string{"__dec_wrapped"}},
		Args:   forward,
	}
	body := &ast.Block{
		Base:  ast.Base{S: sp},
		Stmts: []ast.Stmt{let, &ast.ReturnStmt{Base: ast.Base{S: sp}, Value: call}},
	}
	return &ast.FnDecl{
		Base:         ast.Base{S: sp},
		Visibility:   orig.Visibility,
		Name:         publicName,
		Generics:     orig.Generics,
		Params:       orig.Params,
		RetType:      orig.RetType,
		WhereClauses: orig.WhereClauses,
		Body:         body,
	}
}

// nonDecoratorAttrs keeps every attribute that is not a decorator reference, so
// a `@Deprecated` on a decorated function still applies to the function callers
// see.
func nonDecoratorAttrs(attrs []ast.Attribute, p *decPass) []ast.Attribute {
	var out []ast.Attribute
	for _, a := range attrs {
		if p.isDecoratorName(a) {
			continue
		}
		out = append(out, a)
	}
	return out
}

// rebuild replaces each decorated declaration with the declarations the pass
// produced, preserving source order: a function becomes its inner declaration
// followed by its wrappers, and an impl keeps its methods in place.
func (p *decPass) rebuild(files []*ast.File, repl map[*ast.FnDecl][]*ast.FnDecl) {
	if len(repl) == 0 {
		return
	}
	for _, f := range files {
		items := make([]ast.Item, 0, len(f.Items))
		for _, item := range f.Items {
			switch v := item.(type) {
			case *ast.FnDecl:
				if r, ok := repl[v]; ok {
					for _, d := range r {
						items = append(items, d)
					}
					continue
				}
				items = append(items, v)
			case *ast.ImplDecl:
				methods := make([]*ast.FnDecl, 0, len(v.Methods))
				for _, m := range v.Methods {
					if r, ok := repl[m]; ok {
						methods = append(methods, r...)
						continue
					}
					methods = append(methods, m)
				}
				v.Methods = methods
				items = append(items, v)
			default:
				items = append(items, item)
			}
		}
		f.Items = items
	}
}
