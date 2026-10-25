package parser

import (
	"testing"

	"github.com/kova/kova-compiler/pkg/diagnostics"
	"github.com/kova/kova-compiler/pkg/source"
)

// Tests for the brace half of f-string parsing (PRD p2-03 sections 8 and 12).
//
// `{{` and `}}` produce literal braces and always worked. What did not: a single
// `}` closes nothing, and the parser copied it into the literal text, so
// `f"a}b"` printed `a}b` and a typo in a template went unnoticed. It is
// E-FMT-BRACE now, which is the diagnostic the escaped spelling exists to avoid.

// interpBagOf parses one file and returns its diagnostics.
func interpBagOf(t *testing.T, src string) *diagnostics.Bag {
	t.Helper()
	bag := diagnostics.NewBag()
	p := New(source.New("<test>", src), bag)
	p.ParseFile()
	return bag
}

func TestInterpRejectsStrayClosingBrace(t *testing.T) {
	bag := interpBagOf(t, "fn main() {\n    println(f\"a}b\")\n}\n")
	found := false
	for _, d := range bag.All() {
		if d.Code == diagnostics.EFmtBrace {
			found = true
			if d.Span.Start.Line != 2 {
				t.Errorf("E-FMT-BRACE at line %d, want 2", d.Span.Start.Line)
			}
		}
	}
	if !found {
		t.Fatalf("a stray `}}` must report E-FMT-BRACE, got: %v", bag.All())
	}
}

// The escaped spelling stays legal, and produces one literal brace rather than
// two characters of markup.
func TestInterpAcceptsEscapedBraces(t *testing.T) {
	if bag := interpBagOf(t, "fn main() {\n    println(f\"{{{n}}} {{literal}}\")\n}\n"); len(bag.All()) != 0 {
		t.Fatalf("escaped braces must parse cleanly, got: %v", bag.All())
	}
}

// A brace inside a nested literal or a body belongs to that context, not to the
// f-string's brace scan: `f"bracechar={is_colon('}')}"` is legal and must not
// report E-FMT-BRACE.
func TestInterpBraceInsideBodyOrLiteralIsNotStray(t *testing.T) {
	src := "fn main() {\n" +
		"    let flag = is_colon('}')\n" +
		"    println(f\"bracechar={is_colon('}')} flag={flag}\")\n" +
		"}\n"
	if bag := interpBagOf(t, src); len(bag.All()) != 0 {
		t.Fatalf("a '}' inside a char literal or an interpolation body is not stray, got: %v", bag.All())
	}
}
