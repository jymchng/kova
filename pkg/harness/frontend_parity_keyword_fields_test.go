// Front-end parity, keyword-member half: a keyword as a field or method name
// after a `.`.
//
// `input.fields[0].type` was the smallest expression the corpus could not
// parse. `type` is a reserved word, so compiler/parser.kova's postfix dot arm
// demanded `at("IDENT")` and refused everything else with "this field access",
// even though the preceding dot already settles the question: nothing but a
// member name can follow it. stage-0 therefore keeps a list of keywords that may
// name a member (pkg/parser/parser_types.go isKeywordUsableAsField) and builds
// the same FieldExpr - or MethodCallExpr, with its own optional turbofish - that
// an identifier would build, reading the name from the keyword token's text.
//
// Two orders matter and both are pinned here. `await` is on that list *and* is
// the async postfix, so `.await` has to become an AwaitExpr before the
// keyword-as-field question is asked; a parser that asked in the other order
// would turn `f().await.type` into a field named `await`. And the tuple-index
// tails (`c.0.0`, `c.0.5f32`) are answered still earlier, which is why
// `x.0.5f32` keeps its E-PARSE-006 instead of becoming a field called `0`.
//
// The refusal half is deliberate too. The list is a fixed set of keywords, not
// "any keyword": `loop`, `try` and `dyn` are not on it, stage-0 reports
// E-PARSE-006 for them, and the driver must refuse them rather than invent a
// field. A test that only checked the accept side would not notice an arm that
// accepted every keyword.
//
// The last case pins the fixture that motivated the goal. A curated case can
// show that `.type` parses; only the real file shows that a derive macro reading
// a field's declared type now dumps byte-for-byte like stage-0.
package harness

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kova/kova-compiler/pkg/frontdump"
)

// keywordFieldCase is one program plus the properties that decide whether its
// member access was read the way stage-0 reads it.
type keywordFieldCase struct {
	name string
	// why says what this case is the evidence for.
	why string
	// src is the program both sides parse. A front-end parity block is lexer and
	// parser output, so nothing here has to type-check: `x` is never declared.
	src string
	// want are substrings stage-0's dump must contain; missing are substrings it
	// must not contain. Both are checked against the driver's block too, by way
	// of the byte-for-byte comparison that comes first.
	want    []string
	missing []string
	// count maps a substring to the exact number of times it must occur, for the
	// cases whose point is how many nodes were built. Every case binds its
	// expression to a local rather than passing it to a call: stage-0 dumps a
	// call's argument twice (once in `Args` and once in `RawArgs` -> `CallArg`),
	// which would double every count and hide the node count being pinned.
	count map[string]int
}

// everyUsableKeyword is pkg/parser's isKeywordUsableAsField in the order the Go
// list carries it, with `await` kept separate because `.await` is the async
// postfix rather than a member access. The test writes each spelling into a
// program and then counts the nodes, so a keyword missing from
// compiler/parser.kova's table fails here instead of in the corpus counts.
var everyUsableKeyword = []string{
	"type", "fn", "struct", "enum", "trait", "impl", "mod", "use", "pub",
	"const", "static", "let", "if", "else", "for", "while", "in", "return",
	"break", "continue", "match", "async", "self", "Self", "mut", "as",
	"where", "macro", "comptime", "extern",
}

// keywordFieldSource spells every keyword in the list once as a field name.
func keywordFieldSource() string {
	var b strings.Builder
	b.WriteString("fn main() {\n    let x = y\n")
	for _, kw := range everyUsableKeyword {
		b.WriteString("    let f_" + kw + " = x." + kw + "\n")
	}
	b.WriteString("}\n")
	return b.String()
}

var keywordFieldCases = []keywordFieldCase{
	{
		name: "derive_macro_shape",
		why: "this is the shape the goal exists for - a derive macro reading a field's " +
			"declared type through `push_type` - so `input.fields[0].type` must be a " +
			"FieldExpr named `type` whose receiver is the index expression, and " +
			"`input.fields[0].type.fn` must chain a second keyword field on top",
		src: `fn derive_Wrap(input: DeriveInput) -> TokenStream {
    let first = input.fields[0]
    let ty = first.type
    let nm = input.fields[0].type.fn
    return ty
}
`,
		want: []string{
			"FieldExpr",
			`Field: "type"`,
			`Field: "fn"`,
			"IndexExpr",
		},
		// Five FieldExpr nodes: `fields` (written twice), `type` (written twice)
		// and the outer `fn`. A parser that dropped a keyword member would still
		// exit 0, so the count is what makes the two `type` reads visible.
		count: map[string]int{"FieldExpr": 5, `Field: "type"`: 2},
	},
	{
		name: "every_usable_spelling",
		why: "the whole isKeywordUsableAsField list, one field access each: a keyword " +
			"missing from compiler/parser.kova's table refuses the file, and a table " +
			"that accepted them without building a node would show up in the count",
		src: keywordFieldSource(),
		want: []string{
			`Field: "type"`,
			`Field: "fn"`,
			`Field: "match"`,
			`Field: "Self"`,
			`Field: "extern"`,
			`Field: "where"`,
		},
		// `await` is not in the list this case writes, so no AwaitExpr may appear.
		missing: []string{"AwaitExpr"},
		count:   map[string]int{"FieldExpr": 30},
	},
	{
		name: "chained_members",
		why: "a keyword field is a field like any other, so it has to be a receiver in " +
			"turn: `p.type.fn` nests two and `p.mod[0].use` subscripts one",
		src: `fn main() {
    let a = p.type.fn
    let b = p.mod[0].use
}
`,
		want:  []string{`Field: "fn"`, `Field: "use"`, "IndexExpr"},
		count: map[string]int{"FieldExpr": 4},
	},
	{
		name: "keyword_method_call",
		why: "an argument list after the keyword makes it a MethodCallExpr, not a " +
			"field: `x.fn(1)` and `x.match(2)` are methods named `fn` and `match`",
		src: `fn main() {
    let a = x.fn(1)
    let b = x.match(2)
}
`,
		want:  []string{"MethodCallExpr", `Method: "fn"`, `Method: "match"`},
		count: map[string]int{"MethodCallExpr": 2, "FieldExpr": 0},
	},
	{
		name: "keyword_method_turbofish",
		why: "the turbofish has to be available to the keyword arm too, since " +
			"stage-0 builds it in the shared code: `x.match(3)::[i32]` is a method " +
			"call whose GenericArgs holds one type",
		src: `fn main() {
    let c = x.match(3)::[i32]
}
`,
		want: []string{
			"MethodCallExpr",
			`Method: "match"`,
			"GenericArgs: [1]",
		},
	},
	{
		name: "await_wins_over_keyword_field",
		why: "`await` is on the usable list and is also the async postfix, so the " +
			"postfix arm has to answer first: `f().await.type` is a field named " +
			"`type` on an AwaitExpr, never a field named `await`",
		src: `fn main() {
    let t = f().await.type
    let u = f().await
}
`,
		want: []string{"FieldExpr", "AwaitExpr", `Field: "type"`},
		// Two `.await` spellings are written, so two AwaitExpr and one field named
		// `await` would mean the arm was answered in the wrong order.
		missing: []string{`Field: "await"`},
		count:   map[string]int{"AwaitExpr": 2, "FieldExpr": 1},
	},
	{
		name: "identifier_member_unchanged",
		why: "the identifier arm was lifted into the same construction the keyword arm " +
			"now uses, so its three shapes - field, method, method with a turbofish - " +
			"must be byte-identical to what they were before the change",
		src: `fn main() {
    let x = y
    let a = x.name
    let b = x.name(1)
    let c = x.name(1)::[i32]
}
`,
		want: []string{
			"FieldExpr",
			"MethodCallExpr",
			`Field: "name"`,
			`Method: "name"`,
			"GenericArgs: [1]",
		},
		count: map[string]int{"FieldExpr": 1, "MethodCallExpr": 2},
	},
}

// keywordFieldRefusal is one keyword that is *not* usable as a member name.
// stage-0 accepts the file with an E-PARSE-006 diagnostic, which the driver
// cannot reproduce without a diagnostic sink, so it refuses.
type keywordFieldRefusal struct {
	name string
	// why says what this case is the evidence for.
	why string
	// kw is the member name written after the dot.
	kw string
	// wantSays is the part of the refusal's message that names the construct, so
	// a refusal for an unrelated reason cannot satisfy the case.
	wantSays string
	// refDiag is the code stage-0 reports for the same file; asserting it is what
	// keeps this a *documented* divergence rather than a guess.
	refDiag string
}

var keywordFieldRefusals = []keywordFieldRefusal{
	{
		name:     "loop_is_not_a_member_name",
		why:      "`loop` is not in isKeywordUsableAsField, so a preceding dot does not make it a field name",
		kw:       "loop",
		wantSays: "this field access",
		refDiag:  "E-PARSE-006",
	},
	{
		name:     "try_is_not_a_member_name",
		why:      "`try` starts a try/catch expression and is not a usable member name either",
		kw:       "try",
		wantSays: "this field access",
		refDiag:  "E-PARSE-006",
	},
	{
		name:     "dyn_is_not_a_member_name",
		why:      "`dyn` is a type keyword, and the keyword arm must be a list rather than 'anything that is not an identifier'",
		kw:       "dyn",
		wantSays: "this field access",
		refDiag:  "E-PARSE-006",
	},
}

// TestFrontendParityKeywordFields compares each program with stage-0's `MODE
// both` block byte for byte and then asserts the property the case exists for.
func TestFrontendParityKeywordFields(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)
	dir := t.TempDir()

	for _, tc := range keywordFieldCases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			src := filepath.Join(dir, tc.name+".kova")
			if err := os.WriteFile(src, []byte(tc.src), 0o644); err != nil {
				t.Fatalf("writing the fixture failed: %v", err)
			}

			want, err := frontdump.Block("both", src)
			if err != nil {
				t.Fatalf("the reference front end cannot render this case: %v", err)
			}

			got := runAngleListDriver(t, driver, root, src)
			compareParity(t, paritySplitLines(want), paritySplitLines(got), 1)

			for _, s := range tc.want {
				if !strings.Contains(got, s) {
					t.Errorf("the dump has no %q; this case is the evidence that %s:\n%s", s, tc.why, got)
				}
			}
			for _, s := range tc.missing {
				if strings.Contains(got, s) {
					t.Errorf("the dump contains %q, so the member was read the wrong way; this case is the evidence that %s:\n%s", s, tc.why, got)
				}
			}
			for s, n := range tc.count {
				if c := strings.Count(got, s); c != n {
					t.Errorf("the dump holds %d %q, want %d; this case is the evidence that %s:\n%s", c, s, n, tc.why, got)
				}
			}
		})
	}
}

// TestFrontendParityKeywordFieldRefusals pins the other side of the list: a
// keyword that stage-0 rejects after a dot is still refused here, with a message
// naming the construct and with no partial block on stdout.
func TestFrontendParityKeywordFieldRefusals(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)
	dir := t.TempDir()

	for _, tc := range keywordFieldRefusals {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			src := filepath.Join(dir, "refusal_"+tc.name+".kova")
			body := "fn main() {\n    let x = y\n    let a = x." + tc.kw + "\n}\n"
			if err := os.WriteFile(src, []byte(body), 0o644); err != nil {
				t.Fatalf("writing the fixture failed: %v", err)
			}

			ref, err := frontdump.Block("both", src)
			if err != nil {
				t.Fatalf("the reference front end cannot render this case: %v", err)
			}
			if !strings.Contains(ref, tc.refDiag) {
				t.Fatalf("stage-0 reports no %s for `x.%s`, so refusing it is not a "+
					"diagnostic-sink divergence any more - re-check the shape against "+
					"pkg/parser's isKeywordUsableAsField. Reference block:\n%s", tc.refDiag, tc.kw, ref)
			}

			cmd := exec.Command(driver)
			cmd.Stdin = strings.NewReader("MODE both\n" + src + "\n")
			cmd.Env = cleanEnv("KOVA_STD=" + filepath.Join(root, "std"))
			var stdout, stderr bytes.Buffer
			cmd.Stdout = &stdout
			cmd.Stderr = &stderr
			err = cmd.Run()
			exitErr, ok := err.(*exec.ExitError)
			if !ok || exitErr.ExitCode() != 2 {
				t.Fatalf("the driver should refuse this shape with exit 2 (got %v): %s", err, tc.why)
			}
			if !strings.Contains(stderr.String(), tc.wantSays) {
				t.Errorf("the refusal should name %q, said:\n%s", tc.wantSays, stderr.String())
			}
			if !strings.Contains(stderr.String(), "PARITY.md") {
				t.Errorf("the refusal should point at compiler/PARITY.md, said:\n%s", stderr.String())
			}
			if stdout.Len() != 0 {
				t.Errorf("a refused file must print no block, printed:\n%s", stdout.String())
			}
		})
	}
}

// TestFrontendParityDerivePushTypeFixture pins the corpus file the goal was
// written for. The curated cases above prove that a keyword can name a member;
// this one proves that the derive macro which reads a field's declared type -
// `body.push_type(first.type)` - now dumps byte-for-byte like stage-0, which is
// the outcome the goal asked for and which no synthetic fixture can stand in
// for (the file also exercises attributes, `@derive`, TokenStream method calls
// and the `Braces` group constant in the same function body).
func TestFrontendParityDerivePushTypeFixture(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := filepath.Join(root, "tests", "integration", "test_derive_push_type.kova")
	if _, err := os.Stat(src); err != nil {
		t.Fatalf("the fixture the goal names is missing: %v", err)
	}

	want, err := frontdump.Block("both", src)
	if err != nil {
		t.Fatalf("the reference front end cannot render test_derive_push_type.kova: %v", err)
	}
	got := runAngleListDriver(t, driver, root, src)
	compareParity(t, paritySplitLines(want), paritySplitLines(got), 1)

	// Both `DeriveField.type` reads are in the file: the field name is `type` in
	// the `push_type` argument and in the `let first = input.fields[0]` chain, and
	// `push_type` itself is a method named with an identifier, so the counts keep
	// the two arms apart.
	if c := strings.Count(got, `Field: "type"`); c != 2 {
		t.Errorf("the dump holds %d `Field: \"type\"` nodes, want 2 (the RawArgs and Args halves of push_type's argument):\n%s", c, got)
	}
	if !strings.Contains(got, `Method: "push_type"`) {
		t.Errorf("the dump has no `Method: \"push_type\"`, so the fixture's own method call is missing:\n%s", got)
	}
}
