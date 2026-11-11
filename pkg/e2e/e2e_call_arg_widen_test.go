package e2e

import (
	"regexp"
	"strings"
	"testing"
)

// Call arguments are widened to the parameter's type, at the IR level.
//
// An implicit integer widening in argument position (`take(x.o)` where `o: u8`
// and `take(n: i64)`) is accepted by the checker but left the argument at its
// own width, so the module contained a call that passed an `i8` to a function
// defined with an `i64` parameter:
//
//	%fld.10 = extractvalue {i64, i8, i64} %ld.9, 1
//	%call.11 = call i64 @kova___take(i8 %fld.10)
//	define i64 @kova___take(i64 %arg.0)
//
// llc kept it, and the callee read the register's undefined upper bytes: a
// stored 0 came back as 2467710464. Printing the same field was correct, so
// the defect was invisible to every test that printed a narrow value directly.
//
// The executable half is tests/integration/test_field_widen_arg.kova.

// callArgTypes returns, for each call to name, the type spellings of its
// arguments as the module writes them.
func callArgTypes(t *testing.T, ir, name string) [][]string {
	t.Helper()
	re := regexp.MustCompile(`call [^@]*@` + regexp.QuoteMeta(name) + `\(([^)]*)\)`)
	var out [][]string
	for _, m := range re.FindAllStringSubmatch(ir, -1) {
		args := strings.TrimSpace(m[1])
		if args == "" {
			out = append(out, nil)
			continue
		}
		var tys []string
		for _, part := range strings.Split(args, ",") {
			part = strings.TrimSpace(part)
			// "<type> <value>": the type is everything before the last space.
			if i := strings.LastIndex(part, " "); i > 0 {
				tys = append(tys, part[:i])
			}
		}
		out = append(out, tys)
	}
	return out
}

// TestCallArgumentsAreWidenedToTheParameter pins the conversion itself: the
// argument is extended from the field's width to the parameter's width, with
// `zext` for an unsigned source and `sext` for a signed one, and the call then
// passes the wider value.
func TestCallArgumentsAreWidenedToTheParameter(t *testing.T) {
	r := CompileOK(t, `
struct Narrow { u8f: u8, i8f: i8, u16f: u16 }
fn take(n: i64) -> i64 { return n }
fn main() {
    let s = Narrow { u8f: 0u8, i8f: 0i8 - 2i8, u16f: 65535u16 }
    println(take(s.u8f))
    println(take(s.i8f))
    println(take(s.u16f))
}
`, true)

	for _, want := range []string{
		"zext i8",  // u8 -> i64
		"sext i8",  // i8 -> i64
		"zext i16", // u16 -> i64
	} {
		if !strings.Contains(r.LLVMIR, want) {
			t.Errorf("the module has no %q: the narrow argument was not extended to the parameter's width", want)
		}
	}

	// The call itself must pass i64, never the field's own width. This is the
	// assertion that fails on the old lowering: it emitted
	// `call i64 @kova___take(i8 %fld.10)`.
	for _, tys := range callArgTypes(t, r.LLVMIR, "kova___take") {
		if len(tys) != 1 {
			t.Fatalf("call to kova___take has %d argument types, want 1: %v", len(tys), tys)
		}
		if tys[0] != "i64" {
			t.Errorf("call to kova___take passes %s, want i64: the argument was emitted at its own width", tys[0])
		}
	}
	if len(callArgTypes(t, r.LLVMIR, "kova___take")) != 3 {
		t.Errorf("expected three calls to kova___take in the module")
	}
}

// TestCallArgumentWideningLeavesExactTypesAlone pins the other side: an
// argument whose type already matches the parameter must not gain a redundant
// conversion, or every call in every program would grow one.
func TestCallArgumentWideningLeavesExactTypesAlone(t *testing.T) {
	r := CompileOK(t, `
fn take(n: i32) -> i32 { return n }
fn main() {
    let x: i32 = 7
    println(take(x))
    println(take(9))
}
`, false)

	for _, want := range []string{"zext i32", "sext i32"} {
		if strings.Contains(r.LLVMIR, want) {
			t.Errorf("the module contains %q for an i32 argument passed to an i32 parameter", want)
		}
	}
	for _, tys := range callArgTypes(t, r.LLVMIR, "kova___take") {
		if len(tys) == 1 && tys[0] != "i32" {
			t.Errorf("call to kova___take passes %s, want i32", tys[0])
		}
	}
}
