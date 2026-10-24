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

func (s *SourceFile) computeLineOffsets() {
	s.lineOffs = []int{0}
	for i := 0; i < len(s.Content); i++ {
		if s.Content[i] == '\n' {
			s.lineOffs = append(s.lineOffs, i+1)
		}
	}
}

// LineCount returns the number of lines in the file.
func (s *SourceFile) LineCount() int { return len(s.lineOffs) }

// LineText returns the text of the given 1-indexed line, without the newline.
func (s *SourceFile) LineText(line int) string {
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

// Resolve converts a byte offset into a 1-indexed line/column pair.
func (s *SourceFile) Resolve(offset int) (line, col int) {
	if offset < 0 {
		offset = 0
	}
	if offset > len(s.Content) {
		offset = len(s.Content)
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
