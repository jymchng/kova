package sema

import (
	"strings"
	"testing"
)

// Tests for `IndexExpr` (array/slice/string indexing).
//
// The index of an index expression used to be type-checked only implicitly:
// checkIndex validated the receiver and reused whatever type the index
// expression had. The default integer type is i32, so the ordinary spelling
//
//	let v = [10, 20, 30]; let i = 1; v[i]
//
// type-checked and then failed in the backend, where the i32 index was placed
// in an i64 getelementptr operand. The checker now accepts an index of any
// integer width (codegen widens it) and rejects a non-integer index with a
// diagnostic instead of lowering it.

// TestArrayIndexAnyIntegerWidthTypeChecks pins the accepted half: an index of
// every integer width type-checks, and the result carries the element type.
func TestArrayIndexAnyIntegerWidthTypeChecks(t *testing.T) {
	src := `fn f(v: [i32; 3]) -> i32 {
    let i = 1
    let l: i64 = 1
    let u: u32 = 1
    let b: u8 = 1
    let n: usize = 1
    return v[i] + v[l] + v[u] + v[b] + v[n]
}
`
	prog, bag := analyze(t, src)
	requireNoErrors(t, bag)
	fn := findFunction(t, prog, "f")
	if fn == nil || fn.Body == nil {
		t.Fatalf("function f not found")
	}
	idx := findIndexExprInStmts(fn.Body.Stmts)
	if idx == nil {
		t.Fatalf("no index expression found in f")
	}
	if idx.Type() == nil || idx.Type().Kind != TypeI32 {
		t.Fatalf("v[i] type = %v, want i32 (the element type)", idx.Type())
	}
	if idx.Idx == nil || idx.Idx.Type() == nil || idx.Idx.Type().Kind != TypeI32 {
		t.Fatalf("index type = %v, want the unchanged i32", idx.Idx.Type())
	}
	if idx.Idx.Type().Size != 4 {
		t.Fatalf("index size = %d, want 4 (the i32 default)", idx.Idx.Type().Size)
	}
}

// TestIndexNonIntegerRejected is the negative half: a non-integer index is
// diagnosed once, at the index expression's span.
func TestIndexNonIntegerRejected(t *testing.T) {
	src := `fn main() {
    let v = [10, 20, 30]
    println(v["x"])
}
`
	_, bag := analyze(t, src)
	errs := bag.Errors()
	if len(errs) != 1 {
		t.Fatalf("expected exactly one error, got %d: %v", len(errs), bag.All())
	}
	if want := "index must be an integer, but got &str"; !strings.Contains(errs[0].Message, want) {
		t.Fatalf("error = %q, want it to contain %q", errs[0].Message, want)
	}
}

// TestIndexBoolRejected covers a non-string non-integer index as well: the
// diagnostic names the type that was used.
func TestIndexBoolRejected(t *testing.T) {
	src := `fn main() {
    let v = [10, 20, 30]
    println(v[true])
}
`
	_, bag := analyze(t, src)
	errs := bag.Errors()
	if len(errs) != 1 {
		t.Fatalf("expected exactly one error, got %d: %v", len(errs), bag.All())
	}
	if want := "index must be an integer, but got bool"; !strings.Contains(errs[0].Message, want) {
		t.Fatalf("error = %q, want it to contain %q", errs[0].Message, want)
	}
}

// findIndexExprInStmts returns the first IndexExpr reachable from a statement
// list, which is enough for these fixtures (a `let` initialiser or a call
// argument inside an expression statement).
func findIndexExprInStmts(stmts []Stmt) *IndexExpr {
	var found *IndexExpr
	for _, st := range stmts {
		switch s := st.(type) {
		case *LetStmt:
			if found == nil {
				found = firstIndexExpr(s.Init)
			}
		case *ReturnStmt:
			if found == nil && s.Value != nil {
				found = firstIndexExpr(s.Value)
			}
		case *ExprStmt:
			if found == nil {
				found = firstIndexExpr(s.X)
			}
		}
		if found != nil {
			return found
		}
	}
	return found
}

// firstIndexExpr walks an expression tree looking for an IndexExpr.
func firstIndexExpr(ex Expr) *IndexExpr {
	switch v := ex.(type) {
	case *IndexExpr:
		return v
	case *BinaryExpr:
		if r := firstIndexExpr(v.L); r != nil {
			return r
		}
		return firstIndexExpr(v.R)
	case *CallExpr:
		for _, a := range v.Args {
			if r := firstIndexExpr(a); r != nil {
				return r
			}
		}
	case *MethodCallExpr:
		for _, a := range v.Args {
			if r := firstIndexExpr(a); r != nil {
				return r
			}
		}
	}
	return nil
}

// TestStringIndexResultTypeIsChar pins the checker half of the string-index
// fix: an index expression on a `&str` or `String` receiver is typed as `char`
// (i32), and the index itself keeps its own integer type.
//
// The backend used to disagree: `pkg/codegen/llvm`'s string branch set
// `elemTy = "i8"`, loaded one byte and returned that `i8` register unchanged,
// so `let s = "hello"; println(s[1])` type-checked ("OK: 1 file(s)
// type-checked") and then died in llc with
//
//	'%elem.8' defined with type 'i8' but expected 'i32'
//	  call void @kova_print_char(i32 %elem.8)
//
// The declared type below is what the lowering now produces (a `zext i8` to
// i32); the emitter half is pinned by
// pkg/e2e/e2e_string_index_test.go and the executable half by
// tests/integration/test_string_index*.kova.
func TestStringIndexResultTypeIsChar(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{
			name: "strref",
			src: `fn f(s: &str) -> char {
    return s[1]
}
`,
		},
		{
			name: "string",
			src: `fn f(s: String) -> char {
    return s[0]
}
`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			prog, bag := analyze(t, tc.src)
			requireNoErrors(t, bag)
			fn := findFunction(t, prog, "f")
			if fn == nil || fn.Body == nil {
				t.Fatalf("function f not found")
			}
			idx := findIndexExprInStmts(fn.Body.Stmts)
			if idx == nil {
				t.Fatalf("no index expression found in f")
			}
			ty := idx.Type()
			if ty == nil || ty.Kind != TypeChar {
				t.Fatalf("s[i] type = %v, want char", ty)
			}
			if ty.Size != 4 {
				t.Fatalf("char size = %d, want 4 (the i32 the backend emits)", ty.Size)
			}
			// The index keeps its own integer type; only the *result* is a
			// char, so the index is not silently retyped.
			if idx.Idx == nil || idx.Idx.Type() == nil || idx.Idx.Type().Kind != TypeI32 {
				t.Fatalf("index type = %v, want the unchanged i32", idx.Idx.Type())
			}
			if idx.Idx.Type().Size != 4 {
				t.Fatalf("index size = %d, want 4 (the i32 default)", idx.Idx.Type().Size)
			}
			// The declared return type agrees with the expression type, so the
			// result needs no conversion at the return.
			if fn.RetType == nil || fn.RetType.Kind != TypeChar {
				t.Fatalf("declared return type = %v, want char", fn.RetType)
			}
		})
	}
}

// TestStringIndexAnyIntegerWidthTypeChecks covers the index side of the same
// path: like array indexing, a string may be indexed by an integer of any
// width (the backend widens it to the pointer-index type), and each expression
// is still typed as `char`.
func TestStringIndexAnyIntegerWidthTypeChecks(t *testing.T) {
	src := `fn f(s: &str) -> char {
    let i = 1
    let l: i64 = 1
    let u: u32 = 1
    let b: u8 = 1
    let n: usize = 1
    let a = s[i]
    let c = s[l]
    let d = s[u]
    let e = s[b]
    let g = s[n]
    return a
}
`
	prog, bag := analyze(t, src)
	requireNoErrors(t, bag)
	fn := findFunction(t, prog, "f")
	if fn == nil || fn.Body == nil {
		t.Fatalf("function f not found")
	}
	idx := findIndexExprInStmts(fn.Body.Stmts)
	if idx == nil {
		t.Fatalf("no index expression found in f")
	}
	if idx.Type() == nil || idx.Type().Kind != TypeChar {
		t.Fatalf("s[i] type = %v, want char", idx.Type())
	}
}

// TestStringIndexNonIntegerRejected keeps the negative half honest for string
// receivers: the receiver is a string, so a non-integer index is diagnosed by
// the same rule as an array index.
func TestStringIndexNonIntegerRejected(t *testing.T) {
	src := `fn main() {
    let s = "hello"
    println(s["x"])
}
`
	_, bag := analyze(t, src)
	errs := bag.Errors()
	if len(errs) != 1 {
		t.Fatalf("expected exactly one error, got %d: %v", len(errs), bag.All())
	}
	if want := "index must be an integer, but got &str"; !strings.Contains(errs[0].Message, want) {
		t.Fatalf("error = %q, want it to contain %q", errs[0].Message, want)
	}
}

// --- indexing through a reference receiver -------------------------------

// TestIndexThroughReferenceDerefsReceiver pins the checker half of indexing
// through a reference: `r[i]` on a `&[i32; 3]` (a `&mut` one, a reference to a
// reference, and a reference to a string) is checked against the value the
// reference points at, by inserting the same `DerefExpr` the explicit spelling
// `(*r)[i]` names.
//
// The index case used to accept only `TypeArray`, `TypeSlice` and the two
// string layouts, so an array one dereference away was rejected with
// `cannot index type &[i32; 3]`, even though `r.0` on a reference to a tuple
// and `r.b` on a reference to a struct already worked that way. The inserted
// node is what makes the checker and the emitter agree: the emitter lowers it
// exactly like an explicit `*`, on the value path and on the address path
// behind `r[i] = x` (see tests/integration/test_index_ref.kova and
// pkg/e2e/e2e_index_ref_test.go).
func TestIndexThroughReferenceDerefsReceiver(t *testing.T) {
	cases := []struct {
		name       string
		src        string
		wantRecv   string // the type the dereference reaches
		wantResult string // the type of `r[i]`
		wantDerefs int    // how many DerefExpr the receiver carries
	}{
		{
			name: "array reference",
			src: `fn f(r: &[i32; 3]) -> i32 {
    return r[0]
}
`,
			wantRecv:   "[i32; 3]",
			wantResult: "i32",
			wantDerefs: 1,
		},
		{
			name: "mut array reference",
			src: `fn f(r: &mut [i32; 3]) -> i32 {
    return r[1]
}
`,
			wantRecv:   "[i32; 3]",
			wantResult: "i32",
			wantDerefs: 1,
		},
		{
			name: "reference to a reference",
			src: `fn f(r: &[i32; 3]) -> i32 {
    let rr = &r
    return rr[0]
}
`,
			wantRecv:   "[i32; 3]",
			wantResult: "i32",
			wantDerefs: 2,
		},
		{
			name: "string reference",
			src: `fn f(s: &str) -> char {
    let r = &s
    return r[1]
}
`,
			wantRecv:   "&str",
			wantResult: "char",
			wantDerefs: 1,
		},
		{
			name: "explicit dereference spelling",
			src: `fn f(r: &[i32; 3]) -> i32 {
    return (*r)[0]
}
`,
			wantRecv:   "[i32; 3]",
			wantResult: "i32",
			wantDerefs: 1,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			prog, bag := analyze(t, tc.src)
			requireNoErrors(t, bag)
			fn := findFunction(t, prog, "f")
			if fn == nil || fn.Body == nil {
				t.Fatalf("function f not found")
			}
			idx := findIndexExprInStmts(fn.Body.Stmts)
			if idx == nil {
				t.Fatalf("no index expression found in f")
			}
			if idx.Type() == nil || idx.Type().String() != tc.wantResult {
				t.Fatalf("r[i] type = %v, want %s", idx.Type(), tc.wantResult)
			}
			if _, ok := idx.Recv.(*DerefExpr); !ok {
				t.Fatalf("receiver is %T, want the inserted *DerefExpr", idx.Recv)
			}
			if idx.Recv.Type() == nil || idx.Recv.Type().String() != tc.wantRecv {
				t.Fatalf("indexed receiver type = %v, want %s", idx.Recv.Type(), tc.wantRecv)
			}
			n := 0
			for recv := idx.Recv; ; {
				d, ok := recv.(*DerefExpr)
				if !ok {
					break
				}
				n++
				recv = d.Inner
			}
			if n != tc.wantDerefs {
				t.Fatalf("receiver carries %d dereference(s), want %d", n, tc.wantDerefs)
			}
		})
	}
}

// TestSliceReceiverIsAlreadyASlice is the other side of the same rule: `&[T]`
// denotes the borrowed view itself (resolveType collapses `&[T]` to
// `TypeSlice`), so a slice receiver is not a reference at all and `s[i]` was
// already accepted - the new rule must not insert a `DerefExpr` for it, since
// there is no pointer to follow.
func TestSliceReceiverIsAlreadyASlice(t *testing.T) {
	src := `fn f(s: &[i32]) -> i32 {
    return s[0]
}
`
	prog, bag := analyze(t, src)
	requireNoErrors(t, bag)
	fn := findFunction(t, prog, "f")
	if fn == nil || fn.Body == nil {
		t.Fatalf("function f not found")
	}
	idx := findIndexExprInStmts(fn.Body.Stmts)
	if idx == nil {
		t.Fatalf("no index expression found in f")
	}
	if _, ok := idx.Recv.(*DerefExpr); ok {
		t.Fatalf("a `&[T]` receiver was dereferenced; a slice is already the borrowed view")
	}
	if idx.Recv.Type() == nil || idx.Recv.Type().Kind != TypeSlice {
		t.Fatalf("receiver type = %v, want the slice itself", idx.Recv.Type())
	}
	if idx.Type() == nil || idx.Type().Kind != TypeI32 {
		t.Fatalf("s[i] type = %v, want i32 (the element type)", idx.Type())
	}
}

// TestIndexReferenceToNonIndexableRejected is the negative half: a reference to
// something that cannot be indexed at all is still rejected, once, and the
// message names the type the dereference reached - the same way `r.b` on a
// `&i32` names `i32` (checkField follows references too).
func TestIndexReferenceToNonIndexableRejected(t *testing.T) {
	src := `fn f(x: &i32) -> i32 {
    return x[0]
}
`
	_, bag := analyze(t, src)
	errs := bag.Errors()
	if len(errs) != 1 {
		t.Fatalf("expected exactly one error, got %d: %v", len(errs), bag.All())
	}
	if want := "cannot index type i32"; !strings.Contains(errs[0].Message, want) {
		t.Fatalf("error = %q, want it to contain %q", errs[0].Message, want)
	}
}
