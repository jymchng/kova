package sema

import (
	"strconv"

	"github.com/kova/kova-compiler/pkg/ast"
	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// checkSlice checks and lowers the slice forms of the bracket suffix:
// `recv[lo..hi]`, `recv[lo..=hi]`, `recv[..hi]`, `recv[lo..]`, `recv[..]` and the
// stepped spelling `recv[lo..hi..step]`.
//
// A slice is a *view*: it produces the borrowed subsequence without copying, so
// the result type is the borrowed form of the receiver's sequence - `&[T]` for
// an array, a slice or a `Vec`, `&str` for a `&str` or an owned `String`. That
// is also why no `&` is written in front: the borrow is what the expression
// *is*. (`&xs[1..3]` therefore means a reference to a slice, exactly as `&xs[0]`
// means a reference to an element - see PRD p2-04 section 2.)
//
// Bounds are checked here as far as they are known at compile time - a negative
// bound, a bound past the end of an array or a string literal, a start after its
// end - and by the emitted runtime check otherwise, so a slice can never read
// outside its sequence. Because the result is contiguous, a step other than 1
// has no representation (a `{ i8*, i64 }` view has no stride) and is rejected
// rather than silently ignored; steps are supported where they can be honoured,
// as the domain of a `for` loop (see checkForRange).
func (c *checker) checkSlice(v *ast.SliceExpr) Expr {
	recv := c.checkExpr(v.Recv)
	if recv.Type() == nil {
		return &UnitLit{SpanV: v.S}
	}
	// A slice through a reference reads the sequence the reference points at -
	// the same one-level-per-reference DerefExpr that `r[i]` inserts (see
	// checkIndex), so `r[1..3]` on a `&[i32; 4]` slices the array itself.
	recv = c.derefReceiver(recv)
	rt := recv.Type()

	var elemTy *Type
	knownLen := 0 // 0 = the length is not known at compile time
	isStr := false
	switch rt.Kind {
	case TypeArray:
		elemTy = rt.Elem
		if rt.Len > 0 {
			knownLen = rt.Len
		}
	case TypeSlice, TypeVec:
		elemTy = rt.Elem
	case TypeStrRef, TypeString:
		isStr = true
	default:
		c.bag.Error(diagnostics.ECall077, v.S,
			"cannot slice type %s: only an array, a slice, a `Vec` and a string have a subsequence", rt)
		return &UnitLit{SpanV: v.S}
	}

	// A string literal's length is the byte length of its text, which also gives
	// the compile-time UTF-8 boundary check below.
	litBytes := ""
	if isStr {
		if sl, ok := v.Recv.(*ast.StringLit); ok {
			litBytes = sl.Value
			knownLen = len(litBytes)
		}
	}

	lo := c.checkSliceBound(v.Lo)
	hi := c.checkSliceBound(v.Hi)
	c.checkSliceStep(v.Step)

	// Every bound written as a literal is judged against the length when the
	// length is known, so an impossible slice is a diagnostic rather than a
	// runtime panic - and a negative bound is rejected outright, because Kova
	// has no negative-index semantics (PRD p2-04 section 5): an index counts
	// from the beginning of the sequence.
	loVal, loConst := sliceConstIndex(v.Lo)
	hiVal, hiConst := sliceConstIndex(v.Hi)
	// endVal is the end as a count of elements from the start: `xs[lo..hi]`
	// reaches hi, `xs[lo..=hi]` reaches hi+1, and an open end is the length.
	endVal, endConst := hiVal, hiConst
	if v.Inclusive && endConst {
		endVal++
	}
	if v.Hi == nil {
		endVal, endConst = int64(knownLen), knownLen > 0
	}
	if loConst && loVal < 0 {
		c.bag.Error(diagnostics.ESliceBound, v.S,
			"slice start %d is negative: a slice index counts from the beginning of the sequence", loVal)
	}
	if hiConst && hiVal < 0 {
		c.bag.Error(diagnostics.ESliceBound, v.S,
			"slice end %d is negative: a slice index counts from the beginning of the sequence", hiVal)
	}
	if loConst && endConst && loVal > endVal {
		c.bag.Error(diagnostics.ESliceOrder, v.S,
			"slice start %d is greater than its end %d: a slice's bounds must ascend, and an empty slice is written with equal bounds", loVal, endVal)
	}
	if knownLen > 0 {
		if loConst && loVal > int64(knownLen) {
			c.bag.Error(diagnostics.ESliceBound, v.S,
				"slice start %d is past the end of a sequence of length %d", loVal, knownLen)
		}
		if endConst && endVal > int64(knownLen) {
			c.bag.Error(diagnostics.ESliceBound, v.S,
				"slice end %d is past the end of a sequence of length %d", endVal, knownLen)
		}
	}
	// A string slice may only cut on a code-point boundary. A literal receiver
	// is checked here; a runtime string is checked by the emitted code, which
	// tests the byte at each cut for the `10xxxxxx` shape of a continuation
	// byte.
	if isStr && litBytes != "" {
		for _, cut := range [2]struct {
			val int64
			ok  bool
			end string
		}{{loVal, loConst, "start"}, {endVal, endConst, "end"}} {
			if !cut.ok || cut.val < 0 || cut.val >= int64(len(litBytes)) {
				continue
			}
			if b := litBytes[cut.val]; b&0xC0 == 0x80 {
				c.bag.Error(diagnostics.ESliceUTF8, v.S,
					"string slice cuts through a UTF-8 code point: byte %d (the slice %s) is a continuation byte", cut.val, cut.end)
			}
		}
	}

	ty := c.prog.Types.Str
	if !isStr {
		ty = c.prog.Types.makeSlice(elemTy)
	}
	var step Expr
	if v.Step != nil {
		step = c.checkExpr(v.Step)
	}
	return &SliceExpr{
		SpanV:     v.S,
		Recv:      recv,
		Lo:        lo,
		Hi:        hi,
		Inclusive: v.Inclusive,
		Step:      step,
		Ty:        ty,
	}
}

// checkSliceBound checks one bound of a slice expression. A bound is either open
// (nil, meaning the sequence's own start or end) or an integer; anything else
// cannot be a position in a sequence and is diagnosed instead of being lowered.
// The bound is returned as the checked expression, or nil when it is open.
func (c *checker) checkSliceBound(e ast.Expr) Expr {
	if e == nil {
		return nil
	}
	x := c.checkExpr(e)
	if t := x.Type(); t == nil || !t.IsInteger() {
		c.bag.Error(diagnostics.ESliceBound, e.Span(),
			"slice bound must be an integer, but got %s", t)
	}
	return x
}

// checkSliceStep checks the `..step` component of a slice expression.
//
// The result of a slice is the contiguous view `{ i8*, i64 }` - a data pointer
// and a length - so it can only describe a run of adjacent elements: a step of 2
// has no representation and would produce a slice of the wrong elements. Only
// the literal step 1 is accepted, which is the step the plain spelling already
// means; every other step is rejected rather than ignored. Steps are supported
// where they can be honoured, as the domain of a `for` loop (see checkForRange),
// which walks the values itself.
func (c *checker) checkSliceStep(e ast.Expr) {
	if e == nil {
		return
	}
	x := c.checkExpr(e)
	if t := x.Type(); t == nil || !t.IsInteger() {
		c.bag.Error(diagnostics.ESliceStep, e.Span(),
			"invalid slice step %s: a step is an integer", sliceExprText(e))
		return
	}
	if n, ok := sliceConstIndex(e); !ok || n != 1 {
		c.bag.Error(diagnostics.ESliceStep, e.Span(),
			"invalid slice step %s: a slice is contiguous, so its step must be 1", sliceExprText(e))
	}
}

// sliceConstIndex returns the value of a bound or step written as an integer
// literal, and whether it was one. A negative literal is a unary minus applied
// to the literal (`-1`), which is the only way Kova spells one.
//
// The literal is read from the syntax rather than from the checked expression so
// the answer does not depend on inference having run on it yet.
func sliceConstIndex(e ast.Expr) (int64, bool) {
	switch x := e.(type) {
	case *ast.IntLit:
		if x.Big {
			return 0, false
		}
		return x.Value, true
	case *ast.UnaryExpr:
		if x.Op == "-" {
			if il, ok := x.X.(*ast.IntLit); ok && !il.Big {
				return -il.Value, true
			}
		}
	}
	return 0, false
}

// sliceExprText renders a bound or step for a diagnostic: the literal's own
// spelling when it is one, and a short description of the shape otherwise, so
// the message never prints an internal Go type name.
func sliceExprText(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.IntLit:
		if x.Raw != "" {
			return x.Raw
		}
		return strconv.FormatInt(x.Value, 10)
	case *ast.UnaryExpr:
		if x.Op == "-" && x.X != nil {
			return "-" + sliceExprText(x.X)
		}
		return "a computed value"
	case *ast.Ident:
		return "`" + x.Path[len(x.Path)-1] + "`"
	case *ast.FloatLit:
		if x.Raw != "" {
			return x.Raw
		}
		return "a floating-point literal"
	case *ast.CallExpr, *ast.MethodCallExpr:
		return "a call result"
	case *ast.BinaryExpr:
		return "a computed value"
	case *ast.StringLit:
		return "a string literal"
	case *ast.BoolLit:
		return "a boolean literal"
	}
	return "that expression"
}
