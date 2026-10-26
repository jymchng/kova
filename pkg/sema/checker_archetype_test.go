package sema

import (
	"testing"

	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// Tests for p4-09 archetype construction: the `Type { field := value }`
// spelling, field defaults applied to omitted fields, and the three
// construction diagnostics the PRD names and this compiler can observe.
//
// The runtime behaviour (a default actually reaching the emitted struct) lives
// in tests/integration/archetype_defaults.kova, because only an executed
// program can show that the value is stored rather than merely type-checked.
// What these tests pin is the checker's half: which constructions are accepted,
// which are rejected, and under which code.

// TestArchetypeShorthandSeparator checks the `field := value` spelling the PRD
// uses. The lexer has no `:=` token, so the parser consumes `:` and folds a
// directly adjacent `=` into it; the literal is therefore the same literal, and
// the field is typed exactly like the `field: value` spelling.
func TestArchetypeShorthandSeparator(t *testing.T) {
	src := `struct Vector2 { x: f64 = 0.0, y: f64 = 0.0 }

fn main() {
    let a = Vector2{ x := 1.0 };
    let b = Vector2{ x: 1.0, y: 2.0 };
    let sum: f64 = a.x + b.y;
    println(f"{sum}");
}
`
	_, bag := analyze(t, src)
	requireNoErrors(t, bag)
}

// TestArchetypeDefaultFillsOmittedField checks that a construction which omits a
// defaulted field is accepted, and that the field it omits still has the
// declared type (so `v.x` is an i32 and not an unknown or untyped slot).
func TestArchetypeDefaultFillsOmittedField(t *testing.T) {
	src := `struct V { x: i32 = 5, y: f64 = 0.5 }

fn main() {
    let empty = V{};
    let partial = V{ x := 1 };
    let n: i32 = empty.x + partial.x;
    let f: f64 = empty.y;
    println(f"{n} {f}");
}
`
	_, bag := analyze(t, src)
	requireNoErrors(t, bag)
}

// TestArchetypeMissingFieldIsRejected pins E-ARCH-MISSING: a field with no
// default cannot be omitted, because the construction would leave it holding
// whatever the storage happened to contain.
func TestArchetypeMissingFieldIsRejected(t *testing.T) {
	src := `struct Point { x: i32, y: i32 }

fn main() {
    let p = Point { x: 1 };
    println(f"{p.x}");
}
`
	_, bag := analyze(t, src)
	requireErrorContaining(t, bag, "missing required field `y`")
	requireErrorCode(t, bag, diagnostics.EArchMissing)
}

// TestArchetypeDuplicateFieldIsRejected pins E-ARCH-FIELD. The second value used
// to win silently, because the emitter stores each named field in order.
func TestArchetypeDuplicateFieldIsRejected(t *testing.T) {
	src := `struct Point { x: i32 = 0, y: i32 = 0 }

fn main() {
    let p = Point { x := 1, x := 2 };
    println(f"{p.x}");
}
`
	_, bag := analyze(t, src)
	requireErrorContaining(t, bag, "given more than once")
	requireErrorCode(t, bag, diagnostics.EArchField)
}

// TestArchetypeBadDefaultIsRejected pins E-ARCH-DEFAULT. The default is checked
// against the field's declared type where it is applied, so the diagnostic names
// both types.
func TestArchetypeBadDefaultIsRejected(t *testing.T) {
	src := `struct Settings { retries: i32 = 1.5 }

fn main() {
    let s = Settings {};
    println(f"{s.retries}");
}
`
	_, bag := analyze(t, src)
	requireErrorContaining(t, bag, "has type f64, but the field has type i32")
	requireErrorCode(t, bag, diagnostics.EArchDefault)
}

// TestArchetypeBadDefaultOnlyWhereApplied documents the scope of the default
// check: a construction that supplies the field never evaluates the default, so
// a broken default is reported by the constructions that omit it and by nothing
// else. That is the "defaults are evaluated at the construction site" decision
// recorded in section 21 of the PRD - a declaration on its own stays quiet
// rather than failing programs that never use the default.
func TestArchetypeBadDefaultOnlyWhereApplied(t *testing.T) {
	src := `struct Settings { retries: i32 = 1.5 }

fn main() {
    let s = Settings { retries: 2 };
    println(f"{s.retries}");
}
`
	_, bag := analyze(t, src)
	requireNoErrors(t, bag)
}

// TestArchetypeUnknownFieldDoesNotCascade checks that one mistake is reported
// once. A literal naming a field that does not exist already reports the unknown
// field; the default filling that follows must not add "missing field" errors for
// the fields the literal did not bind, because then a single typo would be
// reported twice under two codes and the second message would point at the whole
// literal rather than at the mistake.
func TestArchetypeUnknownFieldDoesNotCascade(t *testing.T) {
	src := `struct Point { x: i32, y: i32 }

fn main() {
    let p = Point { nope: 1 };
    println(f"{p.x}");
}
`
	_, bag := analyze(t, src)
	requireErrorCode(t, bag, diagnostics.ECall095)
	if len(bag.Errors()) != 1 {
		t.Fatalf("expected exactly one error (the unknown field), got %d: %v", len(bag.Errors()), bag.Errors())
	}
}

// requireErrorCode fails the test unless the bag contains an error with exactly
// this code. requireErrorContaining already checks wording; this checks identity,
// which is what the PRD's diagnostic table actually specifies (two conditions
// must not share a code, and one condition must not be reported under two).
func requireErrorCode(t *testing.T, bag *diagnostics.Bag, code diagnostics.Code) {
	t.Helper()
	for _, d := range bag.Errors() {
		if d.Code == code {
			return
		}
	}
	t.Fatalf("expected an error with code %s, got: %v", code, bag.Errors())
}
