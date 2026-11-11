package e2e

import (
	"regexp"
	"strings"
	"testing"
)

// The stream a print call writes to, at the IR level.
//
// `print`/`println` write fd 1 and `eprint`/`eprintln` write fd 2 - for every
// type, not just for text. printArg took a `stream` argument and honoured it in
// the string case only, so the integer, float, bool and char cases called
// `kova_print_int`/`_float`/`_bool`/`_char`/`_u64` no matter which builtin was
// being lowered. `eprint(2.5)` therefore put its digits on stdout and only the
// newline that followed on stderr:
//
//	fn main() { eprint(2.5); eprintln("") }
//
//	$ prog >out.txt 2>err.txt
//	out.txt: 2.5
//	err.txt: "\n"
//
// while spec/10 documents `eprint(args...)` as "writes to stderr". A merged
// capture cannot see this - the bytes and their order are identical either way -
// which is why the executable half is tests/integration/test_eprint_streams,
// whose `.stderr` file the harness compares against stderr alone. That test
// needs the whole toolchain; this one reads the module the emitter produced and
// says which descriptor each call names, so a regression is reported as a
// routing change rather than as a diff of two files.

// printCallRe matches every call the emitter makes to a print-family helper.
// The `_print`/`_eprint` distinction is in the symbol name, which is the whole
// point: the runtime defines both spellings for every printable type
// (std/runtime/format.kova), so the emitter's choice of symbol is the only thing
// that decides where the bytes go.
var printCallRe = regexp.MustCompile(`call void @(kova_(?:eprint|print)_[a-z0-9_]+)\(`)

// printSinks returns the print-family symbols the function body calls, in call
// order. Nothing else in the body is interesting here, and skipping the rest is
// what makes the expectation below readable.
func printSinks(body string) []string {
	var out []string
	for _, m := range printCallRe.FindAllStringSubmatch(body, -1) {
		out = append(out, strings.TrimPrefix(m[1], "kova_"))
	}
	return out
}

// TestEprintRoutesEveryTypeToStderr is the routing assertion: for each printable
// type the same value is sent to both builtins, and the symbols must alternate
// print/eprint per type. A case that ignores the stream collapses into two
// identical entries, which is exactly the defect.
func TestEprintRoutesEveryTypeToStderr(t *testing.T) {
	r := CompileOK(t, `
fn main() {
    let u: u64 = 7u64
    print(1)
    eprint(1)
    print(2.5)
    eprint(2.5)
    print(u)
    eprint(u)
    print(true)
    eprint(true)
    print('c')
    eprint('c')
    print("s")
    eprint("s")
}
`, true)
	body := functionBody(t, r.LLVMIR, "i32 @__kova_main()")
	want := []string{
		"print_int", "eprint_int",
		"print_float", "eprint_float",
		"print_u64", "eprint_u64",
		"print_bool", "eprint_bool",
		"print_char", "eprint_char",
		"print_str", "eprint_str",
	}
	got := printSinks(body)
	if len(got) != len(want) {
		t.Fatalf("expected %d print calls (one to each stream for each of the six printable types), got %d:\n%s\n%s",
			len(want), len(got), strings.Join(got, " "), body)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("print call %d is %s, want %s: the stream is chosen per call, not per type, so "+
				"`eprint` of a non-text value must use the stderr helper (std/runtime/format.kova)",
				i+1, got[i], want[i])
		}
	}
}

// TestEprintOnlyProgramWritesNothingToStdout states the consequence a user
// relies on: a program whose only output is diagnostics leaves stdout empty, so
// its data can be piped. The routing is complete here - not one stdout helper is
// named, for any type.
func TestEprintOnlyProgramWritesNothingToStdout(t *testing.T) {
	r := CompileOK(t, `
fn main() {
    let h: f16 = 2.5 as f16
    eprintln(7)
    eprintln(2.5)
    eprintln(1.5f32)
    eprintln(h)
    eprintln(true)
    eprintln('c')
    eprintln("boom")
}
`, true)
	body := functionBody(t, r.LLVMIR, "i32 @__kova_main()")
	for _, sink := range printSinks(body) {
		if strings.HasPrefix(sink, "print_") {
			t.Errorf("an eprint-only program called the stdout helper %s, so a diagnostic would "+
				"land on stdout and mix with the program's data:\n%s", sink, body)
		}
	}
	if !strings.Contains(body, "kova_eprint_float") || !strings.Contains(body, "fpext half") {
		t.Errorf("the f16 diagnostic did not reach the stderr float helper widened to double:\n%s", body)
	}
}

// TestPrintlnAndEprintlnNewlinesFollowTheirStream pins the other half: the
// newline belongs to the same descriptor as the arguments. `println` writes it
// with kova_print_char(10); `eprintln` writes it with kova_eprint_str, which is
// the one-byte @.nl global, so there is no path where a stderr argument gets a
// stdout newline.
func TestPrintlnAndEprintlnNewlinesFollowTheirStream(t *testing.T) {
	r := CompileOK(t, `
fn main() {
    println(9)
    eprintln(9)
}
`, true)
	body := functionBody(t, r.LLVMIR, "i32 @__kova_main()")
	want := []string{
		"print_int", "print_char", // println(9): digits, then the newline on fd 1
		"eprint_int", "eprint_str", // eprintln(9): digits, then @.nl on fd 2
	}
	got := printSinks(body)
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("println/eprintln emitted %q, want %q\n%s", got, want, body)
	}
	if !strings.Contains(body, "call void @kova_print_char(i32 10)") {
		t.Errorf("println no longer writes its newline as kova_print_char(10):\n%s", body)
	}
}
