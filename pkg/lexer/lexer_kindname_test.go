// Guards the token-kind name table itself, which is what the front-end parity
// protocol prints.
//
// compiler/PARITY.md specifies `<KIND>` as stage-0's `TokenKind.String()`
// spelling and lists the keywords, operators and literal kinds by name, so a
// kind that stringifies to the "TOK?" fallback -- or to its predecessor's name,
// which is the same defect one step less visible -- makes the Kova front end
// and the reference disagree about a token that both lexed correctly.
//
// That happened: `nova` was appended to the enum and to keywordMap but not to
// the positional kindNames table, so KwNova printed as "BYTESTRING",
// TokenByteString as "RAWBYTESTRING", and TokenRawByteString as "TOK?".
package lexer

import "testing"

// lastKindName is the kind that must still be inside the table; every kind
// declared before it is expected to be named too.
const lastKindName = TokenRawByteString

func TestEveryTokenKindHasItsOwnName(t *testing.T) {
	seen := make(map[string]TokenKind, int(TokenRawByteString)+1)
	for k := TokenKind(0); k <= lastKindName; k++ {
		name := k.String()
		if name == "TOK?" {
			t.Fatalf("kind %d has no entry in kindNames (prints %q); the table must name every kind up to %q",
				int(k), name, lastKindName.String())
		}
		if other, dup := seen[name]; dup {
			t.Fatalf("kinds %d and %d both print as %q; a spelling has to identify one kind", int(other), int(k), name)
		}
		seen[name] = k
	}
}

// TestKeywordKindNamesAreTheKeywordSpelling pins the other half of the mapping:
// a keyword's token kind spells the keyword the user wrote, which is what lets
// the parity dump name the token instead of a constant.
func TestKeywordKindNamesAreTheKeywordSpelling(t *testing.T) {
	for text, kind := range keywordMap {
		if got := kind.String(); got != text {
			t.Fatalf("keyword %q stringifies as %q", text, got)
		}
	}
}

// TestLateAddedKindsAreNamed is the specific regression: the four kinds that
// were appended after the table was last extended must each print their own
// spelling, not a neighbour's.
func TestLateAddedKindsAreNamed(t *testing.T) {
	cases := map[TokenKind]string{
		KwNova:             "nova",
		TokenByteString:    "BYTESTRING",
		TokenRawByteString: "RAWBYTESTRING",
		KwStatic:           "static",
		KwExtern:           "extern",
		KwDyn:              "dyn",
	}
	for kind, want := range cases {
		if got := kind.String(); got != want {
			t.Fatalf("kind %d prints %q, want %q", int(kind), got, want)
		}
	}
}
