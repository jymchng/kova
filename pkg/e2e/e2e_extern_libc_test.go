// IR-level checks for `extern "C" fn` declarations, the substrate a Kova
// program needs to reach libc without the C runtime.
//
// The end-to-end proof is tests/integration/test_extern_libc.kova, which links
// with no runtime/kova.c and prints through libc. That fixture is slow (it
// builds and runs a binary), so the properties it depends on are pinned here as
// well, where a regression names the exact IR text that is wrong:
//
//   - the declaration keeps its C symbol, so libc's `write` is `@write` and not
//     a mangled `@kova___write`;
//   - a declaration the emitter already makes is not repeated, because LLVM
//     rejects a second `declare` of one symbol and refused to compile a program
//     that declared `putchar` itself;
//   - pointer/integer casts are ptrtoint and inttoptr, which is how a program
//     tests an allocation against zero.
package e2e

import (
	"strings"
	"testing"
)

// TestExternKeepsItsCSymbol pins the symbol name. Mangling an extern
// declaration made every libc call an undefined reference to a symbol the
// source never wrote.
func TestExternKeepsItsCSymbol(t *testing.T) {
	r := CompileOK(t, `
extern "C" fn write(fd: i32, buf: *u8, n: usize) -> isize;

fn main() {
    let p: *u8 = 0 as *u8;
    write(1, p, 0 as usize);
}
`, true)

	for _, want := range []string{
		"declare i64 @write(i32, i8*, i64)",
		"call i64 @write(i32 1,",
	} {
		if !strings.Contains(r.LLVMIR, want) {
			t.Errorf("expected %q in the emitted IR:\n%s", want, r.LLVMIR)
		}
	}
	// The mangled spelling is the bug: `mangleLLVM` names every Kova function
	// `kova_<module>_<name>`, and applied to an extern declaration it names a
	// symbol nothing implements.
	if strings.Contains(r.LLVMIR, "@kova___write") || strings.Contains(r.LLVMIR, "kova_nova_write") {
		t.Errorf("the extern declaration was mangled:\n%s", r.LLVMIR)
	}
}

// TestExternDuplicateDeclarationIsEmittedOnce is the regression for the build
// failure the fixture hit: the emitter declares `putchar` for its own use, and a
// program that declares it too produced two `declare i32 @putchar(i32)` lines,
// which llc rejects with "invalid redefinition of function 'putchar'".
func TestExternDuplicateDeclarationIsEmittedOnce(t *testing.T) {
	r := CompileOK(t, `
extern "C" fn putchar(c: i32) -> i32;
extern "C" fn malloc(n: usize) -> *u8;

fn main() {
    putchar(65);
}
`, true)

	if n := strings.Count(r.LLVMIR, "declare i32 @putchar(i32)"); n != 1 {
		t.Errorf("putchar is declared %d times, want exactly 1:\n%s", n, r.LLVMIR)
	}
	if n := strings.Count(r.LLVMIR, "declare i8* @malloc(i64)"); n != 1 {
		t.Errorf("malloc is declared %d times, want exactly 1:\n%s", n, r.LLVMIR)
	}
	if !strings.Contains(r.LLVMIR, "call i32 @putchar(i32 65)") {
		t.Errorf("expected the call to reach @putchar:\n%s", r.LLVMIR)
	}
}

// TestExternConflictingDeclarationIsReported covers the other half of the
// dedupe rule: a declaration that disagrees with the one already emitted is
// dropped and noted, rather than silently reinterpreting the symbol.
func TestExternConflictingDeclarationIsReported(t *testing.T) {
	r := CompileOK(t, `
extern "C" fn malloc(n: i32) -> *u8;

fn main() {
    let p: *u8 = 0 as *u8;
}
`, true)

	if !strings.Contains(r.LLVMIR, "skipped duplicate declaration of @malloc") {
		t.Errorf("expected the conflicting declaration to be reported:\n%s", r.LLVMIR)
	}
	if n := countDeclLines(r.LLVMIR, "declare i8* @malloc("); n != 1 {
		t.Errorf("malloc is declared %d times, want exactly 1:\n%s", n, r.LLVMIR)
	}
}

// TestPointerIntegerCastsArePtrToIntAndIntToPtr pins the conversions a libc
// program needs: `p as usize` to test an allocation against zero, and
// `0 as *u8` for the "no hint" address mmap takes. Both used to pass the value
// through unchanged, so the IR stored a `ptr` into an `i64` slot and llc
// refused the module.
func TestPointerIntegerCastsArePtrToIntAndIntToPtr(t *testing.T) {
	r := CompileOK(t, `
fn main() {
    let p: *u8 = 0 as *u8;
    let addr = p as usize;
    if addr == 0 as usize {
        let q: *u8 = addr as *u8;
    }
}
`, true)

	for _, want := range []string{"inttoptr i64", "ptrtoint i8*"} {
		if !strings.Contains(r.LLVMIR, want) {
			t.Errorf("expected %q in the emitted IR:\n%s", want, r.LLVMIR)
		}
	}
}

// TestLibcOnlyProgramHasNoKovaRuntimeCalls is the property the whole goal turns
// on: a program whose outside calls are all extern libc declarations emits no
// reference to a `kova_*` symbol, so it links with no runtime/kova.c. The value
// declarations in the header are ignored - only calls matter.
func TestLibcOnlyProgramHasNoKovaRuntimeCalls(t *testing.T) {
	r := CompileOK(t, `
extern "C" fn write(fd: i32, buf: *u8, n: usize) -> isize;
extern "C" fn malloc(n: usize) -> *u8;
extern "C" fn free(p: *u8);

fn main() {
    let p: *u8 = malloc(8 as usize);
    write(1, p, 0 as usize);
    free(p);
}
`, true)

	for _, line := range strings.Split(r.LLVMIR, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "declare ") || strings.HasPrefix(trimmed, ";") {
			continue
		}
		if strings.Contains(trimmed, "@kova_") {
			t.Errorf("a libc-only program must not reference a kova_* symbol, found: %s", trimmed)
		}
	}
}

// countDeclLines counts real `declare` lines, ignoring the comment that reports
// a skipped duplicate (whose text contains the declaration it skipped).
func countDeclLines(ir, prefix string) int {
	n := 0
	for _, line := range strings.Split(ir, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "declare ") && strings.HasPrefix(strings.TrimSpace(line), prefix) {
			n++
		}
	}
	return n
}
