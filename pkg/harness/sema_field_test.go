// A field access: resolved against the receiver's declared type.
//
// The claim under test: `FieldExpr` was one refusal arm, so no field access in
// the corpus was ever compared. `field_expr_ty` now takes the receiver's type,
// strips the reference layers stage-0 auto-derefs, looks the field up in the
// declaration table and answers with the field's declared type - which is what
// lets a rule that reads a type (a binary operator, a return boundary) see
// through `p.x` instead of refusing on an unknown.
//
// The accepting program is a struct field read by value and through a
// reference: both sides must print an empty @DIAG body. The refusing one names
// a field the struct does not declare: stage-0 reports E-CALL-096, and the
// analyzer refuses with its arm named rather than inventing that diagnostic.

package harness

import (
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/semadump"
)

const semaFieldAccepted = `struct Pair {
    x: i32,
    y: i32,
}

fn sum(p: Pair) -> i32 {
    return p.x + p.y;
}

fn first(r: &Pair) -> i32 {
    return r.x;
}

fn main() {
    println(1)
}
`

const semaFieldUnknown = `struct Pair {
    x: i32,
    y: i32,
}

fn bad(p: Pair) -> i32 {
    return p.z;
}

fn main() {
    println(1)
}
`

// TestSemaFieldAccessResolves pins the accepting half: the field's declared
// type reaches the return boundary, so the method-less struct program analyzes
// clean on both sides.
func TestSemaFieldAccessResolves(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	path := writeSemaUseTreeFixture(t, "field_ok.kova", semaFieldAccepted)
	reference, err := semadump.Block(path)
	if err != nil {
		t.Fatalf("stage-0 cannot analyze the field-access program: %v", err)
	}
	want, ok := semaDiagBody(reference, path)
	if !ok || len(want) != 0 {
		t.Fatalf("stage-0 was expected to accept the field-access program, but its body is not empty:\n%s", reference)
	}

	drive := runSemaDriver(root, driver, path)
	if drive.err != nil {
		t.Fatalf("a struct field access is inside the slice, but the analyzer refused: %v\nstderr:\n%s", drive.err, drive.stderr)
	}
	got, ok := semaDiagBody(drive.stdout, path)
	if !ok {
		t.Fatalf("the driver exited 0 without a well-formed block:\n%s", drive.stdout)
	}
	if !semaLinesEqual(want, got) {
		failSemaDivergence(t, "field access", want, got)
	}
}

// TestSemaUnknownFieldRefuses pins the guard: the field is not in the
// declaration table, so the access must refuse naming the arm (stage-0's
// E-CALL-096 is not reproduced here) and print no block.
func TestSemaUnknownFieldRefuses(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	path := writeSemaUseTreeFixture(t, "field_unknown.kova", semaFieldUnknown)
	drive := runSemaDriver(root, driver, path)
	if drive.err == nil {
		t.Fatalf("an undeclared field must refuse, but the driver exited 0:\n%s", drive.stdout)
	}
	if strings.TrimSpace(drive.stdout) != "" {
		t.Fatalf("a refusal must print no block on stdout, got:\n%s", drive.stdout)
	}
	if !strings.Contains(drive.stderr, "compiler/PARITY-SEMA.md") {
		t.Fatalf("a refusal must name compiler/PARITY-SEMA.md, got stderr:\n%s", drive.stderr)
	}
	if !strings.Contains(drive.stderr, "a field the type does not declare") {
		t.Fatalf("the refusal should name the arm, got stderr:\n%s", drive.stderr)
	}
}
