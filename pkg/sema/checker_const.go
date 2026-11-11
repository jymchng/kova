package sema

import (
	"math"
	"strings"

	"github.com/kova/kova-compiler/pkg/ast"
	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// This file implements `const` items.
//
// A `const` declaration was previously accepted by the parser and recorded by
// the resolver, but nothing ever read the record: the resolver registered a
// Static in a map no code consults, and a plain identifier expression only
// looked at locals, functions, enum variants and the built-in integer
// associated constants. Every *use* of a constant was therefore reported as
//
//	error: undefined name N
//
// at the use site, pointing away from the declaration and saying nothing about
// the real problem. A named constant is also the natural way to write the count
// of the repeat form of an array literal (`[val; N]`), which the checker types
// from the count, so the failure surfaced there too.
//
// The model implemented here is the one the half-built feature implied:
//
//   - a `const` is an item, lowered once, before any function body, so its
//     value is known at every use;
//   - the initializer must be a *constant expression* - a literal, another
//     constant, an associated integer constant such as `u64::MAX`, or
//     arithmetic/comparison on those - and is folded to the literal it stands
//     for;
//   - a use of the name folds to that literal (checkIdent), so it needs no
//     storage at run time and works in every position a literal works in,
//     including the count of `[val; N]` and the annotation of `let`;
//   - the type annotation is optional (`const N = 3` infers i32), and when it
//     is present the value is checked against it with the same rule an
//     annotated `let` uses.
//
// Anything the folder cannot reduce is rejected *at the declaration*, with the
// initializer's span, instead of being accepted and then blamed at every use.

// constValue returns the literal a constant stands for, lowering its
// initializer on first use.
//
// The pre-pass in AnalyzeModules lowers every constant before any body, so the
// lazy path here only serves a constant that refers to another constant which
// has not been lowered yet (`const M: i32 = N` with `N` declared later, or a
// cross-module reference). The evaluating flag turns a constant defined in
// terms of itself - directly, or through a cycle of several constants - into a
// diagnostic instead of unbounded recursion.
func (c *checker) constValue(con *Const) Expr {
	if con == nil {
		return nil
	}
	if con.Value != nil {
		return con.Value
	}
	if con.evaluated {
		// The initializer was already lowered and produced no value; its
		// diagnostic has been reported, so re-lowering it would only repeat
		// it at every use of the name.
		return nil
	}
	if con.evaluating {
		c.bag.Error(diagnostics.EConst002, con.Span, "constant %s is defined in terms of itself", con.Name)
		return nil
	}
	con.evaluating = true
	defer func() {
		con.evaluating = false
		con.evaluated = true
	}()
	c.checkConst(con)
	return con.Value
}

// checkModuleConsts lowers every `const` item of every module.
//
// It runs after all declarations are registered and before any function body is
// lowered, because a body folds a constant into a literal at its use site: the
// value has to be known by then, whichever module declares it. A `comptime
// const` is skipped, as the resolver deliberately does not expose it (the
// comptime machinery consumes it, nothing at run time may), and a synthetic
// Const without an AST declaration (a `comptime let`) has no initializer to
// lower.
func (c *checker) checkModuleConsts() {
	for _, m := range c.prog.Modules {
		for _, con := range m.Consts {
			if con.Decl == nil || con.Decl.IsComptime {
				continue
			}
			c.constValue(con)
		}
	}
}

// checkConst resolves a constant's declared type, lowers its initializer and
// stores the resulting literal on the HIR node.
func (c *checker) checkConst(con *Const) {
	if con == nil || con.Decl == nil {
		return
	}
	cd := con.Decl
	// The initializer belongs to the module that declares the constant, which
	// is not necessarily the module whose body first uses the name.
	oldMod, oldFn, oldScope := c.cur, c.curFn, c.scope
	if con.Mod != nil {
		c.cur = con.Mod
	}
	// A constant's initializer is not inside a function and cannot see any
	// local, so neither the enclosing function nor the scope it was lowered in
	// may leak in. Without this, a constant used inside a function body would
	// have its initializer resolved in that body's scope.
	c.curFn = nil
	c.scope = NewScope(nil)
	// A constant's initializer has no suspendable body either, so an `await`
	// written in one is E-ASYNC-CTX (it would otherwise inherit the context of
	// whichever function first happened to use the constant).
	savedAsyncCtx := c.asyncCtx
	c.asyncCtx = false
	defer func() {
		c.cur, c.curFn, c.scope = oldMod, oldFn, oldScope
		c.asyncCtx = savedAsyncCtx
	}()

	var declared *Type
	if cd.Type != nil {
		declared = c.resolveType(cd.Type)
	}
	if cd.Value == nil {
		c.bag.Error(diagnostics.EConst001, cd.S, "constant %s has no initializer", cd.Name)
		return
	}
	span := cd.Value.Span()
	val := c.expectExpr(cd.Value, declared)
	if declared != nil {
		// The same chokepoint an annotated `let` uses: it re-types an
		// unsuffixed literal from the annotation, reports an integer literal
		// that does not fit the declared type ("integer literal 300 does not
		// fit in u8") and reports a value of an unrelated type as
		// "cannot assign i32 to bool".
		val = c.checkDeclaredValue(val, declared, span)
	}
	folded := c.foldConstExpr(val)
	if folded == nil {
		if _, alreadyReported := val.(*UnitLit); !alreadyReported {
			c.reportConstNotConstant(con, declared, span)
		}
		return
	}
	con.Value = folded
	if declared != nil {
		con.Type = declared
		return
	}
	con.Type = folded.Type()
	if con.Type == nil {
		con.Type = c.prog.Types.Unit
	}
}

// reportConstNotConstant explains why a constant's initializer is not a
// compile-time value.
//
// The generic message - "must be initialised with a constant expression: a
// literal, another constant, or arithmetic or comparison on those" - is right
// for an expression the folder cannot reduce: a call, a read of a local, a
// field access. It is *wrong* for a type that owns heap storage, because there
// the initializer is already as constant as it can be. `pub const A: String =
// "x"` is a literal; the reason it cannot be a constant is that an owned
// `String` has to be allocated at run time. Answering a literal with "must be a
// literal" sends the reader looking for a problem in an expression that has
// none - it is what blocked the AST mirror from declaring `Code` as a `String`
// until it became a `&str`, and the message gave no hint that `&str` was the
// spelling that works.
//
// Which types own storage is decided by staticTypeAllowed, the same recursive
// walk a `static` uses to reject an owned handle. Sharing it means the two
// constant positions agree, and an aggregate that merely *hides* an owner
// (`struct S { name: String }`) is explained the same way as a bare `String`
// rather than falling back to the generic message. An array or struct of
// scalars stays on the generic path: it owns nothing, so allocation is not the
// reason its initializer was refused.
func (c *checker) reportConstNotConstant(con *Const, declared *Type, span diagnostics.Span) {
	if declared != nil && !staticTypeAllowed(declared) {
		if declared.Kind == TypeString {
			c.bag.Error(diagnostics.EConst007, span,
				"constant %s of type %s cannot be a compile-time constant: an owned `String` is allocated at run time, so it is not a value the compiler can know before the program starts; declare it `&str`, a borrowed view of compile-time bytes, or build the `String` at run time",
				con.Name, constDeclaredTypeLabel(con, declared))
			return
		}
		c.bag.Error(diagnostics.EConst007, span,
			"constant %s of type %s cannot be a compile-time constant: the type owns heap storage that is allocated at run time; build it at run time instead",
			con.Name, constDeclaredTypeLabel(con, declared))
		return
	}
	c.bag.Error(diagnostics.EConst004, span, "constant %s must be initialised with a constant expression: a literal, another constant, or arithmetic or comparison on those", con.Name)
}

// constDeclaredTypeLabel names the type a constant was declared with, for the
// allocating-type diagnostic.
//
// A `type A = B` alias is transparent: resolving the annotation yields `B`, so
// printing only the resolved type would answer a declaration written `S` with a
// message about `String`, and the reader would have to work out that the two are
// the same type. Both spellings are therefore given when the alias actually
// renames something.
//
// The written spelling is preferred whenever it is a complete name - an
// annotation without generic arguments - because it is what the reader typed. A
// generic annotation keeps the resolved spelling (`Vec<i32>`, not the bare
// `Vec` the annotation's own path records without its arguments), and a
// same-named type is named once, so a nominal type is not reported as
// "`P`, which denotes `P`" - Type.String already drops a root-module type's
// qualifier (see displayTypePath), and this message must not add a second
// spelling for one type.
func constDeclaredTypeLabel(con *Const, resolved *Type) string {
	resolvedName := resolved.String()
	if con.Decl != nil {
		if nt, ok := con.Decl.Type.(*ast.NamedType); ok && nt != nil && len(nt.Args) == 0 {
			written := strings.Join(nt.Path, "::")
			if written == "" {
				return "`" + resolvedName + "`"
			}
			if written != constTypeBaseName(resolvedName) {
				return "`" + written + "` (which denotes `" + resolvedName + "`)"
			}
			return "`" + written + "`"
		}
	}
	return "`" + resolvedName + "`"
}

// constTypeBaseName strips the generic arguments and the module qualifier from a
// rendered type, leaving the name the type is declared under: `Pair<i32>`
// becomes `Pair`.
func constTypeBaseName(name string) string {
	if i := strings.IndexByte(name, '<'); i >= 0 {
		name = name[:i]
	}
	if i := strings.LastIndex(name, "::"); i >= 0 {
		name = name[i+2:]
	}
	return name
}

// foldConstExpr reduces a lowered expression to the literal a constant stands
// for, or returns nil when the expression is not a compile-time value. A
// *UnitLit is returned when the reduction itself failed and has already been
// reported (division by zero, a value that does not fit), so the caller does
// not add a second, less specific message.
//
// The supported forms are the literals themselves (integer, float, bool, char,
// string), a signed literal, and arithmetic or comparison over those. An
// integer result is computed in 64-bit signed arithmetic, which is exact for
// every value the language's own integer types can hold except the top half of
// u64's domain; a constant that large is written as a literal rather than
// computed.
func (c *checker) foldConstExpr(e Expr) Expr {
	switch v := e.(type) {
	case *IntLit, *FloatLit, *BoolLit, *CharLit, *StringLit:
		return e
	case *UnaryExpr:
		return c.foldConstUnary(v)
	case *BinaryExpr:
		return c.foldConstBinary(v)
	}
	return nil
}

// foldConstUnary folds `+x`, `-x` and `!x` over a constant operand.
func (c *checker) foldConstUnary(v *UnaryExpr) Expr {
	inner := c.foldConstExpr(v.X)
	if inner == nil {
		return nil
	}
	switch v.Op {
	case "+":
		switch inner.(type) {
		case *IntLit, *FloatLit:
			return inner
		}
	case "-":
		switch lit := inner.(type) {
		case *IntLit:
			m, ok := intLitMagOf(lit)
			if !ok {
				return nil
			}
			m.Neg = !m.Neg
			if !m.fitsIn(v.Ty) {
				c.bag.Error(diagnostics.EConst005, v.SpanV, "constant expression value %s does not fit in %s", m, v.Ty)
				return &UnitLit{SpanV: v.SpanV}
			}
			return intLitForMag(v.SpanV, v.Ty, m)
		case *FloatLit:
			return &FloatLit{SpanV: v.SpanV, Val: -lit.Val, Ty: v.Ty}
		}
	case "!":
		if bl, ok := inner.(*BoolLit); ok {
			return &BoolLit{SpanV: v.SpanV, Val: !bl.Val, Ty: c.prog.Types.Bool}
		}
	}
	return nil
}

// foldConstBinary folds an arithmetic, bit-free comparison or boolean operation
// whose operands are both constants.
func (c *checker) foldConstBinary(v *BinaryExpr) Expr {
	l := c.foldConstExpr(v.L)
	r := c.foldConstExpr(v.R)
	if l == nil || r == nil {
		return nil
	}
	if li, ok := l.(*IntLit); ok {
		if ri, ok := r.(*IntLit); ok {
			return c.foldConstIntBinary(v, li, ri)
		}
	}
	if lf, ok := l.(*FloatLit); ok {
		if rf, ok := r.(*FloatLit); ok {
			return c.foldConstFloatBinary(v, lf, rf)
		}
	}
	if lb, ok := l.(*BoolLit); ok {
		if rb, ok := r.(*BoolLit); ok {
			switch v.Op {
			case "==":
				return &BoolLit{SpanV: v.SpanV, Val: lb.Val == rb.Val, Ty: c.prog.Types.Bool}
			case "!=":
				return &BoolLit{SpanV: v.SpanV, Val: lb.Val != rb.Val, Ty: c.prog.Types.Bool}
			case "&&":
				return &BoolLit{SpanV: v.SpanV, Val: lb.Val && rb.Val, Ty: c.prog.Types.Bool}
			case "||":
				return &BoolLit{SpanV: v.SpanV, Val: lb.Val || rb.Val, Ty: c.prog.Types.Bool}
			}
		}
	}
	return nil
}

func (c *checker) foldConstIntBinary(v *BinaryExpr, l, r *IntLit) Expr {
	lm, ok1 := intLitMagOf(l)
	rm, ok2 := intLitMagOf(r)
	if !ok1 || !ok2 {
		return nil
	}
	lv, ok1 := constMagInt64(lm)
	rv, ok2 := constMagInt64(rm)
	if !ok1 || !ok2 {
		// A magnitude an int64 cannot carry (above i64::MAX). Such a value is
		// usable as a constant, but not as an operand of folded arithmetic.
		return nil
	}
	switch v.Op {
	case "==":
		return &BoolLit{SpanV: v.SpanV, Val: lv == rv, Ty: c.prog.Types.Bool}
	case "!=":
		return &BoolLit{SpanV: v.SpanV, Val: lv != rv, Ty: c.prog.Types.Bool}
	case "<":
		return &BoolLit{SpanV: v.SpanV, Val: lv < rv, Ty: c.prog.Types.Bool}
	case "<=":
		return &BoolLit{SpanV: v.SpanV, Val: lv <= rv, Ty: c.prog.Types.Bool}
	case ">":
		return &BoolLit{SpanV: v.SpanV, Val: lv > rv, Ty: c.prog.Types.Bool}
	case ">=":
		return &BoolLit{SpanV: v.SpanV, Val: lv >= rv, Ty: c.prog.Types.Bool}
	}
	var res int64
	switch v.Op {
	case "+":
		res = lv + rv
	case "-":
		res = lv - rv
	case "*":
		res = lv * rv
	case "/":
		if rv == 0 {
			c.bag.Error(diagnostics.EConst006, v.SpanV, "division by zero in constant expression")
			return &UnitLit{SpanV: v.SpanV}
		}
		res = lv / rv
	case "%":
		if rv == 0 {
			c.bag.Error(diagnostics.EConst006, v.SpanV, "division by zero in constant expression")
			return &UnitLit{SpanV: v.SpanV}
		}
		res = lv % rv
	case "<<":
		// A shift count outside 0..63 is left unfolded rather than computed:
		// the value would be a bit pattern the language's own widths cannot
		// represent, and shiftAmount (the AST-level folder) takes the same
		// position, so the two agree on which counts are foldable.
		if rv < 0 || rv > 63 {
			return nil
		}
		res = lv << uint(rv)
	case ">>":
		if rv < 0 || rv > 63 {
			return nil
		}
		res = lv >> uint(rv)
	default:
		return nil
	}
	mag := litMag{M: uint64(res)}
	if res < 0 {
		mag = litMag{M: uint64(-(res + 1)) + 1, Neg: true}
	}
	if !mag.fitsIn(v.Ty) {
		c.bag.Error(diagnostics.EConst005, v.SpanV, "constant expression value %s does not fit in %s", mag, v.Ty)
		return &UnitLit{SpanV: v.SpanV}
	}
	return intLitForMag(v.SpanV, v.Ty, mag)
}

func (c *checker) foldConstFloatBinary(v *BinaryExpr, l, r *FloatLit) Expr {
	switch v.Op {
	case "==":
		return &BoolLit{SpanV: v.SpanV, Val: l.Val == r.Val, Ty: c.prog.Types.Bool}
	case "!=":
		return &BoolLit{SpanV: v.SpanV, Val: l.Val != r.Val, Ty: c.prog.Types.Bool}
	case "<":
		return &BoolLit{SpanV: v.SpanV, Val: l.Val < r.Val, Ty: c.prog.Types.Bool}
	case "<=":
		return &BoolLit{SpanV: v.SpanV, Val: l.Val <= r.Val, Ty: c.prog.Types.Bool}
	case ">":
		return &BoolLit{SpanV: v.SpanV, Val: l.Val > r.Val, Ty: c.prog.Types.Bool}
	case ">=":
		return &BoolLit{SpanV: v.SpanV, Val: l.Val >= r.Val, Ty: c.prog.Types.Bool}
	}
	var res float64
	switch v.Op {
	case "+":
		res = l.Val + r.Val
	case "-":
		res = l.Val - r.Val
	case "*":
		res = l.Val * r.Val
	case "/":
		res = l.Val / r.Val
	default:
		return nil
	}
	return &FloatLit{SpanV: v.SpanV, Val: res, Ty: v.Ty}
}

// constMagInt64 returns the int64 value of a literal magnitude, or ok=false
// when the magnitude is the one int64 cannot carry (2^63 negated is fine, its
// positive counterpart is not).
func constMagInt64(m litMag) (int64, bool) {
	if m.Neg {
		if m.M > uint64(1)<<63 {
			return 0, false
		}
		if m.M == uint64(1)<<63 {
			return math.MinInt64, true
		}
		return -int64(m.M), true
	}
	if m.M > uint64(math.MaxInt64) {
		return 0, false
	}
	return int64(m.M), true
}

// constLitAt returns a copy of a constant's folded literal carrying the span of
// the *use* of the name, so a diagnostic about the use points at the use. The
// copy is shallow on purpose: a StringLit's index into prog.Strings is shared,
// which is exactly right for a value emitted once as a global.
func constLitAt(e Expr, span diagnostics.Span) Expr {
	switch v := e.(type) {
	case *IntLit:
		cp := *v
		cp.SpanV = span
		return &cp
	case *FloatLit:
		cp := *v
		cp.SpanV = span
		return &cp
	case *BoolLit:
		cp := *v
		cp.SpanV = span
		return &cp
	case *CharLit:
		cp := *v
		cp.SpanV = span
		return &cp
	case *StringLit:
		cp := *v
		cp.SpanV = span
		return &cp
	}
	return e
}

// lookupConstName resolves a bare (single-segment) constant name the way a
// function name is resolved: the module's *own* declaration wins, and only then
// the program-wide short-name slot the resolver fills for a `pub` constant (or
// any constant of the root module).
//
// The resolver registers a constant under its short name only when it is `pub`
// or belongs to the root module, so a private constant of a child module used
// to be reachable *only* by its module-qualified path (`m::PRIV`) - even from
// inside `m` itself. `const PRIV: i32 = 3` followed by
// `pub fn f() -> i32 { return PRIV * 2 }` in m.kova was therefore rejected with
//
//	error: undefined name PRIV
//	error: cannot apply '*' to ? and i32: the operands have no common numeric type
//
// although the constant is declared right there (the same "declared but not in
// scope" shape goal #93 fixed for the qualified spelling, mirrored).
//
// Registering the short name globally instead would make two modules that each
// declare a private `N` shadow one another, and a short-name use from a third
// module would then reach a private constant *before* the visibility check
// could reject it (constAccessible would blame the wrong module). So the
// declaring module's own list is consulted explicitly - Module.Consts is the
// per-module registry the resolver always fills, whatever the visibility - and
// the program-wide slot keeps exactly the reach it had. A `comptime const` is
// skipped, mirroring the resolver's deliberate early return for it.
func (c *checker) lookupConstName(name string) *Const {
	if c.cur != nil {
		for _, con := range c.cur.Consts {
			if con == nil || con.Name != name {
				continue
			}
			if con.Decl != nil && con.Decl.IsComptime {
				continue
			}
			return con
		}
	}
	if con := c.importedConst(name); con != nil {
		return con
	}
	return c.prog.Symbols.Consts[name]
}

// constIntValue returns the integer value a constant stands for, for the
// compile-time integer evaluator: the length of an array type (`[i32; N]`), the
// count of a repeat form, a `where` predicate. It is deliberately separate from
// constRefFor, which produces a HIR literal for an ordinary expression
// position: this one serves the AST-level evaluator, which has no HIR node to
// fold into.
func (c *checker) constIntValue(name string, span diagnostics.Span) (int64, bool) {
	con := c.lookupConstName(name)
	if con == nil {
		return 0, false
	}
	if !c.constAccessible(con, name, span) {
		return 0, false
	}
	val := c.constValue(con)
	if val == nil {
		return 0, false
	}
	lit, ok := val.(*IntLit)
	if !ok {
		return 0, false
	}
	return intLitOf(lit)
}

// constIntValueQualified is constIntValue for a multi-segment constant path,
// using the same module-relative spellings as constRefForQualified so that an
// array length written `[i32; wrap::N]` finds the constant of the nested module
// rather than falling back to a bare-name lookup.
func (c *checker) constIntValueQualified(path []string, span diagnostics.Span) (int64, bool) {
	con := c.lookupQualifiedConst(path)
	if con == nil {
		return 0, false
	}
	if !c.constAccessible(con, strings.Join(path, "::"), span) {
		return 0, false
	}
	val := c.constValue(con)
	if val == nil {
		return 0, false
	}
	lit, ok := val.(*IntLit)
	if !ok {
		return 0, false
	}
	return intLitOf(lit)
}

// constRefFor lowers a use of a constant name to the literal it stands for. The
// second result reports whether the name is a constant at all, which is what
// lets the caller distinguish "not a constant, keep looking" from "a constant
// whose initializer was rejected, whose diagnostic is already in the bag".
func (c *checker) constRefFor(name string, span diagnostics.Span) (Expr, bool) {
	con := c.lookupConstName(name)
	if con == nil {
		return nil, false
	}
	if !c.constAccessible(con, name, span) {
		return nil, true
	}
	val := c.constValue(con)
	if val == nil {
		return nil, true
	}
	return constLitAt(val, span), true
}

// constRefForQualified is constRefFor for a multi-segment constant path. The
// path is written relative to the module the expression belongs to, so the
// spellings qualifiedCandidates produces are tried in turn -- otherwise
// `wrap::N` written in a.kova missed the constant of the module `a::wrap` that
// the inline body declares, exactly as `wrap::shout()` missed its function.
// `spelled` is the path as the source wrote it, used for the privacy
// diagnostic so the message quotes what the program says.
func (c *checker) constRefForQualified(path []string, spelled string, span diagnostics.Span) (Expr, bool) {
	con := c.lookupQualifiedConst(path)
	if con == nil {
		return nil, false
	}
	if !c.constAccessible(con, spelled, span) {
		return nil, true
	}
	val := c.constValue(con)
	if val == nil {
		return nil, true
	}
	return constLitAt(val, span), true
}

// constUseKey identifies one use site of one constant, so the privacy
// diagnostic is emitted once per site even when the compile-time evaluator
// visits the same expression more than once (an array length is resolved while
// the type annotation is built and again when the array literal is lowered).
type constUseKey struct {
	con  *Const
	file string
	off  int
}

// constAccessible reports whether a use of the constant `con`, written as
// `name`, is allowed from the module currently being checked, and reports a
// source-spanned diagnostic when it is not.
//
// It applies the same rule the function path uses (checker_calls.go): a private
// declaration is not reachable from a *different* module, whether it is written
// qualified (`m::SECRET`) or through a short name. Before this check the
// resolver registered every constant in Symbols.Consts by its mangled path
// regardless of visibility, so `m::SECRET` type-checked and ran even though the
// analogous `m::hidden()` was correctly rejected - the same "declared but not
// in scope" leak goal #93 fixed from the other side, and the compile-time
// integer path (`[i32; m::SECRET]`) leaked just as much.
//
// A `pub` constant, a constant used inside the very module that declares it,
// and any constant whose declaring module cannot be determined are always
// allowed, so a module's own constants and every `pub` constant keep working
// exactly as before.
func (c *checker) constAccessible(con *Const, name string, span diagnostics.Span) bool {
	if con == nil || con.Decl == nil || con.Decl.Visibility == ast.VisPub {
		return true
	}
	if c.cur == nil || con.Mod == nil || con.Mod.FullPath == c.cur.FullPath {
		return true
	}
	key := constUseKey{con: con, file: span.Start.File, off: span.Start.Offset}
	if c.constPrivateReported[key] {
		return false
	}
	if c.constPrivateReported == nil {
		c.constPrivateReported = make(map[constUseKey]bool)
	}
	c.constPrivateReported[key] = true
	c.bag.Error(diagnostics.EUsePrivate, span, "constant %s is private and cannot be accessed from module %s",
		name, c.cur.FullPath)
	return false
}
