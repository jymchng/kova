package e2e

import (
	"strings"
	"testing"
)

// Printing an `f16`, at the IR level.
//
// Every float prints through `kova_print_float`, whose parameter is a `double`.
// printArg widened an `f32` with `fpext` and passed everything else through
// untouched, which was correct for the one width it checked and wrong for `f16`:
//
//	fn main() { let h: f16 = 2.5 as f16; println(h) }
//
// passed `kova check` and then died in the backend with
//
//	llc: error: '%ld.3' defined with type 'half' but expected 'double'
//	     call void @kova_print_float(double %ld.3)
//
// The call itself is no help to a text assertion: the emitter writes the
// parameter type it declares (`double`) and the operand as a register, so the
// wrong module and the right one contain the same call line. The defect lives in
// the register's *definition* - `%ld.3 = load half, half* %v.1` reaching a double
// parameter - so that is what these tests read. The executable half is
// tests/integration/test_f16_print.kova, which links the module and runs it.

// irDefinition is one SSA assignment in a function body.
type irDefinition struct {
	line int
	rhs  string
}

// definitionsOf indexes the body by the register each line defines. Only the
// function body is scanned, so a `load half` in another function cannot be
// confused with the value a print call received.
func definitionsOf(body string) map[string]irDefinition {
	defs := map[string]irDefinition{}
	for i, line := range strings.Split(body, "\n") {
		eq := strings.Index(line, " = ")
		if eq < 0 {
			continue
		}
		reg := strings.TrimSpace(line[:eq])
		if !strings.HasPrefix(reg, "%") {
			continue
		}
		defs[reg] = irDefinition{line: i, rhs: line[eq+3:]}
	}
	return defs
}

// resultTypeOf reads the IR type an instruction produces. It covers the shapes a
// float can arrive through on its way to a print call - a load, an fpext, an
// fptrunc, an arithmetic op, or a call whose return type is written before the
// callee - and reports "" for anything it does not recognise, which the caller
// treats as "do not judge".
func resultTypeOf(rhs string) string {
	switch {
	case strings.HasPrefix(rhs, "load "):
		// `load half, half* %v.1`
		if comma := strings.Index(rhs, ","); comma > 5 {
			return strings.TrimSpace(rhs[5:comma])
		}
	case strings.Contains(rhs, " to "):
		// `fpext half %ld.3 to double`, `fptrunc double %x to half`
		if i := strings.LastIndex(rhs, " to "); i >= 0 {
			return strings.TrimSpace(rhs[i+4:])
		}
	case strings.HasPrefix(rhs, "fadd "), strings.HasPrefix(rhs, "fsub "),
		strings.HasPrefix(rhs, "fmul "), strings.HasPrefix(rhs, "fdiv "),
		strings.HasPrefix(rhs, "frem "), strings.HasPrefix(rhs, "fneg "):
		fields := strings.Fields(rhs)
		if len(fields) > 1 {
			return fields[1]
		}
	case strings.HasPrefix(rhs, "call "):
		fields := strings.Fields(rhs)
		if len(fields) > 1 {
			return fields[1]
		}
	}
	return ""
}

// printFloatOperand extracts the register a kova_print_float call received.
func printFloatOperand(call string) string {
	// Both streams have their own float helper (std/runtime/format.kova binds one
	// formatter to fd 1 and fd 2), and both take a double, so a call to either is
	// a place where a narrow float has to have been widened.
	for _, marker := range []string{
		"call void @kova_print_float(double ",
		"call void @kova_eprint_float(double ",
	} {
		i := strings.Index(call, marker)
		if i < 0 {
			continue
		}
		rest := call[i+len(marker):]
		end := strings.IndexAny(rest, "),")
		if end < 0 {
			return ""
		}
		return strings.TrimSpace(rest[:end])
	}
	return ""
}

// TestF16PrintWidensToDouble checks that an f16 reaches kova_print_float as a
// double, that the widths that already worked did not grow a redundant
// conversion, and that the check is driven by the operand type rather than by a
// list of the widths known today.
func TestF16PrintWidensToDouble(t *testing.T) {
	r := CompileOK(t, `
fn main() {
    let h: f16 = 2.5 as f16
    let n: f16 = -(0.5 as f16)
    let f: f32 = 1.25f32
    let d: f64 = 3.5
    println(h)
    println(n)
    eprintln(h)
    println(f)
    println(d)
}
`, true)
	body := functionBody(t, r.LLVMIR, "i32 @__kova_main()")
	defs := definitionsOf(body)

	prints := 0
	for _, line := range strings.Split(body, "\n") {
		op := printFloatOperand(line)
		if op == "" {
			continue
		}
		prints++
		def, ok := defs[op]
		if !ok {
			t.Errorf("`%s` reaches kova_print_float from a register this function never defines, "+
				"so its type cannot be checked here:\n%s", op, line)
			continue
		}
		if got := resultTypeOf(def.rhs); got != "double" {
			t.Errorf("kova_print_float takes a double but %s is a %q: `%s`. A float narrower "+
				"than double has to be fpext'd first, or llc rejects the module with "+
				"\"defined with type '%s' but expected 'double'\".", op, got, def.rhs, got)
		}
	}
	if prints < 5 {
		t.Fatalf("expected five float print calls in the fixture body, found %d:\n%s", prints, body)
	}

	// The widening really is an fpext of a half, not an accident of another path.
	if !strings.Contains(body, "fpext half") {
		t.Errorf("no `fpext half ... to double` in the emitted IR:\n%s", body)
	}
	// A double is passed as it is: converting it would be a second bug that the
	// tests above would not notice, because `fpext double` also produces a double.
	if strings.Contains(body, "fpext double") {
		t.Errorf("a double is being widened to double, so the conversion is not driven by the "+
			"operand type:\n%s", body)
	}
}

// TestF16FormatSpecWidensToDouble covers the other double-taking helper. The
// formatted path already widened on `lt != "double"`, so this pins that the two
// paths still agree - the bug was visible only in the unformatted one, and a
// reader fixing that one by hand could easily leave the two rules different.
func TestF16FormatSpecWidensToDouble(t *testing.T) {
	r := CompileOK(t, `
fn main() {
    let h: f16 = 2.5 as f16
    println(f"{h:>8.3}")
}
`, true)
	body := functionBody(t, r.LLVMIR, "i32 @__kova_main()")
	defs := definitionsOf(body)

	idx := strings.Index(body, "kova_fmt_f64(")
	if idx < 0 {
		t.Fatalf("the formatted path did not call kova_fmt_f64:\n%s", body)
	}
	line := body[idx:]
	if nl := strings.Index(line, "\n"); nl >= 0 {
		line = line[:nl]
	}
	// `... = call i8* @kova_fmt_f64(double %f64.12, i64 ...`
	const marker = "kova_fmt_f64(double "
	if !strings.Contains(line, marker) {
		t.Fatalf("kova_fmt_f64 is not declared with a double parameter here: %s", line)
	}
	rest := line[strings.Index(line, marker)+len(marker):]
	op := strings.TrimSpace(rest[:strings.IndexAny(rest, "),")])
	def, ok := defs[op]
	if !ok {
		t.Fatalf("%s is passed to kova_fmt_f64 but never defined in this function", op)
	}
	if got := resultTypeOf(def.rhs); got != "double" {
		t.Errorf("kova_fmt_f64 takes a double but %s is a %q: `%s`", op, got, def.rhs)
	}
}
