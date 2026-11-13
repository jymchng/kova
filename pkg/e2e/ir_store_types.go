package e2e

// This file is the answer to a question the code could not answer by reading:
// *which layer* materialises a `&str`/string literal as the owned `String`
// element of a `Vec[String]`?
//
// The measurement (recorded here so nobody has to redo it):
//
//	sema's `case "push"` arm in pkg/sema/checker_calls.go ends with
//	`args[0] = c.tryCoerce(args[0], recv.Type().Elem)`. Deleting that call,
//	rebuilding and running `./kova ir` on
//
//	    fn main() {
//	        let mut v: Vec[String] = Vec::new[String]()
//	        v.push("lit")
//	        println(v.get(0))
//	    }
//
//	still emits the *identical store instruction*
//
//	    store { i8*, i64, i64 } %sval2.12, { i8*, i64, i64 }* %vp.elem.13
//
//	- which is exactly why the coercion looked redundant - but the value it
//	stores is now the two-word view:
//
//	    %sval2.12 = insertvalue { i8*, i64 } %sval.11, i64 3, 1
//
//	i.e. a `{ i8*, i64 }` value stored into a `{ i8*, i64, i64 }` slot. llc-19
//	rejects that module ("'%sval2.12' defined with type '{ ptr, i64 }' but
//	expected '{ ptr, i64, i64 }'"); the text of the `store` is unchanged
//	because the emitter prints the *destination* type in both the store type
//	and after the comma.
//
// So there is no emitter-side widening and no second coercion pass:
//
//   - `lowerCoerceExpr` (pkg/codegen/llvm/emitter_closures.go, the
//     `IsStrRefToString` branch) is the only place that turns a `&str` into an
//     owned `String`, and it is reached only through a `sema.CoerceExpr`;
//   - `case "vec_push"` in pkg/codegen/llvm/emitter_calls.go stores whatever
//     `lowerExpr(v.Args[0])` produces, into an alloca of the *element* type,
//     with no destination-type-aware conversion of any kind.
//
// sema's coercion is therefore load-bearing, and the previous IR assertions in
// e2e_vec_string_coerce_test.go could not see it: they matched the store
// instruction's text (`store \{ i8\*, i64, i64 \} ... %vp\.elem`), which is the
// same text for the well-typed store and for the two-word store into the
// three-word slot. The tests passed with the coercion deleted.
//
// The helper below closes that hole generally rather than case by case: for
// every `store` in the emitted module it resolves the *producing* instruction
// of the stored register and requires the value's own type to be identical to
// the type the store declares. That is precisely the rule llc's verifier
// enforces, so a two-word store into a three-word element slot can no longer
// return silently - in any store, anywhere in the emitted module.
//
// A definition whose opcode the resolver does not understand is reported back
// to the caller instead of being skipped, so a sweep that silently stopped
// covering the stores it cares about fails rather than passes.

import (
	"fmt"
	"strings"
)

// irTypeFlagWords are operand-position modifiers that may appear between an
// opcode and its type (or between `call` and the return type). They are not
// types, so the scanners step over them.
var irTypeFlagWords = map[string]bool{
	"nsw": true, "nuw": true, "exact": true, "inbounds": true,
	"volatile": true, "atomic": true, "tail": true, "musttail": true,
	"notail": true, "fast": true, "nnan": true, "ninf": true, "nsz": true,
	"arcp": true, "contract": true, "afn": true, "reassoc": true,
	"nneg": true, "disjoint": true, "nonnull": true, "noundef": true,
	"signext": true, "zeroext": true, "inreg": true, "noalias": true,
	"nocapture": true, "readonly": true, "readnone": true, "swiftself": true,
	"returned": true, "immarg": true, "willreturn": true, "nounwind": true,
}

// irNormType renders a type for comparison: LLVM's textual form is
// whitespace-insensitive, and the emitter is not consistent about the space
// after a brace (`{ i8*, i64, i64 }` in one place, `{i8*, i64}` in another).
func irNormType(t string) string {
	return strings.Join(strings.Fields(t), "")
}

// irScanType reads one LLVM type from the front of s and returns it together
// with the unconsumed remainder. It understands the aggregate forms
// (`{ ... }`, `[N x T]`, `<...>`), pointer stars in any number, and the
// parenthesised function type the emitter writes for a call's casts
// (`i8* (i8*, i32*)*`).
func irScanType(s string) (typ, rest string) {
	s = strings.TrimLeft(s, " ")
	if s == "" {
		return "", ""
	}
	var b strings.Builder
	switch s[0] {
	case '{', '[', '<':
		depth, i := 0, 0
		for ; i < len(s); i++ {
			switch s[i] {
			case '{', '[', '<':
				depth++
			case '}', ']', '>':
				depth--
			}
			if depth == 0 {
				i++
				break
			}
		}
		b.WriteString(s[:i])
		s = s[i:]
	default:
		i := 0
		for i < len(s) && !strings.ContainsRune(" ,(*", rune(s[i])) {
			i++
		}
		b.WriteString(s[:i])
		s = s[i:]
	}
	for {
		t := strings.TrimLeft(s, " ")
		if t == "" {
			break
		}
		if t[0] == '*' {
			b.WriteByte('*')
			s = t[1:]
			continue
		}
		if t[0] == '(' {
			depth, i := 0, 0
			for ; i < len(t); i++ {
				if t[i] == '(' {
					depth++
				}
				if t[i] == ')' {
					depth--
					if depth == 0 {
						i++
						break
					}
				}
			}
			b.WriteString(t[:i])
			s = t[i:]
			continue
		}
		break
	}
	return b.String(), s
}

// irTypeFields returns the field types of an aggregate type: the members of a
// literal struct `{ ... }`, or the single element of `[N x T]`. It returns nil
// for a type that is not an aggregate, which is what tells `extractvalue`
// resolution to give up rather than guess.
func irTypeFields(t string) []string {
	t = strings.TrimSpace(t)
	if strings.HasPrefix(t, "{") && strings.HasSuffix(t, "}") {
		inner := t[1 : len(t)-1]
		var out []string
		depth, cur := 0, strings.Builder{}
		for _, r := range inner {
			switch r {
			case '{', '[', '<', '(':
				depth++
			case '}', ']', '>', ')':
				depth--
			}
			if r == ',' && depth == 0 {
				out = append(out, strings.TrimSpace(cur.String()))
				cur.Reset()
				continue
			}
			cur.WriteRune(r)
		}
		if s := strings.TrimSpace(cur.String()); s != "" {
			out = append(out, s)
		}
		return out
	}
	if strings.HasPrefix(t, "[") && strings.HasSuffix(t, "]") {
		inner := t[1 : len(t)-1]
		if i := strings.Index(inner, " x "); i >= 0 {
			return []string{strings.TrimSpace(inner[i+3:])}
		}
	}
	return nil
}

// irScanOperand steps over one value operand (a register, a literal, an
// aggregate constant) and returns the remainder. Only the register form is
// interesting to the checker; a literal is typed by the store's own text and
// llc checks it in place.
func irScanOperand(s string) (operand, rest string) {
	s = strings.TrimLeft(s, " ")
	if s == "" {
		return "", ""
	}
	switch s[0] {
	case '%', '@':
		i := 0
		for i < len(s) && !strings.ContainsRune(", ", rune(s[i])) {
			i++
		}
		return s[:i], s[i:]
	case '{', '[':
		// An aggregate constant such as `zeroinitializer`/`{ i8*, i64 } zeroinitializer`.
		if typ, r := irScanType(s); typ != "" {
			return irScanOperand(r)
		}
	}
	// A bare literal (integer, float, `null`, `true`, `undef`, `zeroinitializer`).
	i := 0
	for i < len(s) && !strings.ContainsRune(",", rune(s[i])) {
		i++
	}
	return strings.TrimSpace(s[:i]), s[i:]
}

// irDefResultType returns the LLVM type produced by the definition text that
// follows `%reg = ` in `def`. It returns false for an opcode it does not model,
// which the caller reports instead of ignoring.
func irDefResultType(def string) (string, bool) {
	def = strings.TrimSpace(def)
	op, rest := def, ""
	if i := strings.IndexByte(def, ' '); i >= 0 {
		op, rest = def[:i], def[i+1:]
	}
	switch op {
	case "call", "invoke":
		// `call [flags] <retty> <callee>(...)`, where the callee may be a
		// global or a register and the return type may be `void`.
		r := rest
		for {
			t, nr := irScanType(r)
			if !irTypeFlagWords[t] {
				return t, t != ""
			}
			r = nr
		}
	case "getelementptr":
		r := strings.TrimSpace(rest)
		for {
			if strings.HasPrefix(r, "inbounds") {
				r = strings.TrimSpace(r[len("inbounds"):])
				continue
			}
			if strings.HasPrefix(r, "inrange") {
				i := strings.IndexByte(r, ')')
				if i < 0 {
					return "", false
				}
				r = strings.TrimSpace(r[i+1:])
				continue
			}
			break
		}
		t, _ := irScanType(r)
		if t == "" {
			return "", false
		}
		return t + "*", true
	case "alloca":
		r := rest
		for {
			t, nr := irScanType(r)
			if irTypeFlagWords[t] || strings.HasPrefix(t, "align") || strings.HasPrefix(t, "addrspace") {
				r = nr
				continue
			}
			if t == "" {
				return "", false
			}
			return t + "*", true
		}
	case "extractvalue":
		t, r := irScanType(rest)
		cur := t
		_, r = irScanOperand(r)
		for _, idx := range strings.Split(r, ",") {
			idx = strings.TrimSpace(idx)
			if idx == "" {
				continue
			}
			var n int
			if _, err := fmt.Sscanf(idx, "%d", &n); err != nil {
				return "", false
			}
			fields := irTypeFields(cur)
			if fields == nil || n < 0 || n >= len(fields) {
				return "", false
			}
			cur = fields[n]
		}
		if cur == "" {
			return "", false
		}
		return cur, true
	case "icmp", "fcmp":
		return "i1", true
	case "select":
		// `select i1 <c>, <ty> <a>, <ty> <b>` -> the second operand's type.
		_, r := irScanType(rest)
		_, r = irScanOperand(r)
		t, _ := irScanType(strings.TrimLeft(r, " ,"))
		return t, t != ""
	case "phi":
		t, _ := irScanType(rest)
		return t, t != ""
	case "bitcast", "inttoptr", "ptrtoint", "addrspacecast",
		"trunc", "zext", "sext", "fptrunc", "fpext",
		"uitofp", "sitofp", "fptoui", "fptosi":
		// Every one of these writes `<opty> <val> to <resultty>`: the result is
		// the type *after* `to`, not the operand's.
		i := strings.Index(rest, " to ")
		if i < 0 {
			return "", false
		}
		t, _ := irScanType(rest[i+len(" to "):])
		return t, t != ""
	case "load":
		r := rest
		for {
			t, nr := irScanType(r)
			if irTypeFlagWords[t] {
				r = nr
				continue
			}
			if t == "" {
				return "", false
			}
			return t, true
		}
	case "fneg", "freeze",
		"add", "sub", "mul", "sdiv", "udiv", "srem", "urem",
		"shl", "lshr", "ashr", "and", "or", "xor",
		"fadd", "fsub", "fmul", "fdiv", "frem", "insertvalue":
		r := rest
		for {
			t, nr := irScanType(r)
			if irTypeFlagWords[t] {
				r = nr
				continue
			}
			if t == "" {
				return "", false
			}
			return t, true
		}
	}
	return "", false
}

// irRegisterDefs maps every SSA register defined in the module to the text of
// its defining instruction (everything after `= `).
func irRegisterDefs(ir string) map[string]string {
	defs := make(map[string]string)
	for _, line := range strings.Split(ir, "\n") {
		t := strings.TrimSpace(line)
		if !strings.HasPrefix(t, "%") {
			continue
		}
		eq := strings.Index(t, " = ")
		if eq <= 0 {
			continue
		}
		defs[t[:eq]] = t[eq+len(" = "):]
	}
	return defs
}

// irStoreTypeReport walks every `store` in the module and classifies it:
//
//   - mismatches: the stored register's own type differs from the type the
//     store declares. This is invalid IR (llc's verifier rejects it) and it is
//     the shape a two-word `&str` stored into a three-word `String` slot takes.
//   - unknown: the stored register's defining opcode is not modelled here, so
//     the store was not checked. A caller that wants a complete sweep asserts
//     this is empty.
func irStoreTypeReport(ir string) (mismatches, unknown []string) {
	defs := irRegisterDefs(ir)
	seenUnknown := map[string]bool{}
	for _, line := range strings.Split(ir, "\n") {
		t := strings.TrimSpace(line)
		if !strings.HasPrefix(t, "store ") {
			continue
		}
		rest := strings.TrimSpace(t[len("store "):])
		for {
			if len(rest) > 0 && (strings.HasPrefix(rest, "volatile") || strings.HasPrefix(rest, "atomic")) {
				i := strings.IndexByte(rest, ' ')
				if i < 0 {
					rest = ""
					break
				}
				rest = strings.TrimSpace(rest[i+1:])
				continue
			}
			break
		}
		declTy, rest := irScanType(rest)
		if declTy == "" {
			continue
		}
		operand, _ := irScanOperand(rest)
		if !strings.HasPrefix(operand, "%") {
			// A literal or an aggregate constant: the store's own text carries
			// the type, and llc checks it in place.
			continue
		}
		def, ok := defs[operand]
		if !ok {
			continue
		}
		valTy, ok := irDefResultType(def)
		if !ok {
			op := def
			if i := strings.IndexByte(def, ' '); i > 0 {
				op = def[:i]
			}
			if !seenUnknown[op] {
				seenUnknown[op] = true
				unknown = append(unknown, op)
			}
			continue
		}
		if irNormType(valTy) != irNormType(declTy) {
			mismatches = append(mismatches, fmt.Sprintf(
				"%s: store declares %s but %s is defined as %s (%s)",
				t, irNormType(declTy), operand, irNormType(valTy), def))
		}
	}
	return mismatches, unknown
}

// irStore is one store instruction, resolved against the definition of the
// register it stores.
type irStore struct {
	Line     string // the instruction as emitted
	Slot     string // the destination pointer register
	DeclTy   string // the type the store declares (normalised)
	ValueReg string // the register (or literal) stored
	ValueTy  string // the type the value's definition produces (normalised), or "" if unresolved
}

// irStoresInto returns every store whose destination pointer register contains
// slot (e.g. "vp.elem"), resolved against the stored value's definition. It is
// the targeted form of the sweep above, used to state what a particular
// container element slot holds.
func irStoresInto(ir, slot string) []irStore {
	defs := irRegisterDefs(ir)
	var out []irStore
	for _, line := range strings.Split(ir, "\n") {
		t := strings.TrimSpace(line)
		if !strings.HasPrefix(t, "store ") {
			continue
		}
		rest := strings.TrimSpace(t[len("store "):])
		declTy, rest := irScanType(rest)
		if declTy == "" {
			continue
		}
		operand, rest2 := irScanOperand(rest)
		// rest2 is now `, <ty>* %slot...`; the destination register follows
		// the last '*' of the pointer type.
		star := strings.LastIndex(rest2, "*")
		if star < 0 {
			continue
		}
		dest, _ := irScanOperand(rest2[star+1:])
		if dest == "" || !strings.Contains(dest, slot) {
			continue
		}
		valTy := ""
		if def, ok := defs[operand]; ok {
			if t, ok := irDefResultType(def); ok {
				valTy = irNormType(t)
			}
		}
		out = append(out, irStore{
			Line:     t,
			Slot:     dest,
			DeclTy:   irNormType(declTy),
			ValueReg: operand,
			ValueTy:  valTy,
		})
	}
	return out
}
