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

// TestLibcOnlyProgramHasNoUndefinedKovaSymbols is the property the whole goal
// turns on: a program whose outside calls are all extern libc declarations
// leaves no Kova symbol undefined, so its object links with no runtime/kova.c.
//
// The check is "undefined", not "absent": a program's own functions are named
// `kova_<module>_<name>` too (`kova___emit` for a root-module `fn emit`), so a
// prefix test would fail a perfectly good program and prove nothing. What must
// not happen is a *reference* to a `kova_*` symbol that this module does not
// define - that is exactly the undefined reference the linker would report.
func TestLibcOnlyProgramHasNoUndefinedKovaSymbols(t *testing.T) {
	r := CompileOK(t, `
extern "C" fn write(fd: i32, buf: *u8, n: usize) -> isize;
extern "C" fn malloc(n: usize) -> *u8;
extern "C" fn free(p: *u8);

// A helper function: it is itself emitted as kova___emit, which is why the test
// cannot simply forbid the kova_ prefix.
fn emit(p: *u8, n: usize) {
    write(1, p, n);
}

fn main() {
    let p: *u8 = malloc(8 as usize);
    emit(p, 0 as usize);
    free(p);
}
`, true)

	defined := map[string]bool{}
	referenced := map[string]bool{}
	for _, line := range strings.Split(r.LLVMIR, "\n") {
		trimmed := strings.TrimSpace(line)
		if name, ok := symbolAfter(trimmed, "define "); ok {
			defined[name] = true
		}
		// A call is written `%call.9 = call i64 @write(...)`, so the keyword
		// is not at the start of the line.
		if idx := strings.Index(trimmed, "call "); idx >= 0 {
			if name, ok := symbolAfter(trimmed[idx:], "call "); ok {
				referenced[name] = true
			}
		}
	}
	if !referenced["write"] {
		t.Fatalf("expected a call to the libc symbol @write:\n%s", r.LLVMIR)
	}
	for name := range referenced {
		if !strings.HasPrefix(name, "kova_") || defined[name] {
			continue
		}
		t.Errorf("the libc-only program references @%s, which it does not define: "+
			"linking without runtime/kova.c would fail", name)
	}
}

// symbolAfter returns the @symbol named by an IR line, if the line begins with
// the given prefix and precedes its symbol with `@`.
func symbolAfter(line, prefix string) (string, bool) {
	if !strings.HasPrefix(line, prefix) {
		return "", false
	}
	at := strings.IndexByte(line, '@')
	if at < 0 {
		return "", false
	}
	rest := line[at+1:]
	end := strings.IndexAny(rest, " (,\t")
	if end < 0 {
		return rest, true
	}
	return rest[:end], true
}

// countDeclLines counts real `declare` lines, ignoring the comment that reports
// a skipped duplicate (whose text contains the declaration it skipped).
func countDeclLines(ir, prefix string) int {
	n := 0
	for _, line := range strings.Split(ir, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "declare ") && strings.HasPrefix(trimmed, prefix) {
			n++
		}
	}
	return n
}
