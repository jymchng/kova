package e2e

// The command-line argument built-ins: `arg_count()` and `arg(i)`.
//
// A Kova `main` takes no parameters, so the arguments have to reach the program
// some other way: the emitter writes the platform entry point as
//
//	define i32 @main(i32 %argc, i8** %argv)
//	  call void @kova_set_args(i32 %argc, i8** %argv)
//	  %r = call i32 @__kova_main()
//
// and the functions it calls are ordinary Kova source in std/runtime/args.kova,
// compiled into the same module as everything else. That shape is the point of
// the feature: a language whose entry point has to spell `argc, argv` to read
// its own arguments makes every beginner's first program carry two parameters
// it does not use.
//
// These tests are the IR half: the wrapper's signature and the call it makes,
// the definitions the runtime supplies, and the lowering of the two built-ins.
// The executable half is pkg/harness/argv_test.go, which runs a real binary with
// real arguments; tests/integration/test_if_value_dyn_trait.kova is the fixture
// that caught the name collision described in
// TestUserDeclarationWinsOverArgBuiltin.

import (
	"strings"
	"testing"
)

// TestArgvBuiltinsAreLoweredToRuntimeCalls checks both ends of the feature in
// one module: the `@main` wrapper has to take argc/argv and hand them over
// before user code runs, and the two built-ins have to become calls to Kova
// functions that are *defined* here (not `declare`d - llc rejects a symbol that
// is both declared and defined in one module).
func TestArgvBuiltinsAreLoweredToRuntimeCalls(t *testing.T) {
	res := CompileOK(t, `
fn main() {
    let n: usize = arg_count()
    println(n)
    println(arg(0))
}
`, true)

	ir := res.LLVMIR
	for _, want := range []string{
		// The platform entry point carries the arguments; user `main` does not.
		"define i32 @main(i32 %argc, i8** %argv) {",
		"call void @kova_set_args(i32 %argc, i8** %argv)",
		// arg_count() -> usize lowers to a call returning i64.
		"call i64 @kova_arg_count()",
		// arg(i) -> String lowers to the pair-returning call plus a String
		// built from the two halves, so the result is reference counted like
		// any other String.
		"call { i8*, i64 } @kova_arg(i64",
	} {
		if !strings.Contains(ir, want) {
			t.Errorf("emitted IR is missing %q", want)
		}
	}

	// The runtime side: std/runtime/args.kova is Kova source compiled into the
	// program, so the module defines these rather than declaring them.
	for _, def := range []string{
		"define void @kova_set_args(i32 %arg.0, i8** %arg.1) {",
		"define i64 @kova_arg_count() {",
		"define {i8*, i64} @kova_arg(i64 %arg.0) {",
	} {
		if !strings.Contains(ir, def) {
			t.Errorf("std/runtime/args.kova did not contribute %q to the module", def)
		}
	}
	for _, decl := range []string{
		"declare void @kova_set_args",
		"declare i64 @kova_arg_count",
		"declare {i8*, i64} @kova_arg(",
	} {
		if strings.Contains(ir, decl) {
			t.Errorf("module still declares %q; args.kova defines it", decl)
		}
	}
}

// TestArgCountRejectsArguments pins the arity rule: `arg_count()` takes nothing,
// and a call with an argument is a compile error rather than a silently ignored
// value.
func TestArgCountRejectsArguments(t *testing.T) {
	r := CompileFail(t, `
fn main() {
    println(arg_count(1))
}
`)
	if !HasErrorContaining(r.Bag, "arg_count() takes no arguments") {
		t.Errorf("missing the arity diagnostic, got: %v", r.Bag.All())
	}
}

// TestArgRejectsWrongArityAndType covers the two ways `arg(i)` can be wrong: the
// wrong number of arguments, and an index that is not an integer. The second
// matters because the runtime indexes argv with it.
func TestArgRejectsWrongArityAndType(t *testing.T) {
	arity := CompileFail(t, `
fn main() {
    println(arg())
}
`)
	if !HasErrorContaining(arity.Bag, "arg(i) takes exactly one argument") {
		t.Errorf("missing the arity diagnostic, got: %v", arity.Bag.All())
	}

	badType := CompileFail(t, `
fn main() {
    println(arg("zero"))
}
`)
	if !HasErrorContaining(badType.Bag, "arg() index must be an integer") {
		t.Errorf("missing the index-type diagnostic, got: %v", badType.Bag.All())
	}
}

// TestUserDeclarationWinsOverArgBuiltin is the regression test for a real
// collision: tests/integration/test_if_value_dyn_trait.kova declares
//
//	fn arg(n: i32) -> i32 { .. }
//
// and calls `arg(0)`. While the built-in won unconditionally, that program
// compiled and printed the executable's own path where it expected 12, because
// the built-in ran instead of the user's function. A name a module declares is
// that module's name, so no `@kova_arg` call may appear in the module.
func TestUserDeclarationWinsOverArgBuiltin(t *testing.T) {
	res := CompileOK(t, `
fn arg(n: i32) -> i32 {
    return n * 3
}

fn arg_count() -> i32 {
    return 7
}

fn main() {
    println(arg(4))
    println(arg_count())
}
`, true)

	for _, unwanted := range []string{
		"call { i8*, i64 } @kova_arg(i64",
		"call i64 @kova_arg_count()",
	} {
		if strings.Contains(res.LLVMIR, unwanted) {
			t.Errorf("the built-in replaced the module's own declaration: found %q", unwanted)
		}
	}
}
