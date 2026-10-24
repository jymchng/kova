// Package source provides SourceFile, a structure that owns the raw bytes of
// a compilation unit and offers line/column resolution for diagnostics.
package source

import (
	"os"
	"strings"
)

// SourceFile holds raw source text and precomputed line offsets.
type SourceFile struct {
	Path     string
	Content  string
	lineOffs []int // byte offset where each line starts; lineOffs[0] = 0

	// origin, when non-nil, is the SourceFile that Content is a slice of, and
	// originOffset is where that slice begins in it. See NewSub.
	origin       *SourceFile
	originOffset int
}

// Read loads a source file from disk.
//
// On failure it returns the error from os.ReadFile unchanged. That error is an
// *fs.PathError whose text already names the failing operation and the path,
// e.g. "read child.kova: is a directory" or "open a.kova: no such file or
// directory". Re-wrapping it with the path a second time (as this function used
// to do with fmt.Errorf("read %s: %w", path, err)) printed both twice:
//
//	read child.kova: read child.kova: is a directory
//
// Callers that add their own context -- the module loader's "failed to load
// module 'child'" is the one users see -- therefore stay readable, and because
// the underlying *fs.PathError is returned untouched, errors.Is(err,
// fs.ErrNotExist) and friends keep working for callers that inspect the error
// instead of printing it.
func Read(path string) (*SourceFile, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return New(path, string(b)), nil
}

// New builds a SourceFile from in-memory text.
func New(path, content string) *SourceFile {
	sf := &SourceFile{Path: path, Content: content}
	sf.computeLineOffsets()
	return sf
}

// NewSub builds a SourceFile for content that is a slice of parent's Content
// beginning at parentOffset.
//
// This is how the parser re-reads an f-string interpolation body. The body is
// not a compilation unit of its own; it is a range of the file the reader
// wrote. Resolving its offsets in the parent's coordinates is what makes a
// diagnostic inside f"{p.x}" name the file, line and column of the `p` on
// screen, and Path names that same file so the renderer can fetch the line to
// quote under the caret.
//
// The reader-visible failure this exists to prevent: the parser used to build a
// standalone source named "<interp>" for the body, so every diagnostic from
// inside an interpolation reported `<interp>:1:1` with no source line at all --
// three unrelated codes (use of moved value, undefined name, bad operand type)
// all pointed at the same nowhere location.
func NewSub(parent *SourceFile, parentOffset int, content string) *SourceFile {
	sf := &SourceFile{Path: parent.Path, Content: content, origin: parent, originOffset: parentOffset}
	sf.computeLineOffsets()
	return sf
}

func (s *SourceFile) computeLineOffsets() {
	s.lineOffs = []int{0}
	for i := 0; i < len(s.Content); i++ {
		if s.Content[i] == '\n' {
			s.lineOffs = append(s.lineOffs, i+1)
		}
	}
}

// LineCount returns the number of lines in the file.
//
// For a sub-source the line count is the parent's, because sub-source line
// numbers are parent line numbers.
func (s *SourceFile) LineCount() int {
	if s.origin != nil {
		return s.origin.LineCount()
	}
	return len(s.lineOffs)
}

// LineText returns the text of the given 1-indexed line, without the newline.
func (s *SourceFile) LineText(line int) string {
	if s.origin != nil {
		return s.origin.LineText(line)
	}
	if line < 1 || line > len(s.lineOffs) {
		return ""
	}
	start := s.lineOffs[line-1]
	end := len(s.Content)
	if line < len(s.lineOffs) {
		end = s.lineOffs[line]
	}
	return strings.TrimRight(s.Content[start:end], "\n\r")
}

// OriginOffset maps a byte offset in this file onto the file that owns the text:
// the offset itself for an ordinary file, and the parent's offset for a
// sub-source (recursively, so a body inside a body still resolves).
//
// This is what keeps Position.Offset in the same coordinate space as
// Position.File. A span inside an f-string interpolation reports the enclosing
// file's name and line/column; if its Offset still counted from the start of the
// body, the offset would index bytes of a text that File does not contain, and
// any reader that slices File at Offset -- an editor jumping to a span, a
// dedupe key built from (File, Offset) -- would land somewhere unrelated.
func (s *SourceFile) OriginOffset(offset int) int {
	if offset < 0 {
		offset = 0
	}
	if offset > len(s.Content) {
		offset = len(s.Content)
	}
	if s.origin != nil {
		return s.origin.OriginOffset(s.originOffset + offset)
	}
	return offset
}

// Resolve converts a byte offset into a 1-indexed line/column pair.
//
// An offset into a sub-source is first clamped to the sub-source, then handed to
// the parent as originOffset+offset, so a position inside an f-string
// interpolation body is reported where it actually appears in the file.
func (s *SourceFile) Resolve(offset int) (line, col int) {
	if offset < 0 {
		offset = 0
	}
	if offset > len(s.Content) {
		offset = len(s.Content)
	}
	if s.origin != nil {
		return s.origin.Resolve(s.originOffset + offset)
	}
	// Binary search for the largest line index whose start <= offset.
	lo, hi := 0, len(s.lineOffs)-1
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if s.lineOffs[mid] <= offset {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	line = lo + 1
	col = offset - s.lineOffs[lo] + 1
	return
}

// Span returns a Span covering [start, end) byte offsets.
func (s *SourceFile) Span(start, end int) (lineS, colS, lineE, colE int) {
	lineS, colS = s.Resolve(start)
	lineE, colE = s.Resolve(end)
	return
}
