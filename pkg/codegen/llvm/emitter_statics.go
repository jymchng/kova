package llvm

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/kova/kova-compiler/pkg/sema"
)

// Module-level storage: the `static` items.
//
// A static is one address for the whole run, so it is emitted as an LLVM
// `global` and every use is a load or a store of it. This is what lets a
// runtime be written in Kova: a collector needs a list head, counters and a
// threshold that outlive every call, and a local cannot hold them.
//
// The initializer is a constant expression (sema rejects anything else), which
// is what makes a global initializer expressible at all: the storage is created
// before `main` runs, so there is no point at which a computed initializer could
// be executed.

// staticSymbol is the LLVM name of a static's storage.
func staticSymbol(s *sema.Static) string {
	return "@" + s.LLVMName
}

// emitStatics writes one `global` definition per `static` item of every module.
func (e *Emitter) emitStatics() {
	wrote := false
	for _, m := range e.prog.Modules {
		for _, s := range m.Statics {
			if s == nil || s.Type == nil || s.LLVMName == "" {
				continue
			}
			ty := e.llvmType(s.Type)
			init := e.staticInit(s.Value, s.Type)
			e.out.WriteString(fmt.Sprintf("%s = global %s %s\n", staticSymbol(s), ty, init))
			wrote = true
		}
	}
	if wrote {
		e.out.WriteString("\n")
	}
}

// staticInit renders a static's initializer as an LLVM constant.
//
// Only the forms sema's foldStaticInit accepts reach here: a literal, a `&str`
// literal, a cast of one, or an aggregate of those, with every arithmetic,
// comparison and shift already folded away. An unsupported form yields
// `zeroinitializer`, which is what an uninitialised static means; sema has
// already reported the program, so the module is never used.
func (e *Emitter) staticInit(v sema.Expr, t *sema.Type) string {
	zero := "zeroinitializer"
	if v == nil || t == nil {
		return zero
	}
	if t.Kind == sema.TypeUnit {
		return "zeroinitializer"
	}
	switch x := v.(type) {
	case *sema.IntLit:
		return e.intConstText(x.Val, t)
	case *sema.BoolLit:
		if x.Val {
			return "true"
		}
		return "false"
	case *sema.CharLit:
		return strconv.FormatInt(int64(x.Val), 10)
	case *sema.FloatLit:
		return e.floatConstText(x, t)
	case *sema.StringLit:
		// A `&str` is { i8*, i64 }: the pointer to the literal's bytes and its
		// length. The bytes themselves are the module's string table, which is
		// emitted before any global that can name it.
		if x.Index >= 0 && x.Index < len(e.strs) {
			sc := e.strs[x.Index]
			return fmt.Sprintf("{ i8* getelementptr inbounds ([%d x i8], [%d x i8]* @.str.%d, i64 0, i64 0), i64 %d }",
				len(sc.Value)+1, len(sc.Value)+1, x.Index, len(sc.Value))
		}
		return zero
	case *sema.UnaryExpr:
		if x.Op == "-" {
			if in, ok := x.X.(*sema.IntLit); ok {
				return e.intConstText(-in.Val, t)
			}
		}
		return zero
	case *sema.CastExpr:
		return e.castConstText(x, t)
	case *sema.StructLit:
		// A struct constant is its fields' constants in *declaration* order, which
		// is the order llvmType wrote them in. The literal may name the fields in
		// any order, so position comes from Field.Index rather than from the order
		// they were written.
		fields := aggregateFieldTypes(x.Ty)
		if t != nil && t.Kind == sema.TypeStruct {
			fields = t.Fields
		}
		if len(fields) == 0 && len(x.Fields) == 0 {
			return "zeroinitializer"
		}
		parts := make([]string, len(fields))
		filled := make([]bool, len(fields))
		for _, f := range x.Fields {
			idx := len(parts)
			if f.Field != nil {
				idx = f.Field.Index
			}
			if idx < 0 || idx >= len(parts) {
				return zero
			}
			var ft *sema.Type
			if idx < len(fields) {
				ft = fields[idx].Type
			}
			if ft == nil {
				ft = f.Value.Type()
			}
			parts[idx] = e.llvmType(ft) + " " + e.staticInit(f.Value, ft)
			filled[idx] = true
		}
		for i := range parts {
			if !filled[i] {
				// Omitted fields carry their declared defaults, which the checker
				// has already inserted; a gap here means a constant could not be
				// rendered and zero is the defined fallback (sema has reported it).
				ft := fields[i].Type
				parts[i] = e.llvmType(ft) + " " + zero
			}
		}
		return "{" + strings.Join(parts, ", ") + "}"
	case *sema.TupleLit:
		fields := aggregateFieldTypes(x.Ty)
		parts := make([]string, len(x.Elems))
		for i, el := range x.Elems {
			var et *sema.Type
			if i < len(fields) {
				et = fields[i].Type
			}
			if et == nil {
				et = el.Type()
			}
			parts[i] = e.llvmType(et) + " " + e.staticInit(el, et)
		}
		return "{" + strings.Join(parts, ", ") + "}"
	case *sema.ArrayLit:
		elemTy := t.Elem
		n := t.Len
		if elemTy == nil || n <= 0 {
			return zero
		}
		et := e.llvmType(elemTy)
		parts := make([]string, 0, n)
		if x.RepeatVal != nil {
			// `[v; N]` has no LLVM spelling: a constant array is written out.
			one := et + " " + e.staticInit(x.RepeatVal, elemTy)
			for i := 0; i < n; i++ {
				parts = append(parts, one)
			}
		} else {
			for _, el := range x.Elems {
				parts = append(parts, et+" "+e.staticInit(el, elemTy))
			}
		}
		return fmt.Sprintf("[%s]", strings.Join(parts, ", "))
	}
	return zero
}

// aggregateFieldTypes returns the field descriptors of a struct or tuple type,
// which is where a literal's per-field types come from.
func aggregateFieldTypes(t *sema.Type) []sema.Field {
	if t == nil {
		return nil
	}
	switch t.Kind {
	case sema.TypeStruct, sema.TypeTuple:
		return t.Fields
	}
	return nil
}

// intConstText renders an integer value as an LLVM integer constant of t.
func (e *Emitter) intConstText(val int64, t *sema.Type) string {
	if t != nil && t.Kind == sema.TypePtr {
		// A pointer global is initialised from an integer address: `0 as *Node`
		// is the null pointer a collector's list head starts as.
		return fmt.Sprintf("inttoptr (i64 %d to %s)", val, e.llvmType(t))
	}
	return strconv.FormatInt(val, 10)
}

// floatConstText renders a float literal at the declared width.
func (e *Emitter) floatConstText(x *sema.FloatLit, t *sema.Type) string {
	bits := 64
	if t != nil && t.Size == 4 {
		bits = 32
	} else if t != nil && t.Size == 2 {
		bits = 16
	}
	switch bits {
	case 32:
		return strconv.FormatFloat(float64(float32(x.Val)), 'e', -1, 32)
	case 16:
		return strconv.FormatFloat(float64(float32(x.Val)), 'e', -1, 32)
	}
	return strconv.FormatFloat(x.Val, 'e', -1, 64)
}

// castConstText renders `literal as T` as a constant of the target type.
func (e *Emitter) castConstText(x *sema.CastExpr, t *sema.Type) string {
	inner, ok := x.X.(*sema.IntLit)
	if !ok {
		if u, isNeg := x.X.(*sema.UnaryExpr); isNeg && u.Op == "-" {
			if in, isInt := u.X.(*sema.IntLit); isInt {
				return e.intConstText(-in.Val, t)
			}
		}
		if s, isStr := x.X.(*sema.StringLit); isStr {
			return e.staticInit(s, t)
		}
		return "zeroinitializer"
	}
	if t != nil && t.Kind == sema.TypePtr {
		return fmt.Sprintf("inttoptr (i64 %d to %s)", inner.Val, e.llvmType(t))
	}
	return strconv.FormatInt(inner.Val, 10)
}

// staticLoad lowers a read of a static: a load of its storage.
func (e *Emitter) staticLoad(s *sema.Static) string {
	if s == nil || s.Type == nil {
		return "0"
	}
	ty := e.llvmType(s.Type)
	reg := e.fresh("gs")
	e.emitf("%s = load %s, %s* %s", reg, ty, ty, staticSymbol(s))
	return reg
}

// staticAddr is the address of a static's storage, which is what a store to it
// and a `&STATIC` both need.
func (e *Emitter) staticAddr(s *sema.Static) string {
	return staticSymbol(s)
}

var _ = strings.TrimSpace
