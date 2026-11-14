package llvm

import (
	"github.com/kova/kova-compiler/pkg/diagnostics"
	"github.com/kova/kova-compiler/pkg/sema"
)

// emitPatternCond emits code that computes the boolean (i1) condition for a
// pattern without branching. It returns (reg, false) when a real test was
// emitted, or ("", true) when the pattern always matches.
//
// This is the recursive form of pattern testing: it is used for user-defined
// enum patterns so that sub-patterns are actually tested (a nested pattern
// such as `Expr::Neg(Expr::Lit(n))` must not match every `Expr::Neg(_)`).
func (e *Emitter) emitPatternCond(pat sema.Pattern, val string, ty *sema.Type) (string, bool) {
	switch p := pat.(type) {
	case *sema.WildPat, *sema.IdentPat:
		// Always matches; nothing to bind here.
		return "", true
	case *sema.LitPat:
		return e.emitLitPatternCond(p, val, ty)
	case *sema.BuiltinVariantPat:
		return e.emitBuiltinVariantCond(p, val, ty)
	case *sema.EnumPat:
		return e.emitEnumPatternCond(p, val, ty)
	case *sema.TuplePat:
		// A tuple pattern is refutable only through its elements: `(a, ..)` is
		// a catch-all, `(0, ..)` is not.
		return e.emitTuplePatternCond(p, val, ty)
	case *sema.StructPat:
		return e.emitStructPatternCond(p, val, ty)
	case *sema.SeqPat:
		return e.emitSeqPatternCond(p, val, ty)
	case *sema.OrPat:
		// An or-pattern matches when any alternative does. Only the test is
		// computed here; which alternative matched decides the bindings, so the
		// arm path handles an or-pattern itself (see emitPatternTest).
		return e.emitOrPatternCond(p, val, ty)
	}
	// A pattern node the emitter does not know cannot be tested at all. Answering
	// "always matches" widened the arm to every value with no diagnostic, which is
	// the same silent control-flow rewrite as the literal-pattern case below; the
	// node kind is named and the build stops.
	return e.failUntestablePattern("a pattern of an unrecognised kind", pat,
		"the emitter has no condition for this pattern node")
}

// failUntestablePattern records a pattern whose condition cannot be computed and
// answers never-match.
//
// (reg, false) is a real test; ("", true) means "this pattern matches every
// value". A pattern the emitter cannot test must never answer the second one: the
// arm body then runs for a scrutinee it does not match, the program is wrong, and
// nothing says so. The report turns that into a build failure, and `false` is a
// defined condition for the arm - a branch that is never taken - rather than a
// guess. There is no expression to name (the gap is in the pattern's shape, not
// in a value), so `construct` and `node` carry the reader's terms and the node
// kind, exactly as the unresolved payload-field case in emitEnumPatternCond does.
func (e *Emitter) failUntestablePattern(construct string, pat sema.Pattern, detail string) (string, bool) {
	e.failLowering(construct, patternNodeName(pat), diagnostics.Span{}, detail)
	return "false", false
}

// emitBuiltinVariantCond computes the condition for a built-in Ok/Err/Some/None
// pattern, including any sub-pattern. It is used when such a pattern appears
// nested inside another pattern.
//
// A nil scrutinee type means the pattern cannot be tested at all. That cannot
// happen *unreported* for a match lowered through lowerExpr (the scrutinee is an
// expression and lowerExpr records its nil type), so this only has to answer
// something *defined*: never-match. Answering "irrefutable" - which is what this
// did - turned an arm no one could test into an arm that matches every value, so
// the program ran the wrong body with no diagnostic: the same invisible failure
// as a dropped instruction, one call site over (see the literal-pattern case in
// emitLitPatternCond).
func (e *Emitter) emitBuiltinVariantCond(p *sema.BuiltinVariantPat, val string, ty *sema.Type) (string, bool) {
	if ty == nil {
		return "false", false
	}
	isResult := ty.IsResult()
	isOption := ty.IsOption()
	if !isResult && !isOption {
		// `Ok`/`Err`/`Some`/`None` are patterns over Result and Option only; on any
		// other type there is no tag to read, so the pattern cannot be tested.
		return e.failUntestablePattern("a built-in variant pattern on a non-Result, non-Option scrutinee", p,
			"the scrutinee type `"+ty.String()+"` is neither `Result` nor `Option`, so there is no variant tag to compare")
	}
	if isResult && (ty.Elem == nil || ty.Output == nil) {
		// The declared payload type is what the extract would be typed by, so an
		// unresolved one means the test cannot be built. Skipping it widened the
		// arm to every value of the variant with no diagnostic.
		return e.failUntestablePattern("a Result pattern whose payload type is unresolved", p,
			"`Result` was declared without a resolved Ok or Err payload type, so the variant test has no width")
	}
	if isOption && ty.Elem == nil {
		return e.failUntestablePattern("an Option pattern whose payload type is unresolved", p,
			"`Option` was declared without a resolved payload type, so the variant test has no width")
	}

	var disc string
	if isResult {
		okLL := e.llvmType(ty.Elem)
		errLL := e.llvmType(ty.Output)
		disc = e.fresh("bv.is")
		e.emitf("%s = extractvalue { i8, %s, %s } %s, 0", disc, okLL, errLL, val)
	} else {
		disc = e.fresh("bv.is")
		e.emitf("%s = extractvalue { i8, %s } %s, 0", disc, e.llvmType(ty.Elem), val)
	}

	var cond string
	subIdx := -1
	subTy := (*sema.Type)(nil)
	switch p.Variant {
	case "Ok", "Some":
		// is_ok / is_some != 0
		cond = e.fresh("bv.cmp")
		e.emitf("%s = icmp ne i8 %s, 0", cond, disc)
		subIdx, subTy = 1, ty.Elem
	case "Err":
		cond = e.fresh("bv.cmp")
		e.emitf("%s = icmp eq i8 %s, 0", cond, disc)
		if isResult {
			subIdx, subTy = 2, ty.Output
		}
	case "None":
		cond = e.fresh("bv.cmp")
		e.emitf("%s = icmp eq i8 %s, 0", cond, disc)
	default:
		// A built-in variant pattern is one of these four by construction, so an
		// unknown name is a checker gap. Answering irrefutable would run the arm
		// for every value.
		return e.failUntestablePattern("a built-in variant pattern with an unrecognised variant name", p,
			"`"+p.Variant+"` is not one of `Ok`, `Err`, `Some` or `None`, so there is no tag value to compare against")
	}

	if subIdx >= 0 && subTy != nil && len(p.Subs) == 1 && p.Subs[0] != nil {
		extract := e.fresh("bv.val")
		if isResult {
			e.emitf("%s = extractvalue { i8, %s, %s } %s, %d",
				extract, e.llvmType(ty.Elem), e.llvmType(ty.Output), val, subIdx)
		} else {
			e.emitf("%s = extractvalue { i8, %s } %s, %d",
				extract, e.llvmType(ty.Elem), val, subIdx)
		}
		if subCond, always := e.emitPatternCond(p.Subs[0], extract, subTy); !always {
			reg := e.fresh("bv.and")
			e.emitf("%s = and i1 %s, %s", reg, cond, subCond)
			cond = reg
		}
	}
	return cond, false
}

// emitEnumPatternCond computes the condition for a user-defined enum pattern:
// the variant tag must match and every sub-pattern must hold for the
// corresponding payload field. It mirrors bindEnumPatternVars so that binding
// only happens for values that really matched.
func (e *Emitter) emitEnumPatternCond(p *sema.EnumPat, val string, ty *sema.Type) (string, bool) {
	if ty == nil {
		// Unresolved scrutinee: reported where the scrutinee was lowered.
		// Never-match rather than irrefutable - see emitBuiltinVariantCond.
		return "false", false
	}
	if enumTypeOf(ty) == nil {
		// An enum pattern over a type that is not an enum: there is no discriminant
		// to read. Answering irrefutable ran the arm for every value with no
		// diagnostic.
		return e.failUntestablePattern("an enum pattern on a non-enum scrutinee", p,
			"the scrutinee type `"+ty.String()+"` is not an enum, so there is no variant discriminant to compare")
	}
	enumLL := e.llvmType(ty)
	disc := e.fresh("mt.disc")
	e.emitf("%s = extractvalue %s %s, 0", disc, enumLL, val)
	cond := e.fresh("mt.cmp")
	e.emitf("%s = icmp eq i32 %s, %d", cond, disc, p.Variant)

	variant, ok := variantOfEnumPat(p, ty)
	if !ok || len(p.Subs) == 0 {
		return cond, false
	}
	// The payload can only be addressed through memory, so spill the value
	// into a temporary slot in the current (test) block. The arm's own block
	// is a successor of this one, so the loaded values dominate their uses.
	slot := e.fresh("enum.cond.slot")
	e.emitf("%s = alloca %s", slot, enumLL)
	e.emitf("store %s %s, %s* %s", enumLL, val, enumLL, slot)
	arrLL := e.enumPayloadArrayType(ty)
	offs := e.enumFieldOffsets(variant)
	for i, sub := range p.Subs {
		fi := sema.RestFieldIndex(i, len(p.Subs), len(variant.Fields), p.HasRest, p.RestIndex)
		if sub == nil || fi < 0 || fi >= len(variant.Fields) || fi >= len(offs) {
			continue
		}
		f := variant.Fields[fi]
		if f.Type == nil {
			// The payload field's declared type was left unresolved, so this
			// sub-pattern cannot be compared. Skipping it used to widen the arm
			// to every value of the variant with no diagnostic; the field is
			// declared in the enum's own definition, so there is no expression
			// to name - record the gap against the pattern and make the arm
			// never-match (the build stops on the record).
			e.failLowering("the payload field `"+f.Name+"` of a variant pattern", "EnumPat",
				diagnostics.Span{},
				"the field's declared type is unresolved, so the sub-pattern cannot be compared")
			return "false", false
		}
		fLL := e.llvmType(f.Type)
		fv := e.loadEnumField(enumLL, arrLL, slot, fLL, offs[fi])
		if subCond, always := e.emitPatternCond(sub, fv, f.Type); !always {
			reg := e.fresh("mt.and")
			e.emitf("%s = and i1 %s, %s", reg, cond, subCond)
			cond = reg
		}
	}
	return cond, false
}

// emitLitPatternCond emits the condition for a literal pattern against a
// scrutinee of type ty. Scalars (integers, bools, chars, floats) use a single
// `icmp`/`fcmp`-style equality; string scrutinees (`str` / `String`) are
// compared with the runtime helper `kova_str_eq`, because an LLVM string is a
// struct ({ i8*, i64 } or { i8*, i64, i64 }) and `icmp` on a struct is invalid
// IR ("icmp requires integer operands").
//
// It returns (reg, false) when a comparison was emitted, or ("", true) when
// the pattern cannot be tested and must be treated as irrefutable.
//
// A literal whose *value* has no type is the case this must never answer
// "irrefutable" for. `if ty == nil { return }` used to be the whole story here,
// and `("", true)` means the arm matches every value: `match 1 { 1 => one, _ =>
// other }` printed `one` for every scrutinee, with no diagnostic and a module
// that built and ran (measured: 320 504 bytes of IR accepted, `Err()` nil). The
// type is nil because the checker left it unresolved, so it is recorded like any
// other untyped expression (emitter_failures.go) and the arm is made to
// never-match, which is a defined condition rather than a guess.
func (e *Emitter) emitLitPatternCond(p *sema.LitPat, val string, ty *sema.Type) (string, bool) {
	if p == nil {
		return e.failUntestablePattern("a literal pattern", nil,
			"the pattern node is missing, so there is no value to compare against")
	}
	if p.Value == nil {
		// A literal pattern with no value expression is untestable for the same
		// reason a nil-typed one is, and it is the same class of gap one level
		// earlier: the checker never attached a value. Answering "irrefutable"
		// here widened the arm to every scrutinee exactly as the nil-typed case
		// did (measured: `match 1 { <no value> => one, _ => other }` emitted
		// `br label %mexpr_arm1_0` with Err() nil), so it reports instead.
		return e.failUntestablePattern("a literal pattern", p,
			"the pattern has no value expression, so there is nothing to compare the scrutinee with")
	}
	if p.Value.Type() == nil {
		e.failUntyped(p.Value, "the value of a literal pattern")
		return "false", false
	}
	if ty == nil {
		// The scrutinee was lowered by lowerExpr, which recorded its nil type.
		return "false", false
	}
	litVal := e.lowerExpr(p.Value)
	// String comparison: length + byte compare via kova_str_eq, which returns
	// a non-zero i32 when equal. Both operands are extracted by their own
	// type, so a `String` ({i8*,i64,i64}) scrutinee compared against a `&str`
	// ({i8*,i64}) literal works too.
	if ty.IsString() {
		return e.emitStringEqCond(litVal, p.Value.Type(), val, ty), false
	}
	litVal = e.coerce(litVal, p.Value.Type(), ty)
	reg := e.fresh("mt.litcmp")
	e.emitf("%s = icmp eq %s %s, %s", reg, e.llvmType(ty), litVal, val)
	return reg, false
}

// emitStringEqCond emits a boolean (i1) string-equality condition for two
// string values, using the runtime `kova_str_eq` (length then bytes).
func (e *Emitter) emitStringEqCond(a string, aTy *sema.Type, b string, bTy *sema.Type) string {
	ap, al := e.strPtrLenByType(a, aTy)
	bp, bl := e.strPtrLenByType(b, bTy)
	eq := e.fresh("streq")
	e.emitf("%s = call i32 @kova_str_eq(i8* %s, i64 %s, i8* %s, i64 %s)", eq, ap, al, bp, bl)
	cond := e.fresh("streq.cmp")
	e.emitf("%s = icmp ne i32 %s, 0", cond, eq)
	return cond
}

// strPtrLenByType extracts the (pointer, length) pair from a string value,
// using the value's sema type to choose the correct LLVM struct shape:
// `String` is { i8*, i64, i64 } and `str`/`&str` is { i8*, i64 }. Both keep
// the pointer at index 0 and the length at index 1.
func (e *Emitter) strPtrLenByType(v string, ty *sema.Type) (ptr, length string) {
	if ty != nil && ty.Kind == sema.TypeString {
		ptr = e.fresh("sxp.s")
		e.emitf("%s = extractvalue { i8*, i64, i64 } %s, 0", ptr, v)
		length = e.fresh("sxp.l")
		e.emitf("%s = extractvalue { i8*, i64, i64 } %s, 1", length, v)
		return
	}
	ptr = e.fresh("sxp.s")
	e.emitf("%s = extractvalue { i8*, i64 } %s, 0", ptr, v)
	length = e.fresh("sxp.l")
	e.emitf("%s = extractvalue { i8*, i64 } %s, 1", length, v)
	return
}

// isStringTy reports whether t is one of the two string types. It is the
// emitter-side counterpart of sema.isStringType, used by lowerBinary to route
// string operands away from the numeric instructions.
func isStringTy(t *sema.Type) bool { return t != nil && t.IsString() }

// lowerStringBinary lowers one of the operations the checker allows on two
// string operands (sema.checkStringBinary):
//
//   - `+` allocates a fresh buffer with kova_str_concat and returns an owned
//     String ({ i8*, i64, i64 }) whose capacity is the concatenated length.
//     Either side may be an owned String or a borrowed &str: both are
//     extracted by their own shape.
//   - `==` / `!=` compare length then bytes via kova_str_eq. The result is a
//     real i1, so it can feed an `if`, a `&&`, or a match guard.
//   - `<` / `>` / `<=` / `>=` order by bytes via kova_str_cmp, whose ordering
//     (memcmp of the common prefix, then the shorter string first) is the one
//     the comptime evaluator uses, so runtime and comptime agree.
func (e *Emitter) lowerStringBinary(op, l string, lty *sema.Type, r string, rty *sema.Type) string {
	if op == "==" || op == "!=" {
		cond := e.emitStringEqCond(l, lty, r, rty)
		if op == "==" {
			return cond
		}
		neg := e.fresh("strne")
		e.emitf("%s = xor i1 %s, true", neg, cond)
		return neg
	}
	lp, ll := e.strPtrLenByType(l, lty)
	rp, rl := e.strPtrLenByType(r, rty)
	if op == "+" {
		ptr := e.fresh("concat.ptr")
		e.emitf("%s = call i8* @kova_str_concat(i8* %s, i64 %s, i8* %s, i64 %s)", ptr, lp, ll, rp, rl)
		length := e.fresh("concat.len")
		e.emitf("%s = add i64 %s, %s", length, ll, rl)
		return e.buildString(ptr, length)
	}
	pred := "slt"
	switch op {
	case ">":
		pred = "sgt"
	case "<=":
		pred = "sle"
	case ">=":
		pred = "sge"
	}
	cmp := e.fresh("strcmp")
	e.emitf("%s = call i32 @kova_str_cmp(i8* %s, i64 %s, i8* %s, i64 %s)", cmp, lp, ll, rp, rl)
	reg := e.fresh("strcmp.cmp")
	e.emitf("%s = icmp %s i32 %s, 0", reg, pred, cmp)
	return reg
}
