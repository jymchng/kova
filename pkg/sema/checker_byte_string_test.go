package sema

import (
	"testing"

	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// Raw and byte string literals (PRD p3-06), type-checking side.
//
// The lexer decides that `b"..."`/`br"..."` are bytes and `r"..."` is raw text;
// pkg/sema turns a byte string into the `[u8; N]` array it denotes and refuses
// to let it stand where *text* is required. Two things are pinned here:
//
//   - the type is a fixed-size byte array whose length is the literal's, so
//     `[u8; 3]` accepts `b"GET"` and `[i32; 3]` does not, and the `&[u8]` view
//     is the ordinary `[..]` slice;
//   - E-BYTES-TYPE is reported at every position where the checker knows the
//     target type is text - a `let` annotation, an assignment, a `return`, a
//     struct-literal field and a call argument - exactly once per position, with
//     the message naming the rule and the concrete byte type instead of the two
//     types.
//
// The integration fixtures tests/integration/test_byte_string_* exercise the
// same five positions through the real binary; these tests keep the checker's
// own contract independent of the harness's text matching.

// hasBytesCode reports whether the bag contains an error with this code.
func hasBytesCode(bag *diagnostics.Bag, code diagnostics.Code) bool {
	for _, d := range bag.Errors() {
		if d.Code == code {
			return true
		}
	}
	return false
}

// TestByteStringIsAFixedSizeByteArray pins the type a byte string denotes: an
// array of `u8` whose length is the number of bytes lexed. `[u8; 3]` is the same
// type, `[i32; 3]` is not, and the `[..]` view is what a `&[u8]` parameter takes.
func TestByteStringIsAFixedSizeByteArray(t *testing.T) {
	ok := []struct {
		name string
		src  string
	}{
		{"array annotation matches the literal length", `fn main() { let b: [u8; 3] = b"GET"; println(len(b)) }`},
		{"escaped bytes count once each", `fn main() { let b: [u8; 3] = b"\xFF\x00\x7F"; println(len(b)) }`},
		{"raw byte string length is its source length", `fn main() { let b: [u8; 4] = br"\x41"; println(len(b)) }`},
		{"slice view is a &[u8]", `fn take(b: &[u8]) -> i32 { return len(b) } fn main() { println(take(b"GET"[..])) }`},
		{"empty byte string is [u8; 0]", `fn main() { let b: [u8; 0] = b""; println(len(b)) }`},
	}
	for _, tc := range ok {
		t.Run(tc.name, func(t *testing.T) {
			_, bag := analyze(t, tc.src)
			requireNoErrors(t, bag)
		})
	}

	// An array of another element type is an ordinary assignment mismatch: the
	// byte string's element type is fixed by its spelling, so it cannot widen to
	// i32 the way `[1, 300]` does.
	_, bag := analyze(t, `fn main() { let b: [i32; 3] = b"GET"; println(len(b)) }`)
	requireErrorContaining(t, bag, "cannot assign [u8; 3] to [i32; 3]")
	if hasBytesCode(bag, diagnostics.EBytesType) {
		t.Fatalf("a bytes-to-bytes mismatch is not E-BYTES-TYPE: %v", bag.All())
	}
}

// TestByteStringWhereTextIsRequired pins E-BYTES-TYPE at every position the
// checker knows the target type is text. The rule is about *why* the value does
// not fit, so each position reports the rule and not a bare type mismatch; the
// error count assertion is what keeps a position from reporting both.
func TestByteStringWhereTextIsRequired(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want string
	}{
		{
			"let annotation",
			`fn main() { let s: &str = b"GET" }`,
			"a byte string is bytes, not text: it cannot be used where &str is required; use a string literal for text or [u8; 3] for the bytes",
		},
		{
			"String annotation",
			`fn main() { let s: String = b"GET" }`,
			"a byte string is bytes, not text: it cannot be used where String is required; use a string literal for text or [u8; 3] for the bytes",
		},
		{
			"assignment to an existing text binding",
			`fn main() { let mut s = "x"; s = b"GET"; println(s) }`,
			"a byte string is bytes, not text: it cannot be used where &str is required",
		},
		{
			"return from a text function",
			`fn f() -> &str { return b"GET" } fn main() { println(f()) }`,
			"a byte string is bytes, not text: it cannot be used where &str is required",
		},
		{
			"trailing expression of a text function",
			`fn f() -> &str { b"GET" } fn main() { println(f()) }`,
			"a byte string is bytes, not text: it cannot be used where &str is required",
		},
		{
			"struct field of text type",
			`struct S { name: &str } fn main() { let s = S { name: b"GET" }; println(s.name) }`,
			"a byte string is bytes, not text: it cannot be used where &str is required",
		},
		{
			"call argument of text type",
			`fn t(s: &str) -> i32 { return len(s) } fn main() { println(t(b"GET")) }`,
			"a byte string is bytes, not text: it cannot be used where &str is required",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, bag := analyze(t, tc.src)
			requireErrorContaining(t, bag, tc.want)
			if !hasBytesCode(bag, diagnostics.EBytesType) {
				t.Fatalf("expected %s, got: %v", diagnostics.EBytesType, bag.All())
			}
			if got := len(bag.Errors()); got != 1 {
				t.Fatalf("got %d error(s), want exactly 1 (the rule must not cascade): %v", got, bag.All())
			}
		})
	}
}

// TestByteStringInBytesPositionIsAccepted is the control for the test above: the
// same literal is fine wherever bytes are wanted, so the rule cannot be "a byte
// string is always wrong". It covers the array position, the `&[u8]` view
// position and a `u8` element read.
func TestByteStringInBytesPositionIsAccepted(t *testing.T) {
	src := `
fn take(b: &[u8]) -> i32 { return len(b) }
fn main() {
    let owned: [u8; 3] = b"GET"
    let view: &[u8] = owned[..]
    println(take(view))
    println(owned[0])
    println(len(br"a\tb"))
}
`
	_, bag := analyze(t, src)
	requireNoErrors(t, bag)
}

// TestBytesTypeIsAboutTheLiteralNotTheArray pins the boundary of the rule: once
// the literal has been bound, the value is an ordinary `[u8; N]` and the origin
// is not carried any further, so a later assignment reports the ordinary
// assignment mismatch (E-TYPE-014) rather than claiming the *use* was a byte
// string. That is deliberate - the marker exists to explain a literal, not to
// make every array of bytes suspect - and this test fixes the day the behaviour
// changes.
func TestBytesTypeIsAboutTheLiteralNotTheArray(t *testing.T) {
	_, bag := analyze(t, `fn main() { let a = b"GET"; let s: &str = a; println(s) }`)
	if !bag.HasErrors() {
		t.Fatal("expected an error assigning a [u8; 3] to a &str")
	}
	if hasBytesCode(bag, diagnostics.EBytesType) {
		t.Fatalf("an array bound first is not a byte string literal any more: %v", bag.All())
	}
	requireErrorContaining(t, bag, "cannot assign [u8; 3] to &str")
}
