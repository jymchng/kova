package sema

import "testing"

// Tests for the runtime range `for` loop: `for i in lo..hi` / `lo..=hi`.
//
// Before this, a runtime range loop reached checkExpr's default case and was
// rejected with the internal-looking `unsupported expression *ast.RangeExpr`,
// even though `comptime for i in 0..N` (unrolled) and `for x in iter` (over an
// array/slice/string/Vec) both worked. checkForRange lowers the range to a
// numeric induction-variable loop: the bounds are ordinary runtime expressions,
// the loop variable takes their common numeric type, and the inclusive spelling
// `..=` includes the upper bound.

// forRangeStmt finds the first *ForStmt in a function body.
func forRangeStmt(t *testing.T, f *Function) *ForStmt {
	t.Helper()
	if f.Body == nil {
		t.Fatalf("function %s has no body", f.Name)
	}
	for _, s := range f.Body.Stmts {
		if fs, ok := s.(*ForStmt); ok {
			return fs
		}
	}
	t.Fatalf("no for statement found in %s", f.Name)
	return nil
}

func TestForRangeLoopIsAccepted(t *testing.T) {
	src := `fn main() {
    let total = 0
    for i in 0..3 {
        total = total + i
    }
    println(total)
}
`
	prog, bag := analyze(t, src)
	requireNoErrors(t, bag)
	fs := forRangeStmt(t, findFunction(t, prog, "main"))
	if fs.Range == nil {
		t.Fatalf("expected the for statement to carry a Range, got Iter=%T", fs.Iter)
	}
	if fs.Iter != nil {
		t.Fatalf("a range loop must not also carry an Iter, got %T", fs.Iter)
	}
	if fs.Range.Inclusive {
		t.Fatalf("`0..3` must be exclusive")
	}
	if fs.Var == nil || fs.Var.Type == nil || fs.Var.Type.Kind != TypeI32 {
		t.Fatalf("loop variable must be i32, got %v", fs.Var)
	}
}

func TestForRangeInclusiveIsAccepted(t *testing.T) {
	src := `fn main() {
    let total = 0
    for i in 0..=4 {
        total = total + i
    }
    println(total)
}
`
	prog, bag := analyze(t, src)
	requireNoErrors(t, bag)
	fs := forRangeStmt(t, findFunction(t, prog, "main"))
	if fs.Range == nil || !fs.Range.Inclusive {
		t.Fatalf("`0..=4` must be inclusive, got %+v", fs.Range)
	}
}

// The loop variable takes the common numeric type of the two bounds, so a bound
// of a wider type widens the loop variable.
func TestForRangeLoopVarTakesCommonNumericType(t *testing.T) {
	src := `fn main() {
    let n: i64 = 3
    let total: i64 = 0
    for i in 0..n {
        total = total + i
    }
    println(total)
}
`
	prog, bag := analyze(t, src)
	requireNoErrors(t, bag)
	fs := forRangeStmt(t, findFunction(t, prog, "main"))
	if fs.Var == nil || fs.Var.Type == nil || fs.Var.Type.Kind != TypeI64 {
		t.Fatalf("loop variable must widen to i64, got %v", fs.Var)
	}
}

func TestForRangeNonIntegerBoundIsReported(t *testing.T) {
	src := `fn main() {
    for i in 0.."x" {
        println(i)
    }
}
`
	_, bag := analyze(t, src)
	requireErrorContaining(t, bag, "for loop range bounds must be integers, but they have types i32 and &str")
}

func TestForRangeNonIdentPatternIsReported(t *testing.T) {
	src := `fn main() {
    for (a, b) in 0..3 {
        println(1)
    }
}
`
	_, bag := analyze(t, src)
	requireErrorContaining(t, bag, "a for loop over a range binds a single loop variable")
}

// A range is not a first-class value: using it outside a `for` names the
// supported spelling instead of the internal `unsupported expression` message.
func TestRangeUsedAsValueIsReported(t *testing.T) {
	src := `fn main() {
    let r = 0..3
    println(1)
}
`
	_, bag := analyze(t, src)
	requireErrorContaining(t, bag, "a range expression (`..`) is only supported as the iterable of a `for` loop")
}
