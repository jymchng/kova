package sema

import (
	"github.com/kova/kova-compiler/pkg/ast"
	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// checker performs type-checking and HIR lowering over a Program.
type checker struct {
	prog  *Program
	cur   *Module
	curFn *Function
	scope *Scope
	bag   *diagnostics.Bag

	// tryStack holds the `try` regions currently being checked, innermost
	// last. A `?` consults it to find the catch clause that handles its error
	// (see catchFor) and to record the error in the unions of the regions it
	// escapes; a `return` consults the emitter's counterpart, not this.
	tryStack []*tryScope

	// expectedType is the type the expression that is about to be lowered has
	// to produce, when the surrounding context already knows it: a `let`
	// annotation, a function's declared return type, a call argument's
	// parameter type, an assignment target. checkExpr consumes it on entry
	// (takeExpectedType), so it applies to exactly one expression and never
	// leaks into a nested sub-expression; checkBlockExpecting supplies it to
	// the trailing statement of a block whose value is typed by its caller.
	// Match lowering is the consumer that needs it: it is what lets the arms of
	// `fn pick(n: i32) -> dyn Shape { match n { 0 => Circle { r: 2 }, _ => Square { s: 3 } } }`
	// - which have no common type of their own - be joined at the declared
	// `dyn Shape` instead of being reported as a mismatch (see checkMatchArms).
	expectedType *Type

	// pendingStmts holds the statements a lowering produced *in addition* to the
	// one it returns. Destructuring is desugared into a temporary binding
	// followed by one statement per name or target (see checker_unpack.go), and
	// the extra statements must be spliced into the enclosing block rather than
	// nested in a block of their own: a nested block would push a scope, and the
	// names a `let (a, b) = pair` introduces have to be visible to the following
	// statements. checkBlock drains it after each statement.
	pendingStmts []Stmt

	// unpackTemps counts the hidden temporaries the unpacking lowering has
	// introduced, so each gets a distinct name (`__unpack1`, `__unpack2`, ...).
	unpackTemps int

	// forTemps numbers the hidden collection bindings the `for`-expression
	// lowering introduces (`__for1`, `__for2`, ...), on the same principle.
	forTemps int

	// modularNegLit is true while lowering an operand of a folded constant
	// integer expression that is computed modulo an *unsigned* type's width and
	// whose folded value the annotation can represent. It is what lets
	// checkUnary type a negated literal leaf at the annotation even though the
	// negative value itself is not representable there, which is the whole
	// point of the folded path: `let f: u8 = -2 + 3` folds to 1 and is now
	// accepted, where the leaf -2 alone keeps its i32 default and the precise
	// "integer literal -1 does not fit in u8" diagnostic (see
	// modularNegationSafe in checker_constint.go). It is set around exactly the
	// operands of one folded expression and restored on the way out, so it
	// never reaches the operands of an ordinary (unfolded) expression.
	modularNegLit bool

	// constIntOperandDepth is the number of folded constant integer expressions
	// the checker is currently *inside*: 0 for the annotated position itself
	// and >0 for an operand of such an expression (see
	// expectConstIntOperand). It distinguishes the value the annotation must
	// range-check from the intermediate values of a nested operand.
	constIntOperandDepth int

	// constIntIntermediates is true while lowering an operand of a folded
	// constant integer expression whose operators are all congruent modulo the
	// target's width (`!hasNonModularOperator`). In that case the expression's
	// computed value agrees with the folded value, so a nested operand's own
	// value is not observable and must not be range-checked: `let f: u32 = -1 -
	// 1 + 4` folds to 2 and is accepted, where checking the nested `-1 - 1`
	// reported its -2. It is inherited unchanged down the whole expression, so
	// one `/`, `%` or `>>` anywhere keeps the strict per-intermediate check
	// (there the intermediate really is observable: `(200 + 100) / 3` computes
	// 44 / 3 = 14 in a u8, not the folded 100). It is set around exactly the
	// operands of one folded expression and restored on the way out.
	constIntIntermediates bool

	// modularNegOutOfRange reports that the folded constant expression currently
	// being typed contains a modular-negated leaf whose magnitude exceeds the
	// target's bit pattern (e.g. -300 in a u8). Such an expression has to reduce
	// its other leaves modulo the target's width too, so they are carried at the
	// annotation even when they do not individually fit. It is only true inside
	// the operands of one folded expression and restored on the way out.
	modularNegOutOfRange bool

	// blockValueConsumed is true while lowering a block whose value is consumed
	// even though the surrounding context declares no type for it: the body of
	// an arm of a match whose value is used (`let m = match c { true => { if c
	// { 5 } else { 6 } }, false => 7 }`), and the branches of an if/else that is
	// itself such a value. checkBlockExpecting consumes a trailing `if` as the
	// block's value when it or ifValueExpected(expected) holds, so an
	// unannotated match no longer discards the branch values of a block-bodied
	// arm and then blames the arm for yielding nothing (which is what the
	// unconditional trailing-`match` conversion in checkBlockExpecting already
	// does for the same spelling with a match). The mark applies to one block:
	// checkBlockExpecting clears it on entry and restores it on the way out,
	// and the constructs that really consume a nested block's value (buildIf
	// for an if's branches, checkMatchArms for its arms) re-mark before
	// lowering them.
	blockValueConsumed bool

	// asyncCtx is true while the body being lowered can actually suspend: the
	// body of an `async fn` or of an `async` closure, and nothing else. It is
	// what lets `await` be rejected outside such a body (E-ASYNC-CTX, PRD
	// p4-01 section 12, "await outside async"): `fn main() { await
	// make_future(1) }` used to type-check because the checker lowered every
	// AwaitExpr the same way, and the emitter then treated it as a plain call
	// to `_create` - a future that was never polled, so a program that read
	// as "wait for this" silently awaited nothing.
	//
	// It is *syntactic* async-ness that grants the context, not the
	// sync-downgrade decision: an async fn with no real awaits still has a
	// suspendable body as far as the source is concerned (the downgrade is the
	// compiler's optimisation, see checker.go's HasAwaits handling), so it must
	// not turn its own `await`s into errors. Saved and restored around every
	// body that can change it - checkFunctionBody, the closure body in
	// checkClosureWithExpected, and a constant's initializer in checkConst
	// (which is not inside any function at all) - so it always describes the
	// innermost callable, exactly like closureReturn above.
	asyncCtx bool

	// closureReturn is non-nil while the body of a closure is being checked,
	// and nil everywhere else (a function body, a comptime evaluation). A
	// `return` inside a closure body returns from the *closure*, so its value
	// has to be checked against the closure's own return type instead of the
	// enclosing function's. Leaving it nil made the `return` path read
	// c.curFn - the enclosing function - so
	// `fn main() { let f = |n: i32| -> i32 { return n } }` was rejected with
	// "cannot return i32 from a function declared to return ()" even though
	// the closure is annotated `-> i32`, and the identical closure inside
	// `fn main() -> i32` was accepted only because the enclosing type happened
	// to be i32 (the annotation was ignored). It also carries the returned
	// values of an *unannotated* closure so the closure's return type can be
	// inferred from them (`|x: i32| { return x }` is i32, not unit).
	//
	// It is saved and restored around a nested closure's body and around a
	// function body (checkFunctionBody), so it always describes the innermost
	// callable being lowered.
	closureReturn *closureReturnCtx

	// typeEnv is a stack of generic-type-parameter bindings. The top entry
	// is the innermost set of generic params. When checking a generic fn's
	// body for monomorphization, the type env maps each type param name
	// to its concrete *Type. When checking the generic definition itself
	// (for error checking), each param maps to a fresh TypeTypeParam.
	typeEnv []map[string]*Type

	// curSelfTy is the type the `Self` spelling denotes in the signature
	// currently being resolved, when the surrounding context knows the
	// monomorphised owner. Monomorphizing a method of a *generic* owner sets
	// it to the substituted owner type (e.g. `Wrapper$i32` for
	// `impl[T] Wrapper[T] { fn dup(self) -> Self }`), which is what makes
	// `Self` in the declared return/parameter type resolve to `Wrapper<i32>`
	// instead of falling back to the unsubstituted owner (or to unit when the
	// caller's function has no owner at all, which used to emit a `define
	// {void}` with an `alloca {void}` body). It is restored on the way out, so
	// it only applies to the signature being built.
	curSelfTy *Type

	// comptimeEnv is a stack of compile-time value bindings. Each entry
	// maps a comptime value param name (e.g. "N") to its concrete int64
	// value. Used during monomorphization to resolve array lengths and
	// other compile-time expressions that reference comptime params.
	comptimeEnv []map[string]int64

	// monoCache caches monomorphized functions keyed by "<fn path>::<type args>".
	// Each entry is a fully-checked Function ready for codegen.
	monoCache map[string]*Function

	// monoQueue is the list of monomorphizations that need to be checked
	// (bodies lowered). Processed after the initial pass through modules.
	monoQueue []*monoTask

	// resolvedEnums records which enum declarations have had their variant
	// field types resolved. Modules can be checked in any order (the module
	// containing `main` may be checked before the modules it imports), so
	// enum fields are resolved on demand as well as up-front.
	resolvedEnums map[*NamedType]bool

	// aliasExpanding records the `type A = B` aliases whose target is currently
	// being resolved, so a cyclic alias (`type A = B` / `type B = A`) is
	// diagnosed instead of recursing forever. aliasCyclesReported keeps that
	// diagnostic to one per alias declaration however often the alias is used.
	aliasExpanding      map[*NamedType]bool
	aliasCyclesReported map[*NamedType]bool

	// fromImpls holds the registered user-defined `From` conversions
	// (`impl From<X> for Y { fn from(v: X) -> Self }`). It is built once,
	// before any function body is checked, by buildFromImpls, so the `?`
	// operator can select the real declared conversion.
	fromImpls []*FromImpl
	// fromImplsBuilt guards buildFromImpls so the registry (and the
	// diagnostics for malformed impls) is produced exactly once.
	fromImplsBuilt bool
	// genericFromImpls holds `impl[T] From<..> for ..` conversions, which have
	// no concrete source type before monomorphization. The `?` operator
	// instantiates them for the concrete source type it sees (see
	// instantiateGenericFrom); a generic impl that the `?` operator can use is
	// therefore no longer silently ignored.
	genericFromImpls []*genericFromImpl
	// genericFromReported records the generic conversions for which an
	// instantiation error has already been reported, so one bad declaration is
	// diagnosed once however many `?` operators need it.
	genericFromReported map[*Impl]bool

	// monoEnumCache memoises concrete instantiations of generic enums, keyed by
	// "<enum path>$<type args>". The instance is registered *before* its variant
	// fields are resolved, so a recursive payload such as
	// `enum List<T> { Nil, Cons(T, List<T>) }` resolves back to the very same
	// *Type instead of building a new instantiation forever (which used to hang
	// the compiler). checkInlineRecursiveTypes reports the cycle as an error,
	// and enumMonoDepth below is a bounded backstop for an instantiation chain
	// that keeps growing a type argument at every step.
	monoEnumCache map[string]*Type

	// enumMonoDepth is the current depth of nested monomorphizeEnum calls;
	// enumMonoDepthReported guards the one-time backstop diagnostic emitted
	// when that depth exceeds maxEnumMonoDepth.
	enumMonoDepth         int
	enumMonoDepthReported bool

	// rectypeReported records the declarations for which an inline-recursion
	// diagnostic has already been emitted (one error per cycle), rectypeSafe
	// memoises declarations that were proven to have a finite layout, and
	// rectypeErrors counts the diagnostics the inline-recursion pass produced
	// (used to keep the monomorphization backstop from piling on).
	rectypeReported map[string]bool
	rectypeSafe     map[string]bool
	rectypeAliases  map[string]*rectypeAlias
	rectypeErrors   int

	// constPrivateReported records the (constant, use-site) pairs for which the
	// "constant ... is private" diagnostic has already been emitted, so a use
	// the compile-time integer evaluator visits more than once (the same
	// expression resolved for a type annotation and again for the array
	// literal) is reported once rather than once per visit.
	constPrivateReported map[constUseKey]bool

	// staticPrivateReported is the same record for a static read that reached
	// across a module boundary. A static use is reported once per site, so an
	// expression the checker visits twice (an assignment target that is also
	// read, a `&S` operand) does not produce two diagnostics for one mistake.
	staticPrivateReported map[staticUseKey]bool
}

// maxEnumMonoDepth bounds nested enum instantiation. A cycle declared in the
// source is reported by checkInlineRecursiveTypes; this limit only exists so
// that a cycle which only appears through substitution still terminates the
// compiler instead of hanging it.
const maxEnumMonoDepth = 24

// monoTask is a pending monomorphization: check fn's body with typeArgs.
type monoTask struct {
	fn       *Function
	typeArgs []*Type
}

// closureReturnCtx is the return-type context of the closure whose body is
// currently being checked (see checker.closureReturn).
//
// ret is the closure's declared return type (`-> T`), or nil for an
// unannotated closure. For the unannotated case, seen collects the checked
// value of every `return <expr>` in the body, in source order, so that the
// closure's return type can be inferred from them once the whole body has been
// lowered: a block-bodied closure whose only value comes from `return`
// (`|x: i32| { return x }`) has a unit-typed block, so without the collected
// values the closure was typed `void (i32)*`, codegen emitted `ret void`, and
// the call yielded garbage.
type closureReturnCtx struct {
	ret  *Type
	seen []Expr
}

func newChecker(prog *Program) *checker {
	return &checker{
		prog:      prog,
		bag:       prog.Bag,
		monoCache: make(map[string]*Function),
	}
}

// pushTypeEnv pushes a new type-parameter scope.
func (c *checker) pushTypeEnv(env map[string]*Type) {
	c.typeEnv = append(c.typeEnv, env)
}

// popTypeEnv pops the top type-parameter scope.
func (c *checker) popTypeEnv() {
	if len(c.typeEnv) > 0 {
		c.typeEnv = c.typeEnv[:len(c.typeEnv)-1]
	}
}

// lookupTypeParam searches the type env stack for a type parameter by name.
func (c *checker) lookupTypeParam(name string) *Type {
	for i := len(c.typeEnv) - 1; i >= 0; i-- {
		if t, ok := c.typeEnv[i][name]; ok {
			return t
		}
	}
	return nil
}

// pushComptimeEnv pushes a new comptime-value scope.
func (c *checker) pushComptimeEnv(env map[string]int64) {
	c.comptimeEnv = append(c.comptimeEnv, env)
}

// popComptimeEnv pops the top comptime-value scope.
func (c *checker) popComptimeEnv() {
	if len(c.comptimeEnv) > 0 {
		c.comptimeEnv = c.comptimeEnv[:len(c.comptimeEnv)-1]
	}
}

// lookupComptimeValue searches the comptime env stack for a value by name.
// Returns the value and true if found, or 0 and false if not.
func (c *checker) lookupComptimeValue(name string) (int64, bool) {
	for i := len(c.comptimeEnv) - 1; i >= 0; i-- {
		if v, ok := c.comptimeEnv[i][name]; ok {
			return v, true
		}
	}
	return 0, false
}

// prepareModuleTypes resolves everything a module's declarations need before
// any function body is type-checked: struct/enum field types, the HIR
// functions for the module's impl methods, and the function signatures.
//
// It is deliberately idempotent and safe to call for every module up front
// (see AnalyzeModules step 2.7). checkModule calls it again for its own
// module; the guards inside resolveImplMethods make the second call a no-op,
// so no method is registered twice.
func (c *checker) prepareModuleTypes(m *Module) {
	if m == nil {
		return
	}
	oldCur, oldFn := c.cur, c.curFn
	c.cur = m
	for _, s := range m.Structs {
		c.resolveStructFields(s)
	}
	for _, e := range m.Enums {
		c.resolveEnumFields(e)
	}
	for _, im := range m.Impls {
		// The impl's associated-type bindings are resolved first: a method
		// signature spelled `-> Option[Self::Item]` needs the binding to be
		// known when the signature itself is resolved (PRD p3-02).
		c.resolveAssocBindings(im)
		c.resolveImplMethods(im)
	}
	for _, f := range m.Functions {
		if !f.IsGeneric {
			c.resolveFunctionSignature(f)
		}
	}
	for _, im := range m.Impls {
		for _, f := range im.Methods {
			if !f.IsGeneric {
				c.resolveFunctionSignature(f)
			}
		}
	}
	c.cur, c.curFn = oldCur, oldFn
}

func (c *checker) checkModule(m *Module) {
	c.cur = m
	// First, resolve struct/enum field types now that all types are registered.
	for _, s := range m.Structs {
		c.resolveStructFields(s)
	}
	for _, e := range m.Enums {
		c.resolveEnumFields(e)
	}
	// Then attach impl methods to their owners. The associated-type bindings come
	// first, for the same reason as in prepareModuleTypes: a `Self::Item` in a
	// method signature is resolved when that signature is.
	for _, im := range m.Impls {
		c.resolveAssocBindings(im)
		c.resolveImplMethods(im)
	}
	// Build trait method lists from the trait DECLARATIONS.
	for _, tr := range m.Traits {
		c.buildTraitMethodList(tr)
	}
	// Check the traits' own associated-type declarations: a name declared twice,
	// or a bound that names no declared trait, is decidable from the declaration
	// alone (PRD p3-02).
	c.validateTraitAssocDecls(m)
	// Pre-resolve function signatures (params + return types) so that
	// cross-module calls can resolve types before bodies are checked.
	// Skip generic functions (they don't have resolved types yet).
	for _, f := range m.Functions {
		if !f.IsGeneric {
			c.resolveFunctionSignature(f)
		}
	}
	// Check method signatures too
	for _, im := range m.Impls {
		for _, f := range im.Methods {
			if !f.IsGeneric {
				c.resolveFunctionSignature(f)
			}
		}
	}
	// Validate every declaration's where clauses against its own generic
	// parameters (PRD p3-01). This is decidable without any instantiation, so it
	// runs before the bodies: a clause that names a parameter the declaration
	// does not have, or states the same predicate twice, is reported once here
	// rather than once per call site.
	c.validateWhereClauses(m)
	// With the impl methods resolved, each impl can be checked against the trait
	// it names: a method the trait declares and the impl omits would leave a null
	// vtable slot, and a method whose signature differs would give the dyn call
	// site a different type than the declaration promises (see
	// validateTraitImpls in checker_traitimpl.go).
	c.validateTraitImpls()
	// Types must be complete for the functions below to read a static's type,
	// so every static is resolved and its initializer lowered *before* any
	// body. This mirrors `const`: an initializer is a constant expression, so
	// it cannot depend on a body being checked first.
	for _, s := range m.Statics {
		c.checkStatic(s)
	}
	// Finally type-check function bodies.
	for _, f := range m.Functions {
		c.checkFunction(f)
	}
	// Check method bodies (from impl blocks)
	for _, im := range m.Impls {
		for _, f := range im.Methods {
			c.checkFunction(f)
		}
	}
	// Constants are lowered by checkModuleConsts before any body is checked,
	// because a body folds them at the use site (see checker_const.go).
}

// resolveFunctionSignature resolves the param types and return type of a
// function from its AST declaration, without checking the body. This allows
// cross-module calls to resolve the function's type before its body is checked.
func (c *checker) resolveFunctionSignature(f *Function) {
	if f == nil || f.Decl == nil {
		return
	}
	// Skip if already resolved
	if f.RetType != nil {
		return
	}
	// Resolve params
	f.Params = nil
	for _, p := range f.Decl.Params {
		if p.IsSelf || p.IsRefSelf {
			continue
		}
		pt := c.prog.Types.Unit
		if p.Type != nil {
			pt = c.resolveType(p.Type)
		}
		f.Params = append(f.Params, &LocalVar{
			Name: p.Name,
			Type: pt,
			Span: p.Span,
		})
	}
	// Resolve return type
	if f.Decl.RetType != nil {
		f.InternalRet = c.resolveType(f.Decl.RetType)
	} else {
		f.InternalRet = c.prog.Types.Unit
	}
	if f.IsAsync {
		f.RetType = c.prog.Types.makeFuture(f.InternalRet)
	} else {
		f.RetType = f.InternalRet
	}
}

// buildTraitMethodList builds the trait's method list from the trait
// DECLARATION. Each method in the list is a stub Function (no body) that
// represents the trait method signature. The vtable uses these indices.
func (c *checker) buildTraitMethodList(tr *Trait) {
	if tr.Decl == nil || tr.Named == nil {
		return
	}
	// Clear any methods accumulated from impls
	tr.Named.Methods = nil
	for _, member := range tr.Decl.Members {
		if fn, ok := member.Node.(*ast.FnDecl); ok {
			// Create a stub Function for the trait method
			f := &Function{
				Name:     fn.Name,
				Path:     tr.Named.Path + "::" + fn.Name,
				IsMethod: true,
				Owner:    tr.Named,
				Decl:     fn,
				LLVMName: tr.Named.Name + "_" + fn.Name,
			}
			tr.Named.Methods = append(tr.Named.Methods, f)
		}
	}
}

// checkFunction type-checks a function's body and lowers it to HIR.
func (c *checker) checkFunction(f *Function) {
	if f.Decl == nil || f.Decl.Body == nil {
		// extern or signature only
		return
	}
	// Generic functions and generic-impl methods are not checked directly —
	// they are monomorphized on demand at each call site. We skip the body
	// here; the monomorphize pass will check specialized versions.
	if f.IsGeneric {
		return
	}
	c.checkFunctionBody(f)
}

// checkFunctionBody lowers a function's body to HIR. Used both for
// non-generic functions and for monomorphized generic functions.
// typeArgs, if non-empty, is the concrete substitution for the fn's
// generic parameters (in declaration order).
func (c *checker) checkFunctionBody(f *Function) {
	c.curFn = f
	// A function body is not a closure body: a `return` here belongs to f, not
	// to an enclosing closure. checkFunctionBody can be reached while a closure
	// body is being lowered (on-demand monomorphization of a generic function
	// called from the closure), so the previous context is restored on the way
	// out instead of being dropped.
	savedClosureRet := c.closureReturn
	c.closureReturn = nil
	defer func() { c.closureReturn = savedClosureRet }()
	// The body can suspend only if the declaration says `async`, so `await`
	// inside a plain `fn` is reported by the AwaitExpr case in checkExpr
	// (E-ASYNC-CTX). Restored on the way out for the same reason as
	// closureReturn: a generic function monomorphized on demand from inside an
	// async context must not inherit that context.
	savedAsyncCtx := c.asyncCtx
	c.asyncCtx = f.IsAsync
	defer func() { c.asyncCtx = savedAsyncCtx }()
	// Build the entry scope
	c.scope = NewScope(nil)
	c.scope.Func = f
	// If the function is a method, add `self` to scope.
	if f.Receiver != nil {
		c.scope.Define("self", &Symbol{Kind: SymLocal, Name: "self", Typ: f.Receiver.Type, Var: f.Receiver, Span: f.Receiver.Span})
	}
	// Add comptime value parameters to scope as local variables.
	// Their values are looked up from the comptime env (set during
	// monomorphization). If no comptime env is active (e.g. when
	// checking the generic definition itself), we add a placeholder
	// i32 variable so the name resolves.
	genericParams := f.GenericParams
	if len(genericParams) == 0 && f.Decl != nil {
		genericParams = f.Decl.Generics
	}
	for _, gp := range genericParams {
		if gp.IsComptimeValue {
			// Look up the concrete value from the comptime env.
			val, ok := c.lookupComptimeValue(gp.Name)
			var pt *Type
			if gp.ValueType != nil {
				pt = c.resolveType(gp.ValueType)
			} else {
				pt = c.prog.Types.I32
			}
			if ok {
				// Create a local var with the known compile-time value.
				// We use an IntLit as the init expression so the codegen
				// emits the constant directly.
				_ = val
			}
			lv := &LocalVar{Name: gp.Name, Type: pt, IsMut: false, Index: c.scope.NewSlot()}
			f.Params = append(f.Params, lv)
			c.scope.Define(gp.Name, &Symbol{Kind: SymLocal, Name: gp.Name, Typ: pt, Var: lv})
		}
	}
	// Resolve params
	f.Params = nil
	// Re-append comptime value params (they were added above but f.Params
	// is about to be reset). We need to keep them.
	var comptimeParams []*LocalVar
	for _, gp := range genericParams {
		if gp.IsComptimeValue {
			var pt *Type
			if gp.ValueType != nil {
				pt = c.resolveType(gp.ValueType)
			} else {
				pt = c.prog.Types.I32
			}
			lv := &LocalVar{Name: gp.Name, Type: pt, IsMut: false, Index: c.scope.NewSlot()}
			comptimeParams = append(comptimeParams, lv)
			c.scope.Define(gp.Name, &Symbol{Kind: SymLocal, Name: gp.Name, Typ: pt, Var: lv})
		}
	}
	for _, p := range f.Decl.Params {
		if p.IsSelf || p.IsRefSelf {
			// already set as Receiver
			continue
		}
		pt := c.prog.Types.Unit
		if p.Type != nil {
			pt = c.resolveType(p.Type)
		}
		lv := &LocalVar{Name: p.Name, Type: pt, IsMut: false, Index: c.scope.NewSlot(), Span: p.Span}
		f.Params = append(f.Params, lv)
		c.scope.Define(p.Name, &Symbol{Kind: SymLocal, Name: p.Name, Typ: pt, Var: lv, Span: p.Span})
	}
	// Prepend comptime value params so they appear in the function's
	// parameter list (they're not runtime params, but they're in scope).
	// Actually, comptime params should NOT be in f.Params because they're
	// not runtime parameters. They're only in scope for name resolution.
	// So we DON'T prepend them.
	_ = comptimeParams
	// Resolve return type.
	// For async fns, the *external* return type is Future<T> where T is the
	// declared return type. We keep T separately as InternalRet for use
	// inside the body (return statements produce T, not Future<T>).
	if f.Decl.RetType != nil {
		f.InternalRet = c.resolveType(f.Decl.RetType)
	} else {
		f.InternalRet = c.prog.Types.Unit
	}
	if f.IsAsync {
		f.RetType = c.prog.Types.makeFuture(f.InternalRet)
	} else {
		f.RetType = f.InternalRet
	}
	// Check body. InternalRet is the declared return type; the body's trailing
	// expression *is* the function's value, so a trailing match has to unify
	// its arms at the declared type (see checkBlockExpecting).
	f.Body = c.checkBlockExpecting(f.Decl.Body, f.InternalRet)
	// A Kova function body is itself an expression, so a body that ends in a
	// trailing expression (rather than an explicit `return`) yields that
	// expression as the function's value. It must therefore be coerced to the
	// declared return type exactly as `return <expr>` would be. Doing the
	// coercion here inserts the CoerceExpr nodes the emitter already knows how
	// to lower (&str -> String, concrete -> dyn Trait, Result/Option slot
	// rebuilds) instead of leaving the backend to store a value whose LLVM
	// shape does not match the function's signature, and turns a structurally
	// impossible trailing return into a compile-time diagnostic rather than
	// ill-typed LLVM IR.
	if f.Body != nil && f.Body.Expr != nil && f.InternalRet != nil {
		if src := f.Body.Expr.Type(); src != nil && src.Kind != TypeUnit && src.Kind != TypeNever {
			span := f.Body.Expr.Span()
			f.Body.Expr = c.tryCoerce(f.Body.Expr, f.InternalRet)
			f.Body.Type = f.Body.Expr.Type()
			// Mirror the check applied to explicit `return` statements: a
			// structurally incompatible value and a literal the declared type
			// cannot represent are reported by checkDeclaredReturn, a plain
			// integer width/signedness difference is not. Async functions are
			// declared with the inner type while RetType is Future<T>, so they
			// are checked against InternalRet and skipped, for the same reason
			// the `return` path skips them.
			if !f.IsAsync {
				c.checkDeclaredReturn(f.Body.Expr, f.InternalRet, span, "function")
			}
		}
	}
	// After checking, detect whether the body actually awaits anything.
	// An async fn with no REAL awaits (awaits of Future<T> expressions)
	// is effectively synchronous and we lower its return type to T (not
	// Future<T>) so callers don't need block_on it. This preserves
	// back-compat with examples that call async fns without explicit
	// awaiting, and optimizes the common case where an async fn awaits
	// only other sync-downgraded async fns.
	if f.IsAsync {
		f.HasAwaits = blockHasRealAwait(f.Body)
		if !f.HasAwaits {
			f.RetType = f.InternalRet
		}
	}
}
