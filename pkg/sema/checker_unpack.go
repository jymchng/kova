package sema

import (
	"fmt"
	"strings"

	"github.com/kova/kova-compiler/pkg/ast"
	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// This file lowers Python-style unpacking (PRD p2-05): destructuring `let`
// patterns and simultaneous assignment.
//
// Both are lowered by *desugaring in the checker* rather than by adding new HIR
// nodes. A destructuring `let` becomes a temporary binding of the whole value
// followed by one ordinary `let` per name, each reading a projection of the
// temporary:
//
//	let (a, b) = pair        ->  let __unpack0 = pair
//	                             let a = __unpack0.0
//	                             let b = __unpack0.1
//
// and a simultaneous assignment becomes the same temporary followed by ordinary
// assignments to the places the targets name:
//
//	(a, b) = (b, a)          ->  let __unpack0 = (b, a)
//	                             a = __unpack0.0
//	                             b = __unpack0.1
//
// Two properties fall out of that shape and are worth stating, because they are
// the reasons for it:
//
//   - The right-hand side is evaluated exactly once, into a temporary, before
//     any target is written. A swap therefore cannot observe a half-updated
//     value (PRD p2-05 section 16), and neither can `(a, b) = (b, a + b)`.
//   - Everything downstream already works. The async local promotion, the
//     comptime and match passes and code generation all see only
//     ordinary `let` and assignment statements and ordinary field, index and
//     slice expressions - including the rest element, which reuses the checked
//     slice lowering from PRD p2-04 and therefore keeps its bounds guarantee.
//
// The alternative - new HIR nodes for patterns in binding position - would have
// to teach every one of those passes the new node, which is how the array rest
// would end up reading outside its sequence in one of them.

// unpackBinding is one name a destructuring `let` introduces, together with the
// projection that reads it out of the initializer's temporary.
type unpackBinding struct {
	name  string
	span  diagnostics.Span
	ty    *Type
	isMut bool
	proj  func(base Expr) Expr
}

// checkUnpackLet checks and lowers `let <pattern> = <init>` for every pattern
// form that is not a plain identifier. The identifier form is handled by
// checkLet, which keeps its existing single-binding lowering.
func (c *checker) checkUnpackLet(v *ast.LetStmt, ty *Type, init Expr) *LetStmt {
	// `comptime let` is evaluated by the resolver, which binds a single name.
	// Destructuring there would need a comptime tuple/projection path that no
	// PRD asks for, so it is refused with a precise message instead of binding
	// nothing.
	if v.IsComptime {
		c.bag.Error(diagnostics.EType001, v.S,
			"a `comptime let` binds a single name; destructuring is not supported at compile time")
		return nil
	}
	if ty == nil {
		// The initializer's type could not be worked out (it already has its
		// own diagnostic), so there is nothing to destructure against. Staying
		// quiet here keeps one mistake from being reported twice.
		return nil
	}

	var bindings []unpackBinding
	names := map[string]diagnostics.Span{}
	c.collectUnpackBindings(v.Pattern, ty, v.IsMut, func(b Expr) Expr { return b }, &bindings, names)
	if len(bindings) == 0 {
		// Every element was `_` (or the pattern had none). The initializer still
		// has to run for its effects, so bind it to a temporary that nobody
		// reads; that is exactly what `let _ = f()` already does.
		return c.emitUnpackTemp(v.S, ty, init, nil)
	}

	// Assign the projections first, then emit: the projections capture the
	// temporary, which the temp statement introduces.
	return c.emitUnpackTemp(v.S, ty, init, func(tmp Expr) []Stmt {
		stmts := make([]Stmt, 0, len(bindings))
		for _, b := range bindings {
			lv := &LocalVar{Name: b.name, Type: b.ty, IsMut: b.isMut, Index: c.scope.NewSlot(), Span: b.span}
			c.scope.Define(b.name, &Symbol{Kind: SymLocal, Name: b.name, Typ: b.ty, Var: lv, IsMut: b.isMut, Span: b.span})
			stmts = append(stmts, &LetStmt{
				SpanV: b.span,
				Name:  b.name,
				Ty:    b.ty,
				Init:  b.proj(tmp),
				IsMut: b.isMut,
				Var:   lv,
			})
		}
		return stmts
	})
}

// collectUnpackBindings walks an irrefutable pattern and records the name each
// leaf binds, together with the projection that reads it out of the value.
//
// proj builds the expression that reads the current position from the temporary;
// it is composed as the walk descends, so a nested pattern such as
// `let (a, Point { x }) = v` projects `v.0.x` for `x`.
func (c *checker) collectUnpackBindings(p ast.Pattern, ty *Type, isMut bool, proj func(Expr) Expr, out *[]unpackBinding, names map[string]diagnostics.Span) {
	if p == nil {
		return
	}
	switch v := p.(type) {
	case *ast.IdentPattern:
		// `_` is parsed as an identifier with IsWild, and binds nothing.
		if v.IsWild || v.Name == "_" {
			return
		}
		if prev, dup := names[v.Name]; dup {
			c.bag.Error(diagnostics.EUnpackDup, v.S,
				"duplicate binding `%s` in one pattern: each name may be bound once (the first binding is at %s)",
				v.Name, spanPos(prev))
			return
		}
		names[v.Name] = v.S
		*out = append(*out, unpackBinding{
			name:  v.Name,
			span:  v.S,
			ty:    ty,
			isMut: isMut || v.IsMut,
			proj:  proj,
		})
	case *ast.WildPattern:
		// Discards the value; binds nothing.
	case *ast.TuplePattern:
		base, tup := c.unpackSequenceValue(ty, v.S, "tuple pattern")
		if tup == nil {
			return
		}
		_ = base
		nFields := len(tup.Fields)
		if !restArityOK(len(v.Subs), nFields, v.HasRest) {
			if v.HasRest {
				c.bag.Error(diagnostics.EUnpackArity, v.S,
					"tuple pattern binds %d element(s), but the value is a %d-tuple (the `..` stands for the remaining element(s))",
					len(v.Subs)-1, nFields)
			} else {
				c.bag.Error(diagnostics.EUnpackArity, v.S,
					"tuple pattern binds %d element(s), but the value is a %d-tuple (use `..` to ignore the tail)",
					len(v.Subs), nFields)
			}
			c.defineUnpackPlaceholders(v.Subs, names)
			return
		}
		for i, sub := range v.Subs {
			fi := RestFieldIndex(i, len(v.Subs), nFields, v.HasRest, v.RestIndex)
			if fi < 0 || fi >= nFields {
				continue
			}
			f := tup.Fields[fi]
			c.collectUnpackBindings(sub, f.Type, isMut, composeField(proj, &tup.Fields[fi]), out, names)
		}
	case *ast.ArrayPattern:
		base, seq, elemTy := c.unpackSequenceType(ty, v.S)
		if seq == nil {
			return
		}
		_ = base
		staticLen := -1
		if seq.Kind == TypeArray {
			staticLen = seq.Len
		}
		// A fixed-size array's length is known here, so an impossible pattern is
		// a diagnostic rather than a run-time panic. A slice or a `Vec` only
		// knows its length at run time.
		if staticLen >= 0 {
			if !restArityOK(len(v.Subs), staticLen, v.HasRest) {
				if v.HasRest {
					c.bag.Error(diagnostics.EUnpackArity, v.S,
						"array pattern binds %d element(s), but the value has %d (the `..` stands for the remaining element(s))",
						len(v.Subs)-1, staticLen)
				} else {
					c.bag.Error(diagnostics.EUnpackArity, v.S,
						"array pattern binds %d element(s), but the value has %d (use `..` to ignore the tail)",
						len(v.Subs), staticLen)
				}
				// The names are still introduced (as `()`) so that the statements
				// after a rejected pattern do not each report `undefined name`:
				// one wrong pattern should read as one diagnostic.
				c.defineUnpackPlaceholders(v.Subs, names)
				return
			}
		} else if !v.HasRest {
			// A slice or a `Vec` has no compile-time length, so a pattern with no
			// rest cannot be proven to fit: the elements would be read by an
			// ordinary index, and an index carries no run-time check for an array
			// or a slice. Ask for the rest, which is a checked view, instead of
			// reading past the sequence's data pointer.
			c.bag.Error(diagnostics.EUnpackRest, v.S,
				"a slice or `Vec` pattern needs a `..` rest, because its length is only known at run time; write `[head, ..tail]`")
			c.defineUnpackPlaceholders(v.Subs, names)
			return
		} else if v.HasRest && v.RestIndex != len(v.Subs) {
			// A slice or a `Vec` has no compile-time length, so the position of a
			// trailing element can only be computed at run time. A rest that is
			// not last would need `len - k` offsets, which this lowering does not
			// build; say so instead of placing the elements wrongly.
			c.bag.Error(diagnostics.EUnpackRest, v.S,
				"in a slice or `Vec` pattern the `..` rest must come last, because the length is only known at run time; write `[head, ..tail]`, not `[..tail, last]`")
			c.defineUnpackPlaceholders(v.Subs, names)
			return
		}
		// A `Vec` is not indexable with `[]` (only an array, a slice and a string
		// are - see checkIndex), so a `Vec` pattern first takes the whole-range
		// view `v[..]`, which is the checked slice lowering from PRD p2-04, and
		// then reads elements of that slice. Reading through the Vec's struct
		// directly put the extent fields where the data pointer was expected:
		// `let [first, ..rest] = xs` on a Vec bound `first` to garbage.
		if seq.Kind == TypeVec {
			inner := proj
			sliceTy := c.prog.Types.makeSlice(elemTy)
			proj = func(base Expr) Expr {
				recv := inner(base)
				return &SliceExpr{SpanV: recv.Span(), Recv: recv, Ty: sliceTy}
			}
		}
		for i, sub := range v.Subs {
			idx := RestFieldIndex(i, len(v.Subs), staticLen, v.HasRest, v.RestIndex)
			if idx < 0 {
				continue
			}
			// A fixed-size array's length was proven above, so its element read is
			// an ordinary index. A slice or a `Vec` knows its length only at run
			// time, and an index (`xs[i]`) has no run-time check, so its element is
			// read through a *one-element slice*: the slice is the checked p2-04
			// lowering, so a sequence that is too short panics with this statement's
			// span rather than dereferencing past the data pointer, and the `[0]`
			// that follows is in bounds because the view was just proven to hold
			// exactly one element.
			read := composeIndex(proj, idx, elemTy)
			if staticLen < 0 {
				read = composeCheckedIndex(proj, idx, elemTy, c.prog.Types.makeSlice(elemTy))
			}
			c.collectUnpackBindings(sub, elemTy, isMut, read, out, names)
		}
		// The rest element collects the elements the pattern does not name. It
		// is a *view* (`&[T]`), exactly like `xs[lo..hi]` from PRD p2-04, so it
		// neither copies nor allocates.
		//
		// The end of the view is the length minus the elements written after the
		// rest, so `[..head, last]` over `[1, 2, 3]` collects `1, 2` - the
		// elements the pattern does not name - and not the whole sequence. When
		// the length is only known at run time the rest is necessarily last
		// (checked above), so its end is the sequence's own end.
		if v.HasRest && v.RestName != "" {
			restHi := -1
			if staticLen >= 0 {
				restHi = staticLen - (len(v.Subs) - v.RestIndex)
			}
			sliceTy := c.prog.Types.makeSlice(elemTy)
			c.collectUnpackBindings(&ast.IdentPattern{Name: v.RestName, Base: ast.Base{S: v.S}},
				sliceTy, isMut, composeRest(proj, v.RestIndex, restHi, elemTy, sliceTy), out, names)
		}
	case *ast.StructPattern:
		// A struct pattern names fields; the rest `..` stands for the ones it
		// does not name.
		nt := c.lookupNamedType(v.Path)
		if nt == nil {
			c.bag.Error(diagnostics.ECall118, v.S, "unknown type %s", v.Path[len(v.Path)-1])
			return
		}
		byName := map[string]int{}
		for i, f := range nt.Fields {
			byName[f.Name] = i
		}
		seen := map[string]bool{}
		for _, f := range v.Fields {
			idx, ok := byName[f.Name]
			if !ok {
				c.bag.Error(diagnostics.EUnpackField, f.Span,
					"unknown field `%s` in pattern for %s", f.Name, nt.Name)
				continue
			}
			seen[f.Name] = true
			if f.IsShorthand {
				c.collectUnpackBindings(&ast.IdentPattern{Name: f.Name, Base: ast.Base{S: f.Span}},
					nt.Fields[idx].Type, isMut, composeField(proj, &nt.Fields[idx]), out, names)
				continue
			}
			c.collectUnpackBindings(f.Sub, nt.Fields[idx].Type, isMut, composeField(proj, &nt.Fields[idx]), out, names)
		}
		// Omitting a field without `..` used to be the shape that bound nothing
		// and looked like it had: name the omission instead of ignoring it.
		if !v.HasRest && len(seen) != len(nt.Fields) {
			c.bag.Error(diagnostics.EUnpackField, v.S,
				"struct pattern binds %d of %s's %d field(s); write `..` to ignore the rest",
				len(seen), nt.Name, len(nt.Fields))
		}
	default:
		// Literal, enum, or-pattern and range patterns can fail to match, so
		// they are only meaningful in a `match`. A `let` must be irrefutable.
		c.bag.Error(diagnostics.EType001, p.Span(),
			"a `let` pattern must be irrefutable; a literal, enum or or-pattern can fail to match, so write it in a `match`")
	}
}

// checkUnpackAssign checks and lowers the simultaneous form of assignment,
// `(a, b) = (b, a)` or `[a, b] = [b, a]`.
//
// The value is evaluated once into a temporary before any target is written, so
// a swap cannot observe a half-updated state: with `a` bound to the temporary's
// first element and `b` to its second, `b` is overwritten only after `a` already
// holds the old `b`.
//
// Every target must be a place a plain assignment could write - a local, a
// field, an element - and each may appear once. `_` is accepted and skipped.
func (c *checker) checkUnpackAssign(v *ast.AssignStmt, targets []ast.Expr) *LetStmt {
	if v.Op != "=" {
		c.bag.Error(diagnostics.EType001, v.S,
			"`%s` cannot be applied to a destructuring target; write each assignment out, or use `=` to assign them all at once", v.Op)
		return nil
	}
	value := c.checkExpr(v.Value)
	vt := derefAll(value.Type())
	if vt == nil {
		return nil
	}
	var elemTys []*Type
	switch vt.Kind {
	case TypeTuple:
		for _, f := range vt.Fields {
			elemTys = append(elemTys, f.Type)
		}
	case TypeArray:
		for i := 0; i < vt.Len; i++ {
			elemTys = append(elemTys, vt.Elem)
		}
	default:
		c.bag.Error(diagnostics.EUnpackArity, v.S,
			"a destructuring assignment needs a tuple or an array on the right, but this is %s", value.Type())
		return nil
	}
	if len(targets) != len(elemTys) {
		c.bag.Error(diagnostics.EUnpackArity, v.S,
			"destructuring assignment writes %d target(s), but the value has %d element(s)",
			len(targets), len(elemTys))
		return nil
	}

	// Check each target and reject a place that is written twice: `(a, a) = (1, 2)`
	// has no meaning, and lowering it to two stores would silently keep the last.
	places := make([]Expr, len(targets))
	seen := map[string]bool{}
	for i, t := range targets {
		if isDiscardTarget(t) {
			continue
		}
		place := c.checkExpr(t)
		if !isAssignablePlace(place) {
			c.bag.Error(diagnostics.EType001, t.Span(),
				"cannot assign to this expression: a destructuring target must be a local, a field or an element")
			return nil
		}
		key := placeKey(place)
		if key != "" && seen[key] {
			c.bag.Error(diagnostics.EUnpackDup, t.Span(),
				"duplicate target `%s` in one destructuring assignment: each place may be written once", exprText(place))
			return nil
		}
		if key != "" {
			seen[key] = true
		}
		// The element is stored into the target exactly as a plain assignment
		// stores into it, so the same conversions and the same mismatch
		// diagnostic apply.
		place = c.exprAsPlace(place, elemTys[i], v.S)
		places[i] = place
	}

	return c.emitUnpackTemp(v.S, value.Type(), value, func(tmp Expr) []Stmt {
		stmts := make([]Stmt, 0, len(places))
		for i, place := range places {
			if place == nil {
				continue
			}
			var src Expr
			if vt.Kind == TypeTuple {
				f := &vt.Fields[i]
				src = &FieldExpr{SpanV: v.S, Recv: tmp, Field: f, Ty: f.Type}
			} else {
				src = &IndexExpr{SpanV: v.S, Recv: tmp, Idx: &IntLit{SpanV: v.S, Val: int64(i), Ty: vt.Elem}, Ty: vt.Elem}
			}
			stmts = append(stmts, &AssignStmt{SpanV: v.S, Target: place, Op: "=", Value: src})
		}
		return stmts
	})
}

// isDiscardTarget reports whether an assignment target is the `_` discard.
func isDiscardTarget(t ast.Expr) bool {
	id, ok := t.(*ast.Ident)
	return ok && len(id.Path) == 1 && (id.Path[0] == "_")
}

// checkCompoundAssign reports a compound assignment whose operator has no
// meaning for the type of the place it writes.
//
// `x += v` means `x = x + v`, so the operator is applied to two values of the
// place's own type - a fact that makes the pair decidable from the target type
// alone, which is what this check uses: the right-hand side has already been
// checked against that same type, so the two operands always agree.
//
// The accepted set is exactly what the emitter can lower (emitArithOp and the
// string concatenation), so a program this check accepts cannot reach the
// backend with no instruction to emit:
//
//   - integers and `char`: all ten operators;
//   - floats: `+ - * /` (`%`, the bitwise operators and the shifts are defined
//     for integers only);
//   - an owned `String`: `+` (the concatenation that makes `+=` an append);
//   - a `&str`: nothing, because the concatenation allocates and a borrowed
//     view cannot own the result;
//   - everything else (structs, enums, tuples, `bool`): nothing.
//
// Before this, `f %= 0.5` on an f64, `p += q` on a struct and `s += "b"` on a
// `&str` all type-checked - the value is assignable to the target either way -
// and the emitted code had no arithmetic to perform, so the operator was
// silently dropped or the store received a value of the wrong shape.
func (c *checker) checkCompoundAssign(op string, target *Type, span diagnostics.Span) {
	bare := strings.TrimSuffix(op, "=")
	if bare == op || bare == "" || target == nil {
		// A plain `=`, or a spelling this function has nothing to say about.
		return
	}
	switch {
	case target.Kind == TypeChar || target.IsInteger():
		return
	case target.IsFloat():
		if bare == "+" || bare == "-" || bare == "*" || bare == "/" {
			return
		}
		c.bag.Error(diagnostics.EType044, span,
			"cannot apply '%s' to %s: '%s' is defined for integers only, and `%s` is a float; write the arithmetic form explicitly",
			op, target, bare, target)
		return
	case target.Kind == TypeString:
		if bare == "+" {
			return
		}
		c.bag.Error(diagnostics.EType044, span,
			"cannot apply '%s' to %s: a String supports '+=' (appending) only, and '%s' is defined for numbers",
			op, target, bare)
		return
	case target.Kind == TypeStrRef:
		c.bag.Error(diagnostics.EType044, span,
			"cannot apply '%s' to %s: the concatenation allocates a buffer, and a borrowed `&str` cannot own it; declare the binding as `String` to append",
			op, target)
		return
	}
	c.bag.Error(diagnostics.EType044, span,
		"cannot apply '%s' to %s: '%s' is a numeric operator and %s has no arithmetic",
		op, target, bare, target)
}

// isAssignablePlace reports whether e names storage an assignment can write.
func isAssignablePlace(e Expr) bool {
	switch v := e.(type) {
	case *VarExpr:
		return true
	case *FieldExpr:
		return isAssignablePlace(v.Recv)
	case *IndexExpr:
		return isAssignablePlace(v.Recv)
	case *DerefExpr:
		return true
	}
	return false
}

// placeKey names a place so two targets in one destructuring assignment can be
// compared. It returns "" for a place that cannot be named (and therefore cannot
// be recognised as a duplicate).
func placeKey(e Expr) string {
	switch v := e.(type) {
	case *VarExpr:
		if v.Var == nil {
			return ""
		}
		return v.Var.Name
	case *FieldExpr:
		base := placeKey(v.Recv)
		if base == "" || v.Field == nil {
			return ""
		}
		return base + "." + v.Field.Name
	case *IndexExpr:
		base := placeKey(v.Recv)
		lit, ok := v.Idx.(*IntLit)
		if base == "" || !ok {
			return ""
		}
		return fmt.Sprintf("%s[%d]", base, lit.Val)
	}
	return ""
}

// exprText renders a place for a diagnostic.
func exprText(e Expr) string {
	switch v := e.(type) {
	case *VarExpr:
		if v.Var != nil {
			return v.Var.Name
		}
	case *FieldExpr:
		if v.Field != nil {
			return exprText(v.Recv) + "." + v.Field.Name
		}
	case *IndexExpr:
		if lit, ok := v.Idx.(*IntLit); ok {
			return fmt.Sprintf("%s[%d]", exprText(v.Recv), lit.Val)
		}
	case *DerefExpr:
		// A dereference is a place on its own, but it can appear inside a
		// target that is *not* one (`*p + 1 = v`), and naming it is what makes
		// that diagnostic readable.
		return "*" + exprText(v.Inner)
	case *BinaryExpr:
		return exprText(v.L) + " " + v.Op + " " + exprText(v.R)
	case *IntLit:
		return fmt.Sprintf("%d", v.Val)
	case *CallExpr:
		name := v.BuiltinName
		if v.Callee != nil {
			name = v.Callee.Name
		}
		if name == "" {
			return "a call result"
		}
		return name + "(...)"
	}
	return "this place"
}

// exprAsPlace checks that a target place can hold the element being written to
// it: the same rule a plain `target = value` applies, so a destructuring
// assignment cannot be more permissive than the equivalent statement. The place
// itself is returned unchanged - codegen stores through it and coerces there, so
// replacing it with a converted expression would lose the address.
func (c *checker) exprAsPlace(place Expr, want *Type, span diagnostics.Span) Expr {
	if have := place.Type(); have != nil && want != nil && !c.assignable(have, want) {
		if !isCharI32Identity(have, want) {
			c.bag.Error(diagnostics.EType014, span, "cannot assign %s to %s", have, want)
		}
	}
	return place
}

// unpackSequenceValue dereferences references and requires a tuple type.
func (c *checker) unpackSequenceValue(ty *Type, span diagnostics.Span, what string) (*Type, *Type) {
	t := derefAll(ty)
	if t == nil || t.Kind != TypeTuple {
		c.bag.Error(diagnostics.EUnpackArity, span,
			"%s requires a tuple value, but this is %s", what, ty)
		return nil, nil
	}
	return t, t
}

// unpackSequenceType dereferences references and requires a sequence type
// (array, slice or `Vec`), returning its element type.
func (c *checker) unpackSequenceType(ty *Type, span diagnostics.Span) (*Type, *Type, *Type) {
	t := derefAll(ty)
	if t == nil {
		return nil, nil, nil
	}
	switch t.Kind {
	case TypeArray, TypeSlice, TypeVec:
		return t, t, t.Elem
	}
	c.bag.Error(diagnostics.EUnpackArity, span,
		"array pattern requires an array, a slice or a `Vec`, but this is %s", ty)
	return nil, nil, nil
}

// derefAll strips any number of reference levels, so a pattern may destructure
// through `&T` as field access already does.
func derefAll(t *Type) *Type {
	for t != nil && t.Kind == TypeRef && t.Elem != nil {
		t = t.Elem
	}
	return t
}

// emitUnpackTemp binds the initializer to a hidden temporary once and then
// lowers the statements that read it. When the caller has nothing to read (an
// all-`_` pattern) it still binds, so the initializer's effects are kept.
//
// The temporary is spliced into the enclosing block by checkBlock, so the names
// the pattern introduces land in the enclosing scope - `let (a, b) = pair`
// leaves `a` and `b` usable by the following statements.
func (c *checker) emitUnpackTemp(span diagnostics.Span, ty *Type, init Expr, build func(tmp Expr) []Stmt) *LetStmt {
	c.unpackTemps++
	tmp := &LocalVar{
		Name:  fmt.Sprintf("__unpack%d", c.unpackTemps),
		Type:  ty,
		Index: c.scope.NewSlot(),
		Span:  span,
	}
	c.scope.Define(tmp.Name, &Symbol{Kind: SymLocal, Name: tmp.Name, Typ: ty, Var: tmp, Span: span})
	head := &LetStmt{SpanV: span, Name: tmp.Name, Ty: ty, Init: init, Var: tmp}
	if build != nil {
		c.pendingStmts = append(c.pendingStmts, build(&VarExpr{SpanV: span, Var: tmp})...)
	}
	return head
}

// composeField reads tuple/struct field `f` out of the current position.
func composeField(proj func(Expr) Expr, f *Field) func(Expr) Expr {
	return func(base Expr) Expr {
		recv := proj(base)
		return &FieldExpr{SpanV: recv.Span(), Recv: recv, Field: f, Ty: f.Type}
	}
}

// composeIndex reads element `i` of the current position. The element read is an
// ordinary index expression, so it keeps the bounds check that indexing has.
func composeIndex(proj func(Expr) Expr, i int, elemTy *Type) func(Expr) Expr {
	return func(base Expr) Expr {
		recv := proj(base)
		return &IndexExpr{
			SpanV: recv.Span(),
			Recv:  recv,
			Idx:   &IntLit{SpanV: recv.Span(), Val: int64(i), Ty: elemTy},
			Ty:    elemTy,
		}
	}
}

// composeCheckedIndex reads element `i` of a sequence whose length is only known
// at run time. A plain index has no run-time check for an array or a slice, so
// the element is read through the one-element view `base[i..i+1]` - the checked
// slice lowering of PRD p2-04 - and then indexed at 0, which that view has just
// been proven to hold. An index past the end therefore panics with this
// statement's span instead of reading past the sequence.
func composeCheckedIndex(proj func(Expr) Expr, i int, elemTy, sliceTy *Type) func(Expr) Expr {
	return func(base Expr) Expr {
		recv := proj(base)
		var loE Expr
		if i > 0 {
			loE = &IntLit{SpanV: recv.Span(), Val: int64(i), Ty: elemTy}
		}
		hiE := &IntLit{SpanV: recv.Span(), Val: int64(i + 1), Ty: elemTy}
		view := &SliceExpr{SpanV: recv.Span(), Recv: recv, Lo: loE, Hi: hiE, Ty: sliceTy}
		return &IndexExpr{
			SpanV: recv.Span(),
			Recv:  view,
			Idx:   &IntLit{SpanV: recv.Span(), Val: 0, Ty: elemTy},
			Ty:    elemTy,
		}
	}
}

// composeRest reads the view `base[lo..hi]` of the current position - the `..` of
// an array pattern, which binds `&[T]`. A negative `hi` leaves the end open (the
// sequence's own end), which is the only possibility when the length is not
// known until run time.
func composeRest(proj func(Expr) Expr, lo, hi int, elemTy, sliceTy *Type) func(Expr) Expr {
	return func(base Expr) Expr {
		recv := proj(base)
		var loE, hiE Expr
		if lo > 0 {
			loE = &IntLit{SpanV: recv.Span(), Val: int64(lo), Ty: elemTy}
		}
		if hi >= 0 {
			hiE = &IntLit{SpanV: recv.Span(), Val: int64(hi), Ty: elemTy}
		}
		return &SliceExpr{SpanV: recv.Span(), Recv: recv, Lo: loE, Hi: hiE, Ty: sliceTy}
	}
}

// defineUnpackPlaceholders introduces the identifier names of a rejected pattern
// with the unit type, reporting nothing. Without them, a pattern that was already
// diagnosed makes every following statement report `undefined name`: one mistake
// would read as a page of them.
func (c *checker) defineUnpackPlaceholders(subs []ast.Pattern, names map[string]diagnostics.Span) {
	for _, sub := range subs {
		ip, ok := sub.(*ast.IdentPattern)
		if !ok || ip.IsWild || ip.Name == "_" {
			continue
		}
		if _, dup := names[ip.Name]; dup {
			continue
		}
		names[ip.Name] = ip.S
		ty := c.prog.Types.Unit
		lv := &LocalVar{Name: ip.Name, Type: ty, Index: c.scope.NewSlot(), Span: ip.S}
		c.scope.Define(ip.Name, &Symbol{Kind: SymLocal, Name: ip.Name, Typ: ty, Var: lv, Span: ip.S})
	}
}

// spanPos renders a span's start for a "the first binding is at ..." note.
//
// It is the line and column only, not `file:line:col`: the diagnostic already
// names the file in its own location prefix, both positions are in that file
// (one pattern is one line of one source), and a path embedded in the message
// would make the message depend on where the tree is checked out - a fixture
// asserting the wording could then only be written against an absolute path.
func spanPos(s diagnostics.Span) string {
	p := s.Start
	return fmt.Sprintf("%d:%d", p.Line, p.Column)
}
