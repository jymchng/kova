package sema

import (
        "fmt"
        "math"
        "strconv"
        "strings"

        "github.com/kova/kova-compiler/pkg/ast"
        "github.com/kova/kova-compiler/pkg/diagnostics"
)

// checkStatic lives in checker_static.go: a `static` is storage with one
// address for the whole run, its initializer must be a constant expression, and
// a use of the name lowers to a load of the module-level global.

// Static doesn't have Decl field; this method is a placeholder
// to ensure the field exists. We need to track the AST decl too.
// (Added to type definition above.)

// checkConst lives in checker_const.go: a `const` item is lowered once, before
// any function body, and every use of its name folds to the literal it stands
// for.

// ---- helpers ----

// intSuffix returns the type suffix of an integer literal (`u8` for `42u8`),
// or "" when the literal has none.
//
// The scan is forward and base-aware, so it matches the parser's
// splitIntDigits: the suffix starts at the first character that is neither a
// digit *of the literal's base* nor a digit separator. Two bug classes are
// fixed by scanning this way:
//
//   - the old backward scan returned "" as soon as it met a digit, so every
//     suffix ending in a digit (`u8`, `i32`, `u64`, ...) was unrecognised and
//     the literal silently kept the i32 default: `let x: u64 = 42u64` was
//     rejected with "cannot assign i32 to u64" and `let x = 42u64` was typed
//     i32. Only letter-ending suffixes (`usize`, `isize`) were detected.
//   - for a base-prefixed literal the letters a-f are *digits*, so the old
//     backward scan read the trailing `F`s of `0x7FFFFFFFFFFFFFFF` as a type
//     suffix; that fell through suffixType's default and left the literal
//     typed i32, truncating it to -1 at run time.
func intSuffix(raw string) string {
	base, digits, _ := intBasePrefix(raw)
	for i := 0; i < len(digits); i++ {
		if !isBaseDigit(digits[i], base) && digits[i] != '_' {
			return digits[i:]
		}
	}
	return ""
}

func floatSuffix(raw string) string {
        // similar logic
        for i := len(raw) - 1; i >= 0; i-- {
                c := raw[i]
                if (c >= '0' && c <= '9') || c == '_' || c == '.' || c == 'e' || c == 'E' || c == '+' || c == '-' {
                        continue
                }
                // it's a letter
                j := i
                for j > 0 && ((raw[j-1] >= 'a' && raw[j-1] <= 'z') || (raw[j-1] >= 'A' && raw[j-1] <= 'Z')) {
                        j--
                }
                return raw[j:]
        }
        return ""
}

// suffixType maps a literal's type suffix (`u8`, `f64`, ...) to the matching
// integer/float type. An empty suffix returns def (the literal's default
// type); an *unknown* non-empty suffix returns nil, so the caller can report
// it instead of silently pretending the literal was unsuffixed. `42zz` used to
// be accepted as an i32 with no diagnostic at all.
func (c *checker) suffixType(suf string, def *Type) *Type {
        tt := c.prog.Types
        switch suf {
        case "":
                return def
        case "i8":
                return tt.I8
        case "i16":
                return tt.I16
        case "i32":
                return tt.I32
        case "i64":
                return tt.I64
        case "isize":
                return tt.ISize
        case "u8":
                return tt.U8
        case "u16":
                return tt.U16
        case "u32":
                return tt.U32
        case "u64":
                return tt.U64
        case "usize":
                return tt.USize
        case "f32":
                return tt.F32
        case "f64":
                return tt.F64
        }
        return nil
}

// builtinIntTypeName returns the primitive integer type a type-path segment
// names (`i32`, `u64`, `usize`, ...), or nil when the segment does not name
// one. It reuses suffixType so the set of spellings lives in exactly one place.
func (c *checker) builtinIntTypeName(name string) *Type {
        ty := c.suffixType(name, nil)
        if ty == nil || !ty.IsInteger() {
                return nil
        }
        return ty
}

// builtinIntAssocConst resolves an associated constant on a primitive integer
// type: the MAX and MIN members of `i8`..`u64`, `isize` and `usize`. It returns
// the constant's type and exact magnitude, or ok=false when typeName is not a
// primitive integer type or member is neither MAX nor MIN.
//
// These names only stand for boundary values the language can already spell as
// literals (`18446744073709551615u64`, `-9223372036854775808`), so resolving
// them costs nothing at run time: the result is an ordinary integer literal of
// the named type, emitted as a constant. MIN of an unsigned type is 0, the only
// value its domain has for that bound.
func (c *checker) builtinIntAssocConst(typeName, member string) (*Type, litMag, bool) {
        ty := c.builtinIntTypeName(typeName)
        if ty == nil {
                return nil, litMag{}, false
        }
        bits := ty.Size * 8
        var mag litMag
        switch member {
        case "MAX":
                if ty.IsSigned() {
                        if bits >= 64 {
                                mag.M = uint64(math.MaxInt64)
                        } else {
                                mag.M = (uint64(1) << (bits - 1)) - 1
                        }
                } else {
                        if bits >= 64 {
                                mag.M = ^uint64(0)
                        } else {
                                mag.M = (uint64(1) << bits) - 1
                        }
                }
        case "MIN":
                if ty.IsSigned() {
                        // -2^(bits-1): its magnitude is 2^(bits-1), which for the
                        // 64-bit case is i64::MIN (and isize::MIN).
                        mag.M = uint64(1) << (bits - 1)
                        mag.Neg = true
                } else {
                        mag.M = 0
                }
        default:
                return nil, litMag{}, false
        }
        return ty, mag, true
}

// intLitForMag builds an integer literal HIR node of type ty holding the exact
// magnitude mag. The representation mirrors the parser's: a positive magnitude
// lives in UVal (with Big set above i64::MAX, so codegen prints the exact
// unsigned value) and a negative one in Val. A negative magnitude of 2^63 is
// i64::MIN, which is Val's own most-negative value.
func intLitForMag(span diagnostics.Span, ty *Type, mag litMag) *IntLit {
        lit := &IntLit{SpanV: span, Ty: ty}
        if mag.Neg {
                if mag.M == uint64(1)<<63 {
                        lit.Val = math.MinInt64
                } else {
                        lit.Val = -int64(mag.M)
                }
                return lit
        }
        lit.UVal = mag.M
        lit.Val = int64(mag.M)
        lit.Big = mag.M > uint64(math.MaxInt64)
        return lit
}

// ---- TypeTable.makeArray: returns an interned array type ----

func (tt *TypeTable) makeArray(elem *Type, n int) *Type {
        return &Type{Kind: TypeArray, Elem: elem, Len: n,
                Size:  elem.Size * n,
                Align: elem.Align,
        }
}

// makeSlice constructs the borrowed slice view `&[T]` - the fat pointer
// { i8* data, i64 len }, 16 bytes and 8-byte aligned. It is the type a slice
// expression of an array, a slice or a `Vec` has (see checker.checkSlice), and
// the type `&[T]` already denotes on its own: a reference to a slice *is* the
// slice (see resolveType's RefType case).
func (tt *TypeTable) makeSlice(elem *Type) *Type {
	return &Type{Kind: TypeSlice, Elem: elem, Size: 16, Align: 8}
}

// makeFuture constructs a Future<T> type. The runtime representation is
// { i8* (i8*, i32*)*, i8* } — a poll function pointer plus an opaque
// state pointer. The output type T is tracked in the Output field so
// await expressions can extract it.
func (tt *TypeTable) makeFuture(output *Type) *Type {
        return &Type{
                Kind:   TypeFuture,
                Output: output,
                Size:   16, // 2 pointers
                Align:  8,
        }
}

// makeVec constructs a Vec<T> type. The runtime representation is
// { i8* data, i64 len, i64 cap } — 24 bytes, 8-byte aligned.
func (tt *TypeTable) makeVec(elem *Type) *Type {
        return &Type{
                Kind:  TypeVec,
                Elem:  elem,
                Size:  24,
                Align: 8,
        }
}

// makeHashMap constructs a HashMap<K,V> type. The runtime representation is
// { i8* buckets, i64 len, i64 cap } — 24 bytes, 8-byte aligned.
// K is stored in Elem, V is stored in Output (reusing existing fields).
func (tt *TypeTable) makeHashMap(key, val *Type) *Type {
        return &Type{
                Kind:   TypeHashMap,
                Elem:   key,
                Output: val,
                Size:   24,
                Align:  8,
        }
}

// makeSet constructs a Set<T> type. Same layout as HashMap<T, unit>.
func (tt *TypeTable) makeSet(elem *Type) *Type {
        return &Type{
                Kind:  TypeSet,
                Elem:  elem,
                Size:  24,
                Align: 8,
        }
}

// makeOption constructs an Option<T> type.
// Runtime layout: { i1 is_some, [padding], T value }
func (tt *TypeTable) makeOption(elem *Type) *Type {
        if elem == nil {
                elem = tt.Unit
        }
        // Size = 1 (is_some) + padding + elem.Size
        // Align = max(1, elem.Align)
        sz := 1
        if elem.Align > 1 {
                sz = roundUp(sz, elem.Align)
        }
        sz += elem.Size
        al := elem.Align
        if al < 1 {
                al = 1
        }
        return &Type{
                Kind:  TypeOption,
                Elem:  elem,
                Size:  sz,
                Align: al,
        }
}

// makeResult constructs a Result<T,E> type.
// Runtime layout: { i1 is_ok, [padding], T value, E error }
func (tt *TypeTable) makeResult(ok, err *Type) *Type {
        if ok == nil {
                ok = tt.Unit
        }
        if err == nil {
                err = tt.Unit
        }
        // Size = 1 (is_ok) + padding + ok.Size + padding + err.Size
        // Align = max(1, ok.Align, err.Align)
        sz := 1
        al := 1
        if ok.Align > al {
                al = ok.Align
        }
        if err.Align > al {
                al = err.Align
        }
        sz = roundUp(sz, al)
        sz += ok.Size
        sz = roundUp(sz, err.Align)
        sz += err.Size
        sz = roundUp(sz, al)
        return &Type{
                Kind:   TypeResult,
                Elem:   ok,
                Output: err,
                Size:   sz,
                Align:  al,
        }
}

// ---- Parser's parseIntRaw is in package parser; provide a local version ----
func parseIntRaw(s string) (int64, string, error) {
        if strings.HasPrefix(s, "0x") || strings.HasPrefix(s, "0X") {
                var v int64
                _, err := fmt.Sscanf(s[2:], "%x", &v)
                return v, "", err
        }
        if strings.HasPrefix(s, "0b") || strings.HasPrefix(s, "0B") {
                var v int64
                _, err := fmt.Sscanf(s[2:], "%b", &v)
                return v, "", err
        }
        if strings.HasPrefix(s, "0o") || strings.HasPrefix(s, "0O") {
                var v int64
                _, err := fmt.Sscanf(s[2:], "%o", &v)
                return v, "", err
        }
        // Decimal - find any suffix start
        decPart := s
        for i, c := range s {
                if !((c >= '0' && c <= '9') || c == '_') {
                        decPart = s[:i]
                        break
                }
        }
        clean := strings.ReplaceAll(decPart, "_", "")
        var v int64
        _, err := fmt.Sscanf(clean, "%d", &v)
        return v, "", err
}

// renderMacroArgs renders the args of a macro invocation as Kova source
// text. Used to pass args to user-defined @func_macro implementations.
// For v1 we render each arg as source text and join with ", ".
func renderMacroArgs(args []ast.Expr) string {
        var parts []string
        for _, a := range args {
                parts = append(parts, renderArgExpr(a))
        }
        return strings.Join(parts, ", ")
}

func renderArgExpr(e ast.Expr) string {
        if e == nil {
                return ""
        }
        switch v := e.(type) {
        case *ast.IntLit:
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
                return renderArgExpr(v.L) + " " + v.Op + " " + renderArgExpr(v.R)
        case *ast.UnaryExpr:
                return v.Op + renderArgExpr(v.X)
        case *ast.CallExpr:
                var args []string
                for _, a := range v.Args {
                        args = append(args, renderArgExpr(a))
                }
                return renderArgExpr(v.Callee) + "(" + strings.Join(args, ", ") + ")"
        case *ast.FieldExpr:
                return renderArgExpr(v.Recv) + "." + v.Field
        }
        return ""
}

// resolveComptimeInt evaluates an AST expression as a compile-time
// integer. Returns (value, true) if successful, (0, false) if the
// expression cannot be resolved at compile time.
func (c *checker) resolveComptimeInt(e ast.Expr) int64 {
        v, ok := c.resolveComptimeIntOk(e)
        if !ok {
                return -1
        }
        return v
}

// resolveComptimeIntOk is the primary comptime integer evaluator.
// It returns (value, true) on success and (0, false) on failure.
func (c *checker) resolveComptimeIntOk(e ast.Expr) (int64, bool) {
        if e == nil {
                return 0, false
        }
        switch v := e.(type) {
        case *ast.IntLit:
                return v.Value, true
        case *ast.Ident:
                if len(v.Path) == 1 {
                        if val, ok := c.lookupComptimeValue(v.Path[0]); ok {
                                return val, true
                        }
                }
                // A `const` item: its value is a literal the checker has
                // already folded, so `[i32; N]` and `[7; N]` have a length to
                // give the array instead of falling back to a -1 (which used to
                // reach llc as `alloca [-1 x i32]`). A comptime value parameter
                // is consulted first, because it is the innermost binding.
                if len(v.Path) > 1 {
                        if val, ok := c.constIntValueQualified(v.Path, v.S); ok {
                                return val, true
                        }
                }
                if val, ok := c.constIntValue(v.Path[len(v.Path)-1], v.S); ok {
                        return val, true
                }
        case *ast.UnaryExpr:
                x, ok := c.resolveComptimeIntOk(v.X)
                if !ok {
                        return 0, false
                }
                if v.Op == "-" {
                        return -x, true
                }
                if v.Op == "+" {
                        return x, true
                }
        case *ast.BinaryExpr:
                l, ok1 := c.resolveComptimeIntOk(v.L)
                r, ok2 := c.resolveComptimeIntOk(v.R)
                if !ok1 || !ok2 {
                        return 0, false
                }
                switch v.Op {
                case "+":
                        return l + r, true
                case "-":
                        return l - r, true
                case "*":
                        return l * r, true
                case "/":
                        if r == 0 {
                                return 0, false
                        }
                        return l / r, true
                }
        }
        return 0, false
}

// checkWherePredicates evaluates compile-time predicates from where
// clauses. A predicate is a bool expression (e.g. `N > 0`) that must
// evaluate to true at compile time. If the predicate is false, a
// compile-time error is reported. If the predicate cannot be evaluated,
// a compile-time error is reported.
//
// Only predicate where-clauses (IsPredicate == true) are evaluated here.
// Trait-bound where-clauses are checked separately.
func (c *checker) checkWherePredicates(whereClauses []ast.WhereClause, fnName string) {
        for _, wc := range whereClauses {
                if !wc.IsPredicate || wc.Predicate == nil {
                        continue
                }
                // Evaluate the predicate using resolveComptimeInt for
                // comparison operands.
                result := c.evalComptimePredicate(wc.Predicate)
                if result < 0 {
                        c.bag.Error(diagnostics.EType041, wc.Span,
                                "where predicate in %s could not be evaluated at compile time", fnName)
                } else if result == 0 {
                        c.bag.Error(diagnostics.EType042, wc.Span,
                                "where predicate in %s evaluated to false", fnName)
                }
                // result == 1 means true — OK.
        }
}

// evalComptimePredicate evaluates a boolean expression at compile time.
// Returns 1 for true, 0 for false, -1 if it cannot be evaluated.
func (c *checker) evalComptimePredicate(e ast.Expr) int64 {
        if e == nil {
                return -1
        }
        if be, ok := e.(*ast.BinaryExpr); ok {
                l, ok1 := c.resolveComptimeIntOk(be.L)
                r, ok2 := c.resolveComptimeIntOk(be.R)
                if !ok1 || !ok2 {
                        return -1
                }
                switch be.Op {
                case ">":
                        if l > r {
                                return 1
                        }
                        return 0
                case "<":
                        if l < r {
                                return 1
                        }
                        return 0
                case ">=":
                        if l >= r {
                                return 1
                        }
                        return 0
                case "<=":
                        if l <= r {
                                return 1
                        }
                        return 0
                case "==":
                        if l == r {
                                return 1
                        }
                        return 0
                case "!=":
                        if l != r {
                                return 1
                        }
                        return 0
                }
        }
        return -1
}

// checkInferOnlyParams checks that no explicit turbofish args are
// supplied for infer-only parameters. An infer-only param can only be
// inferred from context, never explicitly provided.
func (c *checker) checkInferOnlyParams(genericParams []ast.GenericParam, turbofishArgs []ast.TurbofishArg, fnName string) {
        // Count the number of explicit type args supplied.
        explicitCount := 0
        for _, ta := range turbofishArgs {
                if ta.IsType {
                        explicitCount++
                }
        }
        // Count how many non-infer-only type params come before the
        // first infer-only param. If explicitCount exceeds this, the
        // caller is trying to supply an infer-only param explicitly.
        allowedCount := 0
        for _, gp := range genericParams {
                if gp.IsComptimeValue {
                        continue
                }
                if gp.InferOnly {
                        break
                }
                allowedCount++
        }
        if explicitCount > allowedCount {
                c.bag.Error(diagnostics.EType011, diagnostics.Span{},
                        "cannot explicitly supply argument for infer-only parameter in %s", fnName)
        }
}

// callableParams returns the parameter types of a callable type, for
// contextual (bidirectional) closure-parameter inference at a call site, or
// nil when t is not a callable type with a parameter list.
func callableParams(t *Type) []*Type {
        if t == nil {
                return nil
        }
        if (t.Kind == TypeFn || t.Kind == TypeClosure) && t.Params != nil {
                return t.Params
        }
        return nil
}

// typesCompatible reports whether two types are considered equivalent for
// the purposes of closure parameter matching in vec.map/filter/fold. It
// treats integer types of the same signedness-and-width as equal, treats
// String and &str as compatible, and otherwise requires pointer identity
// (i.e., same TypeKind and equal element types for composite types).
func (c *checker) typesCompatible(a, b *Type) bool {
        if a == nil || b == nil {
                return a == nil && b == nil
        }
        if a == b {
                return true
        }
        // String / &str interop.
        if (a.Kind == TypeString && b.Kind == TypeStrRef) || (a.Kind == TypeStrRef && b.Kind == TypeString) {
                return true
        }
        // Integer kind equality (ignore named back-ref).
        if a.IsInteger() && b.IsInteger() && a.Kind == b.Kind {
                return true
        }
        if a.Kind != b.Kind {
                return false
        }
        switch a.Kind {
        case TypeVec, TypeSlice, TypeArray, TypeOption, TypeResult:
                // An array's length is part of its type, so `[T; N]` and
                // `[T; M]` are compatible only when the lengths agree too.
                // Comparing just the element type made `Vec<[i32; 2]>`
                // assignable from a `Vec<[i32; 3]>`, which reached llc as
                // "'%ld.11' defined with type '[1 x [3 x i32]]' but expected
                // '[1 x [2 x i32]]'". A negative length is an unresolved const
                // generic and stays a wildcard, as in assignable.
                if a.Kind == TypeArray && a.Len >= 0 && b.Len >= 0 && a.Len != b.Len {
                        return false
                }
                return c.typesCompatible(a.Elem, b.Elem)
        case TypeRef, TypePtr:
                return c.typesCompatible(a.Elem, b.Elem)
        case TypeHashMap, TypeSet:
                return c.typesCompatible(a.Elem, b.Elem) && c.typesCompatible(a.Output, b.Output)
        case TypeTuple:
                // Tuples are structural: compare element types, so a tuple
                // nested in another type (Vec[(i32, i32)], Result[(i64, i64), E])
                // is compared element-wise instead of by the identity of a
                // freshly built *Type.
                if len(a.Fields) != len(b.Fields) {
                        return false
                }
                for i := range a.Fields {
                        if !c.typesCompatible(a.Fields[i].Type, b.Fields[i].Type) {
                                return false
                        }
                }
                return true
        }
        // For named types, compare by Path (mangled).
        if a.Named != nil && b.Named != nil {
                return a.Named.Path == b.Named.Path
        }
        return a == b
}

// intBasePrefix splits a base-prefixed integer literal into its base and the
// digits that follow the prefix. ok is false for a plain decimal literal.
func intBasePrefix(raw string) (base int, digits string, ok bool) {
        switch {
        case strings.HasPrefix(raw, "0x"), strings.HasPrefix(raw, "0X"):
                return 16, raw[2:], true
        case strings.HasPrefix(raw, "0o"), strings.HasPrefix(raw, "0O"):
                return 8, raw[2:], true
        case strings.HasPrefix(raw, "0b"), strings.HasPrefix(raw, "0B"):
                return 2, raw[2:], true
        }
        return 10, raw, false
}

// isBaseDigit reports whether c is a digit of the given integer base. Inside a
// hex literal a-f are digits, which is what keeps `0xFFu8`'s `u8` recognisable
// as a suffix.
func isBaseDigit(c byte, base int) bool {
        switch base {
        case 16:
                return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
        case 8:
                return c >= '0' && c <= '7'
        case 2:
                return c == '0' || c == '1'
        }
        return c >= '0' && c <= '9'
}

// ---- integer literal range helpers ----

// widerIntType returns the integer type that can represent a value of type a
// as well as a value of type b, when both are integer types of the same
// signedness and b is strictly wider than a. It returns nil for every pair
// that needs a real coercion decision (mixed signedness, narrowing, or a
// non-integer operand).
//
// It exists so that the element type of an array literal is inferred from all
// of its elements: `[1, 9000000000]` is a [i64; 2] because the second element
// needs 64 bits, not a [i32; 2] that truncated it to 410065408.
func widerIntType(a, b *Type) *Type {
	if a == nil || b == nil || !a.IsInteger() || !b.IsInteger() {
		return nil
	}
	if a == b || a.IsSigned() != b.IsSigned() || b.Size <= a.Size {
		return nil
	}
	return b
}

// widerArrayElemType returns the element type an array literal takes when it
// holds an element of type a and one of type b, for the pairs whose widening the
// language already performs implicitly.
//
// It is widerIntType for integer-like elements, plus the float widening
// (f32 -> f64) arithmetic already performs through CommonNumericType: the
// element type of `[1.5f32, 2.5]` is f64, so the pair is one array whose
// narrower element is converted at the store (Emitter.coerce emits `fpext`)
// instead of being rejected with "type mismatch in array literal: element 2 has
// type f64, but the array's element type is f32". An integer beside a float
// still has no common numeric type (`[1, 2.5]` remains an error, exactly like
// `n * 1.0` in arithmetic), and a narrowing pair is left to the per-element
// check in checkArrayLit.
func widerArrayElemType(a, b *Type) *Type {
	if w := widerIntType(a, b); w != nil {
		return w
	}
	if a != nil && b != nil && a.IsFloat() && b.IsFloat() {
		// CommonNumericType is symmetric for floats: f64 for a f32/f64 pair,
		// nil when neither float converts into the other.
		return CommonNumericType(a, b)
	}
	return nil
}

// arrayElemLengthsDisagree reports whether a and b are the same array type
// except for its length: both are `[T; N]`/`[T; M]` with element types that
// agree and lengths that differ. It is what makes a jagged nested array literal
// a diagnostic that names the rule instead of a plain type mismatch.
//
// A length that is negative is an unresolved const generic (`[T; -1]`), which
// inference has not bound yet, so it is a wildcard here exactly as it is in
// assignable and in compositeArgCompatible.
func (c *checker) arrayElemLengthsDisagree(a, b *Type) bool {
	if a == nil || b == nil || a.Kind != TypeArray || b.Kind != TypeArray {
		return false
	}
	if a.Len < 0 || b.Len < 0 {
		return false
	}
	if a.Len == b.Len {
		return false
	}
	return c.typesCompatible(a.Elem, b.Elem)
}

// intLitTakesAnnotation returns the integer type an unsuffixed literal takes
// because the position it is written in already declares one, or nil when the
// position fixes no integer type the value can be represented by.
//
// A literal is typed i32 by default, so a value written where the type is
// already known (`let u: u8 = 42`, an element of `let a: [u8; 2] = [1, 2]`, a
// `u32` call argument) used to keep the i32 default and be compared against the
// annotation by the general assignability rule. That rule only widens within
// one signedness (i32 -> i64), so `let u: u8 = 42`, `let w: u32 = 1`,
// `let n: usize = 10` and even `let x: i8 = 5` were rejected with
// "cannot assign i32 to u8" although the value fits the target exactly.
//
// When the value does *not* fit the declared type the literal keeps its
// default, so the precise "integer literal N does not fit in T" diagnostic is
// still produced by checkIntLitFits rather than this silently narrowing it.
func intLitTakesAnnotation(v litMag, expected *Type, modular, large bool) *Type {
	if expected != nil && expected.IsInteger() {
		if v.fitsIn(expected) {
			return expected
		}
		// A leaf of a modular unsigned constant expression may be carried
		// at the annotation even when its magnitude exceeds the bit pattern:
		// the backend reduces it modulo the target's width. See
		// constIntLeavesFit and modularNegationSafe.
		if modular && !expected.IsSigned() && large {
			return expected
		}
	}
	return nil
}

// litMag is an integer literal's exact magnitude together with the sign it is
// written under.
//
// The magnitude is a uint64 rather than an int64 because the literals this
// exists for - `9223372036854775808u64`, `18446744073709551615u64` - are
// exactly the ones an int64 cannot carry: keeping them in a signed 64-bit value
// either rejected them outright (the parser's old int64 conversion) or wrapped
// them to a negative number. A literal that fits in int64 keeps behaving
// exactly as before, because the magnitude of a small value is unchanged by the
// wider representation.
type litMag struct {
	M   uint64
	Neg bool
}

// String renders the literal the way the source spells it (exact digits, with
// the sign), for the "integer literal ... does not fit in ..." diagnostics.
func (v litMag) String() string {
	if v.Neg {
		return "-" + strconv.FormatUint(v.M, 10)
	}
	return strconv.FormatUint(v.M, 10)
}

// fitsIn reports whether a literal of this magnitude and sign can be
// represented exactly by the integer type ty. A non-integer (or unknown) target
// places no constraint, so such a position never reports a range problem.
func (v litMag) fitsIn(ty *Type) bool {
	if ty == nil || !ty.IsInteger() {
		return true
	}
	bits := ty.Size * 8
	if v.Neg {
		// Only a signed type has room for a negative value, whose most
		// negative member is -2^(bits-1): its magnitude may reach 2^(bits-1)
		// (i64::MIN is the 64-bit case, and its magnitude does not fit i64).
		if !ty.IsSigned() {
			return false
		}
		if bits >= 64 {
			return v.M <= uint64(1)<<63
		}
		return v.M <= uint64(1)<<(bits-1)
	}
	if ty.IsSigned() {
		if bits >= 64 {
			return v.M <= uint64(math.MaxInt64)
		}
		return v.M <= (uint64(1)<<(bits-1))-1
	}
	if bits >= 64 {
		// u64 (and a 64-bit usize) spans the whole unsigned domain, which is
		// exactly the range the parser accepts.
		return true
	}
	return v.M < uint64(1)<<bits
}

// fitsModuloUnsigned reports whether this (negated) literal's magnitude is
// representable in the *bit pattern* of an unsigned integer type, so the
// emitter's `sub T 0, M` is a valid constant of that width and the operand is
// the negative value taken modulo 2^bits.
//
// It is the second condition under which a negated leaf may take an unsigned
// annotation whose value the annotation cannot represent (see
// modularNegationSafe in checker_constint.go): -2 is not a u8, but 254 is, and
// `-2 + 3` is then 1 - exactly the folded value.
func (v litMag) fitsModuloUnsigned(ty *Type) bool {
	if ty == nil || !ty.IsInteger() || ty.IsSigned() {
		return false
	}
	bits := ty.Size * 8
	if bits >= 64 {
		// A 64-bit pattern holds every magnitude the parser accepts.
		return true
	}
	return v.M <= (uint64(1)<<uint(bits))-1
}

// intLitMagOf returns the exact magnitude and sign of an integer literal
// expression, looking through a unary sign so that `-9000000000` is recognised
// as a literal too. The bool is false for any other expression.
func intLitMagOf(e Expr) (litMag, bool) {
	switch v := e.(type) {
	case *IntLit:
		// A literal that already carries a negative int64 value is one of the
		// associated constants `T::MIN` (the parser never produces one: a
		// source literal is a magnitude and the sign is a unary operator, so
		// an ordinary literal has UVal set for every non-zero value). Its
		// magnitude must keep the sign, or `let b: i32 = i32::MIN` would be
		// range-checked as the positive 2147483648 and rejected.
		if !v.Big && v.UVal == 0 && v.Val < 0 {
			// The magnitude is taken without negating the value: -i64::MIN
			// overflows int64.
			return litMag{M: uint64(-(v.Val + 1)) + 1, Neg: true}, true
		}
		return litMag{M: v.Mag()}, true
	case *UnaryExpr:
		if v.Op == "+" || v.Op == "-" {
			if inner, ok := intLitMagOf(v.X); ok {
				if v.Op == "-" {
					inner.Neg = !inner.Neg
				}
				return inner, true
			}
		}
	}
	return litMag{}, false
}

// intLitFitsIn reports whether an integer literal value can be represented
// exactly by the integer type ty. A non-integer (or unknown) target places no
// constraint, so such a position never reports a range problem.
func intLitFitsIn(val int64, ty *Type) bool {
	if ty == nil || !ty.IsInteger() {
		return true
	}
	if val < 0 {
		// -(i64::MIN) overflows int64, so the magnitude is taken without
		// negating the value: |MinInt64| is 2^63, which a 64-bit signed
		// magnitude test handles exactly.
		return litMag{M: uint64(-(val + 1)) + 1, Neg: true}.fitsIn(ty)
	}
	return litMag{M: uint64(val)}.fitsIn(ty)
}

// intLitOf returns the compile-time value of an integer literal expression,
// looking through a unary sign so that `-9000000000` is recognised as a
// literal too. The bool is false for any other expression, and for a magnitude
// an int64 cannot represent (`18446744073709551615`); use intLitMagOf when the
// value matters, since only it is exact over the whole literal domain.
func intLitOf(e Expr) (int64, bool) {
	v, ok := intLitMagOf(e)
	if !ok {
		return 0, false
	}
	if v.M > uint64(math.MaxInt64) {
		if !v.Neg || v.M > uint64(1)<<63 {
			return 0, false
		}
		return math.MinInt64, true
	}
	if v.Neg {
		return -int64(v.M), true
	}
	return int64(v.M), true
}
