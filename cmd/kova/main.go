// Package main is the kova command-line compiler driver.
//
// Usage:
//
//	kova build <file.kova> [-o output]
//	kova run  <file.kova> [args...]
//	kova check <file.kova>
//	kova ir   <file.kova> [-o out.ll]
//
// The driver orchestrates: lex -> parse -> sema -> LLVM IR emit ->
// (optional) opt -> llc -> link with libkova.a -> executable.
package main

import (
	"flag"
	"fmt"
	"io/ioutil"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/kova/kova-compiler/pkg/ast"
	"github.com/kova/kova-compiler/pkg/codegen/llvm"
	"github.com/kova/kova-compiler/pkg/diagnostics"
	"github.com/kova/kova-compiler/pkg/manifest"
	"github.com/kova/kova-compiler/pkg/modloader"
	"github.com/kova/kova-compiler/pkg/parser"
	"github.com/kova/kova-compiler/pkg/rtsrc"
	"github.com/kova/kova-compiler/pkg/sema"
	"github.com/kova/kova-compiler/pkg/source"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	cmd := os.Args[1]
	args := os.Args[2:]
	switch cmd {
	case "build":
		cmdBuild(args)
	case "run":
		cmdRun(args)
	case "check":
		cmdCheck(args)
	case "ir":
		cmdIR(args)
	case "help", "-h", "--help":
		usage()
	default:
		fmt.Fprintf(os.Stderr, "unknown command: %s\n", cmd)
		usage()
		os.Exit(2)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, `Kova compiler
Usage:
  kova build <file.kova> [-o output]      Compile to native executable
  kova run  <file.kova> [args...]          Compile and execute
  kova check <file.kova>                   Type-check only
  kova ir  <file.kova> [-o out.ll]        Emit LLVM IR only
  kova help                                 Show this help

Options:
  -o PATH    Output path (default: a.out for build, out.ll for ir)
  -O LEVEL   Optimization level (0, 1, 2, 3) (default 0)
  -v         Verbose output
  --keep-ll  Keep intermediate .ll file
  --keep-o   Keep intermediate .o file
  --no-runtime
             Link without runtime/kova.c, for a program whose outside calls are
             all extern "C" fn declarations of libc functions

Environment:
  KOVA_RUNTIME      Path to runtime/kova.c (or its directory); overrides the search
  KOVA_RUNTIME_DIR  Directory holding runtime/kova.c`)
}

type opts struct {
	output   string
	optLevel int
	verbose  bool
	keepLL   bool
	keepO    bool
	// noRuntime links the program without runtime/kova.c, for a program whose
	// only outside calls are libc functions it declares itself with `extern`.
	// The flag is what makes "no C runtime" a checkable property rather than a
	// claim: the link line either contains the runtime source or it does not.
	noRuntime bool
}

func parseFlags(args []string, fileArgExpected bool) ([]string, *opts) {
	o := &opts{optLevel: 0}
	var files []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch a {
		case "-o":
			if i+1 < len(args) {
				o.output = args[i+1]
				i++
			}
		case "-O":
			if i+1 < len(args) {
				fmt.Sscanf(args[i+1], "%d", &o.optLevel)
				i++
			}
		case "-v":
			o.verbose = true
		case "--keep-ll":
			o.keepLL = true
		case "--keep-o":
			o.keepO = true
		case "--no-runtime":
			o.noRuntime = true
		default:
			if strings.HasPrefix(a, "-") {
				fmt.Fprintln(os.Stderr, diagnostics.Line(diagnostics.ECliInput, "unknown flag: %s", a))
				os.Exit(2)
			}
			files = append(files, a)
		}
	}
	if fileArgExpected && len(files) == 0 {
		fmt.Fprintln(os.Stderr, diagnostics.Line(diagnostics.ECliInput, "no input file"))
		os.Exit(2)
	}
	return files, o
}

// fail reports a compiler-driver failure that has no source span and exits.
//
// Driver failures (a missing input file, a failing linker) cannot go through
// the diagnostic bag because there is no span to attach them to, but they are
// still compiler errors, so they carry a registry code like every other one.
// diagnostics.Line renders exactly the shape the bag renders.
func fail(code diagnostics.Code, format string, args ...any) {
	fmt.Fprintln(os.Stderr, diagnostics.Line(code, format, args...))
	os.Exit(1)
}

// compileToIR runs the front-end and returns the path to a .ll file.
func compileToIR(files []string, o *opts) (string, *diagnostics.Bag) {
	bag := diagnostics.NewBag()

	// The standard-library search is independent of the working directory: the
	// module loader looks beside the running executable itself, and the project
	// root baked in at build time (the same -ldflags value the C-runtime lookup
	// uses) is forwarded so a relocated binary still finds `<root>/std`.
	modloader.SetBuildRoot(buildRuntimeDir)

	// Discover and load modules. If the input is a single file, try
	// module-based loading first (honoring `mod` declarations). If the
	// input is a directory, load via kova.toml or directory walk.
	var astFiles []*ast.File
	var modulePaths []string

	if len(files) == 1 {
		fi, err := os.Stat(files[0])
		if err != nil {
			fail(diagnostics.ECliInputRead, "%v", err)
			os.Exit(1)
		}
		if fi.IsDir() {
			// Directory mode: use manifest or directory walk
			manifest, err := manifest.Load(files[0])
			if err != nil {
				// Fallback: directory walk
				modules, walkErr := modloader.LoadDirectory(files[0], bag)
				if walkErr != nil {
					fail(diagnostics.ECliModuleLoad, "%v", walkErr)
					os.Exit(1)
				}
				for _, lm := range modules {
					astFiles = append(astFiles, lm.File)
					modulePaths = append(modulePaths, lm.ModulePath)
				}
				manifest = nil
			}
			if manifest != nil {
				// Module-based loading from entry file
				loader := modloader.New(files[0], bag)
				modules, loadErr := loader.Load(manifest.EntryFile)
				if loadErr != nil {
					fail(diagnostics.ECliModuleLoad, "%v", loadErr)
					os.Exit(1)
				}
				for _, lm := range modules {
					astFiles = append(astFiles, lm.File)
					modulePaths = append(modulePaths, lm.ModulePath)
				}
			}
		} else {
			// Single file mode: try module-based loading (honors mod declarations)
			dir := filepath.Dir(files[0])
			loader := modloader.New(dir, bag)
			modules, loadErr := loader.Load(files[0])
			if loadErr != nil {
				fail(diagnostics.ECliModuleLoad, "%v", loadErr)
				os.Exit(1)
			}
			for _, lm := range modules {
				astFiles = append(astFiles, lm.File)
				modulePaths = append(modulePaths, lm.ModulePath)
			}
		}
	} else {
		// Multiple files specified explicitly
		for _, path := range files {
			sf, err := source.Read(path)
			if err != nil {
				fail(diagnostics.ECliInputRead, "%v", err)
				os.Exit(1)
			}
			p := parser.New(sf, bag)
			f := p.ParseFile()
			astFiles = append(astFiles, f)
			modulePaths = append(modulePaths, "")
		}
	}

	if bag.HasErrors() {
		bag.Render(os.Stderr, fetchSource)
		return "", bag
	}

	// The runtime is Kova source, not a C archive: std/runtime/*.kova is
	// parsed and compiled into the same module as the user's program. Its
	// functions are `extern "C" fn` with bodies, so they define the exact
	// `kova_*` symbols the emitter calls (see pkg/rtsrc).
	rtFiles, rtPaths, rtErr := rtsrc.Files(bag)
	if rtErr != nil {
		fail(diagnostics.ECliModuleLoad, "%v", rtErr)
	}
	astFiles = append(astFiles, rtFiles...)
	modulePaths = append(modulePaths, rtPaths...)
	if bag.HasErrors() {
		bag.Render(os.Stderr, fetchSource)
		return "", bag
	}

	prog := sema.AnalyzeModules(astFiles, modulePaths, bag)
	if bag.HasErrors() {
		bag.Render(os.Stderr, fetchSource)
		return "", bag
	}
	// Warnings (for example unreachable match arms) do not stop
	// compilation, but they must still be shown to the user.
	if bag.HasWarnings() {
		bag.Render(os.Stderr, fetchSource)
	}
	// Emit LLVM IR
	emitter := llvm.New(prog)
	ir := emitter.Emit()
	tmp, err := ioutil.TempFile("", "kova-*.ll")
	if err != nil {
		fail(diagnostics.ECliOutput, "%v", err)
		os.Exit(1)
	}
	if _, err := tmp.WriteString(ir); err != nil {
		fail(diagnostics.ECliOutput, "%v", err)
		os.Exit(1)
	}
	tmp.Close()
	if o.verbose {
		fmt.Fprintf(os.Stderr, "wrote LLVM IR: %s (%d bytes)\n", tmp.Name(), len(ir))
	}
	return tmp.Name(), bag
}

// astFile is just a wrapper holding the source path and parsed file.
type astFile struct {
	path string
	file *ast.File
}

// fetchSource loads source text for diagnostics rendering.
func fetchSource(path string) (string, error) {
	b, err := ioutil.ReadFile(path)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// ---- Commands ----

func cmdCheck(args []string) {
	files, o := parseFlags(args, true)
	_, bag := compileToIR(files, o)
	if !bag.HasErrors() {
		fmt.Fprintf(os.Stderr, "OK: %d file(s) type-checked\n", len(files))
	} else {
		os.Exit(1)
	}
}

func cmdIR(args []string) {
	files, o := parseFlags(args, true)
	out := o.output
	if out == "" {
		out = "out.ll"
	}
	llPath, bag := compileToIR(files, o)
	if bag.HasErrors() {
		os.Exit(1)
	}
	data, err := ioutil.ReadFile(llPath)
	if err != nil {
		fail(diagnostics.ECliOutput, "%v", err)
		os.Exit(1)
	}
	if err := ioutil.WriteFile(out, data, 0644); err != nil {
		fail(diagnostics.ECliOutput, "%v", err)
		os.Exit(1)
	}
	fmt.Fprintf(os.Stderr, "wrote LLVM IR to %s\n", out)
}

func cmdBuild(args []string) {
	files, o := parseFlags(args, true)
	out := o.output
	if out == "" {
		out = "a.out"
	}
	buildExe(files, out, o)
}

func cmdRun(args []string) {
	files, o := parseFlags(args, true)
	// Remaining args after the input file are program arguments.
	var progArgs []string
	if len(files) > 1 {
		progArgs = files[1:]
		files = files[:1]
	}
	tmp, err := ioutil.TempFile("", "kova-exe-*")
	if err != nil {
		fail(diagnostics.ECliOutput, "%v", err)
		os.Exit(1)
	}
	tmp.Close()
	os.Remove(tmp.Name())
	exePath := tmp.Name()
	buildExe(files, exePath, o)
	// Execute
	cmd := exec.Command(exePath, progArgs...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Stdin = os.Stdin
	if err := cmd.Run(); err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			os.Exit(ee.ExitCode())
		}
		fail(diagnostics.ECliRun, "%v", err)
		os.Exit(1)
	}
	os.Remove(exePath)
}

// buildExe orchestrates the full native build pipeline.
func buildExe(files []string, out string, o *opts) {
	llPath, bag := compileToIR(files, o)
	if bag.HasErrors() {
		os.Exit(1)
	}
	defer func() {
		if !o.keepLL {
			os.Remove(llPath)
		}
	}()
	// A program that declares every outside symbol itself (`extern "C" fn
	// write(...)`) needs nothing but libc, so --no-runtime links the object
	// alone. This is the substrate the no-C runtime port builds on: it proves a
	// program can reach libc without the runtime in the link line at all.
	if o.noRuntime {
		objPath := strings.TrimSuffix(llPath, ".ll") + ".o"
		if err := llcToObj(llPath, objPath, o); err != nil {
			fail(diagnostics.ECliToolchain, "%v", err)
			os.Exit(1)
		}
		if !o.keepO {
			defer os.Remove(objPath)
		}
		if err := linkExe([]string{objPath}, out); err != nil {
			fail(diagnostics.ECliToolchain, "%v", err)
			os.Exit(1)
		}
		if o.verbose {
			fmt.Fprintf(os.Stderr, "wrote executable (no runtime): %s\n", out)
		}
		return
	}
	rtSrc, err := findRuntime()
	if err != nil {
		// findRuntime already enumerated every path it tried; the gcc
		// failure this replaces ("cc1: fatal error: runtime/kova.c: No
		// such file or directory") named neither the paths nor the fix.
		fail(diagnostics.ECliToolchain, "%v", err)
		os.Exit(1)
	}
	// 1. Compile runtime C to .o
	rtObj, err := compileRuntime(rtSrc)
	if err != nil {
		fail(diagnostics.ECliToolchain, "%v", err)
		os.Exit(1)
	}
	defer os.Remove(rtObj)
	// 2. Compile .ll to .o via llc or clang
	objPath := strings.TrimSuffix(llPath, ".ll") + ".o"
	if err := llcToObj(llPath, objPath, o); err != nil {
		fail(diagnostics.ECliToolchain, "%v", err)
		os.Exit(1)
	}
	if !o.keepO {
		defer os.Remove(objPath)
	}
	// 3. Link into native executable
	if err := linkExe([]string{objPath, rtObj}, out); err != nil {
		fail(diagnostics.ECliToolchain, "%v", err)
		os.Exit(1)
	}
	if o.verbose {
		fmt.Fprintf(os.Stderr, "wrote executable: %s\n", out)
	}
}

// ---------------------------------------------------------------------------
// Runtime lookup
//
// Every native build links the C runtime (runtime/kova.c) into the produced
// executable, so the compiler has to locate that source file no matter which
// directory it was invoked from. The historical implementation only tried
// "runtime/kova.c" relative to the *current working directory* first, so
// `kova run`/`build` worked from the repository root and failed everywhere
// else with a gcc error naming a path the user never chose:
//
//	error: compile runtime (gcc): exit status 1
//	cc1: fatal error: runtime/kova.c: No such file or directory
//
// The runtime is now resolved relative to the running *executable* (both the
// in-tree layout and the `<prefix>/bin` install layout), with a build-time
// fallback baked in by the Makefile, an explicit environment override, and a
// diagnostic that lists every path that was tried.
// ---------------------------------------------------------------------------

// Environment overrides for the runtime search.
const (
	// runtimeEnvVar names the runtime source file itself (or the directory
	// that holds it). Because it is an explicit instruction it is used as
	// given: if it does not resolve, that is reported instead of silently
	// falling back to a different runtime.
	runtimeEnvVar = "KOVA_RUNTIME"
	// runtimeDirEnvVar names a directory holding runtime/kova.c.
	runtimeDirEnvVar = "KOVA_RUNTIME_DIR"
	// runtimeRelPath is the runtime's location relative to a Kova root.
	runtimeRelPath = "runtime/kova.c"
)

// buildRuntimeDir is the project root at *build* time. The Makefile injects it
// with
//
//	go build -ldflags "-X main.buildRuntimeDir=$(ROOT_DIR)"
//
// and it is the fallback that keeps a *relocated* binary working: unlike the
// candidates derived from the executable's own path it still names the tree the
// binary was compiled in (for example after `make install`). Without the linker
// flag it is empty and simply skipped.
//
// The same root is forwarded to the module loader (modloader.SetBuildRoot) so
// the standard library is found at `<root>/std` under the same conditions: the
// C runtime and `std/` live in the tree the binary was built in, and both
// lookups have to work from any working directory.
var buildRuntimeDir string

// executableDirs returns the directories to treat as "next to the binary".
// os.Executable() is preferred because it resolves the real path of the running
// program (a PATH lookup, a symlink, /proc/self/exe), so a binary invoked as
// `kova` still finds a runtime that sits beside it; os.Args[0] is a fallback for
// platforms where os.Executable fails.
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

// runtimeCandidates lists the paths to try, in priority order.
//
// The directory holding the running executable comes first, so both supported
// layouts work from any working directory:
//
//   - in-tree:   make build puts ./kova next to ./runtime/kova.c
//   - installed: <prefix>/bin/kova with the runtime under <prefix> (either
//     <prefix>/runtime/kova.c or <prefix>/share/kova/runtime/kova.c)
//
// The build-time root, the current working directory and the historical
// /usr/local/share path follow as fallbacks for relocated or hand-copied
// binaries; in particular the cwd candidate preserves the old behaviour for
// anyone who relied on it. Unlike before, the cwd is no longer consulted
// first, which is exactly what broke `kova run` outside the repository root.
func runtimeCandidates(binDirs []string, bakedDir, cwd string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(p string) {
		if p == "" || seen[p] {
			return
		}
		seen[p] = true
		out = append(out, p)
	}
	for _, d := range binDirs {
		add(filepath.Join(d, "runtime", "kova.c"))
		add(filepath.Join(d, "..", "runtime", "kova.c"))
		add(filepath.Join(d, "..", "share", "kova", "runtime", "kova.c"))
	}
	if bakedDir != "" {
		add(filepath.Join(bakedDir, "runtime", "kova.c"))
	}
	if cwd != "" {
		add(filepath.Join(cwd, "runtime", "kova.c"))
	}
	add("/usr/local/share/kova/runtime/kova.c")
	return out
}

// searchRuntime returns the first candidate that names an existing file, as an
// absolute path. When nothing matches it reports every path it tried, so the
// user can see which locations were consulted instead of reading a gcc error.
func searchRuntime(paths []string) (string, error) {
	for _, p := range paths {
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			return absPath(p), nil
		}
	}
	return "", fmt.Errorf(
		"cannot find the Kova C runtime (%s)\nsearched:\n  %s\nhint: set %s=/path/to/%s (or %s=/path/to/runtime) to point at it explicitly",
		runtimeRelPath, strings.Join(paths, "\n  "),
		runtimeEnvVar, runtimeRelPath, runtimeDirEnvVar)
}

// runtimeInDir resolves runtime/kova.c (or kova.c) inside dir.
func runtimeInDir(dir string) (string, bool) {
	for _, p := range []string{
		filepath.Join(dir, "runtime", "kova.c"),
		filepath.Join(dir, "kova.c"),
	} {
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			return absPath(p), true
		}
	}
	return "", false
}

// findRuntime resolves the path to the C runtime source (runtime/kova.c).
//
// Resolution order:
//  1. $KOVA_RUNTIME      - explicit file (or directory); an absent path is an
//     error, because the user asked for that runtime specifically.
//  2. $KOVA_RUNTIME_DIR  - explicit directory holding the runtime.
//  3. paths derived from the executable's directory, then the build-time root,
//     then the current working directory (see runtimeCandidates).
func findRuntime() (string, error) {
	if v := strings.TrimSpace(os.Getenv(runtimeEnvVar)); v != "" {
		if fi, err := os.Stat(v); err == nil {
			if fi.IsDir() {
				if p, ok := runtimeInDir(v); ok {
					return p, nil
				}
				return "", fmt.Errorf("%s=%s does not contain %s", runtimeEnvVar, v, runtimeRelPath)
			}
			return absPath(v), nil
		}
		return "", fmt.Errorf("%s=%s: no such file or directory", runtimeEnvVar, v)
	}
	if v := strings.TrimSpace(os.Getenv(runtimeDirEnvVar)); v != "" {
		if p, ok := runtimeInDir(v); ok {
			return p, nil
		}
		return "", fmt.Errorf("%s=%s does not contain %s", runtimeDirEnvVar, v, runtimeRelPath)
	}
	cwd, _ := os.Getwd()
	return searchRuntime(runtimeCandidates(executableDirs(), buildRuntimeDir, cwd))
}

// absPath returns the absolute form of p, falling back to p itself when the
// current directory cannot be determined.
func absPath(p string) string {
	if abs, err := filepath.Abs(p); err == nil {
		return abs
	}
	return p
}

// compileRuntime compiles the Kova C runtime to an object file.
func compileRuntime(csrc string) (string, error) {
	obj, err := ioutil.TempFile("", "kova-rt-*.o")
	if err != nil {
		return "", err
	}
	obj.Close()
	objPath := obj.Name()
	// Prefer gcc for the runtime C compilation (clang in the build env
	// may be missing libclang-cpp shared library).
	if path, err := exec.LookPath("gcc"); err == nil {
		cmd := exec.Command(path, "-c", "-O2", "-fPIC", csrc, "-o", objPath)
		if out, err := cmd.CombinedOutput(); err != nil {
			return "", fmt.Errorf("compile runtime (gcc): %w\n%s", err, out)
		}
		return objPath, nil
	}
	if path, err := exec.LookPath("cc"); err == nil {
		cmd := exec.Command(path, "-c", "-O2", "-fPIC", csrc, "-o", objPath)
		if out, err := cmd.CombinedOutput(); err != nil {
			return "", fmt.Errorf("compile runtime (cc): %w\n%s", err, out)
		}
		return objPath, nil
	}
	for _, tool := range []string{"clang", "clang-19"} {
		if path, err := exec.LookPath(tool); err == nil {
			cmd := exec.Command(path, "-c", "-O2", "-fPIC", csrc, "-o", objPath)
			if _, err := cmd.CombinedOutput(); err == nil {
				return objPath, nil
			}
		}
	}
	return "", fmt.Errorf("no C compiler found (tried gcc, cc, clang, clang-19)")
}

// llcToObj compiles LLVM IR to an object file. Uses llc-19, llc, or
// clang-19 / clang as fallback.
func llcToObj(llPath, objPath string, o *opts) error {
	optLevel := fmt.Sprintf("-O%d", o.optLevel)
	var lastErr error
	// Try llc first (preferred because clang may be missing shared libs).
	// We request PIC code so that linking with PIE works on modern distros.
	pieFlag := "-relocation-model=pic"
	for _, tool := range []string{"llc-19", "llc"} {
		path, err := exec.LookPath(tool)
		if err != nil {
			continue
		}
		cmd := exec.Command(path, optLevel, pieFlag, "-filetype=obj", "-o", objPath, llPath)
		out, err := cmd.CombinedOutput()
		if err == nil {
			return nil
		}
		lastErr = fmt.Errorf("%s: %w\n%s", tool, err, out)
	}
	// Fall back to clang compiling .ll directly
	for _, tool := range []string{"clang", "clang-19"} {
		path, err := exec.LookPath(tool)
		if err != nil {
			continue
		}
		cmd := exec.Command(path, optLevel, "-fPIC", "-c", "-x", "ir", llPath, "-o", objPath)
		out, err := cmd.CombinedOutput()
		if err == nil {
			return nil
		}
		lastErr = fmt.Errorf("%s: %w\n%s", tool, err, out)
	}
	if lastErr == nil {
		return fmt.Errorf("no LLVM IR compiler found (tried llc-19, llc, clang, clang-19)")
	}
	return lastErr
}

// linkExe links object files into a native executable.
func linkExe(objs []string, out string) error {
	// Prefer gcc/clang as linker driver (pulls in libc automatically).
	for _, tool := range []string{"gcc", "cc", "clang", "clang-19"} {
		if path, err := exec.LookPath(tool); err == nil {
			args := append([]string{"-o", out}, objs...)
			cmd := exec.Command(path, args...)
			if out, err := cmd.CombinedOutput(); err != nil {
				return fmt.Errorf("link: %w\n%s", err, out)
			}
			return nil
		}
	}
	return fmt.Errorf("no linker found")
}

// flag import (suppress unused warning if --keep-ll is the only flag used)
var _ = flag.CommandLine
