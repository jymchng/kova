// Package frontdump renders stage-0's front-end output in the one text form
// that the Kova-written front end also produces, so parity is a byte diff.
//
// The exact format is specified in compiler/PARITY.md; this package is the
// reference implementation of it. Nothing here knows about the grammar: tokens
// are printed from the lexer's own token stream, the AST is printed by walking
// the value structurally (struct name, then fields in declaration order), which
// is what makes it possible to mirror the same dump in Kova, where reflection
// is not available.
package frontdump

import (
	"fmt"
	"reflect"
	"strconv"
	"strings"

	"github.com/kova/kova-compiler/pkg/ast"
	"github.com/kova/kova-compiler/pkg/diagnostics"
	"github.com/kova/kova-compiler/pkg/lexer"
	"github.com/kova/kova-compiler/pkg/parser"
	"github.com/kova/kova-compiler/pkg/source"
)

// Escape renders s between the quotes the protocol uses. Every byte outside
// printable ASCII is spelled \xNN so a value that is not valid UTF-8 (a byte
// string literal, say) still round-trips exactly.
func Escape(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch c {
		case '\\':
			b.WriteString(`\\`)
		case '"':
			b.WriteString(`\"`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if c >= 0x20 && c <= 0x7e {
				b.WriteByte(c)
			} else {
				b.WriteString(fmt.Sprintf(`\x%02x`, c))
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

func spanText(sp diagnostics.Span) string {
	return fmt.Sprintf("%d:%d-%d:%d@%d-%d",
		sp.Start.Line, sp.Start.Column, sp.End.Line, sp.End.Column,
		sp.Start.Offset, sp.End.Offset)
}

var spanType = reflect.TypeOf(diagnostics.Span{})

// DumpTokens renders the token lines of the protocol for one file.
func DumpTokens(toks []lexer.Token) string {
	var b strings.Builder
	for _, t := range toks {
		b.WriteString("t ")
		b.WriteString(spanText(t.Span))
		b.WriteString(" ")
		b.WriteString(t.Kind.String())
		b.WriteString(" ")
		b.WriteString(Escape(t.Value))
		b.WriteString("\n")
	}
	return b.String()
}

// DumpDiags renders one line per diagnostic in bag order.
func DumpDiags(bag *diagnostics.Bag) string {
	var b strings.Builder
	for _, d := range bag.All() {
		b.WriteString("d ")
		b.WriteString(string(d.Code))
		b.WriteString(" ")
		b.WriteString(spanText(d.Span))
		b.WriteString(" ")
		b.WriteString(Escape(d.Message))
		b.WriteString("\n")
	}
	return b.String()
}

// DumpAST renders the structural dump of a parsed file.
func DumpAST(root any) string {
	var b strings.Builder
	dumpValue(&b, reflect.ValueOf(root), 0)
	return b.String()
}

func isScalar(v reflect.Value) bool {
	if !v.IsValid() {
		return false
	}
	switch v.Kind() {
	case reflect.String, reflect.Bool,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		// A float field is a scalar too: ast.FloatLit.Value is a float64, and
		// leaving it out here made every file holding a float literal abort the
		// whole dump ("frontdump: unhandled field kind float64 in Value of
		// FloatLit") -- 33 of the 849 fixtures, so the reference side could not
		// render the corpus it is supposed to be the reference for. scalarText
		// already knows how to print one (%g, as Go's strconv does), so the
		// only missing line was this case.
		reflect.Float32, reflect.Float64:
		return true
	}
	return false
}

func scalarText(v reflect.Value) string {
	switch v.Kind() {
	case reflect.String:
		return Escape(v.String())
	case reflect.Bool:
		if v.Bool() {
			return "true"
		}
		return "false"
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return strconv.FormatInt(v.Int(), 10)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return strconv.FormatUint(v.Uint(), 10)
	case reflect.Float32, reflect.Float64:
		return strconv.FormatFloat(v.Float(), 'g', -1, 64)
	}
	panic("frontdump: not a scalar: " + v.Type().String())
}

func indent(b *strings.Builder, n int) {
	for i := 0; i < n; i++ {
		b.WriteString("  ")
	}
}

// dumpValue writes v on lines of its own, starting at the given indent.
func dumpValue(b *strings.Builder, v reflect.Value, ind int) {
	if !v.IsValid() {
		indent(b, ind)
		b.WriteString("nil\n")
		return
	}
	switch v.Kind() {
	case reflect.Interface:
		if v.IsNil() {
			indent(b, ind)
			b.WriteString("nil\n")
			return
		}
		dumpValue(b, v.Elem(), ind)
		return
	case reflect.Ptr:
		if v.IsNil() {
			indent(b, ind)
			b.WriteString("nil\n")
			return
		}
		dumpValue(b, v.Elem(), ind)
		return
	case reflect.Struct:
		if v.Type() == spanType {
			indent(b, ind)
			b.WriteString(spanText(v.Interface().(diagnostics.Span)))
			b.WriteString("\n")
			return
		}
		indent(b, ind)
		b.WriteString(v.Type().Name())
		b.WriteString("\n")
		dumpFields(b, v, ind+2)
		return
	case reflect.Slice:
		indent(b, ind)
		b.WriteString("[")
		b.WriteString(strconv.Itoa(v.Len()))
		b.WriteString("]\n")
		for i := 0; i < v.Len(); i++ {
			dumpElement(b, v.Index(i), ind+2)
		}
		return
	}
	if isScalar(v) {
		indent(b, ind)
		b.WriteString(scalarText(v))
		b.WriteString("\n")
		return
	}
	panic("frontdump: unhandled kind " + v.Kind().String() + " of type " + v.Type().String())
}

// dumpElement writes one slice element: a scalar alone on its line, anything
// else as a value.
func dumpElement(b *strings.Builder, v reflect.Value, ind int) {
	if v.Kind() == reflect.Interface && !v.IsNil() {
		v = v.Elem()
	}
	for v.Kind() == reflect.Ptr && !v.IsNil() {
		v = v.Elem()
	}
	if isScalar(v) {
		indent(b, ind)
		b.WriteString(scalarText(v))
		b.WriteString("\n")
		return
	}
	dumpValue(b, v, ind)
}

func dumpFields(b *strings.Builder, v reflect.Value, ind int) {
	t := v.Type()
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if f.PkgPath != "" && f.Anonymous {
			// Unexported embedded field: still part of the value's shape.
			continue
		}
		fv := v.Field(i)
		indent(b, ind)
		b.WriteString(f.Name)
		switch {
		case !fv.IsValid():
			b.WriteString(": nil\n")
		case fv.Kind() == reflect.Ptr:
			if fv.IsNil() {
				b.WriteString(": nil\n")
			} else {
				b.WriteString(":\n")
				dumpValue(b, fv.Elem(), ind+4)
			}
		case fv.Kind() == reflect.Interface:
			if fv.IsNil() {
				b.WriteString(": nil\n")
			} else {
				b.WriteString(":\n")
				dumpValue(b, fv.Elem(), ind+4)
			}
		case fv.Kind() == reflect.Struct:
			if fv.Type() == spanType {
				b.WriteString(": ")
				b.WriteString(spanText(fv.Interface().(diagnostics.Span)))
				b.WriteString("\n")
			} else {
				b.WriteString(":\n")
				dumpValue(b, fv, ind+4)
			}
		case fv.Kind() == reflect.Slice:
			b.WriteString(": [")
			b.WriteString(strconv.Itoa(fv.Len()))
			b.WriteString("]\n")
			for k := 0; k < fv.Len(); k++ {
				dumpElement(b, fv.Index(k), ind+4)
			}
		default:
			if !isScalar(fv) {
				panic("frontdump: unhandled field kind " + fv.Kind().String() + " in " + f.Name + " of " + t.Name())
			}
			b.WriteString(": ")
			b.WriteString(scalarText(fv))
			b.WriteString("\n")
		}
	}
}

// Result is the whole protocol answer for one file.
type Result struct {
	Tokens string
	AST    string
	Diags  string
}

// Run lexes and parses path, collecting the diagnostics of both stages in the
// order stage-0 produces them.
func Run(path string) (*Result, error) {
	src, err := source.Read(path)
	if err != nil {
		return nil, err
	}
	bag := diagnostics.NewBag()
	toks := lexer.New(src, bag).Lex()
	file := parser.New(src, bag).ParseFile()
	return &Result{
		Tokens: DumpTokens(toks),
		AST:    DumpAST(file),
		Diags:  DumpDiags(bag),
	}, nil
}

// Block renders the protocol block for one file in the given mode.
func Block(mode, path string) (string, error) {
	res, err := Run(path)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString("@@FILE ")
	b.WriteString(path)
	b.WriteString("\n")
	switch mode {
	case "tokens":
		b.WriteString("@TOKENS\n")
		b.WriteString(res.Tokens)
	case "ast":
		b.WriteString("@AST\n")
		b.WriteString(res.AST)
		b.WriteString("@DIAG\n")
		b.WriteString(res.Diags)
	default: // both
		b.WriteString("@TOKENS\n")
		b.WriteString(res.Tokens)
		b.WriteString("@AST\n")
		b.WriteString(res.AST)
		b.WriteString("@DIAG\n")
		b.WriteString(res.Diags)
	}
	b.WriteString("@@END\n")
	return b.String(), nil
}

// Ensure the ast package stays imported for the DumpAST callers' benefit.
var _ = ast.File{}
