// Package modloader discovers and loads Kova source modules in a nova.
//
// Module discovery:
//   - Root: main.kova or lib.kova
//   - `mod foo;` in the root declares a submodule, loaded from either:
//   - foo.kova (single file module)
//   - foo/mod.kova (directory module with mod.kova as root)
//   - Nested: `mod bar;` in foo.kova looks for foo/bar.kova or foo/bar/mod.kova
//   - A module path is derived from the file's location in the nova (its
//     nova-relative path), not from the importing module, so one file reached
//     through several `mod` declarations -- `main.kova`'s `mod a;` and
//     `b.kova`'s `mod a;` both resolve to the root-level a.kova -- is loaded and
//     registered once, under one path, whichever declaration is visited first.
//   - A `mod foo;` whose file is absent is a diagnostic at the declaration
//     itself ("module 'foo' not found: no foo.kova or foo/mod.kova found") in
//     both entry modes. It is never silently dropped, and in the walk mode it
//     is also never *followed*, so it can never become an invented cycle.
//   - `use std.foo;` loads the standard-library module at <stdDir>/foo.kova,
//     where <stdDir> is found independently of the current working directory:
//     $KOVA_STD when set, else the `std/` directory next to the compiler binary
//     (or in the installed layout), else `<build-root>/std` for the project root
//     baked in at build time, else a `std/` directory above the cwd, else the
//     system-wide install. See stdSearchDirs.
//
// Import cycles:
//
// Every module path and every source file is tracked with an explicit load
// state (Unseen, Loading, Loaded, Failed), and the files currently being loaded
// form an active import stack. A file that is reached again while it is still
// on that stack is a cycle: it is reported as a diagnostic naming the whole
// chain plus the source location of the `mod` declaration that closes it,
// instead of recursing without bound.
//
// The same state machine validates the flat directory-walk entry mode
// (LoadDirectory/LoadWalk, used when a nova has no entry file at all). That
// walk deliberately does not follow `mod` declarations, so it can never
// recurse; the price used to be that a `mod` cycle written in that layout went
// unreported, and the nova type-checked "successfully". The walked files'
// import graph is therefore checked separately with the same states and the
// same message.
//
// Cycle detection is keyed by resolved *file*, not only by module path, because
// a repeated module path is not the only way to loop. `a.kova` containing
// `mod a;` resolves back to `a.kova` itself, and `main.kova` -> `a.kova` ->
// `b.kova` -> `a.kova` keeps producing fresh module paths ("a", "a::b",
// "a::b::a", ...) for the very same files; both used to recurse until the
// process ran out of memory. Shared dependencies and repeated imports stay
// valid: a module path that already finished loading is reused as is, and a
// file is only rejected while it is still in progress further up the stack.
package modloader

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/kova/kova-compiler/pkg/ast"
	"github.com/kova/kova-compiler/pkg/diagnostics"
	"github.com/kova/kova-compiler/pkg/parser"
	"github.com/kova/kova-compiler/pkg/source"
)

// LoadState is the explicit load state of one module path or one source file.
//
// The zero value is Unseen, so a map lookup for an unknown key already reports
// "not loaded yet" without any initialization.
type LoadState int

const (
	// Unseen means the module has not been loaded yet.
	Unseen LoadState = iota
	// Loading means the module (or file) is being loaded right now, i.e. it is
	// on the active import stack. Reaching it again is an import cycle.
	Loading
	// Loaded means the module and every module it imports finished loading.
	Loaded
	// Failed means loading started but did not complete (a read error, a cycle,
	// or a failed child). A failed module is never reported as loaded, so it
	// cannot be silently reused as if it had been read successfully.
	Failed
)

// String renders a load state for diagnostics and test failure messages.
func (s LoadState) String() string {
	switch s {
	case Unseen:
		return "unseen"
	case Loading:
		return "loading"
	case Loaded:
		return "loaded"
	case Failed:
		return "failed"
	default:
		return fmt.Sprintf("LoadState(%d)", int(s))
	}
}

type LoadedModule struct {
	ModulePath string
	FilePath   string
	File       *ast.File
}

// importFrame is one entry of the active import stack: the module currently
// being loaded plus the `mod` declaration that pulled it in.
type importFrame struct {
	ModPath string
	// FilePath is the canonical (absolute, cleaned) path of the file.
	FilePath string
	// DeclSpan locates the `mod` declaration that imported this file. It is the
	// zero span for the entry file.
	DeclSpan diagnostics.Span
}

type Loader struct {
	novaDir string
	bag     *diagnostics.Bag
	// states maps a module path to its load state; it is what makes repeated
	// imports and shared dependencies cheap.
	states map[string]LoadState
	// fileStates maps a canonical file path to its load state; it is what
	// detects a cycle when the module path keeps growing.
	fileStates map[string]LoadState
	// stack is the active import stack, outermost first.
	stack []importFrame
	// reportedCycles dedupes the diagnostic when several importers close the
	// same cycle.
	reportedCycles map[string]bool
	modules        []*LoadedModule
}

// reportedError marks a load failure that has already been explained to the
// user, either by an import-cycle diagnostic that names the whole chain or by
// the "module not found" message at the `mod` declaration. Importers propagate
// it so that no module in the chain is ever considered Loaded, but they do not
// report it again: one clear message per underlying problem is enough.
type reportedError struct {
	msg string
}

func (e *reportedError) Error() string { return e.msg }

func newReportedError(format string, args ...any) *reportedError {
	return &reportedError{msg: fmt.Sprintf(format, args...)}
}

func New(novaDir string, bag *diagnostics.Bag) *Loader {
	return &Loader{
		// The nova directory is normalised so that cycle chains render paths
		// relative to the nova whether the caller passed an absolute entry
		// file (as the test harness does) or a relative one (as a user typing
		// `kova check src/main.kova` does).
		novaDir:        canonicalPath(novaDir),
		bag:            bag,
		states:         make(map[string]LoadState),
		fileStates:     make(map[string]LoadState),
		reportedCycles: make(map[string]bool),
	}
}

func (l *Loader) Load(entryFile string) ([]*LoadedModule, error) {
	if err := l.loadModule("", entryFile, diagnostics.Span{}); err != nil {
		// A cycle (or a missing module) is a source-level problem and is
		// reported through the diagnostic bag, with the chain and the offending
		// location, so the caller renders it like any other compile error. Only
		// a genuine I/O failure is returned as a Go error.
		var re *reportedError
		if !errors.As(err, &re) {
			return nil, err
		}
	}
	// After loading the entry module and any `mod`-declared submodules,
	// process `use std.X;` declarations: load each standard-library
	// module referenced. The load states prevent double-loading.
	l.loadStdUses()
	return l.modules, nil
}

// State reports the current load state of a module path. It exists so callers
// and tests can assert that a module was really completed rather than left
// half-loaded.
func (l *Loader) State(modPath string) LoadState {
	return l.states[modPath]
}

// FileState reports the load state of a source file, looked up by the path as
// given to Load/loadModule rather than by module path.
func (l *Loader) FileState(filePath string) LoadState {
	return l.fileStates[canonicalPath(filePath)]
}

// loadModule loads filePath as the module modPath. declSpan locates the `mod`
// declaration that requested it (the zero span for the entry file).
func (l *Loader) loadModule(modPath, filePath string, declSpan diagnostics.Span) error {
	key := canonicalPath(filePath)

	switch l.states[modPath] {
	case Loaded, Failed:
		// A repeated import or a shared dependency: the module is either
		// complete already or was diagnosed when it failed, so there is nothing
		// left to do and nothing to report twice.
		return nil
	case Loading:
		// The same module path is being loaded further up the stack. The file
		// check below normally catches this first, but this guard makes it
		// structurally impossible for one module path to recurse into itself.
		l.reportCycle(key, declSpan)
		l.states[modPath] = Failed
		return newReportedError("import cycle at module %q", modPath)
	}

	if l.fileStates[key] == Loading {
		// The very same file is still being loaded further up the stack, so
		// following this import would loop forever. Report the chain and give
		// this module path up; the frames already on the stack keep their own
		// state and finish normally.
		l.reportCycle(key, declSpan)
		l.states[modPath] = Failed
		return newReportedError("import cycle through %s", l.displayPath(key))
	}

	// The same file can be reachable through more than one `mod` declaration --
	// `main.kova`'s `mod a;` and `b.kova`'s `mod a;` both resolve to the
	// root-level a.kova. A file that already finished loading is reused as is:
	// it was read, parsed and appended to the module list exactly once, so its
	// declarations are not registered a second time and the resolver does not
	// report a spurious "duplicate type". A file that already failed keeps its
	// one diagnostic rather than repeating it per importer. (The module path is
	// normally identical for both declarations -- see modulePathForFile -- so
	// the module-path switch above already catches most repeats; this file-level
	// check makes the reuse structural instead of path-spelling-dependent.)
	switch l.fileStates[key] {
	case Loaded:
		l.states[modPath] = Loaded
		return nil
	case Failed:
		l.states[modPath] = Failed
		return nil
	}

	sf, err := source.Read(filePath)
	if err != nil {
		l.states[modPath] = Failed
		l.fileStates[key] = Failed
		// source.Read returns os.ReadFile's *fs.PathError unchanged, so the
		// failing operation and the path are named exactly once ("read
		// <path>: is a directory"). Return it as is rather than wrapping it
		// again: the importer adds the "failed to load module '<name>'"
		// context once, which is what keeps the message readable.
		return err
	}
	p := parser.New(sf, l.bag)
	f := p.ParseFile()

	l.states[modPath] = Loading
	l.fileStates[key] = Loading
	l.stack = append(l.stack, importFrame{ModPath: modPath, FilePath: key, DeclSpan: declSpan})

	l.modules = append(l.modules, &LoadedModule{
		ModulePath: modPath,
		FilePath:   filePath,
		File:       f,
	})

	// A module only reaches State Loaded when it, and everything it imports,
	// loaded completely. Anything else leaves it Failed, and the failure is
	// propagated so that no ancestor is reported as Loaded either.
	complete := true
	var failedChild error

	// loadChildren follows every file `mod` declaration in a list of items,
	// descending into inline module bodies (`mod foo { ... }`).
	//
	// An inline body is not a file: its `mod` declarations are resolved relative
	// to the file the body is written in, exactly as if they had been written at
	// the top level of that file (so `mod util;` inside a body finds util.kova
	// next to the declaring file, and the file keeps its nova-relative module
	// name). Before the descent a nested `mod util;` was never followed, so
	// `util::v()` was reported as an unknown function even though util.kova sat
	// beside the declaring file -- and the missing-module diagnostic that the
	// top-level spelling produces was never emitted for the nested one either.
	var loadChildren func(items []ast.Item)
	loadChildren = func(items []ast.Item) {
		for _, item := range items {
			md, ok := item.(*ast.ModDecl)
			if !ok {
				continue
			}
			if md.Inline {
				// The body is a module of its own (pkg/sema's expandInlineModules
				// gives it one), but it has no file to resolve: recurse into its
				// items so a `mod` declared inside it is followed, resolved
				// relative to the same declaring file.
				loadChildren(md.Items)
				continue
			}
			subFile, err := l.findModuleFile(md.Name, filePath)
			if err != nil {
				l.bag.Error(diagnostics.EModNotFound, md.S, "module '%s' not found: %v", md.Name, err)
				complete = false
				if failedChild == nil {
					failedChild = newReportedError("module '%s' not found: %v", md.Name, err)
				}
				continue
			}
			// The module path is derived from where the file actually lives in
			// the nova, not from the declaring module's path. `main.kova`'s
			// `mod a;` and `b.kova`'s `mod a;` both resolve to the root-level
			// a.kova, so both must name it "a": deriving "a" and "b::a" from the
			// importer instead loaded and registered the same file twice, and the
			// resolver then rejected its declarations with a spurious "duplicate
			// type". An inline body is treated as part of its declaring file for
			// the same reason: a `mod util;` inside it names the nova-relative
			// util.kova, not a body-qualified path.
			subModPath := l.modulePathForFile(subFile, modPath, md.Name)
			if err := l.loadModule(subModPath, subFile, md.S); err != nil {
				complete = false
				var re *reportedError
				if errors.As(err, &re) {
					// Already explained at the failure site (cycle chain or
					// missing module); repeating it once per importer would only
					// bury it.
					if failedChild == nil {
						failedChild = err
					}
					continue
				}
				// Report the underlying I/O failure once, at the first importer,
				// and let the rest of the chain propagate quietly.
				l.bag.Error(diagnostics.EMod001, md.S, "failed to load module '%s': %v", md.Name, err)
				if failedChild == nil {
					failedChild = newReportedError("failed to load module '%s': %v", md.Name, err)
				}
			}
		}
	}
	loadChildren(f.Items)

	l.stack = l.stack[:len(l.stack)-1]
	if complete {
		l.states[modPath] = Loaded
		l.fileStates[key] = Loaded
	} else {
		l.states[modPath] = Failed
		l.fileStates[key] = Failed
	}
	return failedChild
}

// reportCycle emits one diagnostic naming the chain of files that leads back to
// cycleFile. The location is the `mod` declaration that closes the cycle, so
// the user can see exactly which import to break.
func (l *Loader) reportCycle(cycleFile string, declSpan diagnostics.Span) {
	signature := strings.Join(l.cycleChain(cycleFile), " -> ")
	if l.reportedCycles[signature] {
		return
	}
	l.reportedCycles[signature] = true
	// declSpan is the zero span for the entry file itself; the message then
	// simply has no source location to point at, but the chain is still exact.
	l.bag.Error(diagnostics.EModCycle, declSpan, "import cycle detected: %s", signature)
}

// cycleChain returns the cycle as a list of display paths, starting at the
// occurrence of cycleFile that is still on the active import stack and ending
// with cycleFile again to show that the chain closes.
func (l *Loader) cycleChain(cycleFile string) []string {
	start := 0
	for i, fr := range l.stack {
		if fr.FilePath == cycleFile {
			start = i
			break
		}
	}
	chain := make([]string, 0, len(l.stack)-start+1)
	for _, fr := range l.stack[start:] {
		chain = append(chain, l.displayPath(fr.FilePath))
	}
	chain = append(chain, l.displayPath(cycleFile))
	return chain
}

// displayPath renders a file path relative to the nova directory when it lives
// inside it, so cycle chains read as "a.kova -> b.kova -> a.kova".
func (l *Loader) displayPath(path string) string {
	if l.novaDir == "" {
		return filepath.Base(path)
	}
	rel, err := filepath.Rel(l.novaDir, path)
	if err != nil || rel == "" || strings.HasPrefix(rel, "..") {
		return path
	}
	return rel
}

// canonicalPath normalises a path so that two spellings of the same file (for
// example "./a.kova" and "/tmp/nova/a.kova") share one identity.
func canonicalPath(path string) string {
	if abs, err := filepath.Abs(path); err == nil {
		return filepath.Clean(abs)
	}
	return filepath.Clean(path)
}

// loadStdUses walks every loaded module's `use` declarations and loads
// any `use std.X;` reference as a standard-library module. Each
// `std.X` is loaded at module path "std::X".
//
// The walk descends into inline module bodies (`mod foo { ... }`): the body's
// `use` declarations are real declarations of a module of its own (pkg/sema's
// expandInlineModules), so `use std::io;` written inside a body must load
// std::io exactly as the top-level spelling does. The body is reached through
// its declaring file's item tree, because the synthetic module pkg/sema builds
// for it is not part of the loader's module list.
func (l *Loader) loadStdUses() {
	// Iterate over a snapshot of l.modules because loadModule appends.
	snapshot := make([]*LoadedModule, len(l.modules))
	copy(snapshot, l.modules)
	for _, m := range snapshot {
		l.loadStdUsesIn(m.File.Items)
	}
}

// loadStdUsesIn loads the `std.X` modules referenced by a list of items,
// recursing into inline module bodies.
func (l *Loader) loadStdUsesIn(items []ast.Item) {
	for _, item := range items {
		switch d := item.(type) {
		case *ast.UseDecl:
			l.loadStdUse(d)
		case *ast.ModDecl:
			if d.Inline {
				l.loadStdUsesIn(d.Items)
			}
		}
	}
}

// stdUseLeaf is one member of a `use` tree, expanded. It carries the span of
// the member it came from so a diagnostic points at the member and not at the
// whole declaration.
type stdUseLeaf struct {
	Parts []string
	Span  diagnostics.Span
}

// expandStdUseTree flattens a use tree into its leaf paths, applying the same
// rules pkg/sema's expandUseTree applies to the same syntax: a group member
// inherits the prefix of the path it is written in, nesting recurses, and a
// `self` member names the prefix module itself.
//
// The two expansions have to agree, and they are deliberately written to: this
// one decides which standard-library files get *loaded*, the other decides
// which names get *bound*. A `use std::{string, io}` that loaded nothing would
// bind nothing, and the program would be rejected with `unresolved module
// path: std` for a group whose members name real modules.
func expandStdUseTree(paths []ast.UsePath) []stdUseLeaf {
	var out []stdUseLeaf
	var walk func(prefix []string, up ast.UsePath)
	walk = func(prefix []string, up ast.UsePath) {
		segs := up.Parts
		selfHead := false
		for len(segs) > 0 && segs[0] == "self" {
			segs = segs[1:]
			selfHead = true
		}
		full := append(append([]string{}, prefix...), segs...)
		if len(up.Group) > 0 {
			for _, g := range up.Group {
				walk(full, g)
			}
			return
		}
		if selfHead && len(segs) == 0 {
			if len(prefix) == 0 {
				return
			}
			out = append(out, stdUseLeaf{Parts: full, Span: up.Span})
			return
		}
		out = append(out, stdUseLeaf{Parts: full, Span: up.Span})
	}
	for _, p := range paths {
		walk(nil, p)
	}
	return out
}

// loadStdUse loads the standard-library modules referenced by one `use`
// declaration (each `std::X` at module path "std::X").
//
// The members of a tree are loaded, not just its prefix: `use std::{string,
// io};` names two standard-library modules and both are read. For one member
// the *longest prefix that names an existing standard-library module* is the
// module to load, and the rest of the path names an item in it -- so
// `use std::collections::HashMap as Map;` loads std/collections.kova and leaves
// `HashMap` to the resolver, and `use std::io::{self, Read}` loads std/io.kova
// once for both members. A prefix that names no module at all is still the
// source-spanned `standard-library module 'std::nope' not found` error it was.
func (l *Loader) loadStdUse(ud *ast.UseDecl) {
	for _, leaf := range expandStdUseTree(ud.Paths) {
		if len(leaf.Parts) < 2 || leaf.Parts[0] != "std" {
			continue
		}
		l.loadStdUseLeaf(leaf)
	}
}

// loadStdUseLeaf loads the module one expanded use-path names.
func (l *Loader) loadStdUseLeaf(leaf stdUseLeaf) {
	parts := leaf.Parts
	for i := len(parts); i >= 2; i-- {
		subPath := strings.Join(parts[1:i], "/")
		stdModPath := "std::" + strings.Join(parts[1:i], "::")
		if l.states[stdModPath] != Unseen {
			return
		}
		stdFile, err := l.findStdModuleFile(subPath)
		if err != nil {
			// Shorter prefixes may still name a module; keep looking.
			continue
		}
		// A std module that imports back into the nova (or into itself)
		// is a cycle like any other, and loadModule reports it with the
		// same chain and location.
		if err := l.loadModule(stdModPath, stdFile, leaf.Span); err != nil {
			var re *reportedError
			if errors.As(err, &re) {
				return
			}
			l.bag.Error(diagnostics.EMod002, leaf.Span,
				"failed to load standard-library module 'std::%s': %v",
				strings.Join(parts[1:i], "::"), err)
		}
		return
	}
	// No prefix of the path names a standard-library module: report the member
	// as written, with the search detail findStdModuleFile produces.
	subPath := strings.Join(parts[1:], "/")
	_, err := l.findStdModuleFile(subPath)
	l.bag.Error(diagnostics.EModNotFound, leaf.Span,
		"standard-library module 'std::%s' not found: %v",
		strings.Join(parts[1:], "::"), err)
}

// buildRoot is the project root at *build* time, injected by the Makefile with
//
//	go build -ldflags "-X main.buildRootDir=$(ROOT_DIR)"
//
// and forwarded here by cmd/kova through SetBuildRoot. It is what keeps a
// *relocated* compiler able to find `<root>/std`: unlike the candidates derived
// from the executable's own location it still names the tree the binary was
// compiled in (a copied binary, a packaging artifact, `make install`). Without
// the linker flag it is empty and simply skipped.
var buildRoot string

// SetBuildRoot records the project root the compiler was built in so the
// standard library can be found at `<root>/std` when the compiler is invoked
// from a foreign working directory or after the binary has been moved.
// cmd/kova calls it once per compilation with the value the Makefile baked in.
func SetBuildRoot(dir string) { buildRoot = dir }

// executableDirs returns the directories to treat as "next to the binary".
// os.Executable() is preferred because it resolves the real path of the running
// program (a PATH lookup, a symlink, /proc/self/exe); os.Args[0] is a fallback
// for platforms where os.Executable fails. It mirrors cmd/kova's helper for the
// C-runtime search: both lookups have to work from any working directory.
func executableDirs() []string {
	var dirs []string
	add := func(p string) {
		if p == "" {
			return
		}
		d := filepath.Dir(p)
		if d == "" {
			return
		}
		for _, e := range dirs {
			if e == d {
				return
			}
		}
		dirs = append(dirs, d)
	}
	if exe, err := os.Executable(); err == nil {
		add(exe)
	}
	if len(os.Args) > 0 {
		add(os.Args[0])
	}
	return dirs
}

// StdEnvVar is the environment variable that overrides the standard-library
// search. It is exported because the driver names it in a diagnostic: a reader
// who sees `KOVA_STD=/some/tree` in a build log has to be able to find the
// sentence that says why it was refused.
const StdEnvVar = "KOVA_STD"

// ExplicitStdDir returns the standard-library directory named by $KOVA_STD, or
// "" when the variable is unset (an empty value counts as unset, which is how
// the test harness spells "no override").
//
// An explicitly set $KOVA_STD is an *instruction*, so a value that names no std
// sources is an error instead of a hint the search quietly skips. The search
// used to do exactly that: `KOVA_STD=/nonexistent/xyz kova run file.kova`
// compiled and ran against the repository's own `std/` with no diagnostic, rc=0
// and byte-identical output. That is how a measurement recipe came to "confirm"
// four columns of a table without reverting a single file - every iteration set
// KOVA_STD to a path that did not exist, fell through to the working tree, and
// printed the working tree's numbers under four different names. An environment
// fault must not read as a result, so the driver refuses to compile at all
// (E-CLI-007) and names both the variable and the path.
//
// Leaving the variable unset is unaffected: the ordinary search
// (stdSearchDirs) then resolves the repository's, the installed or the
// build-root `std/` as it always did.
func ExplicitStdDir() (string, error) {
	dir := os.Getenv(StdEnvVar)
	if dir == "" {
		return "", nil
	}
	if !HoldsStdSources(dir) {
		return "", fmt.Errorf(
			"%s=%s does not name a standard-library directory: it holds no `.kova` module "+
				"(a `<name>.kova` file or a `<name>/mod.kova` directory module) and no "+
				"`runtime/*.kova` runtime source. Set it to the directory that holds the standard "+
				"library -- the one `make build` finds as `std/` -- or unset it to use the tree "+
				"the compiler was built against.",
			StdEnvVar, dir)
	}
	return dir, nil
}

// HoldsStdSources reports whether dir is a directory holding standard-library
// sources: a `<name>.kova` module (or a `<name>/mod.kova` directory module) at
// its top level, or the `runtime/*.kova` sources every compiled program is
// built with.
//
// The check is deliberately about *sources*, not about the directory's name: a
// measurement recipe copies std/ to `$TMPDIR/std_gc_at_HEAD` and points
// KOVA_STD at the copy, and a name test would reject every such tree. It is
// also deliberately structural rather than a spelling of the two layouts: what
// makes a directory usable is that the compiler can find a module or the
// runtime in it, and that is what is checked.
func HoldsStdSources(dir string) bool {
	fi, err := os.Stat(dir)
	if err != nil || !fi.IsDir() {
		return false
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		name := e.Name()
		if !e.IsDir() {
			if strings.HasSuffix(name, ".kova") {
				return true
			}
			continue
		}
		if name == "runtime" {
			runtimeEntries, err := os.ReadDir(filepath.Join(dir, name))
			if err != nil {
				continue
			}
			for _, r := range runtimeEntries {
				if !r.IsDir() && strings.HasSuffix(r.Name(), ".kova") {
					return true
				}
			}
			continue
		}
		// A directory module (`<name>/mod.kova`) is a module without being a
		// top-level .kova file.
		if fi, err := os.Stat(filepath.Join(dir, name, "mod.kova")); err == nil && !fi.IsDir() {
			return true
		}
	}
	return false
}

// stdSearchDirs returns the directories that may hold the standard library
// (each is searched as `<dir>/<name>.kova` and `<dir>/<name>/mod.kova`), in
// priority order:
//
//  1. $KOVA_STD, when set: an explicit instruction, so it comes first. It is
//     also the one candidate that is *checked*: an explicit value that names
//     no std sources is an error (see ExplicitStdDir), not a hint to ignore.
//  2. directories derived from the running executable -- `<exe-dir>/std` (the
//     in-tree layout `make build` produces), `<exe-dir>/../std` and
//     `<exe-dir>/../share/kova/std` (the installed `<prefix>/bin/kova` layout).
//  3. `<build-root>/std`, the project root baked in at build time (see
//     SetBuildRoot) -- the fallback for a relocated binary.
//  4. `<dir>/std` walking up to 8 parent directories from the current working
//     directory: the historical development-build behaviour, kept as a
//     fallback so a checkout still works without any of the above.
//  5. `/usr/local/share/kova/std` (system-wide install).
//
// The executable's own directory deliberately comes before the current working
// directory: that ordering is what makes `kova run` find `std` from any
// directory, which the old cwd-only candidate list could not do.
func stdSearchDirs() []string {
	var dirs []string
	seen := map[string]bool{}
	add := func(p string) {
		if p == "" || seen[p] {
			return
		}
		seen[p] = true
		dirs = append(dirs, p)
	}
	if env := os.Getenv(StdEnvVar); env != "" {
		add(env)
	}
	for _, d := range executableDirs() {
		add(filepath.Join(d, "std"))
		add(filepath.Join(d, "..", "std"))
		add(filepath.Join(d, "..", "share", "kova", "std"))
	}
	if buildRoot != "" {
		add(filepath.Join(buildRoot, "std"))
	}
	// Walk up from cwd looking for a `std/` directory (typical for development
	// builds run from the project root).
	if cwd, err := os.Getwd(); err == nil {
		d := cwd
		for i := 0; i < 8; i++ {
			add(filepath.Join(d, "std"))
			parent := filepath.Dir(d)
			if parent == d {
				break
			}
			d = parent
		}
	}
	add(filepath.Join("/usr/local/share/kova", "std"))
	return dirs
}

// RuntimeSources returns the Kova source files that implement the runtime the
// compiler bundles into every program it builds: std/runtime/*.kova.
//
// They are ordinary Kova modules, so they are found the same way a `use std::`
// module is (stdSearchDirs: $KOVA_STD, the executable's own std/, the build
// root, a std/ above the cwd, the system install). That is deliberate - the
// runtime a compiler uses must be the runtime that ships beside it, not one
// found relative to whatever directory the user happens to be in.
//
// The files are returned in sorted order so that the module the compiler sees
// is the same on every machine and every run, which keeps emitted IR
// reproducible.
func RuntimeSources() ([]string, error) {
	var candidates []string
	for _, d := range stdSearchDirs() {
		dir := filepath.Join(d, "runtime")
		entries, err := os.ReadDir(dir)
		if err != nil {
			candidates = append(candidates, dir)
			continue
		}
		var files []string
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".kova") {
				continue
			}
			files = append(files, filepath.Join(dir, e.Name()))
		}
		if len(files) > 0 {
			sort.Strings(files)
			return files, nil
		}
		candidates = append(candidates, dir)
	}
	return nil, fmt.Errorf(
		"no Kova runtime source found: looked for std/runtime/*.kova in\n  %s\nhint: set KOVA_STD=/path/to/std to point at the standard library explicitly",
		strings.Join(candidates, "\n  "))
}

// findStdModuleFile resolves a standard-library module name (e.g. "string") to
// a file path, searching stdSearchDirs in order. A name may be multi-segment
// ("net/tcp"), in which case it is joined as a relative path under each
// directory.
//
// When nothing matches, the error names the module spelling and lists every
// candidate path that was tried (plus the KOVA_STD override), so the user can
// see where the compiler looked instead of only being told "not found".
func (l *Loader) findStdModuleFile(name string) (string, error) {
	var candidates []string
	for _, d := range stdSearchDirs() {
		candidates = append(candidates,
			filepath.Join(d, name+".kova"),
			filepath.Join(d, name, "mod.kova"))
	}
	for _, p := range candidates {
		// A directory named like the module file (e.g. a `child.kova/`
		// directory) is not a module: resolving it would turn the load into a
		// confusing "read <path>: is a directory" I/O failure.
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			return p, nil
		}
	}
	return "", fmt.Errorf(
		"no std/%s.kova or std/%s/mod.kova found\nsearched:\n  %s\nhint: set KOVA_STD=/path/to/std to point at the standard library explicitly",
		name, name, strings.Join(candidates, "\n  "))
}

func (l *Loader) findModuleFile(modName, parentFile string) (string, error) {
	parentDir := filepath.Dir(parentFile)
	p := filepath.Join(parentDir, modName+".kova")
	if _, err := os.Stat(p); err == nil {
		return p, nil
	}
	p = filepath.Join(parentDir, modName, "mod.kova")
	if _, err := os.Stat(p); err == nil {
		return p, nil
	}
	return "", fmt.Errorf("no %s.kova or %s/mod.kova found", modName, modName)
}

// modulePathForFile derives a module's path from the source file's location in
// the nova, so that one file reached through two different `mod` declarations
// gets one module path. `findModuleFile` resolves `mod a;` in the parent
// directory of the declaring file, which for `b.kova` at the nova root is the
// nova root itself: `main.kova`'s `mod a;` and `b.kova`'s `mod a;` both name
// the same a.kova. Deriving "a" from main's declaration but "b::a" from b's
// used to read, parse and register that one file twice, and the resolver then
// rejected its declarations with a spurious "duplicate type" -- an ordinary
// three-module program (each module naming the module it imports) was
// unwritable.
//
// A file inside the nova maps to its nova-relative path with the extension
// dropped and separators turned into "::" (utils.kova -> "utils",
// sub/x.kova -> "sub::x"). A directory module root (foo/mod.kova) maps to its
// directory ("foo"), and main.kova/lib.kova map to the root module (""). This
// is the same naming the flat directory walk already uses, and it is
// independent of which declaration happens to be visited first.
//
// A file outside the nova has no nova-relative identity (a standard-library
// module installed at /usr/local/share/kova/std, say), so the declaring
// module's child path is used instead -- that is the explicit path the
// standard-library loader already passes.
func (l *Loader) modulePathForFile(filePath, declModPath, declName string) string {
	rel, err := filepath.Rel(l.novaDir, canonicalPath(filePath))
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return childModulePath(declModPath, declName)
	}
	rel = filepath.ToSlash(strings.TrimSuffix(rel, ".kova"))
	// A directory module root is named after its directory: foo/mod.kova -> foo.
	if strings.HasSuffix(rel, "/mod") {
		rel = strings.TrimSuffix(rel, "/mod")
	}
	if rel == "main" || rel == "lib" {
		return ""
	}
	return strings.ReplaceAll(rel, "/", "::")
}

// childModulePath is the historical "declaring module + child name" spelling,
// used only when the resolved file has no nova-relative identity.
func childModulePath(modPath, name string) string {
	if modPath == "" {
		return name
	}
	return modPath + "::" + name
}

// LoadDirectory loads every `.kova` file under dir as a top-level module. It is
// the entry mode `cmd/kova` falls back to when a directory argument has neither
// a kova.toml nor a main.kova/lib.kova, so there is no entry file to start a
// `mod`-driven traversal from: the directory *is* the nova.
//
// The module list it returns is unchanged from the historical flat walk (every
// `.kova` file, named after its path relative to dir, with main.kova/lib.kova
// mapping to the root module). What is no longer missing is cycle detection:
// because the walk never follows a `mod` declaration, a nova whose files
// import each other in a loop -- `a.kova` declaring `mod b;` and `b.kova`
// declaring `mod a;` -- used to be loaded flat and type-checked "successfully",
// silently accepting in this mode exactly what the entry-file loader rejects
// with "import cycle detected". See LoadWalk for how that is diagnosed; the same
// method also resolves `use std.X;`, so a library-style nova can use the
// standard library without being rewritten as an entry-file nova.
func LoadDirectory(dir string, bag *diagnostics.Bag) ([]*LoadedModule, error) {
	return New(dir, bag).LoadWalk(dir)
}

// LoadWalk loads every `.kova` file under dir (in lexical walk order, as
// LoadDirectory always has) and additionally validates the `mod` graph of those
// files against the same Unseen/Loading/Loaded/Failed state machine that the
// entry-file loader uses.
//
// `use std.X;` resolves here too: after the walk, every `std.X` reference in a
// walked file is loaded through the entry-file loader's own standard-library
// resolution (findStdModuleFile + loadModule), so `std` is usable in this entry
// mode as well and an unknown `std.nope` is reported with the same
// "standard-library module 'std::nope' not found" diagnostic the entry-file
// mode produces. The flat module list is unchanged: the walked files keep their
// path-derived module names and the std modules are appended to the list.
//
// Only edges between walked files are followed: a `mod` declaration that
// resolves outside dir is not part of this nova, and a file that resolves to
// itself, or a chain that returns to a file still on the active import stack,
// is reported with the same chain and the same source location as entry-file
// mode would produce. The walk stays flat (each file is loaded once, under its
// path-derived module name), so a cyclic nova is now *rejected* rather than
// silently accepted, but the module list itself does not change and a diamond
// (`a -> c` and `b -> c`) or a repeated `mod` stays valid.
//
// I/O failures (an unreadable file, a missing directory) are returned as a Go
// error; a cycle is a source-level problem and is reported through the
// diagnostic bag, exactly as in Load.
func (l *Loader) LoadWalk(dir string) ([]*LoadedModule, error) {
	var paths []string
	err := filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() || !strings.HasSuffix(path, ".kova") {
			return nil
		}
		paths = append(paths, path)
		return nil
	})
	if err != nil {
		return nil, err
	}

	// Parse every file once, in walk order, and remember the parsed file under
	// its canonical path so the cycle validation below needs no second read.
	parsed := make(map[string]*ast.File, len(paths))
	fileOf := make(map[string]string, len(paths))
	for _, path := range paths {
		sf, err := source.Read(path)
		if err != nil {
			return nil, err
		}
		p := parser.New(sf, l.bag)
		f := p.ParseFile()
		rel, _ := filepath.Rel(dir, path)
		modPath := strings.TrimSuffix(rel, ".kova")
		modPath = strings.ReplaceAll(modPath, string(filepath.Separator), "::")
		if modPath == "main" || modPath == "lib" {
			modPath = ""
		}
		l.modules = append(l.modules, &LoadedModule{
			ModulePath: modPath,
			FilePath:   path,
			File:       f,
		})
		key := canonicalPath(path)
		parsed[key] = f
		fileOf[key] = path
	}

	// Validate the import graph. The walk order is lexical, so the chain in the
	// diagnostic always starts at the alphabetically first walked file that
	// reaches the cycle -- deterministic, and the same file order the entry-file
	// mode reports for the equivalent nova.
	for _, path := range paths {
		l.checkWalkImports(canonicalPath(path), parsed, fileOf)
	}

	// Resolve the standard library the same way the entry-file loader does.
	// Without this, `use std.X;` in a walked file was left to the type checker,
	// which has no module "std" in the flat module list and rejects it with
	// "unresolved module path: std" -- so a library-style nova could not use
	// the standard library at all, while the identical `use std.X;` inside an
	// entry file worked. Each `std.X` is loaded at module path "std::X" and
	// appended to the flat list, exactly as Load produces it.
	//
	// The walk stays flat and the load stays bounded, because this reuses the
	// entry-file machinery rather than a second traversal: a std module is
	// loaded at most once (loadStdUses skips a path whose state is no longer
	// Unseen and loadModule re-checks it), and a std module that `mod`-imports
	// back into itself, or a cyclic pair inside the std directory, is reported
	// by loadModule's Unseen/Loading/Loaded/Failed check with the same cycle
	// chain and location as in entry-file mode.
	l.loadStdUses()

	return l.modules, nil
}

// checkWalkImports is the walk-mode counterpart of loadModule's `mod`
// traversal. It walks the import graph rooted at one walked file, marking files
// Loading while their imports are visited and Loaded only once all of them
// loaded, and reports a cycle when a `mod` declaration resolves to a file that
// is still Loading -- i.e. to a file on the active import stack. Files already
// Loaded or Failed are skipped, so each file is validated once and a shared
// dependency stays valid.
//
// It reports whether the subtree rooted at key loaded completely, and a failure
// (a cycle anywhere below) marks every file on the path Failed, so a file that
// imports a cycle is never reported as Loaded.
func (l *Loader) checkWalkImports(key string, parsed map[string]*ast.File, fileOf map[string]string) bool {
	switch l.fileStates[key] {
	case Loaded:
		return true
	case Loading, Failed:
		// Loading here means the caller already found the cycle this file is
		// part of; Failed means it was rejected earlier in this validation.
		return false
	}
	f := parsed[key]
	if f == nil {
		return true
	}
	l.fileStates[key] = Loading
	l.stack = append(l.stack, importFrame{FilePath: key})
	complete := true
	// walkChildren follows every file `mod` declaration, descending into inline
	// module bodies (`mod foo { ... }`) exactly as loadModule does, so a nested
	// `mod util;` is validated (and diagnosed when missing) in this entry mode
	// too.
	var walkChildren func(items []ast.Item)
	walkChildren = func(items []ast.Item) {
		for _, item := range items {
			md, ok := item.(*ast.ModDecl)
			if !ok {
				continue
			}
			if md.Inline {
				walkChildren(md.Items)
				continue
			}
			// The walk only compiles the files it found, so an unresolvable
			// `mod` is never *followed* here -- but it is still a broken
			// reference and is reported at the `mod` declaration with the same
			// message entry-file mode produces. The walk does not invent a
			// cycle for it: a missing file simply has no import edge to
			// traverse.
			subFile, err := l.findModuleFile(md.Name, fileOf[key])
			if err != nil {
				l.bag.Error(diagnostics.EModNotFound, md.S, "module '%s' not found: %v", md.Name, err)
				complete = false
				continue
			}
			subKey := canonicalPath(subFile)
			if _, walked := parsed[subKey]; !walked {
				continue
			}
			switch l.fileStates[subKey] {
			case Loading:
				// The file is still being loaded further up the stack:
				// following this import would loop, and in this entry mode it
				// would have gone unreported. This is the same check, chain and
				// source location loadModule produces.
				l.reportCycle(subKey, md.S)
				l.fileStates[subKey] = Failed
				complete = false
				continue
			case Failed:
				complete = false
				continue
			case Loaded:
				continue
			}
			if !l.checkWalkImports(subKey, parsed, fileOf) {
				complete = false
			}
		}
	}
	walkChildren(f.Items)
	l.stack = l.stack[:len(l.stack)-1]
	if complete {
		l.fileStates[key] = Loaded
	} else {
		l.fileStates[key] = Failed
	}
	return complete
}
