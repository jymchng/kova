package sema

import (
	"testing"
)

// The tests in this file are the proof PRD p1-04 sections 7, 8, 13 and 14 ask
// for on the *named* variant spelling: "Struct-variant fields bind by name"
// (section 13) is an acceptance criterion, and section 7 writes both halves of
// it - `Rect { w: f64, h: f64 }` construction and `Shape::Rect { w, h }`
// matching - in the PRD's own example.
//
// Before the fix the checker only ever looked the last path segment up as a
// struct name, so that example was rejected with
//
//	error[E-CALL-118]: unknown type Rect
//
// for the literal and the same message for the pattern. The payload is stored
// positionally (tag, then the variant's fields in declaration order), so both
// spellings lower onto the existing EnumLit/EnumPat: the named initialisers are
// re-ordered into declaration order on the way in, and the named bindings are
// re-ordered on the way out. Nothing about the layout or the emitter changes.

// TestStructVariantLitReordersNamedFieldsIntoDeclarationOrder is the core of
// "struct-variant fields bind by name": the payload is positional, so a literal
// that writes its initialisers in a different order has to be re-ordered to
// declaration order. The field types are what makes the order observable here
// (`n: i32` first, `s: String` second): if the arguments were stored in
// source order, Args[0] would be the String.
func TestStructVariantLitReordersNamedFieldsIntoDeclarationOrder(t *testing.T) {
	prog, bag := analyze(t, `
enum Rec {
    R { n: i32, s: String },
    Empty,
}

fn main() {
    let r = Rec::R { s: "hi", n: 7 }
    println(0)
}
`)
	requireNoErrors(t, bag)
	lit := mainLetEnumLit(t, prog)
	if lit.Variant != 0 {
		t.Fatalf("variant lowered as %d, want 0 (R)", lit.Variant)
	}
	if len(lit.Args) != 2 {
		t.Fatalf("literal lowered with %d payload argument(s), want 2", len(lit.Args))
	}
	if at := lit.Args[0].Type(); at == nil || at.Kind != TypeI32 {
		t.Errorf("payload slot 0 is %v, want i32 (`n` is the first declared field)", at)
	}
	if at := lit.Args[1].Type(); at == nil || at.Kind != TypeString {
		t.Errorf("payload slot 1 is %v, want String (`s` is the second declared field)", at)
	}
}

// TestStructVariantPatternBindsNamedFieldsInDeclarationOrder is the pattern
// half: `Rec::R { s, n }` must bind the *named* fields, so the lowered EnumPat
// carries `n` first (declaration order) even though the pattern wrote `s`
// first. Binding by position instead would make `n` a String and `s` an i32 -
// exactly the mix-up the acceptance criterion rules out.
func TestStructVariantPatternBindsNamedFieldsInDeclarationOrder(t *testing.T) {
	prog, bag := analyze(t, `
enum Rec {
    R { n: i32, s: String },
    Empty,
}

fn first(r: Rec) -> i32 {
    let x = match r {
        Rec::R { s, n } => n,
        Rec::Empty => 0,
    }
    return x
}

fn main() {
    println(first(Rec::R { s: "hi", n: 7 }))
}
`)
	requireNoErrors(t, bag)
	pat := mainLetEnumPat(t, prog, "first")
	if pat.Variant != 0 {
		t.Fatalf("pattern lowered as variant %d, want 0 (R)", pat.Variant)
	}
	if len(pat.Subs) != 2 {
		t.Fatalf("pattern lowered with %d sub-pattern(s), want 2", len(pat.Subs))
	}
	first, ok := pat.Subs[0].(*IdentPat)
	if !ok || first.Name != "n" {
		t.Fatalf("sub-pattern 0 is %#v, want the binding `n`", pat.Subs[0])
	}
	if first.Var == nil || first.Var.Type == nil || first.Var.Type.Kind != TypeI32 {
		t.Errorf("`n` was bound at %v, want i32", first.Var)
	}
	second, ok := pat.Subs[1].(*IdentPat)
	if !ok || second.Name != "s" {
		t.Fatalf("sub-pattern 1 is %#v, want the binding `s`", pat.Subs[1])
	}
	if second.Var == nil || second.Var.Type == nil || second.Var.Type.Kind != TypeString {
		t.Errorf("`s` was bound at %v, want String", second.Var)
	}
}

// TestStructVariantGenericFieldTypesAreInstantiated checks the named payload
// against the *instantiated* variant (`Pair[i32]::P`), not against the generic
// declaration: the field types are the substituted ones.
func TestStructVariantGenericFieldTypesAreInstantiated(t *testing.T) {
	prog, bag := analyze(t, `
enum Pair[T] {
    P { a: T, b: T },
    Q,
}

fn main() {
    let p = Pair[i32]::P { a: 1, b: 2 }
    println(0)
}
`)
	requireNoErrors(t, bag)
	lit := mainLetEnumLit(t, prog)
	if lit.Ty == nil || lit.Ty.Kind != TypeEnum {
		t.Fatalf("literal has type %v, want the enum Pair[i32]", lit.Ty)
	}
	for i, a := range lit.Args {
		if at := a.Type(); at == nil || at.Kind != TypeI32 {
			t.Errorf("payload slot %d is %v, want i32", i, at)
		}
	}
}

// TestStructVariantUnknownFieldIsRejected is the diagnostic PRD section 12
// names `E-ENUM-FIELD`: a field the variant does not declare is reported
// against the field's own span, and the *other* fields still type-check.
func TestStructVariantUnknownFieldIsRejected(t *testing.T) {
	_, bag := analyze(t, `
enum Shape {
    Rect { w: i32, h: i32 },
    Empty,
}

fn main() {
    let s = Shape::Rect { w: 1, h: 2, d: 3 }
    println(0)
}
`)
	requireErrorContaining(t, bag, "has no field `d`")
}

// TestStructVariantDuplicateFieldIsRejected: `w` twice would otherwise
// silently drop one initialiser, because the second one overwrites the first
// slot while the first is never read.
func TestStructVariantDuplicateFieldIsRejected(t *testing.T) {
	_, bag := analyze(t, `
enum Shape {
    Rect { w: i32, h: i32 },
    Empty,
}

fn main() {
    let s = Shape::Rect { w: 1, w: 2, h: 3 }
    println(0)
}
`)
	requireErrorContaining(t, bag, "field `w` is initialized more than once")
}

// TestStructVariantMissingFieldIsRejected: the payload slot of an omitted field
// would be left uninitialised in the enum value, so a literal has to name every
// field (a pattern may instead say `..`).
func TestStructVariantMissingFieldIsRejected(t *testing.T) {
	_, bag := analyze(t, `
enum Shape {
    Rect { w: i32, h: i32 },
    Empty,
}

fn main() {
    let s = Shape::Rect { w: 1 }
    println(0)
}
`)
	requireErrorContaining(t, bag, "missing field `h`")
}

// TestStructVariantPatternRestIsAllowed: `..` stands for the fields a pattern
// does not name, exactly as it does for a struct or tuple pattern.
func TestStructVariantPatternRestIsAllowed(t *testing.T) {
	_, bag := analyze(t, `
enum Shape {
    Rect { w: i32, h: i32 },
    Empty,
}

fn width(s: Shape) -> i32 {
    let x = match s {
        Shape::Rect { w, .. } => w,
        Shape::Rect { .. } => 0 - 1,
        Shape::Empty => 0,
    }
    return x
}

fn main() {
    println(width(Shape::Rect { w: 2, h: 3 }))
}
`)
	requireNoErrors(t, bag)
}

// TestStructVariantPatternMissingFieldIsRejectedWithoutRest: naming some but
// not all fields and omitting `..` is a mistake, not an implicit rest.
func TestStructVariantPatternMissingFieldIsRejectedWithoutRest(t *testing.T) {
	_, bag := analyze(t, `
enum Shape {
    Rect { w: i32, h: i32 },
    Empty,
}

fn width(s: Shape) -> i32 {
    let x = match s {
        Shape::Rect { w } => w,
        Shape::Empty => 0,
    }
    return x
}

fn main() {
    println(width(Shape::Rect { w: 2, h: 3 }))
}
`)
	requireErrorContaining(t, bag, "missing field `h`")
}

// TestStructVariantPatternAgainstWrongScrutinee is the named spelling of a
// mistake the positional form already reported: the pattern names an enum
// variant but the scrutinee is something else.
func TestStructVariantPatternAgainstWrongScrutinee(t *testing.T) {
	_, bag := analyze(t, `
enum Shape {
    Rect { w: i32, h: i32 },
    Empty,
}

fn width(n: i32) -> i32 {
    let x = match n {
        Shape::Rect { w, h } => w * h,
        _ => 0,
    }
    return x
}

fn main() {
    println(width(1))
}
`)
	requireErrorContaining(t, bag, "is an enum variant, but the scrutinee has type")
}

// TestStructLitAndPatternStillResolveAsStructs guards the resolution order: the
// new struct-variant path must not capture `P { .. }` for a real struct `P`,
// with or without `..` in the pattern.
func TestStructLitAndPatternStillResolveAsStructs(t *testing.T) {
	prog, bag := analyze(t, `
struct P {
    a: i32,
    b: i32,
}

fn sum(p: P) -> i32 {
    let x = match p {
        P { a, b } => a + b,
    }
    return x
}

fn main() {
    let p = P { b: 2, a: 1 }
    println(sum(p))
}
`)
	requireNoErrors(t, bag)
	// The initializer must still be a struct literal: if the struct-variant
	// path had claimed the path, this would be an EnumLit (or an error).
	fn := findFunc(t, prog, "main")
	let := fn.Body.Stmts[0].(*LetStmt)
	if _, ok := let.Init.(*StructLit); !ok {
		t.Fatalf("`P { b: 2, a: 1 }` lowered to %T, want *StructLit", let.Init)
	}
}

// mainLetEnumLit returns the EnumLit a `let` in `main` is initialized with.
func mainLetEnumLit(t *testing.T, prog *Program) *EnumLit {
	t.Helper()
	return letEnumLit(t, findFunc(t, prog, "main"))
}

// letEnumLit returns the EnumLit the first `let` of the function's body is
// initialized with.
func letEnumLit(t *testing.T, fn *Function) *EnumLit {
	t.Helper()
	if fn == nil || fn.Body == nil || len(fn.Body.Stmts) == 0 {
		t.Fatalf("function %v has no body to inspect", fn)
	}
	let, ok := fn.Body.Stmts[0].(*LetStmt)
	if !ok {
		t.Fatalf("first statement of %s is %T, want *LetStmt", fn.Name, fn.Body.Stmts[0])
	}
	lit, ok := let.Init.(*EnumLit)
	if !ok {
		t.Fatalf("`let %s` is initialized with %T, want *EnumLit", let.Name, let.Init)
	}
	return lit
}

// mainLetEnumPat returns the EnumPat of the first match arm of the first `let`
// in the named function.
func mainLetEnumPat(t *testing.T, prog *Program, fnName string) *EnumPat {
	t.Helper()
	fn := findFunc(t, prog, fnName)
	if fn == nil || fn.Body == nil || len(fn.Body.Stmts) == 0 {
		t.Fatalf("function %s has no body to inspect", fnName)
	}
	let, ok := fn.Body.Stmts[0].(*LetStmt)
	if !ok {
		t.Fatalf("first statement of %s is %T, want *LetStmt", fnName, fn.Body.Stmts[0])
	}
	m, ok := let.Init.(*MatchExpr)
	if !ok {
		t.Fatalf("`let %s` is initialized with %T, want *MatchExpr", let.Name, let.Init)
	}
	if len(m.Arms) == 0 {
		t.Fatalf("the match in %s has no arms", fnName)
	}
	pat, ok := m.Arms[0].Pattern.(*EnumPat)
	if !ok {
		t.Fatalf("first arm's pattern is %T, want *EnumPat", m.Arms[0].Pattern)
	}
	return pat
}
