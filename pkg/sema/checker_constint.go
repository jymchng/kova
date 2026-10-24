package sema

import (
	"math/big"

	"github.com/kova/kova-compiler/pkg/ast"
)

// Constant integer expressions in an annotated position.
//
// A position that declares an integer type already types a *bare* unsuffixed
// literal at that type (`let u: u8 = 42` is accepted; see
// intLitTakesAnnotation). A *composite* expression made only of such literals
// did not: `let u: u8 = 1 + 2` kept the i32 default of both operands and was
// rejected with "cannot assign i32 to u8", even though the value fits the
// annotation exactly. The same shape reached every annotated position that
// threads the declared type into an element - `let b: [u8; 2] = [1 + 1, 2]`, a
// `u8` call argument, a function whose declared return type is `u8`.
//
// The helpers below decide when the annotation may type the whole expression:
// only when every leaf is an unsuffixed integer literal that the annotation can
// represent *and* the folded value also fits, so that re-typing the operands
// cannot leave the expression typed by an un-retyped operand. Everything else
// (a suffixed literal, a variable, a float, a value that does not fit, a shift
// count the folder refuses to expand) keeps its ordinary typing and the
// ordinary diagnostics, which is what keeps the mixed-width promotion rules and
// the "integer literal ... does not fit in ..." messages untouched.

// annotatedConstIntValue returns the exact value of a constant integer
// expression whose position declares the integer type `expected`, or ok=false
// when the annotation must not type the expression (see the file comment).
func annotatedConstIntValue(e ast.Expr, expected *Type) (*big.Int, bool) {
	if expected == nil || !expected.IsInteger() {
		return nil, false
	}
	val, ok := constIntExprValue(e)
	if !ok {
		return nil, false
	}
	modular := modularNegationSafe(e, expected)
	large := modular && hasOutOfRangeModularNegLeaf(e, expected)
	if !constIntLeavesFit(e, expected, modular, large) {
		return nil, false
	}
	return val, true
}

// modularNegationSafe reports whether a negated literal leaf whose value the
// annotation cannot represent may still be typed at it, because the expression
// is computed modulo the type's width and that computation agrees with the
// folded value.
//
// `let f: u8 = -2 + 3` folds to 1, which the annotation can represent, but the
// leaf -2 cannot: constIntLeavesFit refused the whole expression, so it kept
// the i32 default and was rejected with "cannot assign i32 to u8" while the
// signed spelling `let f: i8 = -2 + 3` was accepted, and the single negated
// literal `let f: i8 = -1` worked. The annotation now types the leaf as well
// (checkUnary), and since -2 as a u8 is 254 the addition is the modular one -
// 254 + 3 is 1, exactly the folded value.
//
// That equivalence is what the two conditions below protect:
//
//   - The annotation must be *unsigned*. A signed annotation has no bit pattern
//     for -2 other than the value itself, and the existing rule (the leaf must
//     fit) already covers every signed case that is representable.
//   - Every operator of the expression must be congruent modulo 2^bits. +, -,
//     *, << and the bitwise operators are (constIntBinOp already refuses a
//     bitwise operator with a negative operand, and `&`/`|`/`^` of two
//     non-negative values cannot become negative), while /, % and >> are not:
//     `let f: u8 = -4 / -1` folds to 4 but computes 252 / 255 = 0, and
//     `let f: u8 = (-8 >> 1) + 10` folds to 6 but computes 124 + 10 = 134. An
//     expression using one of those therefore keeps its ordinary typing and its
//     ordinary diagnostics.
//
// The magnitude must additionally be representable in the target's bit pattern
// (litMag.fitsModuloUnsigned), so the operand the emitter is asked to negate is
// a valid constant of that width.
func modularNegationSafe(e ast.Expr, expected *Type) bool {
	if expected == nil || !expected.IsInteger() || expected.IsSigned() {
		return false
	}
	return !hasNonModularOperator(e)
}

// hasNonModularOperator reports whether e uses an operator whose result depends
// on the *signed* value of its operands, so re-typing a negative leaf at an
// unsigned annotation would compute something other than the folded value. See
// modularNegationSafe.
//
// It is also what decides whether a nested operand's folded value is an
// observable intermediate: with one of these operators anywhere in the
// expression the value the backend computes can differ from the folded value
// (`(200 + 100) / 3` is 14 in a u8, not 100), so the intermediate keeps its own
// range check (see checker_exprs.go's checkBinary and checker.go's
// constIntIntermediates).
func hasNonModularOperator(e ast.Expr) bool {
	switch v := e.(type) {
	case *ast.BinaryExpr:
		switch v.Op {
		case "/", "%", ">>":
			return true
		}
		return hasNonModularOperator(v.L) || hasNonModularOperator(v.R)
	case *ast.UnaryExpr:
		return hasNonModularOperator(v.X)
	}
	return false
}

// constIntExprValue folds an expression built only from unsuffixed integer
// literals, an optional unary sign on a literal, and the integer arithmetic and
// bitwise operators, and returns its exact value.
//
// The value is carried as a big.Int rather than an int64 so a folded
// intermediate cannot overflow: `1000000000 * 1000000000` has no int64 value,
// and the annotation is what decides whether the result is representable, not
// the width of the folder. A shift count above 64 is refused (ok=false) so a
// pathological `1 << 1000000000` cannot make the folder allocate a
// gigabit-wide value.
func constIntExprValue(e ast.Expr) (*big.Int, bool) {
	switch v := e.(type) {
	case *ast.IntLit:
		if intSuffix(v.Raw) != "" {
			return nil, false
		}
		return new(big.Int).SetUint64(v.Mag()), true
	case *ast.UnaryExpr:
		// Only the spelling checkUnary itself re-types at an annotation: a
		// minus applied directly to a literal. A minus on a sub-expression
		// would need checkUnary to thread the annotation further down, which
		// it does not, so folding it here would claim a typing the checker
		// cannot deliver.
		if v.Op != "-" {
			return nil, false
		}
		lit, ok := v.X.(*ast.IntLit)
		if !ok || intSuffix(lit.Raw) != "" {
			return nil, false
		}
		return new(big.Int).Neg(new(big.Int).SetUint64(lit.Mag())), true
	case *ast.BinaryExpr:
		l, ok := constIntExprValue(v.L)
		if !ok {
			return nil, false
		}
		r, ok := constIntExprValue(v.R)
		if !ok {
			return nil, false
		}
		return constIntBinOp(v.Op, l, r)
	}
	return nil, false
}

// constIntBinOp folds one integer operator. It returns ok=false for an
// operator that is not integer arithmetic/bitwise, for a division or remainder
// by zero (the ordinary checker path reports those), and for a bitwise operator
// whose operand is negative: big.Int's bitwise operations use an infinite
// two's-complement representation, which is not what a width-limited i32/u8
// bitwise operator computes, so those keep their ordinary typing.
func constIntBinOp(op string, l, r *big.Int) (*big.Int, bool) {
	z := new(big.Int)
	switch op {
	case "+":
		return z.Add(l, r), true
	case "-":
		return z.Sub(l, r), true
	case "*":
		return z.Mul(l, r), true
	case "/":
		if r.Sign() == 0 {
			return nil, false
		}
		return z.Quo(l, r), true
	case "%":
		if r.Sign() == 0 {
			return nil, false
		}
		return z.Rem(l, r), true
	case "&":
		if l.Sign() < 0 || r.Sign() < 0 {
			return nil, false
		}
		return z.And(l, r), true
	case "|":
		if l.Sign() < 0 || r.Sign() < 0 {
			return nil, false
		}
		return z.Or(l, r), true
	case "^":
		if l.Sign() < 0 || r.Sign() < 0 {
			return nil, false
		}
		return z.Xor(l, r), true
	case "<<":
		n, ok := shiftAmount(r)
		if !ok {
			return nil, false
		}
		return z.Lsh(l, n), true
	case ">>":
		n, ok := shiftAmount(r)
		if !ok {
			return nil, false
		}
		return z.Rsh(l, n), true
	}
	return nil, false
}

// bigIntFitsType reports whether an exact integer value can be represented by
// the integer type ty. It is litMag.fitsIn for a value that may not fit a
// uint64 magnitude, so a folded intermediate of any width is range-checked
// without narrowing it first.
func bigIntFitsType(val *big.Int, ty *Type) bool {
	if ty == nil || !ty.IsInteger() {
		return true
	}
	bits := uint(ty.Size * 8)
	if ty.IsSigned() {
		if val.Sign() >= 0 {
			// The largest signed value is 2^(bits-1)-1, whose bit length is
			// bits-1 (the sign bit is unset).
			return val.BitLen() <= int(bits-1)
		}
		// The smallest signed value is -2^(bits-1), whose magnitude has bit
		// length bits.
		lim := new(big.Int).Lsh(big.NewInt(1), bits-1)
		return new(big.Int).Neg(val).Cmp(lim) <= 0
	}
	if val.Sign() < 0 {
		return false
	}
	// The largest unsigned value is 2^bits-1, whose bit length is bits.
	return val.BitLen() <= int(bits)
}

// shiftAmount validates a folded shift count: it must be a small
// non-negative integer. Anything else is left unfolded.
func shiftAmount(r *big.Int) (uint, bool) {
	if r.Sign() < 0 || !r.IsInt64() || r.Int64() > 64 {
		return 0, false
	}
	return uint(r.Int64()), true
}

// constIntLeavesFit reports whether every literal leaf of a constant integer
// expression can be represented by `expected`. When it cannot, the annotation
// is not allowed to type the expression, so a leaf that does not fit still gets
// the precise "integer literal ... does not fit in ..." diagnostic from the
// ordinary path instead of being silently narrowed.
//
// `modular` is modularNegationSafe for the same expression: it allows a
// *negated* leaf the annotation cannot represent when the expression is
// computed modulo the target's width and that computation agrees with the
// folded value (`let f: u8 = -2 + 3`), so the leaf -2 is typed u8 as 254 rather
// than keeping its i32 default. The leaf's magnitude must still be a valid
// constant of the target's bit pattern (fitsModuloUnsigned), so the emitter is
// never asked to negate a value the width cannot carry.
func constIntLeavesFit(e ast.Expr, expected *Type, modular, large bool) bool {
	switch v := e.(type) {
	case *ast.IntLit:
		if modular && large && expected != nil && expected.IsInteger() && !expected.IsSigned() {
			// Only when the expression also contains a modular-negated leaf
			// whose magnitude exceeds the target's bit pattern: then every
			// leaf is reduced modulo the target's width by the backend.
			return true
		}
		return litMag{M: v.Mag()}.fitsIn(expected)
	case *ast.UnaryExpr:
		if v.Op != "-" {
			return false
		}
		lit, ok := v.X.(*ast.IntLit)
		if !ok {
			return false
		}
		m := litMag{M: lit.Mag(), Neg: true}
		if m.fitsIn(expected) {
			return true
		}
		return modular
	case *ast.BinaryExpr:
		return constIntLeavesFit(v.L, expected, modular, large) && constIntLeavesFit(v.R, expected, modular, large)
	}
	return false
}


// hasOutOfRangeModularNegLeaf reports whether e contains a negated literal leaf
// whose magnitude the unsigned annotation cannot represent, i.e. one that is
// typed only because it is reduced modulo the target's width. Such an
// expression needs every other leaf reduced the same way.
func hasOutOfRangeModularNegLeaf(e ast.Expr, expected *Type) bool {
	switch v := e.(type) {
	case *ast.UnaryExpr:
		if v.Op == "-" {
			if lit, ok := v.X.(*ast.IntLit); ok {
				m := litMag{M: lit.Mag(), Neg: true}
				if expected != nil && !expected.IsSigned() && !m.fitsIn(expected) {
					return true
				}
			}
		}
		return hasOutOfRangeModularNegLeaf(v.X, expected)
	case *ast.BinaryExpr:
		return hasOutOfRangeModularNegLeaf(v.L, expected) || hasOutOfRangeModularNegLeaf(v.R, expected)
	}
	return false
}
