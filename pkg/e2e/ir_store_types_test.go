package e2e

import (
	"strings"
	"testing"
)

// The two modules below are the measured ones from the goal that asked which
// layer materialises the owned `String` element of a `Vec[String]`. They differ
// in exactly one line, and the `store` instruction is byte-identical in both -
// which is why the assertion this file replaces could not tell them apart:
//
//	good (sema's `push` coercion present):
//	  %bs.3.17 = insertvalue { i8*, i64, i64 } %bs.2.16, i64 3, 2
//	  store { i8*, i64, i64 } %bs.3.17, { i8*, i64, i64 }* %vp.elem.18
//	bad (the coercion deleted):
//	  %sval2.12 = insertvalue { i8*, i64 } %sval.11, i64 3, 1
//	  store { i8*, i64, i64 } %sval2.12, { i8*, i64, i64 }* %vp.elem.13
//
// The second module is invalid IR: llc-19 rejects it with
// "'%sval2.12' defined with type '{ ptr, i64 }' but expected '{ ptr, i64, i64 }'".
const (
	irOwnedStringStore = `
define i32 @__kova_main() {
entry:
  %vp.elem.18 = alloca { i8*, i64, i64 }
  %bs.1.15 = insertvalue { i8*, i64, i64 } undef, i8* %sptr.13, 0
  %bs.2.16 = insertvalue { i8*, i64, i64 } %bs.1.15, i64 3, 1
  %bs.3.17 = insertvalue { i8*, i64, i64 } %bs.2.16, i64 3, 2
  store { i8*, i64, i64 } %bs.3.17, { i8*, i64, i64 }* %vp.elem.18
  ret i32 0
}
`
	// irBorrowedViewStore is the same program with sema's push coercion removed:
	// a two-word `&str` view stored into a three-word `String` slot.
	irBorrowedViewStore = `
define i32 @__kova_main() {
entry:
  %vp.elem.13 = alloca { i8*, i64, i64 }
  %sval.11 = insertvalue { i8*, i64 } undef, i8* %sptr.10, 0
  %sval2.12 = insertvalue { i8*, i64 } %sval.11, i64 3, 1
  store { i8*, i64, i64 } %sval2.12, { i8*, i64, i64 }* %vp.elem.13
  ret i32 0
}
`
)

// TestIRStoreTypeReportCatchesTwoWordStore proves the guard is not vacuous: it
// accepts the module where the pushed value really is the owed String and
// reports the module where the two-word view was stored into the three-word
// slot - the exact module llc rejects.
func TestIRStoreTypeReportCatchesTwoWordStore(t *testing.T) {
	mismatches, unknown := irStoreTypeReport(irOwnedStringStore)
	if len(unknown) != 0 {
		t.Errorf("the resolver does not model these definition opcodes: %v", unknown)
	}
	if len(mismatches) != 0 {
		t.Fatalf("the well-typed store was reported as a mismatch:\n%s", strings.Join(mismatches, "\n"))
	}

	mismatches, unknown = irStoreTypeReport(irBorrowedViewStore)
	if len(unknown) != 0 {
		t.Errorf("the resolver does not model these definition opcodes: %v", unknown)
	}
	if len(mismatches) != 1 {
		t.Fatalf("expected exactly one mismatch for the two-word store, got %d:\n%s",
			len(mismatches), strings.Join(mismatches, "\n"))
	}
	msg := mismatches[0]
	for _, want := range []string{"%sval2.12", "{i8*,i64,i64}", "{i8*,i64}"} {
		if !strings.Contains(msg, want) {
			t.Errorf("the mismatch report does not name %q:\n%s", want, msg)
		}
	}
}

// TestIRStoresIntoResolvesElementSlot pins the targeted helper the container
// tests use: it reads the element slot's declared type and the stored value's
// own type, which are the two things that have to agree.
func TestIRStoresIntoResolvesElementSlot(t *testing.T) {
	stores := irStoresInto(irOwnedStringStore, "vp.elem")
	if len(stores) != 1 {
		t.Fatalf("expected one store into vp.elem, got %d", len(stores))
	}
	got := stores[0]
	if got.DeclTy != "{i8*,i64,i64}" {
		t.Errorf("declared store type = %q, want {i8*,i64,i64}", got.DeclTy)
	}
	if got.ValueTy != got.DeclTy {
		t.Errorf("the stored value is %q but the slot declares %q", got.ValueTy, got.DeclTy)
	}

	stores = irStoresInto(irBorrowedViewStore, "vp.elem")
	if len(stores) != 1 {
		t.Fatalf("expected one store into vp.elem, got %d", len(stores))
	}
	if got := stores[0]; got.ValueTy == got.DeclTy {
		t.Errorf("the two-word store was reported as well typed (%q)", got.ValueTy)
	}
}

// TestIRScanType covers the type reader the whole check rests on: the aggregate
// forms, pointer stars, and the parenthesised function type the emitter writes
// for indirect-call casts.
func TestIRScanType(t *testing.T) {
	cases := []struct{ in, typ, rest string }{
		{"{ i8*, i64, i64 } %x, y", "{ i8*, i64, i64 }", " %x, y"},
		{"{i8*, i64} %x", "{i8*, i64}", " %x"},
		{"[4 x i8]* %p", "[4 x i8]*", " %p"},
		{"i32 0", "i32", " 0"},
		{"i8* (i8*, i32*)* %f", "i8* (i8*, i32*)*", " %f"},
		{"{ i8*, i64 }* %s", "{ i8*, i64 }*", " %s"},
		{"{ { i8*, i64 }, i32 } %s", "{ { i8*, i64 }, i32 }", " %s"},
	}
	for _, c := range cases {
		typ, rest := irScanType(c.in)
		if irNormType(typ) != irNormType(c.typ) || rest != c.rest {
			t.Errorf("irScanType(%q) = (%q, %q), want (%q, %q)", c.in, typ, rest, c.typ, c.rest)
		}
	}
}

// TestIRDefResultType covers the opcodes the resolver models, including the two
// families that are easy to get backwards: the casts whose result is the type
// after `to`, and getelementptr, whose result is a pointer to its first type.
func TestIRDefResultType(t *testing.T) {
	cases := []struct{ def, want string }{
		{"insertvalue { i8*, i64 } undef, i8* %p, 0", "{ i8*, i64 }"},
		{"load {i8*, i64}, {i8*, i64}* %slit.1", "{i8*, i64}"},
		{"call i8* @kova_gc_alloc(i64 8)", "i8*"},
		{"call void @kova_release(i8* %p)", "void"},
		{"getelementptr inbounds { i8*, i64, i64 }, i8* %v, i32 0, i32 0", "{ i8*, i64, i64 }*"},
		{"bitcast i8* %p to i64*", "i64*"},
		{"trunc i64 %n to i32", "i32"},
		{"zext i8 %b to i64", "i64"},
		{"extractvalue { i8*, i64, i64 } %s, 0", "i8*"},
		{"extractvalue { i8*, i64, i64 } %s, 1", "i64"},
		{"extractvalue { { i8*, i64 }, i32 } %s, 0, 1", "i64"},
		{"add nsw i32 %a, 1", "i32"},
		{"icmp eq i32 %a, 1", "i1"},
		{"select i1 %c, i32 %a, i32 %b", "i32"},
		{"alloca { i8*, i64, i64 }", "{ i8*, i64, i64 }*"},
	}
	for _, c := range cases {
		got, ok := irDefResultType(c.def)
		if !ok {
			t.Errorf("irDefResultType(%q) failed to resolve", c.def)
			continue
		}
		if irNormType(got) != irNormType(c.want) {
			t.Errorf("irDefResultType(%q) = %q, want %q", c.def, got, c.want)
		}
	}
	if _, ok := irDefResultType("frobnicate i32 %a"); ok {
		t.Error("an unknown opcode must be reported, not resolved")
	}
}
