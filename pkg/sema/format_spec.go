package sema

import (
	"fmt"
	"strings"
)

// FormatAlign is the alignment half of an f-string format spec.
type FormatAlign int

const (
	// FormatAlignDefault means the spec named no alignment. Numbers and
	// strings default to right alignment, the same as `>`.
	FormatAlignDefault FormatAlign = iota
	FormatAlignLeft
	FormatAlignRight
	FormatAlignCenter
)

// FormatKind is the class of value a format spec applies to. It is what the
// checker compares a spec against, and what tells codegen which runtime helper
// to call.
type FormatKind int

const (
	FormatKindNone FormatKind = iota
	FormatKindInt
	FormatKindFloat
	FormatKindString
)

// FormatSpec is a parsed `{expr:spec}` format spec (PRD p2-03 section 7).
//
// The grammar is Python's, restricted to the forms this compiler implements and
// documents in README.md:
//
//	[[fill]align][0][width][.precision][type]
//
// where align is one of `<`, `>`, `^`; type is one of `d x X o b` for an
// integer, `f e g` for a float, and `s` for a string, char or bool. Everything
// the grammar does not cover is a compile-time `E-FMT-SPEC` rather than a
// silently ignored suffix, which is what the feature did before: `{n:>8}` and
// `{n:02x}` both printed the bare number because nothing read the spec at all.
//
// The runtime helpers take the decoded fields (see the encoding comment in
// std/runtime/format.kova), so the grammar is implemented exactly once -- here.
type FormatSpec struct {
	// Fill is the padding byte, ' ' unless the spec names one, as in `{n:*>8}`.
	Fill byte
	// Align is the field alignment. FormatAlignDefault behaves as right.
	Align FormatAlign
	// Zero is Python's `0` flag: pad with zeros after any sign or base prefix.
	Zero bool
	// Width is the minimum field width; 0 means no padding.
	Width int
	// Prec is the number of digits after the decimal point; -1 means the
	// spec named none.
	Prec int
	// Type is the trailing type letter, or 0 when the spec named none.
	Type byte
}

// maxFormatWidth bounds a width so a typo cannot ask the runtime for an
// unbounded allocation. It is far beyond any field width a program wants.
const maxFormatWidth = 1 << 20

// ParseFormatSpec parses the text after the `:` in `{expr:spec}`. It validates
// syntax only; applicability to a type is Check/1's job.
func ParseFormatSpec(text string) (FormatSpec, error) {
	spec := FormatSpec{Fill: ' ', Prec: -1}
	if text == "" {
		return spec, nil
	}
	i := 0
	// A fill character is only a fill when an alignment follows it, which is
	// how Python disambiguates `{n:0>3}` (fill '0') from `{n:03}` (zero flag).
	if len(text) >= 2 && isFormatAlign(text[1]) {
		if text[0] == '{' || text[0] == '}' {
			return spec, fmt.Errorf("`%c` cannot be a fill character: braces delimit an interpolation", text[0])
		}
		spec.Fill = text[0]
		spec.Align = alignOf(text[1])
		i = 2
	} else if len(text) >= 1 && isFormatAlign(text[0]) {
		spec.Align = alignOf(text[0])
		i = 1
	}
	if i < len(text) && text[i] == '0' {
		spec.Zero = true
		i++
	}
	width := 0
	haveWidth := false
	for i < len(text) && text[i] >= '0' && text[i] <= '9' {
		width = width*10 + int(text[i]-'0')
		if width > maxFormatWidth {
			return spec, fmt.Errorf("field width is larger than %d", maxFormatWidth)
		}
		haveWidth = true
		i++
	}
	if haveWidth {
		spec.Width = width
	}
	if i < len(text) && text[i] == '.' {
		i++
		prec := 0
		digits := 0
		for i < len(text) && text[i] >= '0' && text[i] <= '9' {
			prec = prec*10 + int(text[i]-'0')
			if prec > maxFormatWidth {
				return spec, fmt.Errorf("precision is larger than %d", maxFormatWidth)
			}
			digits++
			i++
		}
		if digits == 0 {
			return spec, fmt.Errorf("precision needs at least one digit: write `.2`, not `.`")
		}
		spec.Prec = prec
	}
	if i < len(text) {
		if i != len(text)-1 {
			return spec, fmt.Errorf("`%s` is not a format spec: expected `[[fill]align][0][width][.precision][type]`", text)
		}
		spec.Type = text[i]
		i++
	}
	if i != len(text) {
		return spec, fmt.Errorf("`%s` is not a format spec: expected `[[fill]align][0][width][.precision][type]`", text)
	}
	return spec, nil
}

// isFormatAlign reports whether c is a format-spec alignment marker.
func isFormatAlign(c byte) bool {
	return c == '<' || c == '>' || c == '^'
}

// alignOf maps an alignment marker to its FormatAlign. It is a mapping and not
// a conversion: FormatAlign is a small enum, so `FormatAlign('>')` is 62 -- a
// value no switch expects, which silently fell through to right alignment and
// made `{n:<8}` and `{n:^8}` pad on the left.
func alignOf(c byte) FormatAlign {
	switch c {
	case '<':
		return FormatAlignLeft
	case '>':
		return FormatAlignRight
	case '^':
		return FormatAlignCenter
	}
	return FormatAlignDefault
}

// KindForType reports which class of format spec applies to t, or
// FormatKindNone when an f-string cannot interpolate it at all.
func KindForType(t *Type) FormatKind {
	if t == nil {
		return FormatKindNone
	}
	// A reference is displayed through the value it points at: `f"{&n:>5}"`
	// formats the number, because that is the text the reader is asking for.
	// codegen loads through the pointer to match (see lowerInterp).
	if t.Kind == TypeRef && t.Elem != nil {
		return KindForType(t.Elem)
	}
	switch {
	case t.IsInteger():
		return FormatKindInt
	case t.IsFloat():
		return FormatKindFloat
	case t.IsBool():
		return FormatKindString
	case t.Kind == TypeStrRef || t.Kind == TypeString || t.Kind == TypeChar:
		return FormatKindString
	}
	return FormatKindNone
}

// Check validates the spec against the kind of value it is applied to, so a
// spec that means nothing (`{s:02x}` on a string, `{n:.2f}` on an integer) is a
// compile-time error instead of text the runtime has to guess about.
func (s FormatSpec) Check(kind FormatKind) error {
	switch kind {
	case FormatKindInt:
		switch s.Type {
		case 0, 'd', 'x', 'X', 'o', 'b':
		default:
			return fmt.Errorf("`%c` is not an integer format type: use `d`, `x`, `X`, `o` or `b`", s.Type)
		}
		if s.Prec >= 0 {
			return fmt.Errorf("an integer has no precision: `.%d` applies to a float", s.Prec)
		}
	case FormatKindFloat:
		switch s.Type {
		case 0, 'f', 'e', 'g':
		default:
			return fmt.Errorf("`%c` is not a float format type: use `f`, `e` or `g`", s.Type)
		}
	case FormatKindString:
		switch s.Type {
		case 0, 's':
		default:
			return fmt.Errorf("`%c` is not a string format type: use `s`", s.Type)
		}
		if s.Prec >= 0 {
			return fmt.Errorf("precision is not supported for a string; it truncates text and this compiler does not implement that")
		}
		if s.Zero {
			return fmt.Errorf("the `0` flag pads with zeros, which applies to a number, not to text")
		}
	case FormatKindNone:
		return fmt.Errorf("this expression has no text form")
	}
	return nil
}

// Describe renders the spec the way a reader wrote it, for diagnostics.
func (s FormatSpec) Describe() string {
	var b strings.Builder
	if s.Fill != ' ' && s.Align != FormatAlignDefault {
		b.WriteByte(s.Fill)
	}
	switch s.Align {
	case FormatAlignLeft:
		b.WriteByte('<')
	case FormatAlignRight:
		b.WriteByte('>')
	case FormatAlignCenter:
		b.WriteByte('^')
	}
	if s.Zero {
		b.WriteByte('0')
	}
	if s.Width > 0 {
		fmt.Fprintf(&b, "%d", s.Width)
	}
	if s.Prec >= 0 {
		fmt.Fprintf(&b, ".%d", s.Prec)
	}
	if s.Type != 0 {
		b.WriteByte(s.Type)
	}
	return b.String()
}

// FormatFields are the integers codegen passes to the runtime helper, in the
// encoding documented in std/runtime/format.kova. They exist so the compile-time meaning
// of a spec and the runtime's behaviour cannot drift: both are derived from
// this one parsed value.
type FormatFields struct {
	Base   int64
	Upper  int64
	FloatT int64
	Align  int64
	Fill   int64
	Zero   int64
	Width  int64
	Prec   int64
}

// Fields decodes the spec for the runtime.
func (s FormatSpec) Fields(kind FormatKind) FormatFields {
	f := FormatFields{Base: 10, Prec: -1, Fill: int64(s.Fill), Width: int64(s.Width)}
	if f.Fill == 0 {
		f.Fill = ' '
	}
	if s.Prec >= 0 {
		f.Prec = int64(s.Prec)
	}
	switch s.Align {
	case FormatAlignLeft:
		f.Align = 0
	case FormatAlignCenter:
		f.Align = 2
	default:
		f.Align = 1
	}
	if s.Zero {
		f.Zero = 1
	}
	switch s.Type {
	case 'x':
		f.Base = 16
	case 'X':
		f.Base = 16
		f.Upper = 1
	case 'o':
		f.Base = 8
	case 'b':
		f.Base = 2
	case 'f':
		f.FloatT = 1
	case 'e':
		f.FloatT = 2
	case 'g':
		f.FloatT = 0
	}
	_ = kind
	return f
}
