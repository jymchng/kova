package e2e

import (
	"strconv"
	"strings"
	"testing"
)

// isHexDigit reports whether c is a hex digit, matching the LLVM lexer's
// `\XX` escape.
func isHexDigit(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}

// decodeLLVMBody decodes the body of an LLVM `c"..."` string the way the LLVM
// lexer does: `\XX` (exactly two hex digits) is one byte, `\\` is one
// backslash, and a backslash before any other byte is kept literally.
func decodeLLVMBody(body string) []byte {
	var out []byte
	for i := 0; i < len(body); {
		if body[i] == '\\' && i+1 < len(body) {
			if i+2 < len(body) && isHexDigit(body[i+1]) && isHexDigit(body[i+2]) {
				v, _ := strconv.ParseUint(body[i+1:i+3], 16, 8)
				out = append(out, byte(v))
				i += 3
				continue
			}
			if body[i+1] == '\\' {
				out = append(out, '\\')
				i += 2
				continue
			}
		}
		out = append(out, body[i])
		i++
	}
	return out
}

// TestStringConstantLengthMatchesDecodedText pins that every emitted string
// global declares an array length equal to the number of bytes LLVM will
// actually decode from its c"..." text (the literal's decoded value plus the
// NUL terminator).
//
// Before the fix a quote was written as `\"`, which LLVM does not treat as an
// escape: the backslash stayed literal and the quote ended the string early, so
// the declared length disagreed with the parsed text and `./kova run` on
// `let s = "a\"b"` died in llc with
//
//	constant expression type mismatch: got type '[2 x i8]' but expected '[4 x i8]'
//
// The check is textual rather than a run, because the failure is exactly an
// agreement problem between the two halves of one emitted line.
func TestStringConstantLengthMatchesDecodedText(t *testing.T) {
	src := `fn main() -> i32 {
    let a = "a\"b"
    let b = "a\\b"
    let c = "a\nb"
    let d = "quote\" backslash\\ newline\n tab\t"
    println(a)
    println(b)
    println(c)
    println(d)
    return 0
}`
	r := CompileOK(t, src, true)
	checked := 0
	for _, line := range strings.Split(r.LLVMIR, "\n") {
		if !strings.HasPrefix(line, "@.str.") {
			continue
		}
		lb := strings.Index(line, "[")
		rb := strings.Index(line, " x i8]")
		if lb < 0 || rb < lb {
			t.Fatalf("cannot parse the declared size of string global %q", line)
		}
		declared, err := strconv.Atoi(line[lb+1 : rb])
		if err != nil {
			t.Fatalf("cannot parse the declared size of string global %q: %v", line, err)
		}
		open := strings.Index(line, `c"`)
		if open < 0 || !strings.HasSuffix(line, `"`) {
			t.Fatalf("string global is not a c\"...\" constant: %q", line)
		}
		decoded := decodeLLVMBody(line[open+2 : len(line)-1])
		if len(decoded) != declared {
			t.Errorf("string global declares [%d x i8] but its text decodes to %d bytes: %q",
				declared, len(decoded), line)
		}
		if len(decoded) == 0 || decoded[len(decoded)-1] != 0 {
			t.Errorf("string global is not NUL-terminated: %q", line)
		}
		checked++
	}
	if checked < 4 {
		t.Fatalf("expected at least 4 emitted string globals, checked %d\n%s", checked, r.LLVMIR)
	}
}
