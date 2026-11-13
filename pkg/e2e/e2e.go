// Package e2e provides a Go-test-based end-to-end harness that exercises the
// real Kova compiler pipeline (lex -> parse -> sema -> LLVM IR emit) from
// within the test process. This is what allows `go test -coverprofile` to
// attribute coverage to the codegen package, which would otherwise be a
// black box when invoked via the `kova` CLI subprocess.
package e2e

import (
	"strings"

	"github.com/kova/kova-compiler/pkg/ast"
	"github.com/kova/kova-compiler/pkg/codegen/llvm"
	"github.com/kova/kova-compiler/pkg/diagnostics"
	"github.com/kova/kova-compiler/pkg/parser"
	"github.com/kova/kova-compiler/pkg/rtsrc"
	"github.com/kova/kova-compiler/pkg/sema"
	"github.com/kova/kova-compiler/pkg/source"
)

// Result captures the outcome of running the full front-end pipeline.
type Result struct {
	Bag     *diagnostics.Bag
	Program *sema.Program
	LLVMIR  string
	HasIR   bool // true if LLVM IR was successfully emitted
	// EmitErr reports an expression the backend refused to lower (a nil type
	// that reached codegen). It is set even though Emit still returns the
	// partial module, so a test cannot mistake "IR non-empty" for "this
	// program compiles": the CLI reports E-CG-001 and stops before llc.
	EmitErr error
}

// Compile runs lex -> parse -> sema -> (optional) codegen on the supplied
// source text. If emitIR is true, the LLVM IR is generated and stored in
// result.LLVMIR. Diagnostics are always captured in result.Bag.
//
// The Kova-written runtime (std/runtime/*.kova) is compiled into the same
// module, exactly as `kova build` does, so the IR this returns is the module
// the compiler really emits - with the runtime's definitions in it and without
// the `declare` lines they replace. A test that asserted IR shape against a
// runtime that lives in a C archive would otherwise be checking a module that
// cannot be assembled.
func Compile(src string, emitIR bool) Result {
	bag := diagnostics.NewBag()
	sf := source.New("<e2e>", src)
	p := parser.New(sf, bag)
	f := p.ParseFile()
	files := []*ast.File{f}
	paths := []string{""}
	if rtFiles, rtPaths, err := rtsrc.Files(bag); err == nil {
		files = append(files, rtFiles...)
		paths = append(paths, rtPaths...)
	}
	prog := sema.AnalyzeModules(files, paths, bag)
	r := Result{Bag: bag, Program: prog}
	if emitIR && !bag.HasErrors() {
		emitter := llvm.New(prog)
		r.LLVMIR = emitter.Emit()
		r.EmitErr = emitter.Err()
		r.HasIR = r.LLVMIR != "" && r.EmitErr == nil
	}
	return r
}

// CompileOK is a helper that asserts the program compiles cleanly (no errors)
// and returns the Result for further inspection. Fails the test otherwise.
func CompileOK(t interface {
	Helper()
	Fatalf(format string, args ...any)
}, src string, emitIR bool) Result {
	t.Helper()
	r := Compile(src, emitIR)
	if r.Bag.HasErrors() {
		t.Fatalf("expected no errors, got: %v", r.Bag.All())
	}
	return r
}

// CompileFail is a helper that asserts the program produces at least one
// error diagnostic. Returns the Result for further inspection.
func CompileFail(t interface {
	Helper()
	Fatalf(format string, args ...any)
}, src string) Result {
	t.Helper()
	r := Compile(src, false)
	if !r.Bag.HasErrors() {
		t.Fatalf("expected errors, got none")
	}
	return r
}

// HasErrorContaining returns true if the bag has an error whose message
// contains the given substring.
func HasErrorContaining(bag *diagnostics.Bag, substr string) bool {
	for _, d := range bag.Errors() {
		if strings.Contains(d.Message, substr) {
			return true
		}
	}
	return false
}
