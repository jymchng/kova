package sema

import (
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// `Type.member` in expression position is not a field access (E-TYPE-046).
//
// A type name is not a value, so the dot after one does not name a field or a
// method: the member is an *associated* item and is reached with `::`. The
// checker used to say this in two findings, neither of which named the rule -
// `E-TYPE-035: undefined name Vec` for the receiver, then `E-CALL-109: type ? has
// no field new` for a receiver that never resolved (and, when the parser made the
// bracketed list an index expression, `E-TYPE-035: undefined name String` for the
// type argument). The rule is now one diagnostic at the type name the program has
// to spell differently, and the tests below pin both the sentence and the two
// halves that have to stay quiet for it to be worth anything:
//
//   - the pair it replaces is gone (no E-TYPE-035, no E-CALL-109),
//   - a *value* of the same spelling still wins, exactly as it does in
//     checkIdent: a type name is not special enough to outrank a local,
//
// and one control that the fix touched nothing else: ordinary field access, a
// `::` associated call and a method call on a value all still check clean.
//
// tests/integration/test_assoc_call_dot_spelling_rejected.kova is the
// end-to-end half of this - it pins the same code through `kova check`.

// TestDotAfterATypeIsNotAFieldAccess: the shape from the integration fixture,
// `Vec.new[String]()`, where the parser builds FieldExpr(Ident Vec, "new") whose
// result is indexed by the type-argument list and then called.
func TestDotAfterATypeIsNotAFieldAccess(t *testing.T) {
	_, bag := analyze(t, `fn main() {
    let mut buf = Vec.new[String]();
    buf.push("x");
}
`)
	d := requireCode(t, bag, diagnostics.EType046)
	for _, want := range []string{"Vec is a type, not a value", "Vec.new is not a field access", "write Vec::new"} {
		if !strings.Contains(d.Message, want) {
			t.Errorf("the message does not say %q: %s", want, d.Message)
		}
	}
	// The two findings this diagnostic replaces must not come back: a reader who
	// sees `undefined name Vec` as well has been told to look for a missing
	// declaration, which is the wrong search.
	for _, d := range bag.All() {
		if d.Code == diagnostics.EType035 && strings.Contains(d.Message, "Vec") {
			t.Errorf("E-TYPE-035 for the receiver is still reported beside E-TYPE-046: %s", d.Message)
		}
		if d.Code == diagnostics.ECall109 && strings.Contains(d.Message, "has no field") {
			t.Errorf("E-CALL-109 for the receiver is still reported beside E-TYPE-046: %s", d.Message)
		}
		if d.Code == diagnostics.EType035 && strings.Contains(d.Message, "String") {
			t.Errorf("the bracketed type argument was checked as an expression again: %s", d.Message)
		}
	}
}

// TestDotAfterATypeIsNotAMethodCall: the same rule for the spelling that parses
// as a MethodCallExpr rather than as a field access, so both paths through the
// checker are covered - `Vec.len()` never reaches checkField.
func TestDotAfterATypeIsNotAMethodCall(t *testing.T) {
	_, bag := analyze(t, `fn main() {
    let n = Vec.len();
}
`)
	d := requireCode(t, bag, diagnostics.EType046)
	if !strings.Contains(d.Message, "Vec.len is not a method call") {
		t.Errorf("the method-call shape is not named as such: %s", d.Message)
	}
	if !strings.Contains(d.Message, "write Vec::len") {
		t.Errorf("the message does not name the spelling to use: %s", d.Message)
	}
}

// TestDotAfterAPrimitiveTypeNamesTheAssocConstant: a primitive type is a type
// name too, so `i64.MAX` is the same rule with the associated constant the
// program meant. Before this, the two-segment `i64::MAX` had its own diagnostic
// for a wrong member (E-TYPE-029) while the dot spelling fell into the
// undefined-name path.
func TestDotAfterAPrimitiveTypeNamesTheAssocConstant(t *testing.T) {
	_, bag := analyze(t, `fn main() {
    println(i64.MAX);
}
`)
	d := requireCode(t, bag, diagnostics.EType046)
	if !strings.Contains(d.Message, "write i64::MAX") {
		t.Errorf("the message does not name `i64::MAX`: %s", d.Message)
	}
}

// TestAValueOfTheSameSpellingStillWins: a local named `Vec` makes `Vec.n` an
// ordinary field access on that local's type, which is what checkIdent's
// resolution order already decided. The new diagnostic must not outrank a
// binding - that would turn a typo about a field into a claim about a type that
// is not in the program.
func TestAValueOfTheSameSpellingStillWins(t *testing.T) {
	_, bag := analyze(t, `fn main() {
    let Vec: i32 = 1;
    println(Vec.n);
}
`)
	for _, d := range bag.All() {
		if d.Code == diagnostics.EType046 {
			t.Fatalf("a local named Vec was reported as a type: %s", d.Message)
		}
	}
	d := requireCode(t, bag, diagnostics.ECall109)
	if !strings.Contains(d.Message, "i32 has no field n") {
		t.Errorf("the ordinary field diagnostic is not the one reported: %s", d.Message)
	}
}

// TestAssocDotFixLeavesFieldMethodAndAssocCallsAlone: the control. A struct
// field, a method on a value, and a `::` associated call are the three shapes
// the new checks sit beside, and every one of them must still check clean.
func TestAssocDotFixLeavesFieldMethodAndAssocCallsAlone(t *testing.T) {
	prog, bag := analyze(t, `struct S { n: i32 }
fn main() {
    let s = S { n: 1 };
    println(s.n);
    let v: Vec[i32] = Vec::new[i32]();
    v.push(2);
    println(v.len());
}
`)
	if len(bag.All()) != 0 {
		t.Fatalf("a valid program was rejected: %v", bag.All())
	}
	if prog == nil {
		t.Fatal("the program did not analyse")
	}
}
