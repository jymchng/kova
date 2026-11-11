package e2e

import (
	"regexp"
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/ast"
	"github.com/kova/kova-compiler/pkg/codegen/llvm"
	"github.com/kova/kova-compiler/pkg/diagnostics"
	"github.com/kova/kova-compiler/pkg/parser"
	"github.com/kova/kova-compiler/pkg/sema"
	"github.com/kova/kova-compiler/pkg/source"
)

// TestSameNamedStaticsAcrossModulesEmitTheirOwnTypedGlobals is the IR half of
// the cross-module static fix.
//
// Two modules each declare `static x: bool`, and the root module reads both by
// qualified name. The files are analysed in this order - main first, then the
// two modules - because that is the order in which the bug appeared: the root
// module's body was checked while the child modules' statics still had no
// resolved type, so a qualified read lowered to a load with no type and llc
// rejected the module with "void type only allowed for function results". The
// single-source `Compile` helper cannot express several files, so the pipeline
// is driven here directly.
//
// Three things have to hold in the emitted module:
//
//   - each static is its own global with its own symbol, so a write through one
//     module cannot land in the other's storage;
//   - each global carries the *declared* type `i1`, never `void`;
//   - each qualified read is a `load i1` of the right symbol.
func TestSameNamedStaticsAcrossModulesEmitTheirOwnTypedGlobals(t *testing.T) {
	const leftSrc = `
pub static x: bool = false
pub fn get_x() -> bool { return x }
`
	const rightSrc = `
pub static x: bool = false
pub fn get_x() -> bool { return x }
`
	const mainSrc = `
mod left
mod right

fn main() {
    println(left::x)
    println(right::x)
    println(left::get_x())
    println(right::get_x())
}
`
	bag := diagnostics.NewBag()
	parse := func(name, src string) *ast.File {
		return parser.New(source.New(name, src), bag).ParseFile()
	}
	files := []*ast.File{parse("main.kova", mainSrc), parse("left.kova", leftSrc), parse("right.kova", rightSrc)}
	prog := sema.AnalyzeModules(files, []string{"", "left", "right"}, bag)
	if bag.HasErrors() {
		t.Fatalf("expected no errors, got: %v", bag.All())
	}
	ir := llvm.New(prog).Emit()
	if ir == "" {
		t.Fatal("no LLVM IR was emitted")
	}

	global := regexp.MustCompile(`(?m)^(@[^ ]+) = global i1 false$`)
	matches := global.FindAllStringSubmatch(ir, -1)
	if len(matches) != 2 {
		t.Fatalf("expected two `i1` bool globals, one per module, got %d:\n%s", len(matches), staticGlobalLines(ir))
	}
	if matches[0][1] == matches[1][1] {
		t.Fatalf("both modules' statics use the same symbol %s; they are one global", matches[0][1])
	}
	for _, m := range matches {
		sym := strings.TrimPrefix(m[1], "@")
		if !strings.Contains(ir, "load i1, i1* @"+sym) {
			t.Errorf("no `load i1, i1* @%s`: a read of the static did not load its declared type", sym)
		}
	}
	// Every println in the fixture must actually print its value. This is the
	// observable half of the bug: with the static's type unknown at lowering
	// time the argument was dropped silently, so `println(left::x)` emitted only
	// the newline and the program printed blank lines where values belonged.
	if got := strings.Count(ir, "call void @kova_print_bool"); got != 4 {
		t.Errorf("emitted %d bool prints, want 4 (two qualified static reads and two own-module readers); a read whose type was unknown is dropped without a diagnostic", got)
	}

	// A static's storage must never be an untyped or void global: that is the
	// shape of the bug (`store void true, void* @kova_parser_f_ready`).
	for _, line := range strings.Split(ir, "\n") {
		if strings.HasPrefix(line, "@") && strings.Contains(line, "= global void") {
			t.Errorf("a static was emitted as a `void` global: %s", line)
		}
	}
}

// staticGlobalLines returns the module's global definitions, for a failure
// message that shows what was emitted instead of only a count.
func staticGlobalLines(ir string) string {
	var out []string
	for _, line := range strings.Split(ir, "\n") {
		if strings.HasPrefix(line, "@") && strings.Contains(line, " = global ") {
			out = append(out, line)
		}
	}
	return strings.Join(out, "\n")
}
