package sema

import (
	"sort"
	"strings"

	"github.com/kova/kova-compiler/pkg/ast"
	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// Inline recursive-type detection.
//
// A struct or enum that stores itself *by value* has no finite layout:
//
//	enum Expr {
//	    Lit(i32),
//	    Neg(Expr),   // an Expr stored inside an Expr
//	}
//
// The size computation cannot converge on such a declaration. Before this pass
// existed the checker computed a size from whatever snapshot of the variant
// list happened to be resolved at that moment, so one enum could end up with
// two conflicting sizes: the `Neg` payload was recorded as an 8-byte `Expr`
// while later uses of `Expr` were 12 bytes. The LLVM emitter then stored a
// 12-byte aggregate into the 8 bytes reserved for that payload, and the user
// saw `llc` rejecting generated IR ("defined with type ... but expected ...")
// instead of an error pointing at the source.
//
// Generic enums were worse: `enum List<T> { Nil, Cons(T, List<T>) }` made
// monomorphization resolve `List<T>` while resolving `List<T>`, allocating a
// fresh instantiation each time, and the compiler never terminated.
//
// The pass below walks the declaration graph along *inline* containment only.
// A reference, pointer, slice, trait object, or a heap-backed container
// (`Vec`, `String`, `HashMap`, `Set`) is one pointer wide, so it breaks the
// chain and is not followed. Everything else - a plain struct/enum field, a
// tuple, an array, or the inline `Option`/`Result` layouts - is followed, and
// the edge that closes a cycle is reported. The diagnostic names the cycle and
// tells the user to indirect the payload.

// maxInlineTypeDepth bounds generic-argument expansion while following a type
// parameter (`enum E<F> { A(F) }` used as `E<Expr>`).
const maxInlineTypeDepth = 16

// rectypeStep is one inline containment edge of a declaration: an enum variant
// payload or a struct field.
type rectypeStep struct {
	// label is the qualified edge name used in diagnostics: "Expr::Neg" for an
	// enum variant payload, "Node.next" for a struct field.
	label   string
	variant bool
	owner   string
	ty      ast.Type
	span    diagnostics.Span
}

// rectypeDecl is a user-defined struct or enum whose fields may store other
// user-defined types inline.
type rectypeDecl struct {
	name   string
	kind   string // "enum" or "struct"
	params []string
	steps  []rectypeStep
	span   diagnostics.Span
}

// rectypeFrame is one entry of the traversal path. edge is the label of the
// edge that led into decl ("" for the root of a walk).
type rectypeFrame struct {
	decl *rectypeDecl
	edge string
}

// rectypeRef is a reference from a field type to a user-defined declaration,
// together with the type arguments supplied at that reference.
type rectypeRef struct {
	decl *rectypeDecl
	args []ast.Type
}

// rectypeAlias is a `type Name[P, ...] = Target` declaration. The inline
// containment walk follows aliases so that a payload spelled through one is
// still checked for infinite size: without this, `type ExprAlias = Expr`
// combined with `enum Expr { Lit(i32), Neg(ExprAlias) }` was invisible to the
// walk (the alias name is not in the struct/enum index), so the infinite-size
// diagnostic was silently lost even though `Expr` still stores itself inline.
type rectypeAlias struct {
	name   string
	params []string
	target ast.Type
	span   diagnostics.Span
}

// checkInlineRecursiveTypes reports every struct/enum that would need infinite
// size because it contains itself without indirection. It runs before any
// layout is instantiated, so a recursive generic enum cannot make
// monomorphization recurse without bound either.
func (c *checker) checkInlineRecursiveTypes() {
	idx, decls, aliases := c.buildRectypeIndex()
	c.rectypeAliases = aliases
	if len(decls) == 0 {
		return
	}
	c.rectypeReported = make(map[string]bool)
	c.rectypeSafe = make(map[string]bool)
	for _, d := range decls {
		if c.rectypeReported[d.name] {
			continue
		}
		c.walkRectypeDecl(d, []rectypeFrame{{decl: d}}, nil, idx)
	}
}

// buildRectypeIndex indexes every user-defined struct and enum by its short
// name (and by the tail of its qualified path), every `type A = B` alias by its
// short name, and returns them in declaration order so diagnostics are
// deterministic.
func (c *checker) buildRectypeIndex() (map[string]*rectypeDecl, []*rectypeDecl, map[string]*rectypeAlias) {
	idx := make(map[string]*rectypeDecl)
	aliases := make(map[string]*rectypeAlias)
	var decls []*rectypeDecl
	add := func(d *rectypeDecl, keys ...string) {
		decls = append(decls, d)
		for _, k := range keys {
			if k == "" {
				continue
			}
			if _, ok := idx[k]; !ok {
				idx[k] = d
			}
		}
	}
	for _, m := range c.prog.Modules {
		if m == nil {
			continue
		}
		for _, it := range m.Items {
			td, ok := it.(*ast.TypeAliasDecl)
			if !ok || td == nil || td.Type == nil {
				continue
			}
			a := &rectypeAlias{name: td.Name, target: td.Type, span: td.S}
			for _, gp := range td.Generics {
				a.params = append(a.params, gp.Name)
			}
			// First declaration of a short name wins, mirroring the type
			// index: an alias name always refers to the same underlying type
			// within a program, so following any one of them is sound.
			if _, seen := aliases[td.Name]; !seen {
				aliases[td.Name] = a
			}
		}
		for _, s := range m.Structs {
			if s == nil || s.Named == nil || s.Decl == nil {
				continue
			}
			d := &rectypeDecl{name: s.Named.Name, kind: "struct", span: s.Span}
			for _, gp := range s.Decl.Generics {
				d.params = append(d.params, gp.Name)
			}
			for i := range s.Decl.Fields {
				f := &s.Decl.Fields[i]
				if f.Type == nil {
					continue
				}
				d.steps = append(d.steps, rectypeStep{
					label: d.name + "." + f.Name,
					owner: d.name,
					ty:    f.Type,
					span:  f.Span,
				})
			}
			add(d, s.Named.Name, pathTail(s.Named.Path))
		}
		for _, e := range m.Enums {
			if e == nil || e.Named == nil || e.Decl == nil {
				continue
			}
			d := &rectypeDecl{name: e.Named.Name, kind: "enum", span: e.Span}
			for _, gp := range e.Decl.Generics {
				d.params = append(d.params, gp.Name)
			}
			for vi := range e.Decl.Variants {
				v := &e.Decl.Variants[vi]
				for fi := range v.Fields {
					f := &v.Fields[fi]
					if f.Type == nil {
						continue
					}
					d.steps = append(d.steps, rectypeStep{
						label:   d.name + "::" + v.Name,
						variant: true,
						owner:   d.name,
						ty:      f.Type,
						span:    f.Span,
					})
				}
			}
			add(d, e.Named.Name, pathTail(e.Named.Path))
		}
	}
	return idx, decls, aliases
}

// walkRectypeDecl follows the inline containment edges of d. path always ends
// with d; it is used both to detect a revisit (a cycle) and to render the
// cycle chain in the diagnostic. env is the type-parameter binding stack of the
// enclosing references, innermost last.
func (c *checker) walkRectypeDecl(d *rectypeDecl, path []rectypeFrame, env []map[string]ast.Type, idx map[string]*rectypeDecl) {
	if c.rectypeReported[d.name] {
		return
	}
	safeKey := d.name + "|" + rectypeEnvKey(env)
	if c.rectypeSafe[safeKey] {
		return
	}
	for _, st := range d.steps {
		for _, ref := range c.inlineRefs(st.ty, env, idx, d, 0) {
			if ref.decl == nil {
				continue
			}
			at := -1
			for i := range path {
				if path[i].decl == ref.decl {
					at = i
					break
				}
			}
			if at >= 0 {
				c.reportInlineCycle(path, at, st, ref.decl)
				continue
			}
			next := make([]rectypeFrame, len(path)+1)
			copy(next, path)
			next[len(path)] = rectypeFrame{decl: ref.decl, edge: st.label}
			c.walkRectypeDecl(ref.decl, next, rectypeBindEnv(env, ref), idx)
		}
	}
	c.rectypeSafe[safeKey] = true
}

// reportInlineCycle emits the diagnostic for a cycle that closes at step st:
// the walk is currently inside path[len(path)-1], st stores `back` inline, and
// `back` is already on the path at index at.
func (c *checker) reportInlineCycle(path []rectypeFrame, at int, st rectypeStep, back *rectypeDecl) {
	if c.rectypeReported[back.name] {
		return
	}
	for i := at; i < len(path); i++ {
		c.rectypeReported[path[i].decl.name] = true
	}
	c.rectypeReported[back.name] = true

	var chain strings.Builder
	chain.WriteString(path[at].decl.name)
	for i := at + 1; i < len(path); i++ {
		chain.WriteString(" -> ")
		chain.WriteString(path[i].edge)
		chain.WriteString(" -> ")
		chain.WriteString(path[i].decl.name)
	}
	chain.WriteString(" -> ")
	chain.WriteString(st.label)
	chain.WriteString(" -> ")
	chain.WriteString(back.name)

	stored := "the payload of `" + st.label + "`"
	if !st.variant {
		stored = "field `" + st.label + "`"
	}
	span := st.span
	if span.Start.Line == 0 {
		span = stSpanFallback(path)
	}
	c.bag.Error(diagnostics.EType027, span,
		"recursive %s `%s` has infinite size (cycle: %s): %s stores `%s` inline; "+
			"indirect it through a reference/pointer (`&%s`) or a heap container such as `Vec<%s>`",
		back.kind, back.name, chain.String(), stored, back.name, back.name, back.name)
	c.rectypeErrors++
}

// stSpanFallback returns a usable span (the outermost declaration involved)
// when a field declaration carried none.
func stSpanFallback(path []rectypeFrame) diagnostics.Span {
	if len(path) == 0 {
		return diagnostics.Span{}
	}
	return path[0].decl.span
}

// inlineRefs returns the user-defined declarations that the AST type t stores
// inline, if any. Indirections stop the walk: they occupy a fixed, pointer-wide
// slot, so a type can contain itself through them without growing forever.
func (c *checker) inlineRefs(t ast.Type, env []map[string]ast.Type, idx map[string]*rectypeDecl, owner *rectypeDecl, depth int) []*rectypeRef {
	if t == nil || depth > maxInlineTypeDepth {
		return nil
	}
	switch v := t.(type) {
	case *ast.PrimitiveType:
		return nil
	case *ast.UnitType, *ast.FnType, *ast.FnTraitType, *ast.ComptimeTypeArg:
		return nil
	case *ast.RefType, *ast.PtrType, *ast.SliceType:
		// &T, *T and [T] are pointer-sized fat/plain pointers: not inline.
		return nil
	case *ast.SelfType:
		if owner == nil {
			return nil
		}
		return []*rectypeRef{{decl: owner}}
	case *ast.GenericTypeParam:
		if bt, ok := rectypeLookupParam(env, v.Name); ok {
			return c.inlineRefs(bt, env, idx, owner, depth+1)
		}
		return nil
	case *ast.ArrayType:
		// [T; N] is laid out inline.
		return c.inlineRefs(v.Elem, env, idx, owner, depth+1)
	case *ast.TupleType:
		var out []*rectypeRef
		for _, m := range v.Members {
			out = append(out, c.inlineRefs(m, env, idx, owner, depth+1)...)
		}
		return out
	case *ast.NamedType:
		if len(v.Path) == 0 {
			return nil
		}
		if len(v.Path) >= 2 && v.Path[0] == "dyn" {
			// A trait object is {data pointer, vtable pointer}.
			return nil
		}
		name := v.Path[len(v.Path)-1]
		switch name {
		case "Vec", "HashMap", "Set", "String", "str", "Box", "Rc", "Arc",
			"Value", "Never", "unit", "bool", "char":
			// Heap-backed or scalar builtins: the payload is a pointer/int,
			// not an inline copy of the element type.
			return nil
		case "Option", "Result":
			// Builtin inline tagged unions: storing an Option<Expr> inside an
			// Expr still stores an Expr inline.
			var out []*rectypeRef
			for _, a := range v.Args {
				out = append(out, c.inlineRefs(a, env, idx, owner, depth+1)...)
			}
			return out
		}
		if bt, ok := rectypeLookupParam(env, name); ok {
			return c.inlineRefs(bt, env, idx, owner, depth+1)
		}
		if a, ok := c.rectypeAliases[name]; ok {
			// `type A[P, ...] = B` is transparent: follow the target with the
			// alias's own parameters bound to the arguments written at this
			// reference, exactly as if `B` had been spelled inline. An alias
			// chain (or an alias cycle) is bounded by maxInlineTypeDepth.
			return c.inlineRefs(a.target, rectypeBindAliasEnv(env, a, v.Args), idx, owner, depth+1)
		}
		if d, ok := idx[name]; ok {
			return []*rectypeRef{{decl: d, args: v.Args}}
		}
		// Unknown / non-container (trait, alias to a primitive, ...): nothing
		// to follow.
		return nil
	}
	return nil
}

// rectypeLookupParam resolves a generic type parameter through the binding
// stack, innermost binding first.
func rectypeLookupParam(env []map[string]ast.Type, name string) (ast.Type, bool) {
	for i := len(env) - 1; i >= 0; i-- {
		if t, ok := env[i][name]; ok && t != nil {
			return t, true
		}
	}
	return nil, false
}

// rectypeBindEnv extends the binding stack with the arguments supplied at a
// reference site, aligned with the referenced declaration's type parameters.
func rectypeBindEnv(env []map[string]ast.Type, ref *rectypeRef) []map[string]ast.Type {
	if ref == nil || ref.decl == nil || len(ref.decl.params) == 0 || len(ref.args) == 0 {
		return env
	}
	bindings := make(map[string]ast.Type)
	for i, p := range ref.decl.params {
		if i < len(ref.args) && ref.args[i] != nil {
			bindings[p] = ref.args[i]
		}
	}
	if len(bindings) == 0 {
		return env
	}
	next := make([]map[string]ast.Type, len(env)+1)
	copy(next, env)
	next[len(env)] = bindings
	return next
}

// rectypeBindAliasEnv extends the binding stack with the arguments supplied at
// an alias reference, aligned with the alias's declared type parameters. It is
// the alias counterpart of rectypeBindEnv; a non-generic alias (or a reference
// with no arguments) leaves the environment unchanged.
func rectypeBindAliasEnv(env []map[string]ast.Type, a *rectypeAlias, args []ast.Type) []map[string]ast.Type {
	if a == nil || len(a.params) == 0 || len(args) == 0 {
		return env
	}
	bindings := make(map[string]ast.Type)
	for i, p := range a.params {
		if i < len(args) && args[i] != nil {
			bindings[p] = args[i]
		}
	}
	if len(bindings) == 0 {
		return env
	}
	next := make([]map[string]ast.Type, len(env)+1)
	copy(next, env)
	next[len(env)] = bindings
	return next
}

// rectypeEnvKey renders the binding stack for the "already proven finite"
// memo, so a declaration is only skipped when it was proven finite under the
// same parameter bindings.
func rectypeEnvKey(env []map[string]ast.Type) string {
	if len(env) == 0 {
		return ""
	}
	var b strings.Builder
	for _, m := range env {
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			b.WriteString(k)
			b.WriteByte('=')
			b.WriteString(astTypeKey(m[k], 0))
			b.WriteByte(';')
		}
	}
	return b.String()
}

// astTypeKey renders an AST type compactly and deterministically.
func astTypeKey(t ast.Type, depth int) string {
	if t == nil || depth > 8 {
		return ""
	}
	switch v := t.(type) {
	case *ast.PrimitiveType:
		return v.Name
	case *ast.NamedType:
		s := strings.Join(v.Path, "::")
		if len(v.Args) > 0 {
			parts := make([]string, 0, len(v.Args))
			for _, a := range v.Args {
				parts = append(parts, astTypeKey(a, depth+1))
			}
			s += "[" + strings.Join(parts, ",") + "]"
		}
		return s
	case *ast.RefType:
		return "&" + astTypeKey(v.Inner, depth+1)
	case *ast.PtrType:
		return "*" + astTypeKey(v.Inner, depth+1)
	case *ast.SliceType:
		return "[]" + astTypeKey(v.Elem, depth+1)
	case *ast.ArrayType:
		return "[N]" + astTypeKey(v.Elem, depth+1)
	case *ast.TupleType:
		parts := make([]string, 0, len(v.Members))
		for _, m := range v.Members {
			parts = append(parts, astTypeKey(m, depth+1))
		}
		return "(" + strings.Join(parts, ",") + ")"
	case *ast.GenericTypeParam:
		return v.Name
	case *ast.SelfType:
		return "Self"
	case *ast.UnitType:
		return "unit"
	}
	return "?"
}
