package sema

import (
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// Tests for the diagnostic an allocating type gets as a `const`.
//
// `pub const A: String = "x"` used to be refused with E-CONST-004, "must be
// initialised with a constant expression: a literal, another constant, or
// arithmetic or comparison on those" - while the initializer *is* a literal.
// The real reason is that an owned `String` is allocated at run time and so
// cannot be a value the compiler knows before the program starts, and the
// spelling that does work is the borrowed `&str`. The message sent the reader
// looking for a problem in an expression that had none.
//
// The rule implemented here reports E-CONST-007 instead, naming the declared
// type and the type's ownership as the reason. Which types own storage is
// decided by the same recursive walk a `static` uses (staticTypeAllowed), so a
// `Vec`, a `Set`, a `HashMap` and an aggregate that merely *hides* a `String`
// are explained the same way, while an aggregate of scalars - which owns
// nothing - keeps the generic E-CONST-004: allocation is not why it was
// refused.
//
// Pinned executably by tests/integration/test_const_string_not_constant,
// test_const_string_alias_not_constant and test_const_vec_not_constant, and
// pinned positively (the `&str` spelling compiles and runs) by
// test_const_items.

// constDiag returns the single diagnostic carrying code, failing the test when
// there is not exactly one.
func constDiag(t *testing.T, bag *diagnostics.Bag, code diagnostics.Code) diagnostics.Diagnostic {
	t.Helper()
	var found []diagnostics.Diagnostic
	for _, d := range bag.Errors() {
		if d.Code == code {
			found = append(found, d)
		}
	}
	if len(found) != 1 {
		t.Fatalf("want exactly one %s, got %d in %v", code, len(found), bag.All())
	}
	return found[0]
}

// TestConstStringIsRejectedWithAllocationRule is the reported reproduction: the
// message must name the reason (an owned String allocates) and the spelling that
// works (`&str`), not claim the literal is not a constant.
func TestConstStringIsRejectedWithAllocationRule(t *testing.T) {
	src := `pub const A: String = "x"
fn main() { println(A) }
`
	_, bag := analyze(t, src)
	d := constDiag(t, bag, diagnostics.EConst007)
	if d.Code == diagnostics.EConst004 {
		t.Fatalf("still the generic message: %s", d.Message)
	}
	for _, want := range []string{"constant A", "`String`", "allocated at run time", "`&str`"} {
		if !strings.Contains(d.Message, want) {
			t.Errorf("message %q does not mention %q", d.Message, want)
		}
	}
	if strings.Contains(d.Message, "must be initialised with a constant expression") {
		t.Errorf("message still blames the expression: %q", d.Message)
	}
}

// TestConstStringAliasNamesBothSpellings pins that an alias is not silently
// answered with the type it denotes: `type S = String` resolves transparently,
// so the declaration says `S` while the rule is about `String`, and the reader
// needs both to connect them.
func TestConstStringAliasNamesBothSpellings(t *testing.T) {
	src := `type S = String
pub const B: S = "x"
fn main() { println(B) }
`
	_, bag := analyze(t, src)
	d := constDiag(t, bag, diagnostics.EConst007)
	for _, want := range []string{"constant B", "`S`", "`String`", "`&str`"} {
		if !strings.Contains(d.Message, want) {
			t.Errorf("message %q does not mention %q", d.Message, want)
		}
	}
}

// TestConstAllocatingTypesUseTheSameRule extends the reasoning past String: a
// Vec, a Set and a HashMap all have to be built at run time, so each is refused
// for that reason rather than for having a non-constant initializer.
func TestConstAllocatingTypesUseTheSameRule(t *testing.T) {
	cases := []struct {
		name string
		src  string
		typ  string
	}{
		{
			name: "vec",
			src:  "pub const V: Vec[i32] = Vec::new[i32]()\nfn main() { println(V.len()) }\n",
			typ:  "`Vec<i32>`",
		},
		{
			name: "set",
			src:  "pub const S: Set[i32] = Set::new[i32]()\nfn main() { println(S.len()) }\n",
			typ:  "`Set<i32>`",
		},
		{
			name: "hashmap",
			src:  "pub const M: HashMap[String, i32] = HashMap::new[String, i32]()\nfn main() { println(M.len()) }\n",
			typ:  "`HashMap<String, i32>`",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, bag := analyze(t, tc.src)
			d := constDiag(t, bag, diagnostics.EConst007)
			if !strings.Contains(d.Message, tc.typ) {
				t.Errorf("message %q does not name %s", d.Message, tc.typ)
			}
			if !strings.Contains(d.Message, "owns heap storage") {
				t.Errorf("message %q does not give ownership as the reason", d.Message)
			}
		})
	}
}

// TestConstAggregateHidingAnOwnerIsAllocating pins the recursive half of the
// rule: a struct is not allocating because of what it *is* but because of what
// it holds, and one `String` field is enough. Without the walk this fell into
// the generic path and told the reader `P { name: "x" }` was not constant.
func TestConstAggregateHidingAnOwnerIsAllocating(t *testing.T) {
	src := `struct P { name: String }
pub const C: P = P { name: "x" }
fn main() { println(C.name) }
`
	_, bag := analyze(t, src)
	d := constDiag(t, bag, diagnostics.EConst007)
	if !strings.Contains(d.Message, "`P`") {
		t.Errorf("message %q does not name P", d.Message)
	}
}

// TestConstScalarAggregateStaysGeneric is the boundary: an array of integers owns
// nothing, so allocation is not the reason its initializer was refused. It keeps
// E-CONST-004, and E-CONST-007 must not appear.
func TestConstScalarAggregateStaysGeneric(t *testing.T) {
	src := `pub const A: [i32; 2] = [1, 2]
fn main() { println(A[0]) }
`
	_, bag := analyze(t, src)
	for _, d := range bag.Errors() {
		if d.Code == diagnostics.EConst007 {
			t.Fatalf("an array of scalars was blamed on allocation: %s", d.Message)
		}
	}
	constDiag(t, bag, diagnostics.EConst004)
}

// TestConstStrRefStillCompiles guards the advice the new message gives: if the
// message tells the reader to declare `&str`, that spelling has to work.
func TestConstStrRefStillCompiles(t *testing.T) {
	src := `pub const A: &str = "x"
fn main() { println(A) }
`
	_, bag := analyze(t, src)
	requireNoErrors(t, bag)
}
