package llvm

import (
	"fmt"

	"github.com/kova/kova-compiler/pkg/diagnostics"
	"github.com/kova/kova-compiler/pkg/sema"
)

// lowerSlice lowers a slice expression - `xs[1..3]`, `xs[..2]`, `xs[2..]`,
// `xs[..]`, `xs[0..=3]` - to a borrowed view of the receiver's storage.
//
// The result is the fat pointer `{ i8*, i64 }` for every receiver kind, which is
// the representation `&[T]` (sema.TypeSlice) and `&str` (sema.TypeStrRef) already
// share: the data pointer of the first included element and the number of
// elements (bytes, for a string). Nothing is copied, so the view names the
// receiver's buffer and the program has to keep that buffer alive for as long as
// the view is used. Nothing checks it: the collector keeps a heap buffer alive
// while the view is reachable, and a view of a stack value is only as good as the
// frame (spec/07 §4.3).
//
// The receiver's two words are obtained per kind: an array's storage address and
// its static length, a slice's own two fields, a `Vec`'s data pointer and len
// fields (not its capacity), and a string's pointer and byte length. An open
// bound means the sequence's own start or end, and an inclusive `..=` end is one
// past the bound it names.
//
// Every slice is checked: the emitted bounds check compares the resolved start
// and end against the length and panics outside it, and a string slice also
// tests the byte at each cut so a slice can never produce invalid UTF-8. The
// checks are unconditional because Kova has no `unsafe` construct at all (see
// PRD p2-04 section 2), so there is no way to ask for an unchecked slice.
func (e *Emitter) lowerSlice(v *sema.SliceExpr) string {
	rt := v.Recv.Type()
	if rt == nil {
		return "undef"
	}
	elemTy := "i8"
	isStr := false
	var data, total string
	switch rt.Kind {
	case sema.TypeArray:
		// An array value lives in storage, so its address is the data pointer and
		// the declared length is the count. Whether that storage is an alloca, a
		// field or a dereferenced reference is lowerAddr's business.
		elemTy = e.llvmType(rt.Elem)
		arrLL := e.llvmType(rt)
		addr := e.lowerAddr(v.Recv)
		data = e.fresh("slic.base")
		e.emitf("%s = getelementptr inbounds %s, %s* %s, i64 0, i64 0", data, arrLL, arrLL, addr)
		total = fmt.Sprintf("%d", rt.Len)
	case sema.TypeSlice:
		elemTy = e.llvmType(rt.Elem)
		recv := e.lowerExpr(v.Recv)
		data = e.fresh("slic.base")
		e.emitf("%s = extractvalue { i8*, i64 } %s, 0", data, recv)
		total = e.fresh("slic.total")
		e.emitf("%s = extractvalue { i8*, i64 } %s, 1", total, recv)
	case sema.TypeVec:
		// A Vec is { data, len, cap }: the view covers the elements that exist,
		// so the length field is the bound and the capacity is irrelevant.
		elemTy = e.llvmType(rt.Elem)
		recv := e.lowerExpr(v.Recv)
		data = e.fresh("slic.base")
		e.emitf("%s = extractvalue { i8*, i64, i64 } %s, 0", data, recv)
		total = e.fresh("slic.total")
		e.emitf("%s = extractvalue { i8*, i64, i64 } %s, 1", total, recv)
	case sema.TypeStrRef, sema.TypeString:
		isStr = true
		recv := e.lowerExpr(v.Recv)
		data, total = e.strPtrLenByType(recv, rt)
	default:
		return "undef"
	}

	// Resolve the bounds to i64 registers (or bare literals) in element units.
	lo := "0"
	if v.Lo != nil {
		lo = e.ptrIndex(e.lowerExpr(v.Lo), v.Lo.Type())
	}
	end := total
	if v.Hi != nil {
		end = e.ptrIndex(e.lowerExpr(v.Hi), v.Hi.Type())
		if v.Inclusive {
			one := e.fresh("slic.inc")
			e.emitf("%s = add i64 %s, 1", one, end)
			end = one
		}
	}

	e.emitSliceBoundsCheck(lo, end, total, v.SpanV)
	if isStr {
		// A string slice may only cut on a code-point boundary: a cut inside a
		// multi-byte character would hand the program a `&str` that is not valid
		// UTF-8.
		e.emitUTF8BoundaryCheck(data, lo, total, v.SpanV)
		e.emitUTF8BoundaryCheck(data, end, total, v.SpanV)
	}

	// The view starts at element `lo` and holds `end - lo` of them.
	ptr := e.fresh("slic.ptr")
	e.emitf("%s = getelementptr inbounds %s, %s* %s, i64 %s", ptr, elemTy, elemTy, data, lo)
	n := e.fresh("slic.len")
	e.emitf("%s = sub i64 %s, %s", n, end, lo)
	fat0 := e.fresh("slic.f0")
	e.emitf("%s = insertvalue { i8*, i64 } undef, i8* %s, 0", fat0, ptr)
	fat1 := e.fresh("slic.f1")
	e.emitf("%s = insertvalue { i8*, i64 } %s, i64 %s, 1", fat1, fat0, n)
	return fat1
}

// emitSliceBoundsCheck branches to a loud runtime failure unless `lo` and `end`
// describe a slice inside a sequence of `total` elements: `lo >= 0`, `lo <= end`
// and `end <= total`. Execution continues in a fresh block when the slice is
// legal.
//
// The comparison is signed, so a negative bound (which the checker rejects only
// when it is a literal) is caught here too instead of being read as a huge
// unsigned offset.
func (e *Emitter) emitSliceBoundsCheck(lo, end, total string, span diagnostics.Span) {
	if e.cur == nil || e.cur.curBB == nil {
		return
	}
	e.freshId++
	failLabel := fmt.Sprintf("slic_fail%d", e.freshId)
	e.freshId++
	okLabel := fmt.Sprintf("slic_ok%d", e.freshId)
	negLo := e.fresh("slic.neg")
	e.emitf("%s = icmp slt i64 %s, 0", negLo, lo)
	pastEnd := e.fresh("slic.past")
	e.emitf("%s = icmp sgt i64 %s, %s", pastEnd, end, total)
	reversed := e.fresh("slic.rev")
	e.emitf("%s = icmp sgt i64 %s, %s", reversed, lo, end)
	oob0 := e.fresh("slic.oob0")
	e.emitf("%s = or i1 %s, %s", oob0, negLo, pastEnd)
	oob := e.fresh("slic.oob")
	e.emitf("%s = or i1 %s, %s", oob, oob0, reversed)
	e.emitf("br i1 %s, label %%%s, label %%%s", oob, failLabel, okLabel)
	e.newBB(failLabel)
	msg := e.internTrapString(fmt.Sprintf(
		"slice out of range at %s: the bounds are not a valid subsequence of the sequence",
		formatTrapSpan(span)))
	e.emitf("call void @kova_panic(i8* %s)", msg)
	e.emitf("call void @exit(i32 1) noreturn")
	e.emitf("unreachable")
	e.newBB(okLabel)
}

// emitUTF8BoundaryCheck branches to a loud runtime failure when the byte at
// `idx` in the string whose data pointer is `data` and byte length is `total` is
// a UTF-8 continuation byte (`10xxxxxx`), which means `idx` cuts a code point in
// half. A cut at the very end (`idx == total`) is legal: there is no byte there
// to split, and the string is well formed up to its length.
func (e *Emitter) emitUTF8BoundaryCheck(data, idx, total string, span diagnostics.Span) {
	if e.cur == nil || e.cur.curBB == nil {
		return
	}
	e.freshId++
	checkLabel := fmt.Sprintf("utf8_check%d", e.freshId)
	e.freshId++
	okLabel := fmt.Sprintf("utf8_ok%d", e.freshId)
	// Only a cut strictly inside the buffer has a byte to inspect.
	inside := e.fresh("utf8.in")
	e.emitf("%s = icmp ult i64 %s, %s", inside, idx, total)
	e.emitf("br i1 %s, label %%%s, label %%%s", inside, checkLabel, okLabel)
	e.newBB(checkLabel)
	addr := e.fresh("utf8.addr")
	e.emitf("%s = getelementptr inbounds i8, i8* %s, i64 %s", addr, data, idx)
	b := e.fresh("utf8.b")
	e.emitf("%s = load i8, i8* %s", b, addr)
	// 0xC0 masks off the two high bits: a continuation byte leaves 0x80.
	masked := e.fresh("utf8.m")
	e.emitf("%s = and i8 %s, -64", masked, b)
	isCont := e.fresh("utf8.cont")
	e.emitf("%s = icmp eq i8 %s, -128", isCont, masked)
	e.freshId++
	failLabel := fmt.Sprintf("utf8_fail%d", e.freshId)
	e.emitf("br i1 %s, label %%%s, label %%%s", isCont, failLabel, okLabel)
	e.newBB(failLabel)
	msg := e.internTrapString(fmt.Sprintf(
		"string slice cuts through a UTF-8 code point at %s: the cut is not a character boundary",
		formatTrapSpan(span)))
	e.emitf("call void @kova_panic(i8* %s)", msg)
	e.emitf("call void @exit(i32 1) noreturn")
	e.emitf("unreachable")
	e.newBB(okLabel)
}
