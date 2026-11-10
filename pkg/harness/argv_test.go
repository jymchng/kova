// The executable half of the command-line argument built-ins.
//
// pkg/e2e/e2e_argv_test.go pins the shape of the emitted module; this test pins
// what a person actually observes: a real `kova` binary runs a real program with
// real arguments, and `arg_count()`/`arg(i)` report the bytes the kernel handed
// the process, in order, with the program's own name at index 0.
//
// It has to build the CLI and run a program, because the arguments only exist at
// run time: no IR-level assertion can tell whether the `@main` wrapper's argc and
// argv are the process's, or whether the saved pointer outlives the call that
// saved it.
package harness

import (
	"path/filepath"
	"strings"
	"testing"
)

// argvProg prints the argument count, then every argument, then a deliberate
// out-of-range index. `arg(1000)` must render as the empty string rather than
// reading past the end of argv - the runtime guards the index instead of
// trusting the caller.
const argvProg = `fn main() {
    println(arg_count())
    let mut i: usize = 0
    while i < arg_count() {
        println(arg(i))
        i = i + 1
    }
    println("[" + arg(1000) + "]")
}
`

// TestProgramReadsItsCommandLineArguments runs a compiled program with two
// arguments - one of them containing a space, so a driver that re-splits the
// command line instead of passing the words through cannot pass this test - and
// checks the exact output.
func TestProgramReadsItsCommandLineArguments(t *testing.T) {
	requireTool(t, "go", "gcc", "llc-19")
	if testing.Short() {
		t.Skip("CLI build test skipped in -short mode")
	}

	root := t.TempDir()
	bin := filepath.Join(root, "kova")
	// The baked-in root is what lets the binary find std/ from a foreign
	// working directory; the program needs std/runtime/args.kova.
	buildCLI(t, bin, true)

	work := filepath.Join(root, "work")
	mustWrite(t, filepath.Join(work, "argv.kova"), argvProg)

	out, err := runIn(t, work, cleanEnv(), bin, "run", "argv.kova", "alpha", "two words")
	if err != nil {
		t.Fatalf("kova run with arguments failed: %v\n%s", err, out)
	}

	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	if len(lines) != 5 {
		t.Fatalf("expected 5 lines of output, got %d:\n%s", len(lines), out)
	}
	if lines[0] != "3" {
		t.Errorf("arg_count() = %q, want \"3\" (the program's own name plus two arguments)", lines[0])
	}
	// Index 0 is the program's own name. `kova run` runs a temporary
	// executable, so the exact path is not pinned - only that it is not empty
	// and is not one of the arguments.
	if lines[1] == "" {
		t.Errorf("arg(0) is empty; index 0 must be the program's own name")
	}
	if lines[1] == "alpha" || lines[1] == "two words" {
		t.Errorf("arg(0) = %q, but index 0 must be the program's own name", lines[1])
	}
	if lines[2] != "alpha" {
		t.Errorf("arg(1) = %q, want \"alpha\"", lines[2])
	}
	// The space survives: the argument is one word, not two.
	if lines[3] != "two words" {
		t.Errorf("arg(2) = %q, want \"two words\"", lines[3])
	}
	if lines[4] != "[]" {
		t.Errorf("arg(1000) rendered %q, want \"[]\": an out-of-range index yields the empty string", lines[4])
	}
}
