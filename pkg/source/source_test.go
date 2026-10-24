package source

import (
        "errors"
        "io/fs"
        "os"
        "path/filepath"
        "strings"
        "testing"
)

func TestNewAndLineCount(t *testing.T) {
        sf := New("<test>", "line1\nline2\nline3\n")
        if sf.LineCount() != 4 { // 3 newlines => 4 logical lines
                t.Fatalf("LineCount = %d, want 4", sf.LineCount())
        }
        if sf.Path != "<test>" {
                t.Fatalf("Path = %q", sf.Path)
        }
        if sf.Content != "line1\nline2\nline3\n" {
                t.Fatalf("Content = %q", sf.Content)
        }
}

func TestNewNoTrailingNewline(t *testing.T) {
        sf := New("<test>", "a\nb")
        if sf.LineCount() != 2 {
                t.Fatalf("LineCount = %d, want 2", sf.LineCount())
        }
}

func TestNewEmpty(t *testing.T) {
        sf := New("<test>", "")
        if sf.LineCount() != 1 {
                t.Fatalf("LineCount = %d, want 1", sf.LineCount())
        }
}

func TestLineText(t *testing.T) {
        sf := New("<test>", "fn main() {\n  let x = 1\n  println(x)\n}\n")
        cases := []struct {
                line int
                want string
        }{
                {1, "fn main() {"},
                {2, "  let x = 1"},
                {3, "  println(x)"},
                {4, "}"},
        }
        for _, c := range cases {
                if got := sf.LineText(c.line); got != c.want {
                        t.Errorf("LineText(%d) = %q, want %q", c.line, got, c.want)
                }
        }
        // Out of range returns empty
        if got := sf.LineText(0); got != "" {
                t.Errorf("LineText(0) = %q, want empty", got)
        }
        if got := sf.LineText(99); got != "" {
                t.Errorf("LineText(99) = %q, want empty", got)
        }
}

func TestResolve(t *testing.T) {
        sf := New("<test>", "ab\ncde\nfghi\n")
        cases := []struct {
                offset int
                line   int
                col    int
        }{
                {0, 1, 1},   // 'a'
                {1, 1, 2},   // 'b'
                {2, 1, 3},   // '\n'
                {3, 2, 1},   // 'c'
                {4, 2, 2},   // 'd'
                {5, 2, 3},   // 'e'
                {6, 2, 4},   // '\n'
                {7, 3, 1},   // 'f'
                {10, 3, 4},  // '\n' (last char on line 3)
                {11, 3, 5},  // past end of line 3 — clamps to last line
        }
        for _, c := range cases {
                line, col := sf.Resolve(c.offset)
                if line != c.line || col != c.col {
                        t.Errorf("Resolve(%d) = (line=%d, col=%d), want (line=%d, col=%d)",
                                c.offset, line, col, c.line, c.col)
                }
        }
}

func TestResolveClamps(t *testing.T) {
        sf := New("<test>", "abc\n")
        // Negative offset clamps to 0
        if line, _ := sf.Resolve(-5); line != 1 {
                t.Errorf("Resolve(-5) line = %d, want 1", line)
        }
        // Offset beyond end clamps to end
        if line, _ := sf.Resolve(100); line != 2 {
                t.Errorf("Resolve(100) line = %d, want 2", line)
        }
}

func TestSpan(t *testing.T) {
        sf := New("<test>", "abcdef\nghij\n")
        lineS, colS, lineE, colE := sf.Span(2, 9)
        if lineS != 1 || colS != 3 {
                t.Errorf("Span start = (line=%d, col=%d), want (1, 3)", lineS, colS)
        }
        if lineE != 2 || colE != 3 {
                t.Errorf("Span end = (line=%d, col=%d), want (2, 3)", lineE, colE)
        }
}

func TestRead(t *testing.T) {
        // Write a temp file and read it back
        dir := t.TempDir()
        path := filepath.Join(dir, "test.kova")
        if err := os.WriteFile(path, []byte("hello\nworld\n"), 0644); err != nil {
                t.Fatal(err)
        }
        sf, err := Read(path)
        if err != nil {
                t.Fatalf("Read returned error: %v", err)
        }
        if sf.Path != path {
                t.Fatalf("Path = %q, want %q", sf.Path, path)
        }
        if sf.LineText(1) != "hello" {
                t.Fatalf("LineText(1) = %q, want %q", sf.LineText(1), "hello")
        }
}

// TestReadDirectoryErrorIsNotDoublePrefixed pins the exact message produced
// when the path that should be a source file is a directory: os.ReadFile
// already names the operation and the path ("read <path>: is a directory"),
// and Read used to wrap that again, so the user saw the operation and the path
// twice ("read <path>: read <path>: is a directory"). The comparison is exact
// so that a reintroduced re-prefix fails instead of merely being worded
// differently.
func TestReadDirectoryErrorIsNotDoublePrefixed(t *testing.T) {
        dir := t.TempDir()
        path := filepath.Join(dir, "child.kova") // a directory, not a file
        if err := os.Mkdir(path, 0755); err != nil {
                t.Fatal(err)
        }

        _, err := Read(path)
        if err == nil {
                t.Fatal("Read should fail when the path is a directory")
        }

        want := "read " + path + ": is a directory"
        if err.Error() != want {
                t.Fatalf("Read error = %q, want %q", err.Error(), want)
        }
        // The exact match above already excludes a second "read <path>:" layer;
        // this makes that requirement explicit rather than implicit.
        if n := strings.Count(err.Error(), path); n != 1 {
                t.Fatalf("path appears %d times in %q, want exactly 1", n, err.Error())
        }
}

// TestReadMissingFile checks that dropping the re-prefix did not cost callers
// the information the wrapper carried: the path is still named exactly once,
// and the error is still the underlying *fs.PathError, so errors.Is/As work for
// callers that inspect the failure instead of printing it.
func TestReadMissingFile(t *testing.T) {
        const path = "/nonexistent/path/file.kova"

        _, err := Read(path)
        if err == nil {
                t.Fatal("Read should return an error for missing file")
        }

        want := "open " + path + ": no such file or directory"
        if err.Error() != want {
                t.Fatalf("Read error = %q, want %q", err.Error(), want)
        }
        if n := strings.Count(err.Error(), path); n != 1 {
                t.Fatalf("path appears %d times in %q, want exactly 1", n, err.Error())
        }
        if !errors.Is(err, fs.ErrNotExist) {
                t.Fatalf("errors.Is(err, fs.ErrNotExist) = false for %v", err)
        }
        var pe *fs.PathError
        if !errors.As(err, &pe) {
                t.Fatalf("errors.As(err, *fs.PathError) = false for %v", err)
        }
        if pe.Path != path {
                t.Fatalf("PathError.Path = %q, want %q", pe.Path, path)
        }
        if pe.Op != "open" {
                t.Fatalf("PathError.Op = %q, want %q", pe.Op, "open")
        }
}

// TestNewSubResolvesInParentCoordinates pins the contract that makes an
// f-string interpolation body reportable: a sub-source shares the parent's file
// and resolves offsets in the parent's coordinates, so a position inside the
// body is where the reader can see it.
func TestNewSubResolvesInParentCoordinates(t *testing.T) {
	//            0123456789...
	const src = "let s = f\"x = {p.x}\"\nlet t = 2\n"
	// `p` is at offset 15, on line 1, column 16.
	const bodyOffset = 15
	parent := New("a.kova", src)
	sub := NewSub(parent, bodyOffset, "p.x")

	if sub.Path != "a.kova" {
		t.Errorf("Path = %q, want the parent's file a.kova", sub.Path)
	}
	if line, col := sub.Resolve(0); line != 1 || col != 16 {
		t.Errorf("Resolve(0) = %d:%d, want 1:16 (the `p` the reader sees)", line, col)
	}
	if line, col := sub.Resolve(2); line != 1 || col != 18 {
		t.Errorf("Resolve(2) = %d:%d, want 1:18 (the `x`)", line, col)
	}
	// Line-level accessors answer for the parent, because sub-source line
	// numbers are parent line numbers.
	if sub.LineCount() != parent.LineCount() {
		t.Errorf("LineCount = %d, want the parent's %d", sub.LineCount(), parent.LineCount())
	}
	if got, want := sub.LineText(1), parent.LineText(1); got != want {
		t.Errorf("LineText(1) = %q, want %q", got, want)
	}

	// A body on a later line resolves to that later line, not to line 1.
	secondLineBody := NewSub(parent, len("let s = f\"x = {p.x}\"\n"), "let t = 2")
	if line, _ := secondLineBody.Resolve(0); line != 2 {
		t.Errorf("Resolve(0) for a body on line 2 = line %d, want 2", line)
	}
}

// TestNewSubChainsThroughNestedBodies covers an f-string inside an f-string: the
// inner body's sub-source has a sub-source parent, and the position must still
// reach the real file.
func TestNewSubChainsThroughNestedBodies(t *testing.T) {
	const src = "let s = f\"outer {f\"inner {q}\"} tail\"\n"
	parent := New("a.kova", src)
	outer := NewSub(parent, 17, "f\"inner {q}\"")
	inner := NewSub(outer, len("f\"inner {"), "q")
	if line, col := inner.Resolve(0); line != 1 || col != 27 {
		t.Fatalf("nested Resolve(0) = %d:%d, want 1:27", line, col)
	}
}

// TestOriginOffsetIndexesTheFileItNames pins the invariant that makes
// Position.Offset usable: the offset must index the file Path names, for an
// ordinary file and for an interpolation body alike.
func TestOriginOffsetIndexesTheFileItNames(t *testing.T) {
	const src = "let s = f\"x = {p.x}\"\nlet t = 2\n"
	parent := New("a.kova", src)

	if got := parent.OriginOffset(0); got != 0 {
		t.Errorf("OriginOffset(0) on a plain file = %d, want 0 (a no-op)", got)
	}
	if got := parent.OriginOffset(15); got != 15 {
		t.Errorf("OriginOffset(15) on a plain file = %d, want 15 (a no-op)", got)
	}

	// The body "p.x" begins at byte 15, so body offset 0 is file offset 15.
	sub := NewSub(parent, 15, "p.x")
	if got := sub.OriginOffset(0); got != 15 {
		t.Errorf("OriginOffset(0) in a sub-source = %d, want 15", got)
	}
	if got := sub.OriginOffset(2); got != 17 {
		t.Errorf("OriginOffset(2) in a sub-source = %d, want 17", got)
	}
	if got := src[sub.OriginOffset(0)]; got != 'p' {
		t.Errorf("src[OriginOffset(0)] = %q, want 'p'", got)
	}

	// Offsets are clamped to the text, so a span that ends past the body cannot
	// walk outside the parent.
	if got := sub.OriginOffset(99); got != 15+3 {
		t.Errorf("OriginOffset(past the end) = %d, want %d (clamped to the body)", got, 15+3)
	}

	// Chained: a body inside a body still reaches the real file.
	nested := "let s = f\"outer {f\"inner {q}\"} tail\"\n"
	nparent := New("b.kova", nested)
	outer := NewSub(nparent, 17, "f\"inner {q}\"")
	inner := NewSub(outer, len("f\"inner {"), "q")
	if got, want := inner.OriginOffset(0), 26; got != want {
		t.Fatalf("nested OriginOffset(0) = %d, want %d", got, want)
	}
	if got := nested[inner.OriginOffset(0)]; got != 'q' {
		t.Errorf("nested src[OriginOffset(0)] = %q, want 'q'", got)
	}
}
