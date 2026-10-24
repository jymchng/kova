package diagnostics

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// These tests are the reason the registry can be trusted. Each one pinpoints a
// way the registry can lie — a malformed literal, a code claimed twice, a
// prefix that disagrees with its severity, an entry no call site emits — and
// fails on exactly that, rather than leaving the drift to be noticed by a user
// reading a build log months later.

// codeConsts parses codes.go and returns constant name -> literal, so the
// scan below can tell a *reference to a registered code* (an identifier the
// compiler actually emits) from the declaration that defines it.
func codeConsts(t *testing.T) map[string]Code {
	t.Helper()
	path := filepath.Join("..", "..", "pkg", "diagnostics", "codes.go")
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, nil, 0)
	if err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	out := map[string]Code{}
	for _, decl := range file.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.CONST {
			continue
		}
		for _, spec := range gen.Specs {
			vs, ok := spec.(*ast.ValueSpec)
			if !ok {
				continue
			}
			// Only `Name Code = "E-..."` rows are codes; anything else in the
			// const block (there is nothing else today) is ignored rather than
			// guessed at.
			if id, ok := vs.Type.(*ast.Ident); !ok || id.Name != "Code" {
				continue
			}
			for i, name := range vs.Names {
				if i >= len(vs.Values) {
					continue
				}
				lit, ok := vs.Values[i].(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					continue
				}
				out[name.Name] = Code(strings.Trim(lit.Value, "\"`"))
			}
		}
	}
	if len(out) == 0 {
		t.Fatal("codes.go declares no Code constants; the scan below would pass vacuously")
	}
	return out
}

// TestRegistryIsWellFormed builds the registry from the real table and requires
// it to be free of problems. This is the invariant the compiler panics on at
// start-up, so a broken registry fails here first and with a readable message.
func TestRegistryIsWellFormed(t *testing.T) {
	table, problems := BuildRegistry(registryEntries)
	for _, p := range problems {
		t.Errorf("%s: %s", p.Code, p.Message)
	}
	if len(problems) > 0 {
		t.Fatalf("%d invalid registry entries", len(problems))
	}
	if len(table) != len(registryEntries) {
		t.Fatalf("registry has %d entries but the table holds %d", len(registryEntries), len(table))
	}
	// Every entry must document the condition it identifies: a code with an
	// empty summary is a code nobody can look up.
	for _, e := range registryEntries {
		if strings.TrimSpace(e.Summary) == "" {
			t.Errorf("code %s has no summary", e.Code)
		}
		if _, ok := Lookup(e.Code); !ok {
			t.Errorf("code %s is not in the validated table", e.Code)
		}
	}
	if len(registryEntries) < 200 {
		t.Errorf("registry holds only %d codes; p1-00 surveyed ~327 emission sites, so this looks truncated", len(registryEntries))
	}
}

// TestRegistryRejectsMalformedCode feeds literals that do not match
// E-<AREA>-<NAME> / W-<AREA>-<NAME> and requires each to be reported as
// E-DIAG-FMT rather than registered.
func TestRegistryRejectsMalformedCode(t *testing.T) {
	bad := []Code{
		"",
		"E-TYPE",          // no name segment
		"ETYPE001",        // no separators
		"etype001",        // lowercase
		"E-type-001",      // lowercase name
		"X-TYPE-001",      // unknown severity prefix
		"E--001",          // empty area
		"E-TYPE-",         // empty name
		"E-TYPE-001 ",     // trailing space
		" E-TYPE-001",     // leading space
		"E-TYPE-001:boom", // prose glued to the code
	}
	for _, code := range bad {
		t.Run(string(code), func(t *testing.T) {
			if code.Valid() {
				t.Fatalf("Valid() accepted malformed code %q", string(code))
			}
			table, problems := BuildRegistry([]Entry{{Code: code, Severity: SeverityError, Summary: "x"}})
			if len(problems) != 1 {
				t.Fatalf("got %d problems for %q, want 1", len(problems), string(code))
			}
			if problems[0].Code != EDiagFmt {
				t.Fatalf("problem code = %s, want %s", problems[0].Code, EDiagFmt)
			}
			if len(table) != 0 {
				t.Fatalf("malformed code %q was registered anyway", string(code))
			}
		})
	}
}

// TestRegistryAcceptsMnemonicAndNumericNames keeps both documented name shapes
// legal: the mnemonic form a user is expected to handle, and the numbered form
// that keeps the long tail collision-free.
func TestRegistryAcceptsMnemonicAndNumericNames(t *testing.T) {
	good := []Code{"E-DIAG-UNREG", "E-CALL-001", "W-MATCH-002", "E-CLI-004", "E-TYPE-1A"}
	for _, code := range good {
		if !code.Valid() {
			t.Errorf("Valid() rejected %q", string(code))
		}
	}
}

// TestRegistryRejectsDuplicateCode requires the second claimant of a code to be
// reported: one code, one condition.
func TestRegistryRejectsDuplicateCode(t *testing.T) {
	table, problems := BuildRegistry([]Entry{
		{Code: EType001, Severity: SeverityError, Summary: "first"},
		{Code: EType001, Severity: SeverityError, Summary: "second"},
	})
	if len(problems) != 1 {
		t.Fatalf("got %d problems, want 1", len(problems))
	}
	if problems[0].Code != EDiagDup {
		t.Fatalf("problem code = %s, want %s", problems[0].Code, EDiagDup)
	}
	if !strings.Contains(problems[0].Message, string(EType001)) {
		t.Fatalf("problem message %q does not name the duplicated code", problems[0].Message)
	}
	if len(table) != 1 {
		t.Fatalf("table holds %d entries, want 1 (the duplicate must be rejected)", len(table))
	}
	if got := table[EType001].Summary; got != "first" {
		t.Fatalf("table kept summary %q, want the first registration", got)
	}
}

// TestRegistryRejectsSeverityMismatch requires the prefix and the registered
// severity to agree, in both directions: the prefix is what the user reads.
func TestRegistryRejectsSeverityMismatch(t *testing.T) {
	cases := []struct {
		name string
		code Code
		sev  Severity
	}{
		{"error-prefix-registered-as-warning", EType001, SeverityWarning},
		{"warning-prefix-registered-as-error", WMatch001, SeverityError},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			table, problems := BuildRegistry([]Entry{{Code: tc.code, Severity: tc.sev, Summary: "x"}})
			if len(problems) != 1 {
				t.Fatalf("got %d problems, want 1", len(problems))
			}
			if problems[0].Code != EDiagDup {
				t.Fatalf("problem code = %s, want %s", problems[0].Code, EDiagDup)
			}
			if len(table) != 0 {
				t.Fatalf("severity-mismatched code was registered anyway")
			}
		})
	}
}

// TestRegistryReportsEveryProblem makes sure one bad entry does not hide the
// next: a broken registry should list all of its faults in one pass.
func TestRegistryReportsEveryProblem(t *testing.T) {
	_, problems := BuildRegistry([]Entry{
		{Code: "nonsense", Severity: SeverityError, Summary: "bad literal"},
		{Code: EType001, Severity: SeverityError, Summary: "ok"},
		{Code: EType001, Severity: SeverityError, Summary: "duplicate"},
		{Code: WMatch001, Severity: SeverityError, Summary: "wrong prefix"},
	})
	if len(problems) != 3 {
		t.Fatalf("got %d problems, want 3: %+v", len(problems), problems)
	}
}

// TestMustRegistryPanicsOnInvalidTable pins the start-up behaviour: an invalid
// registry is a compiler bug, and the compiler refuses to run rather than emit
// diagnostics carrying identities nothing can look up.
func TestMustRegistryPanicsOnInvalidTable(t *testing.T) {
	defer func() {
		r := recover()
		if r == nil {
			t.Fatal("mustRegistry accepted an invalid registry")
		}
		if msg, ok := r.(string); !ok || !strings.Contains(msg, "invalid code registry") {
			t.Fatalf("panic value = %v, want a message naming the invalid registry", r)
		}
	}()
	mustRegistry([]Entry{{Code: "", Severity: SeverityError, Summary: "bad"}})
}

// TestEveryRegisteredCodeIsEmitted is the anti-drift gate. It scans the
// compiler's own source for identifiers that name a registered code, and
// requires every registry entry to be named by at least one of them. An entry
// with no call site documents a diagnostic the compiler does not produce, which
// is precisely the drift p1-00 exists to prevent.
//
// Test files are skipped: a code mentioned only by a test is not emitted by the
// compiler, and counting it would hide exactly the drift this looks for.
func TestEveryRegisteredCodeIsEmitted(t *testing.T) {
	consts := codeConsts(t)
	root := filepath.Join("..", "..")
	skipDirs := map[string]bool{
		".git": true, "out": true, "vendor": true, "node_modules": true,
		"tests": true, // fixture data and shell harnesses, not compiler source
	}
	idents := map[string]bool{}
	codesFile := filepath.Join(root, "pkg", "diagnostics", "codes.go")
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			name := d.Name()
			if skipDirs[name] || (strings.HasPrefix(name, ".") && name != "." && name != "..") {
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		// codes.go declares every constant; counting its declarations would mark
		// the whole registry as used and make this test vacuous.
		if path == codesFile {
			return nil
		}
		fset := token.NewFileSet()
		file, perr := parser.ParseFile(fset, path, nil, 0)
		if perr != nil {
			return perr
		}
		ast.Inspect(file, func(n ast.Node) bool {
			if id, ok := n.(*ast.Ident); ok {
				idents[id.Name] = true
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatalf("scan compiler source: %v", err)
	}
	used := map[Code]bool{}
	for name, code := range consts {
		if idents[name] {
			used[code] = true
		}
	}
	if len(used) == 0 {
		t.Fatal("no registered code was found at any call site; the scan is broken")
	}
	for _, problem := range UnusedCodes(used) {
		t.Errorf("%s", problem.Message)
	}
}

// TestUnusedCodesReportsMissingCallSite checks the reported code and wording
// directly, so the gate above is known to fail for the right reason.
func TestUnusedCodesReportsMissingCallSite(t *testing.T) {
	problems := UnusedCodes(map[Code]bool{EType001: true})
	if len(problems) == 0 {
		t.Fatal("UnusedCodes found nothing wrong with an almost-empty used set")
	}
	found := false
	for _, p := range problems {
		if p.Code != WDiagUnused {
			t.Fatalf("problem code = %s, want %s", p.Code, WDiagUnused)
		}
		if strings.Contains(p.Message, string(EType001)) {
			t.Fatalf("code %s is used but was reported unused", EType001)
		}
		if strings.Contains(p.Message, string(WMatch001)) {
			found = true
		}
	}
	if !found {
		t.Fatalf("problem list does not name %s: %+v", WMatch001, problems)
	}
	if all := UnusedCodes(nil); len(all) != len(All()) {
		t.Fatalf("empty used set reported %d of %d codes as unused", len(all), len(All()))
	}
}

// TestLookupUnknownCode requires an unregistered code to be absent rather than
// invented, which is what lets Bag.Error report E-DIAG-UNREG.
func TestLookupUnknownCode(t *testing.T) {
	for _, code := range []Code{"", "E-NOPE-999", "not a code"} {
		if _, ok := Lookup(code); ok {
			t.Fatalf("Lookup(%q) succeeded for an unregistered code", string(code))
		}
	}
	e, ok := Lookup(EType014)
	if !ok {
		t.Fatalf("Lookup(%s) failed for a registered code", EType014)
	}
	if e.Code != EType014 || e.Severity != SeverityError || e.Summary == "" {
		t.Fatalf("Lookup(%s) = %+v, want the registered entry", EType014, e)
	}
}

// TestAllIsSortedAndImmutable requires All to be both ordered and a copy: a
// caller that sorts or edits the result must not disturb the registry.
func TestAllIsSortedAndImmutable(t *testing.T) {
	all := All()
	if len(all) != len(registryEntries) {
		t.Fatalf("All returned %d entries, want %d", len(all), len(registryEntries))
	}
	for i := 1; i < len(all); i++ {
		if all[i-1].Code >= all[i].Code {
			t.Fatalf("All is not sorted: %s before %s", all[i-1].Code, all[i].Code)
		}
	}
	first := all[0]
	all[0] = Entry{Code: "E-HACKED-000", Severity: SeverityWarning, Summary: "tampered"}
	if again := All(); again[0] != first {
		t.Fatalf("mutating the slice returned by All changed the registry: %+v", again[0])
	}
	if _, ok := Lookup("E-HACKED-000"); ok {
		t.Fatal("a code injected into the slice returned by All became registered")
	}
}

// TestCodeSeverityName requires the prefix to be readable as a severity, since
// that is what Line and Render print.
func TestCodeSeverityName(t *testing.T) {
	if got := EType001.SeverityName(); got != "error" {
		t.Fatalf("E- code reports severity %q, want error", got)
	}
	if got := WMatch001.SeverityName(); got != "warning" {
		t.Fatalf("W- code reports severity %q, want warning", got)
	}
}

// TestBagRejectsUnregisteredCode requires the emit path to report a compiler
// bug as E-DIAG-UNREG instead of printing an identity nobody can look up.
func TestBagRejectsUnregisteredCode(t *testing.T) {
	b := NewBag()
	b.Error(Code("E-NOPE-999"), Span{}, "boom %d", 1)
	all := b.All()
	if len(all) != 1 {
		t.Fatalf("got %d diagnostics, want 1", len(all))
	}
	if all[0].Code != EDiagUnreg {
		t.Fatalf("code = %s, want %s", all[0].Code, EDiagUnreg)
	}
	if all[0].Severity != SeverityError {
		t.Fatalf("severity = %s, want error", all[0].Severity)
	}
	if !strings.Contains(all[0].Message, "E-NOPE-999") || !strings.Contains(all[0].Message, "not in the registry") {
		t.Fatalf("message %q does not explain the unregistered code", all[0].Message)
	}

	// The same check applies to warnings, which are equally citable.
	w := NewBag()
	w.Warning(Code("W-NOPE-999"), Span{}, "boom")
	if got := w.All(); len(got) != 1 || got[0].Code != EDiagUnreg || got[0].Severity != SeverityError {
		t.Fatalf("unregistered warning produced %+v, want one E-DIAG-UNREG error", got)
	}
}

// TestBagAcceptsRegisteredCode requires the happy path to keep the code the
// caller passed, with the message formatted.
func TestBagAcceptsRegisteredCode(t *testing.T) {
	b := NewBag()
	b.Error(EType014, Span{}, "cannot assign %s to %s", "i64", "u8")
	b.Warning(WMatch001, Span{}, "unreachable")
	all := b.All()
	if len(all) != 2 {
		t.Fatalf("got %d diagnostics, want 2", len(all))
	}
	if all[0].Code != EType014 || all[0].Message != "cannot assign i64 to u8" {
		t.Fatalf("error diagnostic = %+v", all[0])
	}
	if all[1].Code != WMatch001 || all[1].Severity != SeverityWarning {
		t.Fatalf("warning diagnostic = %+v", all[1])
	}
	// Notes carry no code: a note annotates the diagnostic above it.
	b.Note(Span{}, "declared here")
	if note := b.All()[2]; note.Code != "" || note.Severity != SeverityNote {
		t.Fatalf("note = %+v, want no code", note)
	}
}

// TestRenderPrintsCode requires the rendered line to carry the code, which is
// what the fixtures in tests/ assert against.
func TestRenderPrintsCode(t *testing.T) {
	b := NewBag()
	b.Error(EType014, Span{Start: Position{File: "a.kova", Line: 2, Column: 3}}, "cannot assign i64 to u8")
	b.Warning(WMatch001, Span{Start: Position{File: "a.kova", Line: 5, Column: 1}}, "unreachable")
	b.Note(Span{Start: Position{File: "a.kova", Line: 1, Column: 1}}, "declared here")
	var sb strings.Builder
	b.Render(&sb, nil)
	out := sb.String()
	for _, want := range []string{
		"a.kova:2:3: error[E-TYPE-014]: cannot assign i64 to u8",
		"a.kova:5:1: warning[W-MATCH-001]: unreachable",
		"a.kova:1:1: note: declared here",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("rendered output is missing %q\n--- got ---\n%s", want, out)
		}
	}
}

// TestLineRendersSeverityAndCode covers the spanless form the CLI uses for
// failures outside a compilation.
func TestLineRendersSeverityAndCode(t *testing.T) {
	if got, want := Line(EType014, "cannot assign %s to %s", "i64", "u8"), "error[E-TYPE-014]: cannot assign i64 to u8"; got != want {
		t.Fatalf("Line = %q, want %q", got, want)
	}
	if got, want := Line(WMatch001, "unreachable"), "warning[W-MATCH-001]: unreachable"; got != want {
		t.Fatalf("Line = %q, want %q", got, want)
	}
}

// TestErrorAndWarningRequireCode pins the constructor signatures: a code is a
// required argument, so code-less emission is a compile error in the compiler's
// own source rather than a review comment. Reflection is the only way a test can
// assert a signature, and it fails here the moment someone makes the code
// optional again.
func TestErrorAndWarningRequireCode(t *testing.T) {
	codeType := reflect.TypeOf(Code(""))
	for _, name := range []string{"Error", "Warning"} {
		m, ok := reflect.TypeOf(&Bag{}).MethodByName(name)
		if !ok {
			t.Fatalf("*Bag has no %s method", name)
		}
		ft := m.Type
		if ft.NumIn() < 2 || ft.In(1) != codeType {
			t.Fatalf("*Bag.%s does not take a Code as its first argument: %v", name, ft)
		}
		if ft.In(0) != reflect.TypeOf(&Bag{}) {
			t.Fatalf("*Bag.%s receiver = %v, want *Bag", name, ft.In(0))
		}
	}
}
