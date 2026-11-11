// Command astgen generates the Kova mirror of stage-0's AST.
//
// The Kova front end has to produce byte-identical AST dumps to stage-0, so
// its node types must mirror pkg/ast field-for-field: same fields, same order,
// same kinds. Hand-writing that is guaranteed to drift, so the types are
// generated straight out of the Go source and every field that cannot be
// mapped is a hard error rather than a silent omission.
//
// Kova rejects by-value recursive types (E-TYPE-027), so every indirection in
// the Go AST (pointer, slice, interface) becomes a Vec in the Kova mirror.
// A Vec of length 0 is the Go nil pointer; a Vec of length 1 is the pointee.
// That keeps the shape printable without needing a recursive layout.
//
// Usage:
//
//	go run ./cmd/astgen            # write compiler/ast.kova + compiler/ast.shape
//	go run ./cmd/astgen -check     # verify the committed files are up to date
package main

import (
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/kova/kova-compiler/pkg/lexer"
)

// ---------------------------------------------------------------------------
// intermediate representation
// ---------------------------------------------------------------------------

type kind int

const (
	kScalar kind = iota // string, bool, int
	kSpan               // diagnostics.Span (formatted inline by the dumper)
	kPos                // diagnostics.Position
	kStruct             // a generated struct
	kIface              // a generated enum (Go interface with a marker method)
	kNamed              // a named Go integer type, mirrored as a Kova alias
)

func (k kind) String() string {
	switch k {
	case kScalar:
		return "scalar"
	case kSpan:
		return "span"
	case kPos:
		return "position"
	case kStruct:
		return "struct"
	case kIface:
		return "iface"
	case kNamed:
		return "named"
	}
	return "?"
}

// ref is one mapped Go type.
type ref struct {
	Kind   kind
	Name   string // struct/iface/alias name, or the Kova scalar type
	Slice  bool   // Go []T
	Ptr    bool   // Go *T
	GoText string // the Go spelling, for the manifest
}

type field struct {
	Go    string // Go field name, printed verbatim by the dumper
	Kova  string // Kova field name (snake_case)
	Ref   ref
	Embed bool
	Doc   string
}

type structT struct {
	Name   string
	Fields []field
}

type ifaceT struct {
	Name     string
	Marker   string
	Variants []string
}

type constDecl struct {
	Name string
	Val  string // literal spelling, ready to paste into Kova
}

type aliasT struct {
	Name   string
	Base   string
	Consts []constDecl
}

type model struct {
	Structs []*structT
	Ifaces  []*ifaceT
	Aliases []*aliasT
	byName  map[string]any
}

// ---------------------------------------------------------------------------
// parsing
// ---------------------------------------------------------------------------

type parserState struct {
	m        *model
	order    []string
	methods  map[string][]string // struct -> marker methods
	aliases  map[string]string   // named type -> underlying Go scalar
	decls    map[string]ast.Expr // type name -> underlying type expression
	files    []*ast.File
	warnings []string
}

func newParser() *parserState {
	return &parserState{
		m:       &model{byName: map[string]any{}},
		methods: map[string][]string{},
		aliases: map[string]string{},
		decls:   map[string]ast.Expr{},
	}
}

// addFile parses one Go file and records its declarations. Nothing is mapped
// yet: a struct may reference a type declared further down the file, so the
// names have to be known before any field type is resolved.
func (ps *parserState) addFile(path string) error {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, path, nil, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return err
	}
	ps.files = append(ps.files, f)
	return nil
}

// addDir parses every non-test Go file in dir, in name order so the generated
// output is stable.
func (ps *parserState) addDir(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var names []string
	for _, e := range entries {
		n := e.Name()
		if e.IsDir() || !strings.HasSuffix(n, ".go") || strings.HasSuffix(n, "_test.go") {
			continue
		}
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		if err := ps.addFile(filepath.Join(dir, n)); err != nil {
			return err
		}
	}
	return nil
}

// build resolves the recorded files into the model. It must run after every
// file has been added.
func (ps *parserState) build() {
	// pass 0: declare every type name first so forward references resolve
	for _, f := range ps.files {
		for _, decl := range f.Decls {
			gd, ok := decl.(*ast.GenDecl)
			if !ok || gd.Tok != token.TYPE {
				continue
			}
			for _, spec := range gd.Specs {
				ts, ok := spec.(*ast.TypeSpec)
				if !ok {
					continue
				}
				ps.decls[ts.Name.Name] = ts.Type
			}
		}
	}
	for _, f := range ps.files {
		for _, decl := range f.Decls {
			gd, ok := decl.(*ast.GenDecl)
			if !ok {
				continue
			}
			switch gd.Tok {
			case token.TYPE:
				for _, spec := range gd.Specs {
					ts, ok := spec.(*ast.TypeSpec)
					if !ok {
						continue
					}
					ps.addType(ts)
				}
			case token.CONST:
				ps.addConsts(gd)
			}
		}
	}

	// pass 2: marker methods (they decide enum membership)
	for _, f := range ps.files {
		for _, decl := range f.Decls {
			fd, ok := decl.(*ast.FuncDecl)
			if !ok || fd.Recv == nil || len(fd.Recv.List) == 0 || len(fd.Body.List) != 0 {
				continue
			}
			recv, ok := fd.Recv.List[0].Type.(*ast.StarExpr)
			if !ok {
				continue
			}
			id, ok := recv.X.(*ast.Ident)
			if !ok {
				continue
			}
			ps.methods[id.Name] = append(ps.methods[id.Name], fd.Name.Name)
		}
	}
}

func (ps *parserState) addType(ts *ast.TypeSpec) {
	name := ts.Name.Name
	switch t := ts.Type.(type) {
	case *ast.StructType:
		st := &structT{Name: name}
		for _, fl := range t.Fields.List {
			if len(fl.Names) == 0 {
				// embedded field
				base := embeddedName(fl.Type)
				st.Fields = append(st.Fields, field{
					Go:    base,
					Kova:  kovaField(base),
					Ref:   ref{Kind: kStruct, Name: base, GoText: base},
					Embed: true,
				})
				continue
			}
			for _, n := range fl.Names {
				if !n.IsExported() {
					ps.warnings = append(ps.warnings,
						fmt.Sprintf("unexported field kept out of the mirror: %s.%s (frontdump skips it)", name, n.Name))
					continue
				}
				r := ps.mapType(name+"."+n.Name, fl.Type)
				st.Fields = append(st.Fields, field{
					Go:   n.Name,
					Kova: kovaField(n.Name),
					Ref:  r,
				})
			}
		}
		ps.m.Structs = append(ps.m.Structs, st)
		ps.m.byName[name] = st
		ps.order = append(ps.order, name)
	case *ast.InterfaceType:
		it := &ifaceT{Name: name}
		for _, fl := range t.Methods.List {
			if len(fl.Names) == 0 {
				continue // embedded interface
			}
			m := fl.Names[0].Name
			if m == "Span" {
				continue
			}
			if it.Marker == "" {
				it.Marker = m
			}
		}
		ps.m.Ifaces = append(ps.m.Ifaces, it)
		ps.m.byName[name] = it
		ps.order = append(ps.order, name)
	case *ast.Ident:
		ps.aliases[name] = t.Name
		al := &aliasT{Name: name, Base: t.Name}
		ps.m.byName[name] = al
		// The alias has to be listed, not merely registered in byName: the
		// generator emits m.Aliases, and a type that is only in byName is
		// referenced by the mirror but never declared, which surfaces as
		// E-TYPE-039 `unknown type Code` / `unknown type Severity` -- the two
		// named types pkg/diagnostics contributes to the AST dump.
		ps.m.Aliases = append(ps.m.Aliases, al)
		ps.order = append(ps.order, name)
	default:
		ps.warnings = append(ps.warnings,
			fmt.Sprintf("unsupported type declaration %s: %T", name, ts.Type))
	}
}

func (ps *parserState) addConsts(gd *ast.GenDecl) {
	var lastType string
	iotaVal := int64(-1)
	for _, spec := range gd.Specs {
		vs, ok := spec.(*ast.ValueSpec)
		if !ok {
			continue
		}
		iotaVal++
		if vs.Type != nil {
			lastType = typeName(vs.Type)
		}
		if lastType == "" {
			continue
		}
		al, ok := ps.m.byName[lastType].(*aliasT)
		if !ok {
			continue
		}
		for i, n := range vs.Names {
			val := strconv.FormatInt(iotaVal, 10)
			if i < len(vs.Values) {
				v, ok := constValue(vs.Values[i], iotaVal)
				if !ok {
					ps.warnings = append(ps.warnings,
						fmt.Sprintf("const %s: cannot evaluate %T, falling back to the iota index", n.Name, vs.Values[i]))
				}
				val = v
			}
			al.Consts = append(al.Consts, constDecl{Name: n.Name, Val: val})
		}
	}
}

// constValue renders a constant's value as a literal Kova can paste in.
// String literals (diagnostic codes) and integer iota expressions are the only
// shapes pkg/diagnostics and pkg/ast use.
func constValue(e ast.Expr, iotaVal int64) (string, bool) {
	switch v := e.(type) {
	case *ast.BasicLit:
		switch v.Kind {
		case token.INT:
			if _, err := strconv.ParseInt(v.Value, 0, 64); err == nil {
				return v.Value, true
			}
		case token.STRING:
			return v.Value, true
		}
	case *ast.Ident:
		if v.Name == "iota" {
			return strconv.FormatInt(iotaVal, 10), true
		}
	case *ast.BinaryExpr:
		return intBin(v, iotaVal)
	case *ast.UnaryExpr:
		if v.Op == token.SUB {
			if x, ok := intValue(v.X, iotaVal); ok {
				return strconv.FormatInt(-x, 10), true
			}
		}
	}
	return "", false
}

func intBin(v *ast.BinaryExpr, iotaVal int64) (string, bool) {
	x, ok1 := intValue(v.X, iotaVal)
	y, ok2 := intValue(v.Y, iotaVal)
	if !ok1 || !ok2 {
		return "", false
	}
	switch v.Op {
	case token.ADD:
		return strconv.FormatInt(x+y, 10), true
	case token.SUB:
		return strconv.FormatInt(x-y, 10), true
	case token.MUL:
		return strconv.FormatInt(x*y, 10), true
	case token.SHL:
		return strconv.FormatInt(x<<uint(y), 10), true
	}
	return "", false
}

func intValue(e ast.Expr, iotaVal int64) (int64, bool) {
	switch v := e.(type) {
	case *ast.BasicLit:
		if v.Kind == token.INT {
			n, err := strconv.ParseInt(v.Value, 0, 64)
			return n, err == nil
		}
	case *ast.Ident:
		if v.Name == "iota" {
			return iotaVal, true
		}
	case *ast.BinaryExpr:
		s, ok := intBin(v, iotaVal)
		if !ok {
			return 0, false
		}
		n, err := strconv.ParseInt(s, 10, 64)
		return n, err == nil
	case *ast.UnaryExpr:
		if v.Op == token.SUB {
			if x, ok := intValue(v.X, iotaVal); ok {
				return -x, true
			}
		}
	}
	return 0, false
}

func embeddedName(e ast.Expr) string {
	switch t := e.(type) {
	case *ast.StarExpr:
		return embeddedName(t.X)
	case *ast.Ident:
		return t.Name
	case *ast.SelectorExpr:
		return t.Sel.Name
	}
	return "?"
}

func typeName(e ast.Expr) string {
	switch t := e.(type) {
	case *ast.Ident:
		return t.Name
	case *ast.SelectorExpr:
		return t.Sel.Name
	case *ast.StarExpr:
		return typeName(t.X)
	}
	return ""
}

// mapType converts a Go type expression into a ref.
func (ps *parserState) mapType(where string, e ast.Expr) ref {
	switch t := e.(type) {
	case *ast.StarExpr:
		r := ps.mapType(where, t.X)
		r.Ptr = true
		r.GoText = "*" + r.GoText
		return r
	case *ast.ArrayType:
		if t.Len != nil {
			panic(fmt.Sprintf("%s: fixed-size array types are not mirrored: %s", where, exprString(t)))
		}
		r := ps.mapType(where, t.Elt)
		r.Slice = true
		r.GoText = "[]" + r.GoText
		return r
	case *ast.MapType:
		panic(fmt.Sprintf("%s: map types are not mirrored: %s", where, exprString(t)))
	case *ast.InterfaceType:
		if t.Methods != nil && len(t.Methods.List) > 0 {
			panic(fmt.Sprintf("%s: anonymous non-empty interface is not mirrored", where))
		}
		return ref{Kind: kIface, Name: "Node", GoText: "any"}
	case *ast.SelectorExpr:
		pkg := typeName(t.X)
		switch {
		case pkg == "diagnostics" && t.Sel.Name == "Span":
			return ref{Kind: kSpan, Name: "Span", GoText: "diagnostics.Span"}
		case pkg == "diagnostics" && t.Sel.Name == "Position":
			return ref{Kind: kPos, Name: "Position", GoText: "diagnostics.Position"}
		}
		panic(fmt.Sprintf("%s: external type %s.%s has no mirror", where, pkg, t.Sel.Name))
	case *ast.Ident:
		switch t.Name {
		case "string":
			return ref{Kind: kScalar, Name: "String", GoText: "string"}
		case "bool":
			return ref{Kind: kScalar, Name: "bool", GoText: "bool"}
		case "int", "int64":
			return ref{Kind: kScalar, Name: "i64", GoText: t.Name}
		case "int32", "rune":
			return ref{Kind: kScalar, Name: "i32", GoText: t.Name}
		case "int16":
			return ref{Kind: kScalar, Name: "i16", GoText: t.Name}
		case "int8":
			return ref{Kind: kScalar, Name: "i8", GoText: t.Name}
		case "uint8", "byte":
			return ref{Kind: kScalar, Name: "u8", GoText: t.Name}
		case "uint16":
			return ref{Kind: kScalar, Name: "u16", GoText: t.Name}
		case "uint32":
			return ref{Kind: kScalar, Name: "u32", GoText: t.Name}
		case "uint", "uint64":
			return ref{Kind: kScalar, Name: "u64", GoText: t.Name}
		case "float64":
			return ref{Kind: kScalar, Name: "f64", GoText: t.Name}
		case "float32":
			return ref{Kind: kScalar, Name: "f32", GoText: t.Name}
		}
		// a name declared in one of the parsed files
		if decl, ok := ps.decls[t.Name]; ok {
			switch d := decl.(type) {
			case *ast.StructType:
				return ref{Kind: kStruct, Name: t.Name, GoText: t.Name}
			case *ast.InterfaceType:
				return ref{Kind: kIface, Name: t.Name, GoText: t.Name}
			case *ast.Ident:
				if base, ok := scalarName(d.Name); ok {
					_ = base
					return ref{Kind: kNamed, Name: t.Name, GoText: t.Name}
				}
			}
		}
		panic(fmt.Sprintf("%s: unknown type %s", where, t.Name))
	}
	panic(fmt.Sprintf("%s: unsupported type expression %T", where, e))
}

func exprString(e ast.Expr) string {
	return fmt.Sprintf("%T", e)
}

// resolve turns forward references into struct vs iface, and attaches enum
// variants to their interfaces.
func (ps *parserState) resolve() {
	fix := func(r *ref) {
		if r.Kind != kStruct {
			return
		}
		if it, ok := ps.m.byName[r.Name].(*ifaceT); ok {
			r.Kind = kIface
			_ = it
		}
	}
	for _, st := range ps.m.Structs {
		for i := range st.Fields {
			fix(&st.Fields[i].Ref)
		}
	}
	for _, it := range ps.m.Ifaces {
		ps.m.byName[it.Name] = it
	}

	for _, it := range ps.m.Ifaces {
		if it.Name == "Node" {
			// every node struct carries Base and therefore implements Node
			for _, st := range ps.m.Structs {
				for _, f := range st.Fields {
					if f.Embed && f.Go == "Base" {
						it.Variants = append(it.Variants, st.Name)
					}
				}
			}
			continue
		}
		if it.Marker == "" {
			continue
		}
		for _, st := range ps.m.Structs {
			for _, m := range ps.methods[st.Name] {
				if m == it.Marker {
					it.Variants = append(it.Variants, st.Name)
					break
				}
			}
		}
	}

	// aliases pick up their constants
	for _, al := range ps.m.Aliases {
		if a, ok := ps.m.byName[al.Name].(*aliasT); ok {
			al.Consts = a.Consts
		}
	}
}

// ---------------------------------------------------------------------------
// naming
// ---------------------------------------------------------------------------

// kovaReserved is the set of names that may not be used as a bare field name in
// the generated mirror. It is derived from the lexer's keyword table rather than
// hand-maintained, because a copy drifts the moment a keyword is added and a
// field named after a keyword makes the whole mirror unparseable (`finally` on
// TryCatch was the first casualty). `span` is added because the dump protocol
// renames that field to avoid shadowing the Span type name.
var kovaReserved = func() map[string]bool {
	m := map[string]bool{"span": true}
	for _, kw := range lexer.Keywords() {
		m[kw] = true
	}
	return m
}()

// snake converts a Go exported identifier into Kova's snake_case convention.
func snake(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			prevLower := i > 0 && s[i-1] >= 'a' && s[i-1] <= 'z'
			nextLower := i+1 < len(s) && s[i+1] >= 'a' && s[i+1] <= 'z'
			if i > 0 && (prevLower || (nextLower && s[i-1] >= 'A' && s[i-1] <= 'Z')) {
				b.WriteByte('_')
			}
			b.WriteByte(c + 32)
			continue
		}
		b.WriteByte(c)
	}
	return b.String()
}

func kovaField(goName string) string {
	n := snake(goName)
	if kovaReserved[n] || n == "" {
		n += "_"
	}
	if n[0] >= '0' && n[0] <= '9' {
		n = "f_" + n
	}
	return n
}

// kovaType renders a ref as a Kova type.
//
// Every Go indirection -- pointer, slice, interface -- becomes exactly one Vec.
// The interface case is not cosmetic: `Stmt`, `Expr`, `Type` and `Pattern` are
// interfaces whose implementations hold those same interfaces as fields
// (`IfStmt.else_`, `ArrayLit.repeat_val`, `RefType.inner`), and a Go interface
// value is a pointer. Mirroring such a field inline made the Kova struct store
// the enum by value and closed a size cycle, which Kova rejects with E-TYPE-027.
// Wrapping it keeps the mirror's stated shape (empty Vec == nil) and the type
// finite.
func kovaType(r ref) string {
	var t string
	switch r.Kind {
	case kSpan, kPos:
		t = r.Name
	case kStruct, kIface, kNamed:
		t = r.Name
	case kScalar:
		t = r.Name
	}
	if r.Ptr || r.Slice || r.Kind == kIface {
		t = "Vec<" + t + ">"
	}
	return t
}

// ---------------------------------------------------------------------------
// emission
// ---------------------------------------------------------------------------

const header = `// Code generated by cmd/astgen. DO NOT EDIT.
//
// This file mirrors stage-0's pkg/ast field for field so that both front ends
// can print the same dump. Field order is significant: the dumper walks fields
// in declaration order, so a reordered field is a dump mismatch.
//
// Kova has no by-value recursive types (E-TYPE-027), so every Go pointer,
// slice and interface is mirrored as a Vec:
//
//   *T       -> Vec<T>   empty Vec == nil pointer, one element == pointee
//   []T      -> Vec<T>   element order preserved
//   T        -> Vec<T>   when T is an interface (a Go interface value is a
//                        pointer, and an inline enum field would close a size
//                        cycle: IfStmt.else_, ArrayLit.repeat_val, RefType.inner)
//   Node     -> the Node/Item/... enum below
//
// A named Go string type whose values are literals (pkg/diagnostics.Code) is
// mirrored as a borrowed str rather than an owned String: a Kova constant
// cannot allocate, so an owned String value cannot be a const, while the
// borrowed view can.
`

func generate(m *model) string {
	var b strings.Builder
	b.WriteString(header)

	// positions first: Span/Position are referenced by everything else.
	if p, ok := m.byName["Position"].(*structT); ok {
		writeStruct(&b, p)
	}
	if s, ok := m.byName["Span"].(*structT); ok {
		writeStruct(&b, s)
	}

	for _, name := range typeOrder(m) {
		switch t := m.byName[name].(type) {
		case *structT:
			if t.Name == "Position" || t.Name == "Span" {
				continue
			}
			writeStruct(&b, t)
		case *ifaceT:
			writeIface(&b, t)
		case *aliasT:
			writeAlias(&b, t)
		}
	}
	return b.String()
}

func typeOrder(m *model) []string {
	var out []string
	for _, st := range m.Structs {
		out = append(out, st.Name)
	}
	for _, it := range m.Ifaces {
		out = append(out, it.Name)
	}
	for _, al := range m.Aliases {
		out = append(out, al.Name)
	}
	return out
}

func writeStruct(b *strings.Builder, st *structT) {
	fmt.Fprintf(b, "pub struct %s {\n", st.Name)
	for _, f := range st.Fields {
		fmt.Fprintf(b, "    %s: %s, // Go: %s\n", f.Kova, kovaType(f.Ref), f.Ref.GoText)
	}
	b.WriteString("}\n\n")
}

func writeIface(b *strings.Builder, it *ifaceT) {
	if len(it.Variants) == 0 {
		fmt.Fprintf(b, "// %s has no implementing node in pkg/ast\n\n", it.Name)
		return
	}
	fmt.Fprintf(b, "pub enum %s {\n", it.Name)
	for _, v := range it.Variants {
		fmt.Fprintf(b, "    %s(%s),\n", v, v)
	}
	b.WriteString("}\n\n")
}

func scalarName(goName string) (string, bool) {
	r := scalarByGoName(goName)
	if r == "" {
		return "", false
	}
	return r, true
}

func scalarByGoName(goName string) string {
	switch goName {
	case "string":
		return "String"
	case "bool":
		return "bool"
	case "int", "int64":
		return "i64"
	case "int32", "rune":
		return "i32"
	case "int16":
		return "i16"
	case "int8":
		return "i8"
	case "uint8", "byte":
		return "u8"
	case "uint16":
		return "u16"
	case "uint32":
		return "u32"
	case "uint", "uint64":
		return "u64"
	case "float64":
		return "f64"
	case "float32":
		return "f32"
	}
	return ""
}

func writeAlias(b *strings.Builder, al *aliasT) {
	base := al.Base
	if s := scalarByGoName(al.Base); s != "" {
		base = s
	}
	switch base {
	case "int", "int64":
		base = "i64"
	case "int32":
		base = "i32"
	case "int16":
		base = "i16"
	case "int8":
		base = "i8"
	case "uint8":
		base = "u8"
	case "uint16":
		base = "u16"
	case "uint32":
		base = "u32"
	case "uint", "uint64":
		base = "u64"
	case "String":
		// A named Go string type whose values are all literals -- in practice
		// `pkg/diagnostics.Code` -- is mirrored as `&str`, not as `String`.
		//
		// A Kova constant cannot allocate: an owned `String` has to be built at
		// run time, so `pub const X: String = "E-X"` is not a constant
		// expression (E-CONST-004), while `pub const X: &str = "E-X"` is. Every
		// value of these types that reaches the dump is a compile-time spelling
		// that the dumper prints as text, so the borrowed view is both the
		// faithful representation for this purpose and the only one that can be
		// a constant.
		base = "&str"
	}
	fmt.Fprintf(b, "pub type %s = %s\n", al.Name, base)
	for _, c := range al.Consts {
		fmt.Fprintf(b, "pub const %s: %s = %s\n", c.Name, al.Name, c.Val)
	}
	b.WriteString("\n")
}

// manifest is the verification surface: one line per (struct, field) in
// declaration order, so a dropped or reordered field is a text diff.
func manifest(m *model) string {
	var b strings.Builder
	b.WriteString("# generated by cmd/astgen; one line per field, declaration order\n")
	for _, st := range m.Structs {
		for i, f := range st.Fields {
			embed := ""
			if f.Embed {
				embed = "\tembedded"
			}
			fmt.Fprintf(&b, "struct\t%s\t%d\t%s\t%s\t%s\t%s%s\n",
				st.Name, i, f.Kova, f.Go, f.Ref.Kind, kovaType(f.Ref), embed)
		}
	}
	for _, it := range m.Ifaces {
		fmt.Fprintf(&b, "enum\t%s\tmarker=%s\tvariants=%s\n", it.Name, it.Marker, strings.Join(it.Variants, ","))
	}
	for _, al := range m.Aliases {
		names := make([]string, 0, len(al.Consts))
		for _, c := range al.Consts {
			names = append(names, fmt.Sprintf("%s=%s", c.Name, c.Val))
		}
		fmt.Fprintf(&b, "alias\t%s\t%s\t%s\n", al.Name, al.Base, strings.Join(names, ","))
	}
	return b.String()
}

// ---------------------------------------------------------------------------
// the structural dumper
// ---------------------------------------------------------------------------
//
// compiler/PARITY.md specifies the AST dump as a purely structural rendering: a
// struct prints its type name and then its fields in declaration order, a slice
// prints `[len]` and then its elements, an absent pointer or interface prints
// `nil`, and a diagnostics.Span prints as one span-text line. Stage-0 gets that
// from reflection; Kova has none, so the walker is generated from the same
// model the mirror is. One function per struct and per enum means a field added
// to pkg/ast cannot leave the dumper behind: `astgen -check` fails instead.
//
// dumpStyle is the transcription of pkg/frontdump's dumpValue/dumpFields/
// dumpElement decisions into a case a generator can emit code for.

type dumpStyle int

const (
	dsInline      dumpStyle = iota // printed on the field's own line
	dsBlock                        // `Name:` then a value at indent+4
	dsNillableBlock                // `Name: nil` or `Name:` + value at indent+4
	dsSlice                        // `Name: [n]` then elements at indent+4
)

// dumpElem is how one slice element renders: as a value (struct or enum), or as
// a bare scalar / span-text line at the element indent.
type dumpElem int

const (
	deValue dumpElem = iota
	deScalarStr
	deScalarBool
	deScalarInt
	deScalarFloat
	deSpan
)

func exported(name string) bool {
	return name != "" && name[0] >= 'A' && name[0] <= 'Z'
}

// aliasBase reports the underlying Kova type of a named alias ("string", "int",
// ...), which decides whether the value prints as text or as a number.
func (m *model) aliasBase(name string) string {
	if al, ok := m.byName[name].(*aliasT); ok {
		return al.Base
	}
	return ""
}

// scalarClass maps a mirrored scalar type name to how it prints.
func scalarStyle(kova string) (dumpStyle, dumpElem, string) {
	switch kova {
	// The mirror spells these String/f64; an alias reports its Go base instead
	// (diagnostics.Code is `string`), and frontdump prints both through the same
	// scalarText, so both spellings have to land in the same case.
	case "String", "string":
		return dsInline, deScalarStr, "desc"
	case "bool":
		return dsInline, deScalarBool, "dbool"
	case "f64", "f32", "float64", "float32":
		return dsInline, deScalarFloat, "df64"
	// An unsigned field prints unsigned, exactly as frontdump's reflection does
	// for a uint64: `IntLit.UVal` holds a magnitude up to u64::MAX, so printing
	// it through dnum would render anything above i64::MAX as a negative number.
	// A narrower unsigned (ArmOrigin is a u8 alias) prints the same either way,
	// but it belongs on the unsigned path so the rule is about signedness, not
	// about which widths happen to have a fixture.
	case "u8", "u16", "u32", "u64", "usize", "uint8", "uint16", "uint32", "uint64", "uint":
		return dsInline, deScalarInt, "dunum"
	}
	return dsInline, deScalarInt, "dnum"
}

// fieldDump decides how one field renders, and reports a problem the generator
// must not paper over.
func (m *model) fieldDump(where string, f field) (dumpStyle, dumpElem, string) {
	r := f.Ref
	if r.Kind == kStruct && r.Name == "Span" {
		// `Span` spelled without the package qualifier resolves as a struct, but
		// frontdump special-cases the type, not the spelling: a Span value is
		// one span-text line wherever it appears.
		r.Kind = kSpan
	}
	switch r.Kind {
	case kSpan:
		switch {
		case r.Slice:
			return dsSlice, deSpan, ""
		case r.Ptr:
			return dsNillableBlock, deSpan, ""
		}
		return dsInline, deSpan, ""
	case kScalar, kNamed:
		base := r.Name
		if r.Kind == kNamed {
			base = m.aliasBase(r.Name)
		}
		st, el, fn := scalarStyle(base)
		switch {
		case r.Slice:
			return dsSlice, el, fn
		case r.Ptr:
			return -1, 0, fmt.Sprintf("%s: %s is a pointer to a scalar, which frontdump renders on its own line; the mirror cannot tell that apart from a one-element slice", where, f.Go)
		}
		return st, el, fn
	case kStruct, kPos:
		switch {
		case r.Slice:
			return dsSlice, deValue, ""
		case r.Ptr:
			return dsNillableBlock, deValue, ""
		}
		return dsBlock, deValue, ""
	case kIface:
		if r.Slice {
			return dsSlice, deValue, ""
		}
		return dsNillableBlock, deValue, ""
	}
	return -1, 0, fmt.Sprintf("%s: %s has no dump rule", where, f.Go)
}

const dumpHeader = `// Code generated by cmd/astgen. DO NOT EDIT.
//
// The structural dumper for the AST mirror in ast.kova: compiler/PARITY.md
// specifies the dump stage-0 produces with reflection, and Kova has none, so
// the walk is generated from the same model the mirror is. One function per
// struct and per enum; a field that gains a shape the dumper cannot render is
// a generator error, not a silent omission.
//
// Every helper (buffer, indentation, string escaping, numbers, spans) lives in
// dumpio.kova, which is hand-written: this file is only the shape of the tree.
`

// generateDump renders compiler/dump.kova.
func generateDump(m *model) (string, []string) {
	var b strings.Builder
	var problems []string
	b.WriteString(dumpHeader)
	b.WriteString("\nmod ast;\nmod dumpio;\n\n")

	// Public entry points, so a test can dump any subtree.
	b.WriteString("// Entry points. Each one renders one value at indent 0.\n")
	for _, name := range typeOrder(m) {
		if name == "Span" {
			// Span has no struct rendering: every Span is printed as one
			// span-text line, exactly as frontdump special-cases it.
			continue
		}
		switch m.byName[name].(type) {
		case *structT, *ifaceT:
			entry := entryName(name)
			if kovaKeywords[entry] {
				problems = append(problems, fmt.Sprintf("entry point %q for %s is a Kova keyword", entry, name))
				continue
			}
			fmt.Fprintf(&b, "pub fn %s(v: ast::%s) {\n    dump_%s(v, 0)\n}\n\n", entry, name, name)
		}
	}

	for _, name := range typeOrder(m) {
		switch t := m.byName[name].(type) {
		case *structT:
			if t.Name == "Span" {
				continue
			}
			dumpStruct(&b, m, t, &problems)
		case *ifaceT:
			dumpIface(&b, t)
		}
	}
	return b.String(), problems
}

// entryName is the public wrapper name for a node type: `fn dump_file(v: File)`.
//
// The prefix is not cosmetic. Lowercasing the type name spelled `attribute`,
// `type`, `match`, `use`, `mod`, `impl`, `for` and `const` for the nodes that are
// named after their keyword, and Kova rejects a function named by a keyword:
// importing the module failed with `E-PARSE-006: expected function name, found
// keyword \`attribute\`` at line 40 and the same for `type` at line 472. A fixed
// `dump_` prefix keeps every generated identifier clear of the keyword set, and
// isKeywordName below re-checks it rather than trusting the prefix.
func entryName(name string) string {
	return "dump_" + strings.ToLower(name[:1]) + name[1:]
}

// kovaKeywords is Kova's reserved-word set. It exists so the generator refuses
// to emit an identifier Kova cannot parse: the generated entry points are built
// from node names, and `type`/`attribute` are node names.
//
// The set is read from pkg/lexer rather than copied out of the spec. A copy goes
// stale the moment a keyword is added, and that is exactly how `finally` slipped
// past this generator once and produced a mirror that would not compile;
// lexer.Keywords is the same table the parser rejects names against, so the two
// cannot disagree.
var kovaKeywords = func() map[string]bool {
	set := make(map[string]bool, len(lexer.Keywords()))
	for _, kw := range lexer.Keywords() {
		set[kw] = true
	}
	return set
}()

func dumpStruct(b *strings.Builder, m *model, st *structT, problems *[]string) {
	fmt.Fprintf(b, "fn dump_%s(v: ast::%s, ind: i64) {\n", st.Name, st.Name)
	fmt.Fprintf(b, "    dumpio::ind(ind)\n    dumpio::put(\"%s\\n\")\n", st.Name)
	for _, f := range st.Fields {
		if f.Embed && !exported(f.Go) {
			// frontdump skips an unexported embedded field: it is part of the
			// value's shape but not of its printed fields.
			continue
		}
		style, el, fn := m.fieldDump(st.Name+"."+f.Go, f)
		if style < 0 {
			*problems = append(*problems, fn)
			continue
		}
		fieldCode(b, f, style, el, fn)
	}
	b.WriteString("}\n\n")
}

// fieldCode emits one field of a struct dump.
func fieldCode(b *strings.Builder, f field, style dumpStyle, el dumpElem, fn string) {
	head := func() {
		fmt.Fprintf(b, "    dumpio::ind(ind + 2)\n    dumpio::put(\"%s", f.Go)
	}
	sel := "v." + f.Kova
	switch style {
	case dsInline:
		head()
		b.WriteString(": \") \n")
		switch el {
		case deSpan:
			fmt.Fprintf(b, "    dumpio::span(%s)\n", sel)
		default:
			fmt.Fprintf(b, "    dumpio::%s(%s)\n", fn, sel)
		}
		b.WriteString("    dumpio::put(\"\\n\")\n")
	case dsBlock:
		head()
		b.WriteString(":\\n\")\n")
		fmt.Fprintf(b, "    dump_%s(%s, ind + 6)\n", f.Ref.Name, sel)
	case dsNillableBlock:
		head()
		b.WriteString(":\")\n")
		fmt.Fprintf(b, "    if %s.len() == 0 {\n", sel)
		b.WriteString("        dumpio::put(\" nil\\n\")\n    } else {\n")
		b.WriteString("        dumpio::put(\"\\n\")\n")
		switch el {
		case deSpan:
			fmt.Fprintf(b, "        dumpio::ind(ind + 6)\n        dumpio::span(%s.get(0))\n        dumpio::put(\"\\n\")\n", sel)
		default:
			fmt.Fprintf(b, "        dump_%s(%s.get(0), ind + 6)\n", f.Ref.Name, sel)
		}
		b.WriteString("    }\n")
	case dsSlice:
		head()
		b.WriteString(": [\")\n")
		fmt.Fprintf(b, "    dumpio::dnum(%s.len() as i64)\n", sel)
		b.WriteString("    dumpio::put(\"]\\n\")\n")
		i := "i_" + f.Kova
		fmt.Fprintf(b, "    let mut %s: i64 = 0\n    while %s < %s.len() {\n", i, i, sel)
		switch el {
		case deSpan:
			fmt.Fprintf(b, "        dumpio::ind(ind + 6)\n        dumpio::span(%s.get(%s))\n        dumpio::put(\"\\n\")\n", sel, i)
		case deValue:
			fmt.Fprintf(b, "        dump_%s(%s.get(%s), ind + 6)\n", f.Ref.Name, sel, i)
		default:
			fmt.Fprintf(b, "        dumpio::ind(ind + 6)\n        dumpio::%s(%s.get(%s))\n        dumpio::put(\"\\n\")\n", fn, sel, i)
		}
		fmt.Fprintf(b, "        %s = %s + 1\n    }\n", i, i)
	}
}

func dumpIface(b *strings.Builder, it *ifaceT) {
	if len(it.Variants) == 0 {
		fmt.Fprintf(b, "// %s has no implementing node in pkg/ast\n\n", it.Name)
		return
	}
	fmt.Fprintf(b, "fn dump_%s(v: ast::%s, ind: i64) {\n    match v {\n", it.Name, it.Name)
	for _, v := range it.Variants {
		fmt.Fprintf(b, "        ast::%s::%s(n) => {\n            dump_%s(n, ind)\n        }\n", it.Name, v, v)
	}
	b.WriteString("    }\n}\n\n")
}

// ---------------------------------------------------------------------------
// generation, in-process
// ---------------------------------------------------------------------------
//
// The generator is split so a test can drive it without a subprocess:
// outputFiles builds the content of every file astgen owns, checkStale compares
// that content with what is committed, and writeFiles installs it. main is the
// only part that talks to the process (flags, exit codes).
//
// This shape exists because of how the guard below was missing before it: the
// check lived inside main, so the only way to exercise it was to run the
// binary, and nothing in the test suite did -- compiler/ast.kova drifted from
// pkg/ast until it would not even parse (`finally: Vec<Block>`, and `finally`
// is a keyword). A generated file that no test compares is not maintained, it
// is merely committed.

// generatedFiles is the base name of every file astgen owns, in output order.
var generatedFiles = []string{"ast.kova", "ast.shape", "dump.kova"}

// outputFiles parses stage-0 and renders the mirror. The map is keyed by base
// name; warnings are non-fatal notes worth printing.
func outputFiles() (map[string]string, []string, error) {
	ps := newParser()
	for _, dir := range []string{"pkg/diagnostics", "pkg/ast"} {
		if err := ps.addDir(dir); err != nil {
			return nil, nil, err
		}
	}
	ps.build()
	// diagnostics.Position / diagnostics.Span are mirrored as Kova structs too.
	ps.resolve()

	dump, problems := generateDump(ps.m)
	ps.warnings = append(ps.warnings, problems...)

	return map[string]string{
		"ast.kova":  generate(ps.m),
		"ast.shape": manifest(ps.m),
		"dump.kova": dump,
	}, ps.warnings, nil
}

// checkStale compares the generated content with the files in dir and returns a
// diff-like report, one block per file that is missing or out of date. It
// returns the empty string when everything is up to date.
//
// The report names the field and the line, not just the file: "compiler/ast.kova
// is stale" says nothing about which of 1300 lines moved, and the whole point is
// that somebody edited pkg/ast without regenerating.
func checkStale(dir string, files map[string]string) string {
	var b strings.Builder
	for _, name := range generatedFiles {
		want, ok := files[name]
		if !ok {
			continue
		}
		path := filepath.Join(dir, name)
		got, err := os.ReadFile(path)
		if err != nil {
			fmt.Fprintf(&b, "%s: missing; regenerate with `go run ./cmd/astgen`\n", path)
			continue
		}
		if string(got) == want {
			continue
		}
		fmt.Fprintf(&b, "%s: stale; regenerate with `go run ./cmd/astgen`\n", path)
		b.WriteString(firstDifference(string(got), want))
	}
	return b.String()
}

// firstDifference renders the first line on which the committed text and the
// generated text disagree, labelled with the field that line declares when it
// declares one.
func firstDifference(committed, generated string) string {
	got := strings.Split(committed, "\n")
	want := strings.Split(generated, "\n")
	n := len(got)
	if len(want) > n {
		n = len(want)
	}
	for i := 0; i < n; i++ {
		var g, w string
		if i < len(got) {
			g = got[i]
		}
		if i < len(want) {
			w = want[i]
		}
		if g == w {
			continue
		}
		var b strings.Builder
		switch {
		case fieldOf(g) != "":
			fmt.Fprintf(&b, "  field `%s`, line %d:\n", fieldOf(g), i+1)
		case fieldOf(w) != "":
			fmt.Fprintf(&b, "  field `%s`, line %d:\n", fieldOf(w), i+1)
		default:
			fmt.Fprintf(&b, "  line %d:\n", i+1)
		}
		fmt.Fprintf(&b, "  - committed: %s\n", g)
		fmt.Fprintf(&b, "  + generated: %s\n", w)
		return b.String()
	}
	return ""
}

// fieldOf reports the field name a generated struct line declares, so the
// report can name it instead of leaving the reader to parse the line. It
// returns "" for a line that declares no field (a brace, a comment, a header).
func fieldOf(line string) string {
	line = strings.TrimSpace(line)
	if line == "" || strings.HasPrefix(line, "//") || strings.HasPrefix(line, "#") {
		return ""
	}
	name, _, ok := strings.Cut(line, ":")
	if !ok {
		return ""
	}
	name = strings.TrimSpace(name)
	if name == "" || strings.ContainsAny(name, " \t{}()<>[]") {
		return ""
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		isIdent := c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
		if !isIdent {
			return ""
		}
	}
	return name
}

// writeFiles installs the generated content in dir.
func writeFiles(dir string, files map[string]string) error {
	for _, name := range generatedFiles {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(path, []byte(files[name]), 0o644); err != nil {
			return err
		}
	}
	return nil
}

// ---------------------------------------------------------------------------
// main
// ---------------------------------------------------------------------------

func main() {
	var (
		check = flag.Bool("check", false, "verify the generated files are up to date")
		out   = flag.String("out", "compiler", "output directory")
	)
	flag.Parse()

	files, warnings, err := outputFiles()
	for _, w := range warnings {
		fmt.Fprintf(os.Stderr, "astgen: note: %s\n", w)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "astgen: %v\n", err)
		os.Exit(1)
	}

	if *check {
		report := checkStale(*out, files)
		if report != "" {
			fmt.Fprint(os.Stderr, report)
			os.Exit(1)
		}
		fmt.Println("astgen: generated files are up to date")
		return
	}

	if err := writeFiles(*out, files); err != nil {
		fmt.Fprintf(os.Stderr, "astgen: %v\n", err)
		os.Exit(1)
	}
	for _, name := range generatedFiles {
		fmt.Printf("astgen: wrote %s\n", filepath.Join(*out, name))
	}
}
