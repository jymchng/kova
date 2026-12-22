// The String/&str method set, held to stage-0 on both sides of the line.
//
// compiler/sema.kova resolves a method call only where it can answer exactly:
// the String/&str builtin methods (transcribed from pkg/sema/checker_calls.go
// checkMethodCall) plus the type-independent `to_string` and `len`. Everything
// else refuses by name, because a guessed result type could make a later rule
// print a diagnostic stage-0 never prints.
//
// The two tests are the two directions of that claim. The accepting one calls
// every method the table carries and requires both sides to print nothing - so
// a table entry with the wrong result type fails when a chain built on it is
// typed wrong. The refusing one calls a method stage-0 rejects (E-CALL-116) and
// requires the analyzer to refuse rather than print an empty @DIAG body: an
// empty body there would be a silent accept, the one outcome the contract
// forbids.
package harness

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/semadump"
)

const stringMethodProgram = `fn main() {
    let s = "  Hello Kova  "
    let n = s.len()
    let e = s.is_empty()
    let a = s.startswith("  H")
    let b = s.endswith("  ")
    let c = s.contains("Kova")
    let d = s.find("K")
    let t = s.trim()
    let ts = s.trim_start()
    let te = s.trim_end()
    let lo = s.to_lower()
    let up = s.to_upper()
    let rep = s.replace("Kova", "World")
    let rp = s.repeat(2)
    let sp = s.split(" ")
    let eq = s.eq("x")
    let ba = s.byte_at(2)
    let lb = s.len_bytes()
    let ab = s.as_bytes()
    let asc = s.is_ascii()
    let beq = s.bytes_eq("x")
    let fb = s.find_byte(72)
    let cb = s.count_byte(108)
    let vu = s.is_valid_utf8()
    let ch = s.chars()
    let cc = s.concat("!")
    let pf = s.strip_prefix("  ")
    let sf = s.strip_suffix("  ")
    let mut owned: String = s.trim()
    owned.push_str("!")
    let str_of_int = n.to_string()
    let chain = s.as_bytes().len_bytes()
    let generic_len = sp.len()
    println(n, e, a, b, c, d, t, ts, te, lo, up, rep, eq, ba, lb, ab, asc, beq, fb, cb, vu, cc, pf, sf, str_of_int, chain, generic_len)
    println(ch, rp)
}
`

// TestSemaStringMethodsAgree exercises every method the table resolves. Stage-0
// accepts the program, so a diagnostic on either side is the failure: on
// stage-0's it means the fixture stopped being the accepting shape it is meant
// to be, on the analyzer's it means a table entry is wrong.
func TestSemaStringMethodsAgree(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)
	want, got := runSemaScopeFixture(t, root, driver, "string_methods.kova", stringMethodProgram)
	if len(want) != 0 {
		t.Fatalf("stage-0 reports %d diagnostic(s) for the method program, so it is not the accepting shape this test needs:\n  %s",
			len(want), strings.Join(want, "\n  "))
	}
	if len(got) != 0 {
		t.Fatalf("the analyzer reports %d diagnostic(s) where stage-0 accepts the method program:\n  %s",
			len(got), strings.Join(got, "\n  "))
	}
}

// TestSemaUnknownMethodRefuses is the other direction: `no_such_method` is not
// a method stage-0 knows, so stage-0 reports E-CALL-116 and the analyzer must
// refuse (exit 2, naming compiler/PARITY-SEMA.md) instead of printing an empty
// @DIAG body that would read as agreement.
func TestSemaUnknownMethodRefuses(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	dir := semaScopeTempDir(t)
	path := filepath.Join(dir, "unknown_method.kova")
	src := "fn main() {\n    let s = \"x\"\n    s.no_such_method()\n}\n"
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatalf("write the fixture: %v", err)
	}

	reference, err := semadump.Block(path)
	if err != nil {
		t.Fatalf("stage-0 cannot analyze the fixture: %v", err)
	}
	wantBody, ok := semaDiagBody(reference, path)
	if !ok {
		t.Fatalf("stage-0's block is not @@FILE/@DIAG/@@END around a body:\n%s", reference)
	}
	if len(wantBody) == 0 || !strings.Contains(strings.Join(wantBody, "\n"), "E-CALL-116") {
		t.Fatalf("stage-0 should reject an unknown method with E-CALL-116, its block says:\n%s", reference)
	}

	drive := runSemaDriver(root, driver, path)
	if drive.err == nil {
		t.Fatalf("the analyzer accepted a method call stage-0 rejects (E-CALL-116); a refusal is the only honest answer. stdout:\n%s", drive.stdout)
	}
	if !strings.Contains(drive.stderr, "PARITY-SEMA.md") {
		t.Fatalf("the refusal should name compiler/PARITY-SEMA.md, said:\n%s", drive.stderr)
	}
}
