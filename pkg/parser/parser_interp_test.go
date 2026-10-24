package parser

import (
	"testing"

	"github.com/kova/kova-compiler/pkg/ast"
)

// interpOf parses `fn main() { <expr> }` and returns the first interpolated
// string found in the function body.
func interpOf(t *testing.T, src string) *ast.InterpString {
	t.Helper()
	f, bag := parse(t, src)
	requireNoErrors(t, bag)
	fn, ok := f.Items[0].(*ast.FnDecl)
	if !ok {
		t.Fatalf("item 0 is %T, want *ast.FnDecl", f.Items[0])
	}
	ls, ok := fn.Body.Stmts[0].(*ast.LetStmt)
	if !ok {
		t.Fatalf("stmt 0 is %T, want *ast.LetStmt", fn.Body.Stmts[0])
	}
	is, ok := ls.Init.(*ast.InterpString)
	if !ok {
		t.Fatalf("let init is %T, want *ast.InterpString", ls.Init)
	}
	return is
}

// onlyExprPart returns the single expression part of an interpolation, failing
// if the interpolation has a different shape.
func onlyExprPart(t *testing.T, is *ast.InterpString) ast.InterpPart {
	t.Helper()
	if len(is.Parts) != 1 {
		t.Fatalf("got %d interp parts, want 1: %+v", len(is.Parts), is.Parts)
	}
	if !is.Parts[0].IsExpr {
		t.Fatalf("part 0 is literal %q, want an embedded expression", is.Parts[0].Text)
	}
	return is.Parts[0]
}

// TestSplitInterpFormat pins the rule that decides where an f-string
// interpolation's format spec begins.
//
// ':' is both the format-spec separator (`{x:5}`) and the module path
// separator (`io::eof()`), so the separator has to be the first colon that is
// not part of a `::`, not nested in brackets, and not inside a literal. The
// old rule - the first colon, full stop - split `{io::eof()}` into the
// expression `io` and the format spec `:eof()`.
func TestSplitInterpFormat(t *testing.T) {
	tests := []struct {
		text   string
		expr   string
		format string
	}{
		// No colon at all.
		{"x", "x", ""},
		{"xs.get(0)", "xs.get(0)", ""},
		{"byte_len(a)", "byte_len(a)", ""},
		// Module-qualified names: the ':' belongs to '::'.
		{"io::eof()", "io::eof()", ""},
		{"string::is_valid_utf8(s)", "string::is_valid_utf8(s)", ""},
		{"a::b::c", "a::b::c", ""},
		{"i32::MAX", "i32::MAX", ""},
		{"io::println(s)", "io::println(s)", ""},
		// Nested: a '::' inside brackets, or brackets inside the path.
		{"byte_len(io::read_line())", "byte_len(io::read_line())", ""},
		{"m.get(io::key())", "m.get(io::key())", ""},
		{"xs[0]", "xs[0]", ""},
		// Colons that are only meaningful inside a literal.
		{"c == ':'", "c == ':'", ""},
		{"s == \"a:b\"", "s == \"a:b\"", ""},
		// A real format spec still splits.
		{"x:5", "x", "5"},
		{"x:>5", "x", ">5"},
		{"x:02x", "x", "02x"},
		{"a::b():d", "a::b()", "d"},
		{"c == ':':>3", "c == ':'", ">3"},
		{"x:y:z", "x", "y:z"},
		{"", "", ""},
	}
	for _, tt := range tests {
		expr, format := splitInterpFormat(tt.text)
		if expr != tt.expr || format != tt.format {
			t.Errorf("splitInterpFormat(%q) = (%q, %q), want (%q, %q)",
				tt.text, expr, format, tt.expr, tt.format)
		}
	}
}

// TestParseInterpModuleQualifiedCall covers the reported failure: a
// module-qualified call inside an f-string interpolation used to be cut in half
// at the '::' and reported as `undefined name io`.
func TestParseInterpModuleQualifiedCall(t *testing.T) {
	is := interpOf(t, `fn main() {
    let msg = f"{io::eof()}"
}`)
	part := onlyExprPart(t, is)
	if part.Format != "" {
		t.Errorf("format spec is %q, want empty (the '::' is not a format spec)", part.Format)
	}
	call, ok := part.Expr.(*ast.CallExpr)
	if !ok {
		t.Fatalf("embedded expression is %T, want *ast.CallExpr", part.Expr)
	}
	id, ok := call.Callee.(*ast.Ident)
	if !ok {
		t.Fatalf("callee is %T, want *ast.Ident", call.Callee)
	}
	if len(id.Path) != 2 || id.Path[0] != "io" || id.Path[1] != "eof" {
		t.Errorf("callee path is %v, want [io eof]", id.Path)
	}
}

// TestParseInterpNestedQualifiedCall covers a '::' nested inside the call's
// argument list, which the old first-colon rule turned into a parse error
// (`expected ')', found EOF`).
func TestParseInterpNestedQualifiedCall(t *testing.T) {
	is := interpOf(t, `fn main() {
    let msg = f"len={byte_len(io::read_line())}"
}`)
	if len(is.Parts) != 2 {
		t.Fatalf("got %d interp parts, want 2", len(is.Parts))
	}
	if is.Parts[0].IsExpr || is.Parts[0].Text != "len=" {
		t.Errorf("part 0 = %+v, want literal \"len=\"", is.Parts[0])
	}
	part := is.Parts[1]
	if part.Format != "" {
		t.Errorf("format spec is %q, want empty", part.Format)
	}
	call, ok := part.Expr.(*ast.CallExpr)
	if !ok {
		t.Fatalf("embedded expression is %T, want *ast.CallExpr", part.Expr)
	}
	id, ok := call.Callee.(*ast.Ident)
	if !ok {
		t.Fatalf("callee is %T, want *ast.Ident", call.Callee)
	}
	if len(id.Path) != 1 || id.Path[0] != "byte_len" {
		t.Errorf("callee path is %v, want [byte_len]", id.Path)
	}
}

// TestParseInterpCharLiteralColon pins that a ':' inside a char literal is not
// treated as a format spec: `{c == ':'}` used to be split into `c == '` plus
// the format spec `:'`, which the sub-parser rejected as an unterminated rune
// literal.
func TestParseInterpCharLiteralColon(t *testing.T) {
	is := interpOf(t, `fn main() {
    let msg = f"{c == ':'}"
}`)
	part := onlyExprPart(t, is)
	if part.Format != "" {
		t.Errorf("format spec is %q, want empty (the ':' is inside a char literal)", part.Format)
	}
}

// TestParseInterpFormatSpecKeepsSplitting is the guard rail for the fix: a real
// format spec must still be separated from the expression.
func TestParseInterpFormatSpecKeepsSplitting(t *testing.T) {
	for _, src := range []string{
		"f\"{x:5}\"",
		"f\"{x:02x}\"",
		"f\"{x:>5}\"",
		"f\"{io::eof():>5}\"",
	} {
		is := interpOf(t, "fn main() {\n    let msg = "+src+"\n}")
		part := onlyExprPart(t, is)
		if part.Format == "" {
			t.Errorf("%s: format spec is empty, want non-empty", src)
		}
	}
}

// callArgOf returns the embedded expression of an interpolation as a call's
// single argument, failing if the shape is anything else.
func callArgOf(t *testing.T, part ast.InterpPart) ast.Expr {
	t.Helper()
	call, ok := part.Expr.(*ast.CallExpr)
	if !ok {
		t.Fatalf("embedded expression is %T, want *ast.CallExpr", part.Expr)
	}
	if len(call.Args) != 1 {
		t.Fatalf("callee takes %d args, want 1", len(call.Args))
	}
	return call.Args[0]
}

// TestParseInterpNestedStringLiteral covers the reported failure: a string
// literal written inside an interpolation body with the same unescaped quote as
// the f-string itself.
//
// lexString ended an f"..." literal at the first unescaped '"', so
// `f"quoted={is_valid_utf8("a:b")}"` produced the token
// `quoted={is_valid_utf8(` - an interpolation body that never closes - and the
// parser reported `unterminated interpolation in f-string` plus three cascading
// errors (`expected ')', found IDENT`, `expected expression, found :`). The
// body's nested literal is now part of the same token, so the interpolation
// parses as the call it is written to be; pkg/lexer's
// TestLexFStringNestedStringLiteral pins the token itself.
func TestParseInterpNestedStringLiteral(t *testing.T) {
	is := interpOf(t, `fn main() {
    let msg = f"quoted={is_valid_utf8("a:b")}"
}`)
	if len(is.Parts) != 2 {
		t.Fatalf("got %d interp parts, want 2: %+v", len(is.Parts), is.Parts)
	}
	if is.Parts[0].IsExpr || is.Parts[0].Text != "quoted=" {
		t.Errorf("part 0 = %+v, want the literal \"quoted=\"", is.Parts[0])
	}
	part := is.Parts[1]
	if part.Format != "" {
		t.Errorf("format spec is %q, want empty (the ':' is inside the nested literal)", part.Format)
	}
	call, ok := part.Expr.(*ast.CallExpr)
	if !ok {
		t.Fatalf("embedded expression is %T, want *ast.CallExpr", part.Expr)
	}
	id, ok := call.Callee.(*ast.Ident)
	if !ok {
		t.Fatalf("callee is %T, want *ast.Ident", call.Callee)
	}
	if len(id.Path) != 1 || id.Path[0] != "is_valid_utf8" {
		t.Errorf("callee path is %v, want [is_valid_utf8]", id.Path)
	}
	arg, ok := callArgOf(t, part).(*ast.StringLit)
	if !ok {
		t.Fatalf("argument is %T, want *ast.StringLit", callArgOf(t, part))
	}
	if arg.Value != "a:b" {
		t.Errorf("argument value is %q, want %q", arg.Value, "a:b")
	}
}

// TestParseInterpNestedLiteralBraces pins that a brace inside the nested
// literal belongs to that literal, not to the interpolation: `f"{f("{k}")}"`
// is one interpolation whose body calls f with the literal "{k}".
func TestParseInterpNestedLiteralBraces(t *testing.T) {
	is := interpOf(t, `fn main() {
    let msg = f"{f("{k}")}"
}`)
	part := onlyExprPart(t, is)
	arg, ok := callArgOf(t, part).(*ast.StringLit)
	if !ok {
		t.Fatalf("argument is %T, want *ast.StringLit", callArgOf(t, part))
	}
	if arg.Value != "{k}" {
		t.Errorf("argument value is %q, want %q", arg.Value, "{k}")
	}
}

// TestParseInterpNestedLiteralKeepsEscape pins that an escape inside a nested
// literal belongs to that literal, not to the f-string: in `f"{f("a\nb")}"` the
// `\n` is the nested literal's own newline, so its decoded value is a real
// newline (the token keeps the raw text - see the lexer test - and the body,
// which is re-lexed, resolves it for the literal it belongs to).
func TestParseInterpNestedLiteralKeepsEscape(t *testing.T) {
	is := interpOf(t, "fn main() {\n    let msg = f\"{f(\"a\\nb\")}\"\n}")
	part := onlyExprPart(t, is)
	arg, ok := callArgOf(t, part).(*ast.StringLit)
	if !ok {
		t.Fatalf("argument is %T, want *ast.StringLit", callArgOf(t, part))
	}
	if arg.Value != "a\nb" {
		t.Errorf("argument value is %q, want a real newline (a\\nb)", arg.Value)
	}
}

// TestParseInterpNestedLiteralMatchesEscapedSpelling pins that the unescaped
// spelling builds the same AST as the escaped one: both are the interpolation
// `{f("a:b")}`, which is why the fix only had to teach the lexer where the
// f-string ends.
func TestParseInterpNestedLiteralMatchesEscapedSpelling(t *testing.T) {
	for _, src := range []string{
		`fn main() {
    let msg = f"q={f("a:b")}"
}`,
		"fn main() {\n    let msg = f\"q={f(\\\"a:b\\\")}\"\n}",
	} {
		is := interpOf(t, src)
		if len(is.Parts) != 2 {
			t.Fatalf("%s: got %d interp parts, want 2", src, len(is.Parts))
		}
		if is.Parts[0].IsExpr || is.Parts[0].Text != "q=" {
			t.Errorf("%s: part 0 = %+v, want the literal \"q=\"", src, is.Parts[0])
		}
		arg, ok := callArgOf(t, is.Parts[1]).(*ast.StringLit)
		if !ok {
			t.Fatalf("%s: argument is %T, want *ast.StringLit", src, callArgOf(t, is.Parts[1]))
		}
		if arg.Value != "a:b" {
			t.Errorf("%s: argument value is %q, want %q", src, arg.Value, "a:b")
		}
	}
}

// TestParseInterpUnterminatedBodyStillReported is the guard rail for the fix: a
// body that is genuinely unterminated keeps its single diagnostic. The quote
// after `def` opens no nested literal (no '}' follows it on the line), so it
// ends the f-string and the unmatched `{` is reported once - not silently
// accepted, and not turned into a cascade.
func TestParseInterpUnterminatedBodyStillReported(t *testing.T) {
	_, bag := parse(t, "fn main() {\n    let msg = f\"abc{def\"\n}")
	if !bag.HasErrors() {
		t.Fatalf("expected an error for an unterminated interpolation body, got none")
	}
	msgs := []string{}
	for _, d := range bag.Errors() {
		msgs = append(msgs, d.Message)
	}
	if len(msgs) != 1 || msgs[0] != "unterminated interpolation in f-string" {
		t.Errorf("errors = %v, want exactly [unterminated interpolation in f-string]", msgs)
	}
}

// TestParseInterpUnterminatedBodyBeforeSameLineQuote pins the second half of the
// disambiguation: an unterminated body followed by more code on the same line is
// still one clear diagnostic when that code contains a quote that a following
// '}' could otherwise make look like a nested literal.
//
// `f"open {x" ; let t = "}"` has a quote on the same line whose closing partner is
// followed by a '}', which is what marks a nested literal - so a rule based only
// on that would read the body as `x" ; let t = `, swallow the `let t` declaration
// and report `undefined name t` at the point of use instead of pointing at the
// body the user left open. The candidate quote is preceded by an identifier
// character, where no literal can start, so it ends the f-string and the real
// problem is reported once.
func TestParseInterpUnterminatedBodyBeforeSameLineQuote(t *testing.T) {
	_, bag := parse(t, "fn main() {\n    let s = f\"open {x\" ; let t = \"}\" ; println(t)\n}")
	if !bag.HasErrors() {
		t.Fatalf("expected an error for an unterminated interpolation body, got none")
	}
	msgs := []string{}
	for _, d := range bag.Errors() {
		msgs = append(msgs, d.Message)
	}
	if len(msgs) != 1 || msgs[0] != "unterminated interpolation in f-string" {
		t.Errorf("errors = %v, want exactly [unterminated interpolation in f-string]", msgs)
	}
}

// TestParseInterpNestedLiteralWithSemicolon pins the other side of the same
// discrimination: a ';' inside the nested literal's own text is part of that
// literal, because the candidate quote is preceded by a '(' (`f"semi={f("a;b")}"`
// is one interpolation whose body calls f with "a;b").
func TestParseInterpNestedLiteralWithSemicolon(t *testing.T) {
	is := interpOf(t, `fn main() {
    let msg = f"semi={f("a;b")}"
}`)
	if len(is.Parts) != 2 {
		t.Fatalf("got %d interp parts, want 2: %+v", len(is.Parts), is.Parts)
	}
	if is.Parts[0].IsExpr || is.Parts[0].Text != "semi=" {
		t.Errorf("part 0 = %+v, want the literal \"semi=\"", is.Parts[0])
	}
	arg, ok := callArgOf(t, is.Parts[1]).(*ast.StringLit)
	if !ok {
		t.Fatalf("argument is %T, want *ast.StringLit", callArgOf(t, is.Parts[1]))
	}
	if arg.Value != "a;b" {
		t.Errorf("argument value is %q, want %q", arg.Value, "a;b")
	}
}
