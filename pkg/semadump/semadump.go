// Package semadump renders stage-0's semantic-analysis diagnostics in the text
// form that the Kova-written analyzer must reproduce byte for byte.
//
// The front end already has such a contract (compiler/PARITY.md, pkg/frontdump);
// this is its semantic counterpart and it exists for the same reason: the
// analyzer's acceptance criterion is a diff, so the format has to be fixed
// before either side is written. Nothing here interprets a diagnostic - the
// code, the span and the message text come straight out of the bag, in the
// order stage-0 produced them, so a divergence means the two analyzers really
// disagree rather than that two renderers do.
//
// The diagnostic lines carry the severity as well as the code because sema
// emits notes and warnings, not only errors: a note has no code of its own and
// a wrong severity is a wrong diagnostic even when code and span match.
package semadump

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/kova/kova-compiler/pkg/ast"
	"github.com/kova/kova-compiler/pkg/diagnostics"
	"github.com/kova/kova-compiler/pkg/frontdump"
	"github.com/kova/kova-compiler/pkg/modloader"
	"github.com/kova/kova-compiler/pkg/rtsrc"
	"github.com/kova/kova-compiler/pkg/sema"
)

// SeverityName renders a severity the way the protocol spells it.
func SeverityName(s diagnostics.Severity) string {
	switch s {
	case diagnostics.SeverityWarning:
		return "warning"
	case diagnostics.SeverityNote:
		return "note"
	case diagnostics.SeverityError:
		return "error"
	}
	return "error"
}

// Dump renders one line per diagnostic, in bag order.
func Dump(bag *diagnostics.Bag) string {
	var b strings.Builder
	for _, d := range bag.All() {
		b.WriteString("d ")
		b.WriteString(SeverityName(d.Severity))
		b.WriteString(" ")
		b.WriteString(string(d.Code))
		b.WriteString(" ")
		b.WriteString(fmt.Sprintf("%d:%d-%d:%d@%d-%d",
			d.Span.Start.Line, d.Span.Start.Column,
			d.Span.End.Line, d.Span.End.Column,
			d.Span.Start.Offset, d.Span.End.Offset))
		b.WriteString(" ")
		b.WriteString(frontdump.Escape(d.Message))
		b.WriteString("\n")
	}
	return b.String()
}

// Run analyzes one program the way `kova check` does - the file's own nova
// (honouring `mod` declarations) plus the Kova-written runtime, so a fixture
// that calls a runtime function is checked against the same module sema sees
// during a real build - and returns stage-0's diagnostics.
func Run(path string) (*diagnostics.Bag, error) {
	bag := diagnostics.NewBag()
	loader := modloader.New(filepath.Dir(path), bag)
	modules, err := loader.Load(path)
	if err != nil {
		return bag, err
	}
	astFiles := make([]*ast.File, 0, len(modules))
	modulePaths := make([]string, 0, len(modules))
	for _, lm := range modules {
		astFiles = append(astFiles, lm.File)
		modulePaths = append(modulePaths, lm.ModulePath)
	}
	rtFiles, rtPaths, rtErr := rtsrc.Files(bag)
	if rtErr != nil {
		return bag, rtErr
	}
	astFiles = append(astFiles, rtFiles...)
	modulePaths = append(modulePaths, rtPaths...)
	sema.AnalyzeModules(astFiles, modulePaths, bag)
	return bag, nil
}

// Block renders the protocol block for one file.
func Block(path string) (string, error) {
	bag, err := Run(path)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString("@@FILE ")
	b.WriteString(path)
	b.WriteString("\n@DIAG\n")
	b.WriteString(Dump(bag))
	b.WriteString("@@END\n")
	return b.String(), nil
}
