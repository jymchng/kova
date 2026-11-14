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
// (optional) opt -> llc -> link the object alone -> executable.
//
// There is no runtime archive to link. The runtime is Kova source under
// std/runtime/*.kova (see pkg/rtsrc): its functions are `extern "C" fn` with
// bodies, so they are type-checked by this compiler and emitted into the same
// module as the user's program. The object file therefore needs nothing but
// libc, which is what the link step below links against.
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

Environment:
  KOVA_STD   Path to the standard library (std/), which holds std/runtime/*.kova.
             An explicitly set value that names no std sources is an error
             (E-CLI-007) rather than a silent fallback; unset uses the
             compiler's own tree.`)
}

type opts struct {
	output   string
	optLevel int
	verbose  bool
	keepLL   bool
	keepO    bool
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

// checkStdEnv refuses an explicitly set $KOVA_STD that does not name a
// standard-library tree.
//
// An explicit override is an instruction: the search used to skip a path it
// could not find and fall through to the repository's own std/, so
// `KOVA_STD=/nonexistent/xyz kova run fixture.kova` printed the same output as
// the real tree with rc=0 and no diagnostic. That made an environment fault
// indistinguishable from a result - a measurement recipe pointing at a copy of
// std/ measured the working tree instead, once per iteration, without
// reverting a file - so the driver now refuses before it loads anything.
//
// It is a separate function rather than three lines inside compileToIR so the
// decision can be tested in process: the failure path below reports through
// fail(), which exits, and an exit is exactly what a unit test cannot observe.
func checkStdEnv() error {
	_, err := modloader.ExplicitStdDir()
	return err
}

// compileToIR runs the front-end and returns the path to a .ll file.
func compileToIR(files []string, o *opts) (string, *diagnostics.Bag) {
	bag := diagnostics.NewBag()

	// A $KOVA_STD the compiler cannot use is an error naming the variable and
	// the path, never a silent fallback to another candidate (see checkStdEnv).
	if err := checkStdEnv(); err != nil {
		fail(diagnostics.ECliStd, "%v", err)
	}

	// The standard-library search is independent of the working directory: the
	// module loader looks beside the running executable itself, and the project
	// root baked in at build time (-ldflags, set by `make build`) is forwarded
	// so a relocated binary still finds `<root>/std` - which is where the Kova
	// runtime (std/runtime/*.kova) is read from, since there is no runtime
	// archive to find any more.
	modloader.SetBuildRoot(buildRootDir)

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
	// An expression the checker left untyped reaches codegen with no width or
	// layout, so the emitter can only drop it - and a dropped value is a
	// program that runs and prints nothing (see llvm.emitter_failures.go).
	// Reported into the bag and returned as "" exactly as a checker error is,
	// so nothing downstream can build the module: every command already stops
	// on bag.HasErrors(), and `ir` never reaches llc or the linker. Reporting
	// through the bag rather than calling fail() here is also what makes the
	// path testable in process (cmd/kova/main_test.go), instead of a guard only
	// os.Exit could exercise.
	if err := emitter.Err(); err != nil {
		// One diagnostic per refused expression, at the expression's own span:
		// the reader gets a source snippet and a construct, not a sentence
		// listing twelve positions in a row.
		for _, f := range emitter.Failures() {
			bag.Error(diagnostics.ECodegenUnresolved, f.Span, "%s", f.Message())
		}
		bag.Render(os.Stderr, fetchSource)
		return "", bag
	}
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
//
// The link line is one object file and nothing else: the runtime is part of the
// object (it is emitted into the module from std/runtime/*.kova), so the only
// outside symbols left are libc's, which the linker driver brings in. A program
// that still referenced a symbol only a C runtime could define would fail here
// with an undefined reference - a link that succeeds is the assertion that the
// runtime is gone.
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
	// 1. Compile .ll to .o via llc or clang
	objPath := strings.TrimSuffix(llPath, ".ll") + ".o"
	if err := llcToObj(llPath, objPath, o); err != nil {
		fail(diagnostics.ECliToolchain, "%v", err)
		os.Exit(1)
	}
	if !o.keepO {
		defer os.Remove(objPath)
	}
	// 2. Link into native executable
	if err := linkExe([]string{objPath}, out); err != nil {
		fail(diagnostics.ECliToolchain, "%v", err)
		os.Exit(1)
	}
	if o.verbose {
		fmt.Fprintf(os.Stderr, "wrote executable: %s\n", out)
	}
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

// buildRootDir is the project root at *build* time. The Makefile injects it
// with
//
//	go build -ldflags "-X main.buildRootDir=$(ROOT_DIR)"
//
// and it is forwarded to the module loader (modloader.SetBuildRoot), which is
// how a *relocated* binary still finds the standard library at `<root>/std`:
// the runtime is std/runtime/*.kova, compiled into every program, so `<root>/std`
// is the one place the compiler has to locate. Without the linker flag it is
// empty and simply skipped.
var buildRootDir string
