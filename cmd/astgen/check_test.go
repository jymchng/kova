// The freshness guard for the generated AST mirror.
//
// compiler/ast.kova and compiler/ast.shape are generated from pkg/ast and
// pkg/diagnostics by this command, and they went stale exactly the way an
// unguarded generated file does: quietly, until the mirror referenced a field
// name that is a keyword (`finally: Vec<Block>`) and no longer parsed at all.
// The generator has had a `-check` mode since it was written, but only as a
// command a human might remember to run -- nothing in `make test` invoked it,
// so a change to pkg/ast could land without the mirror following.
//
// These tests are that invocation. `go test ./...` (which is what `make test`
// and CI run) fails if the committed mirror is not byte-identical to what the
// generator produces from the tree's own sources, and it fails with the field
// name and line so the fix is obvious rather than a puzzle.
package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/lexer"
)

// repoRoot returns the directory holding go.mod, which is the working directory
// the generator's relative source paths (pkg/ast, pkg/diagnostics) assume.
func repoRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	return filepath.Dir(filepath.Dir(filepath.Dir(file)))
}

// generatedAt runs the generator from the repository root and returns the
// content it would write, keyed by base name.
func generatedAt(t *testing.T) map[string]string {
	t.Helper()
	t.Chdir(repoRoot(t))
	files, _, err := outputFiles()
	if err != nil {
		t.Fatalf("generating from the current tree: %v", err)
	}
	if len(files) != len(generatedFiles) {
		t.Fatalf("generator produced %d files, want %d", len(files), len(generatedFiles))
	}
	return files
}

// TestCommittedMirrorIsUpToDate is the guard: the mirror in compiler/ must be
// exactly what the generator produces from pkg/ast and pkg/diagnostics.
func TestCommittedMirrorIsUpToDate(t *testing.T) {
	files := generatedAt(t)
	report := checkStale(filepath.Join(repoRoot(t), "compiler"), files)
	if report != "" {
		t.Fatalf("the committed AST mirror is out of date with the sources it is generated from:\n%s", report)
	}
}

// TestStaleMirrorReportNamesTheField pins the message itself, because a guard
// that fails without saying what is wrong only moves the investigation.
//
// The mutation reproduces the historical failure: a field renamed in the
// generator but not in the committed file. The report has to name the file, the
// field and the line, and show both spellings.
func TestStaleMirrorReportNamesTheField(t *testing.T) {
	files := generatedAt(t)

	// A committed mirror that differs from the generated text on exactly one
	// field line -- the shape of every real drift.
	dir := t.TempDir()
	stale := strings.Replace(files["ast.kova"], "    repeat_val: Vec<Expr>,", "    repeat_val: Expr,", 1)
	if stale == files["ast.kova"] {
		t.Fatal("the mutation did not change the generated text; the test is no longer testing anything")
	}
	if err := os.WriteFile(filepath.Join(dir, "ast.kova"), []byte(stale), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ast.shape"), []byte(files["ast.shape"]), 0o644); err != nil {
		t.Fatal(err)
	}

	report := checkStale(dir, files)
	for _, want := range []string{
		"ast.kova: stale",
		"regenerate with `go run ./cmd/astgen`",
		"field `repeat_val`",
		"committed:     repeat_val: Expr,",
		"generated:     repeat_val: Vec<Expr>,",
	} {
		if !strings.Contains(report, want) {
			t.Fatalf("the stale report does not mention %q:\n%s", want, report)
		}
	}
	// The up-to-date file must not be reported at all.
	if strings.Contains(report, "ast.shape") {
		t.Fatalf("a current file was reported as stale:\n%s", report)
	}
}

// TestMissingMirrorIsReported covers the other way the guard fires: the
// generated file is not there at all (a rename, or a checkout without it).
func TestMissingMirrorIsReported(t *testing.T) {
	files := generatedAt(t)
	report := checkStale(t.TempDir(), files)
	if !strings.Contains(report, "ast.kova: missing") || !strings.Contains(report, "ast.shape: missing") {
		t.Fatalf("a missing mirror must be reported for every file:\n%s", report)
	}
}

// TestUpToDateMirrorProducesNoReport keeps the guard from failing on a clean
// tree, which would make it useless.
func TestUpToDateMirrorProducesNoReport(t *testing.T) {
	files := generatedAt(t)
	dir := t.TempDir()
	if err := writeFiles(dir, files); err != nil {
		t.Fatal(err)
	}
	if report := checkStale(dir, files); report != "" {
		t.Fatalf("a freshly written mirror was reported stale:\n%s", report)
	}
	// writeFiles must be idempotent, or the two above can pass by accident.
	if err := writeFiles(dir, files); err != nil {
		t.Fatal(err)
	}
	if report := checkStale(dir, files); report != "" {
		t.Fatalf("a re-written mirror was reported stale:\n%s", report)
	}
}

// TestDumpEntryNamesAvoidKeywords pins the second way the generated files went
// stale: compiler/dump.kova did not parse at all.
//
// The freshness guard above compares generated text with committed text, so it
// was perfectly happy with a file that no Kova compiler could read. The entry
// points were named by lowercasing the node type (`Attribute` -> `attribute`,
// `Type` -> `type`, `Match` -> `match`, ...) and Kova rejects a function named
// by a reserved word: importing the module failed with
//
//	E-PARSE-006: expected function name, found keyword `attribute`
//
// at line 40 and the same for `type` at line 472. The fix is the `dump_` prefix
// in entryName, and this test is what keeps it: every emitted entry point has to
// be a `dump_`-prefixed identifier, and entryName has to stay clear of every
// spelling in kovaKeywords even if the prefix is ever changed.
func TestDumpEntryNamesAvoidKeywords(t *testing.T) {
	files := generatedAt(t)
	dump, ok := files["dump.kova"]
	if !ok {
		t.Fatalf("the generator produced no dump.kova")
	}

	// Every public function in the generated dumper is an entry point.
	entries := 0
	for _, line := range strings.Split(dump, "\n") {
		rest, found := strings.CutPrefix(line, "pub fn ")
		if !found {
			continue
		}
		name, _, found := strings.Cut(rest, "(")
		if !found {
			t.Fatalf("cannot read a function name out of %q", line)
		}
		entries++
		if !strings.HasPrefix(name, "dump_") {
			t.Errorf("entry point %q does not carry the dump_ prefix: a bare lowercased node name can be a Kova keyword", name)
		}
		if kovaKeywords[name] {
			t.Errorf("entry point %q is a Kova keyword: importing the module would fail with E-PARSE-006", name)
		}
	}
	// The dumper is generated for every node type; a handful of entry points
	// would mean the sweep above passed by looking at almost nothing.
	if entries < 100 {
		t.Fatalf("found only %d entry points in dump.kova; the keyword sweep would be vacuous", entries)
	}

	// And the naming rule itself, over the node names the generator sees, so a
	// future edit to entryName is caught even for a node that has no wrapper
	// (an enum, whose dump function is private).
	ps := newParser()
	for _, dir := range []string{"pkg/diagnostics", "pkg/ast"} {
		if err := ps.addDir(dir); err != nil {
			t.Fatalf("reading %s: %v", dir, err)
		}
	}
	ps.build()
	ps.resolve()
	if len(ps.m.byName) < 100 {
		t.Fatalf("the model holds only %d names; the entryName sweep would be vacuous", len(ps.m.byName))
	}
	for name := range ps.m.byName {
		if got := entryName(name); kovaKeywords[got] {
			t.Errorf("entryName(%q) = %q, which is a Kova keyword", name, got)
		}
	}
}

// TestKeywordSetCoversLexer keeps kovaKeywords honest.
//
// The set decides whether a generated identifier is refused, so an incomplete
// set is a guard that cannot fire: the first hand-written copy listed 41
// spellings and had already lost `attribute` (a node name, and the keyword the
// original E-PARSE-006 named), `macro`, `Self`, `super` and `unreachable` —
// five keywords the parser rejects and the generator would have accepted. It is
// derived from pkg/lexer now; this test fails if that derivation is ever
// replaced by a literal again.
func TestKeywordSetCoversLexer(t *testing.T) {
	kws := lexer.Keywords()
	if len(kws) < 40 {
		t.Fatalf("pkg/lexer reports only %d keywords; the coverage check would be vacuous", len(kws))
	}
	for _, kw := range kws {
		if !kovaKeywords[kw] {
			t.Errorf("keyword %q is missing from kovaKeywords: a node named after it would be emitted as an identifier Kova cannot parse", kw)
		}
	}
	// The spellings that actually bit the generator, pinned by name so a
	// regression names the construct instead of reporting a set difference.
	for _, kw := range []string{"attribute", "type", "match", "impl", "use", "mod", "for", "if", "const", "finally"} {
		if !kovaKeywords[kw] {
			t.Errorf("keyword %q is missing from kovaKeywords", kw)
		}
	}
}

// TestScalarStyleSeparatesSignedFromUnsigned pins the printer choice per
// signedness, not per width.
//
// frontdump renders a mirrored field through reflection, so a uint64 field
// prints unsigned: `IntLit.UVal` is the exact magnitude of an integer literal
// and is valid up to u64::MAX. The dumper used to route every integer spelling
// through dnum, which prints anything above i64::MAX as a negative number, so
// commit 45f47ce hand-edited the generated line to dunum — and that edit made
// the freshness guard fail, because regeneration wrote dnum back. The fix
// belongs in the generator: the signedness of the mirror type decides.
//
// A narrower unsigned (ArmOrigin is a u8 alias) prints the same through either
// helper, because its range cannot reach the sign bit; it is still routed
// through dunum, so the rule is about signedness and not about which widths
// happen to appear in a fixture today.
func TestScalarStyleSeparatesSignedFromUnsigned(t *testing.T) {
	unsigned := []string{"u8", "u16", "u32", "u64", "usize", "uint8", "uint16", "uint32", "uint64", "uint"}
	for _, kova := range unsigned {
		style, elem, fn := scalarStyle(kova)
		if fn != "dunum" {
			t.Errorf("scalarStyle(%q) prints through %q; an unsigned field must print unsigned (dunum)", kova, fn)
		}
		if style != dsInline || elem != deScalarInt {
			t.Errorf("scalarStyle(%q) = style %d, elem %d; want an inline scalar integer", kova, style, elem)
		}
	}
	signed := []string{"i8", "i16", "i32", "i64", "isize", "int", "int8", "int16", "int32", "int64"}
	for _, kova := range signed {
		if _, _, fn := scalarStyle(kova); fn != "dnum" {
			t.Errorf("scalarStyle(%q) prints through %q; a signed field must print through dnum", kova, fn)
		}
	}
}
