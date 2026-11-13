package sema

import (
	"fmt"
	"testing"

	"github.com/kova/kova-compiler/pkg/diagnostics"
)

// Tests for the `as` rule (E-TYPE-045).
//
// A cast used to be resolved and nothing else: `expr as T` simply had type T,
// whatever the operand was (chapter 03 section 8.5 said so). The backend has a
// closed conversion matrix - numbers in every direction, addresses to
// addresses, addresses to and from integers - and passes every other pair
// through unchanged, so the checker accepted programs llc could not compile:
//
//	let c: char = "x" as char
//	// llc: '%sval2.4' defined with type '{ ptr, i64 }' but expected 'i32'
//	let c: char = true as char
//	// llc: constant expression type mismatch: got type 'i1' but expected 'i32'
//
// and `() as char` compiled and printed a replacement character read from an
// uninitialised slot. The rule is the backend's matrix, so these tests pin both
// halves: every pair the backend converts still checks, and every pair it does
// not is reported once, at the cast, naming the source type, the target type and
// the set a cast accepts.

// castProbe is a program prefix that declares one value of each awkward type,
// so a case can cast any of them by name.
const castProbe = `struct S { n: i32 }
extern "C" fn malloc(n: usize) -> *u8;
fn mk() -> String { let s: String = "x"; return s }
fn main() {
    let p: *u8 = malloc(8)
    let mut v: Vec[i32] = Vec::new[i32]()
    v.push(1)
    let n: i32 = 5
    let r: &i32 = &n
    let s: String = mk()
    let t: (i32, i32) = (1, 2)
    let b: bool = true
    %s
}
`

func castSrc(body string) string { return fmt.Sprintf(castProbe, body) }

// TestCastToCharAcceptsEveryNumber pins the target of the goal: a cast to
// `char` takes an integer of any width, a `char` or a float, and nothing else.
func TestCastToCharAcceptsEveryNumber(t *testing.T) {
	ok := []string{
		`let c: char = 65 as char; println(c)`,
		`let c: char = 65u8 as char; println(c)`,
		`let c: char = 65i8 as char; println(c)`,
		`let c: char = 65u16 as char; println(c)`,
		`let c: char = 65i16 as char; println(c)`,
		`let c: char = 65u32 as char; println(c)`,
		`let c: char = 65i32 as char; println(c)`,
		`let c: char = 65u64 as char; println(c)`,
		`let c: char = 65i64 as char; println(c)`,
		`let c: char = 65usize as char; println(c)`,
		`let c: char = 65isize as char; println(c)`,
		`let c: char = 'A' as char; println(c)`,
		`let f: f16 = 65.0 as f16; let c: char = f as char; println(c)`,
		`let f: f32 = 65.5 as f32; let c: char = f as char; println(c)`,
		`let f: f64 = 65.5 as f64; let c: char = f as char; println(c)`,
		`let c: char = (n as u8) as char; println(c)`,
	}
	for _, body := range ok {
		t.Run(body, func(t *testing.T) {
			_, bag := analyze(t, castSrc(body))
			requireNoErrors(t, bag)
		})
	}
}

// TestCastToCharRejectsEverythingElse is the negative half, one case per kind
// of operand that has no conversion to a char.
func TestCastToCharRejectsEverythingElse(t *testing.T) {
	bad := []struct {
		name string
		body string
		want []string
	}{
		{
			// The measured case: the store of a two-word slice into the i32
			// slot of the char.
			name: "string literal",
			body: `let c: char = "x" as char; println(c)`,
			want: []string{"cannot cast &str to char", "an integer of any width, a `char` or a float", "&str is a string"},
		},
		{
			name: "owned String",
			body: `let c: char = s as char; println(c)`,
			want: []string{"cannot cast String to char", "String is a string"},
		},
		{
			// The second measured case: an i1 stored where an i32 is expected.
			name: "bool",
			body: `let c: char = b as char; println(c)`,
			want: []string{"cannot cast bool to char", "bool is a boolean"},
		},
		{
			// This one used to compile and print U+FFFD.
			name: "unit",
			body: `let c: char = () as char; println(c)`,
			want: []string{"cannot cast () to char", "() is the unit value"},
		},
		{
			name: "struct",
			body: `let c: char = S { n: 1 } as char; println(c)`,
			want: []string{"cannot cast S to char", "S is an aggregate value"},
		},
		{
			name: "Vec",
			body: `let c: char = v as char; println(c)`,
			want: []string{"cannot cast Vec<i32> to char", "is an aggregate value"},
		},
		{
			name: "tuple",
			body: `let c: char = t as char; println(c)`,
			want: []string{"cannot cast (i32, i32) to char", "is an aggregate value"},
		},
		{
			name: "pointer",
			body: `let c: char = p as char; println(c)`,
			want: []string{"cannot cast *u8 to char", "*u8 is an address"},
		},
		{
			name: "reference",
			body: `let c: char = r as char; println(c)`,
			want: []string{"cannot cast &i32 to char", "&i32 is an address"},
		},
	}
	for _, tc := range bad {
		t.Run(tc.name, func(t *testing.T) {
			_, bag := analyze(t, castSrc(tc.body))
			requireErrorCode(t, bag, diagnostics.EType045)
			for _, w := range tc.want {
				requireErrorContaining(t, bag, w)
			}
			// One diagnostic, at the cast: the annotation and the println must
			// not report the consequences of the type the cast declares.
			if n := len(bag.Errors()); n != 1 {
				t.Fatalf("expected exactly 1 error for one rejected cast, got %d: %v", n, bag.Errors())
			}
		})
	}
}

// TestCastRejectsAnUnusableTarget: the other side of the same rule. `String`
// is not a type a cast can produce, and neither is a struct.
func TestCastRejectsAnUnusableTarget(t *testing.T) {
	for _, body := range []string{
		`let x: String = 65 as String; println(x.len_bytes())`,
		`let x: S = 1 as S; println(x.n)`,
		`let x: bool = 1 as bool; println(x)`,
	} {
		t.Run(body, func(t *testing.T) {
			_, bag := analyze(t, castSrc(body))
			requireErrorCode(t, bag, diagnostics.EType045)
			requireErrorContaining(t, bag, "a cast target must be a number")
			if n := len(bag.Errors()); n != 1 {
				t.Fatalf("expected exactly 1 error for one rejected cast, got %d: %v", n, bag.Errors())
			}
		})
	}
}

// TestCastKeepsTheConversionsTheRuntimeNeeds: the address conversions are what
// a libc-only runtime is written with (a malloc result compared against zero, a
// block of bytes reinterpreted as a typed header), and the numeric ones are
// what every arithmetic cast is. None of them may become an error.
func TestCastKeepsTheConversionsTheRuntimeNeeds(t *testing.T) {
	ok := []string{
		`let a: usize = p as usize; println(a != 0)`,
		`let a: i64 = p as i64; println(a != 0)`,
		`let q: *u8 = 0 as *u8; println(q as usize)`,
		`let h: *i32 = p as *i32; println(h as usize)`,
		`let w: &u8 = p as &u8; println(w as usize)`,
		// A reference is an address for conversion purposes, exactly like a
		// raw pointer: isAddressType in pkg/codegen/llvm covers TypeRef, and
		// castClassOf here puts both in one castAddress class. Without the
		// backend half every one of these passed `check` and then reached llc
		// as an unconverted `ptr` ("'%ld.4' defined with type 'ptr' but
		// expected 'i32'" on `store i32 %ld.4, i32* %v.3`), so the pair must
		// stay accepted *and* stay converted.
		`let a: usize = r as usize; println(a != 0)`,
		`let a: i64 = r as i64; println(a)`,
		`let a: i32 = r as i32; println(a)`,
		`let a: u8 = r as u8; println(a)`,
		`let rd: &i32 = n as &i32; println(rd as usize)`,
		`let rp: *u8 = r as *u8; println(rp as usize)`,
		`let rr: &i32 = r as &i32; println(rr as usize)`,
		`let f: f64 = 65u8 as f64; println(f)`,
		`let i: i32 = 1.5 as i32; println(i)`,
		`let u: u8 = 65u16 as u8; println(u)`,
		`let g: f32 = 1.5 as f32; println(g)`,
		`let h: f16 = 1.5 as f16; println(h)`,
	}
	for _, body := range ok {
		t.Run(body, func(t *testing.T) {
			_, bag := analyze(t, castSrc(body))
			requireNoErrors(t, bag)
		})
	}
}
