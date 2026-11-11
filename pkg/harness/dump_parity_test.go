// The generated AST dumper against the reference implementation.
//
// compiler/dump.kova is generated from pkg/ast (cmd/astgen) and
// compiler/dumpio.kova is hand-written, but neither is the definition of the
// format: pkg/frontdump is (compiler/PARITY.md), and stage-0 renders the dump
// through reflection. Kova has no reflection, so the walk has to be emitted —
// which means the only thing that can go wrong is a *silent* divergence from
// frontdump: a field printed on the wrong line, a nil child spelled some other
// way, a float rounded to six digits, a span formatted differently.
//
// This test builds one tree twice — once as compiler/ast.kova values in
// compiler/dump_selftest.kova, once as pkg/ast values here — and compares
// frontdump.DumpAST of the Go value with the Kova program's stdout, byte for
// byte. The tree is chosen for the cases that are easy to get subtly wrong
// rather than for size: a float (shortest round-trip spelling, not the runtime's
// six significant digits), a string containing a tab (escaping), a string
// *slice* (`Ident.Path: [1]`), a nested enum payload (`Expr::BinaryExpr`),
// a nil interface (`LetStmt.Type`, `FnDecl.RetType`), an embedded struct
// (`Base` printed on its own block) and a bare struct (`Param.Span`) that
// frontdump special-cases and prints as span text.
//
// A failure names the first differing line with both sides, so the report says
// which construct diverged instead of dumping two 115-line blocks.
package harness

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/ast"
	"github.com/kova/kova-compiler/pkg/diagnostics"
	"github.com/kova/kova-compiler/pkg/frontdump"
)

// dumpSelftestPath is the Kova side of the comparison: a program that builds the
// tree below and prints dumpio::reset() + dump::dump_file(f) + dumpio::flush().
const dumpSelftestPath = "compiler/dump_selftest.kova"

// dumpPos / dumpSpan / dumpBase mirror the selftest's pos/span/base helpers.
func dumpPos(line, col, off int) diagnostics.Position {
	return diagnostics.Position{File: "dump_selftest.kova", Line: line, Column: col, Offset: off}
}

func dumpSpan(sl, sc, so, el, ec, eo int) diagnostics.Span {
	return diagnostics.Span{Start: dumpPos(sl, sc, so), End: dumpPos(el, ec, eo)}
}

func dumpBase(sl, sc, so, el, ec, eo int) ast.Base {
	return ast.Base{S: dumpSpan(sl, sc, so, el, ec, eo)}
}

// dumpParityTree is the Go twin of compiler/dump_selftest.kova's `main`. Every
// span, name and value here has to stay in step with that program; the test
// compares the two renderings, so a drift in either is a failure rather than a
// silent mismatch.
func dumpParityTree() *ast.File {
	fnDecl := &ast.FnDecl{
		Base:       dumpBase(4, 1, 0, 9, 2, 112),
		Visibility: ast.VisPub,
		Name:       "main",
		Params: []ast.Param{{
			Span: dumpSpan(4, 12, 11, 4, 18, 17),
			Name: "x",
			Type: &ast.PrimitiveType{Base: dumpBase(4, 15, 14, 4, 18, 17), Name: "i32"},
		}},
		Body: &ast.Block{
			Base: dumpBase(5, 22, 60, 9, 6, 110),
			Stmts: []ast.Stmt{
				// let y = 1.10
				&ast.LetStmt{
					Base:       dumpBase(6, 5, 26, 6, 20, 41),
					IsMut:      true,
					IsComptime: false,
					Pattern:    &ast.IdentPattern{Base: dumpBase(6, 9, 30, 6, 13, 34), Name: "y"},
					Init:       &ast.FloatLit{Base: dumpBase(8, 13, 50, 8, 24, 61), Raw: "1.10", Value: 1.1},
				},
				// 1 + y
				&ast.ExprStmt{
					Base: dumpBase(7, 5, 26, 7, 23, 50),
					X: &ast.BinaryExpr{
						Base: dumpBase(7, 5, 26, 7, 22, 49),
						Op:   "+",
						L:    &ast.IntLit{Base: dumpBase(7, 13, 40, 7, 14, 41), Raw: "1", Value: 1},
						R:    &ast.Ident{Base: dumpBase(7, 17, 44, 7, 18, 45), Path: []string{"y"}},
					},
					Semi: true,
				},
			},
		},
	}
	structDecl := &ast.StructDecl{
		Base:       dumpBase(10, 1, 120, 12, 2, 150),
		Visibility: ast.VisPrivate,
		Name:       "Point",
		Fields: []ast.FieldDecl{{
			Span: dumpSpan(11, 18, 137, 11, 24, 143),
			Name: "x",
			Type: &ast.PrimitiveType{Base: dumpBase(11, 21, 140, 11, 24, 143), Name: "f64"},
		}},
	}
	return &ast.File{
		Base:       dumpBase(1, 1, 0, 12, 2, 152),
		Path:       "dump\tselftest.kova",
		Items:      []ast.Item{fnDecl, structDecl},
		ModuleDocs: "a\\b\"c\nd\re\tf é",
	}
}

// TestASTDumpParity is the proof goal #43(c) asks for: the generated dumper
// reproduces stage-0's structural dump exactly.
func TestASTDumpParity(t *testing.T) {
	requireTool(t, "go", "gcc", "llc-19")
	if testing.Short() {
		t.Skip("AST dump parity builds the CLI and runs the Kova dumper; skipped in -short mode")
	}
	root := repoRoot(t)
	src := filepath.Join(root, dumpSelftestPath)
	if _, err := os.Stat(src); err != nil {
		t.Fatalf("dumper self-test %s is missing: %v", dumpSelftestPath, err)
	}
	bin := filepath.Join(t.TempDir(), "kova")
	buildCLI(t, bin, true)

	out, err := runIn(t, root, cleanEnv("KOVA_STD="), bin, "run", src)
	if err != nil {
		t.Fatalf("running %s failed: %v\n%s", dumpSelftestPath, err, out)
	}

	want := frontdump.DumpAST(dumpParityTree())
	got := out
	wantLines := strings.Split(strings.TrimSuffix(want, "\n"), "\n")
	gotLines := strings.Split(strings.TrimSuffix(got, "\n"), "\n")

	for i := 0; i < len(wantLines) && i < len(gotLines); i++ {
		if wantLines[i] != gotLines[i] {
			lo := i - 3
			if lo < 0 {
				lo = 0
			}
			hi := i + 4
			if hi > len(wantLines) {
				hi = len(wantLines)
			}
			t.Fatalf("%s diverges from frontdump at dump line %d (%s)\n"+
				"frontdump (want): %q\n"+
				"kova dump (got):  %q\n"+
				"context:\n%s",
				dumpSelftestPath, i+1, dumpConstructAt(wantLines, i),
				wantLines[i], gotLines[i],
				dumpNumbered(wantLines, gotLines, lo, hi))
		}
	}
	if len(wantLines) != len(gotLines) {
		t.Fatalf("%s printed %d lines, frontdump prints %d: the tree has a different shape\n"+
			"frontdump tail: %q\nkova dump tail:  %q",
			dumpSelftestPath, len(gotLines), len(wantLines),
			wantLines[len(wantLines)-1], gotLines[len(gotLines)-1])
	}
}

// dumpConstructAt names the nearest enclosing block above dump line idx: the
// indentation levels of the dump make the type name of a value the last line
// with less indentation that is not a `Field: value` line.
func dumpConstructAt(lines []string, idx int) string {
	indent := func(s string) int {
		n := 0
		for n < len(s) && s[n] == ' ' {
			n++
		}
		return n
	}
	want := indent(lines[idx])
	for i := idx - 1; i >= 0; i-- {
		line := lines[i]
		if indent(line) >= want {
			continue
		}
		if k := strings.Index(line, ": "); k < 0 || strings.HasSuffix(line, ":") {
			_ = k
			return strings.TrimSpace(line)
		}
		want = indent(line)
	}
	return "<file>"
}

// dumpNumbered renders the window lo..hi of both renderings side by side.
func dumpNumbered(want, got []string, lo, hi int) string {
	var b strings.Builder
	for i := lo; i < hi && i < len(want); i++ {
		w := want[i]
		g := ""
		if i < len(got) {
			g = got[i]
		}
		mark := " "
		if w != g {
			mark = "!"
		}
		fmt.Fprintf(&b, "%s%4d  want %-58s | got %s\n", mark, i+1, w, g)
	}
	return b.String()
}
