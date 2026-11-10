// Package rtsrc bundles the Kova-written runtime into a compilation.
//
// The runtime lives in std/runtime/*.kova as ordinary Kova: every function is
// an `extern "C" fn` with a body, so it keeps the exact `kova_*` symbol the
// emitter calls and the C ABI the emitter assumes. What is left for the
// compiler is to put those functions into the module it is compiling, and that
// is what this package does: it locates the sources (pkg/modloader does the
// searching, so the runtime is found exactly like a `use std::` module) and
// parses them into AST files that sema checks and codegen emits alongside the
// user's program.
//
// The alternative - declaring the runtime as an external archive and linking it
// - is what the C runtime did, and it is what this replaces: no archive, no C
// compiler in the build path, and the runtime is type-checked by the same
// compiler that type-checks the program.
package rtsrc

import (
	"github.com/kova/kova-compiler/pkg/ast"
	"github.com/kova/kova-compiler/pkg/diagnostics"
	"github.com/kova/kova-compiler/pkg/modloader"
	"github.com/kova/kova-compiler/pkg/parser"
	"github.com/kova/kova-compiler/pkg/source"
)

// ModulePath is the module path the runtime sources are registered under. It
// does not appear in any emitted symbol: an `extern "C" fn` is never mangled,
// which is the whole point of spelling the runtime that way.
const ModulePath = "runtime"

// Files parses the runtime sources and returns them ready to append to the
// lists handed to sema.AnalyzeModules. Errors go into bag; a missing runtime
// source is returned as a Go error because it is an installation problem, not a
// problem in the user's program.
func Files(bag *diagnostics.Bag) ([]*ast.File, []string, error) {
	paths, err := modloader.RuntimeSources()
	if err != nil {
		return nil, nil, err
	}
	files := make([]*ast.File, 0, len(paths))
	mods := make([]string, 0, len(paths))
	for _, p := range paths {
		sf, err := source.Read(p)
		if err != nil {
			return nil, nil, err
		}
		files = append(files, parser.New(sf, bag).ParseFile())
		mods = append(mods, ModulePath)
	}
	return files, mods, nil
}
