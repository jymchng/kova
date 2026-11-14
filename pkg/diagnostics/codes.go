// Code is the stable identifier of one diagnosable condition.
//
// A code is the diagnostic's *identity*; the message beside it is prose that
// may be reworded. Codes are printed as `error[E-CALL-001]: ...` and
// `warning[W-MATCH-002]: ...`, so a user can cite one, a test can assert one
// and a PRD can specify one without pinning the wording of a sentence.
//
// # Stability
//
// Codes never change meaning. Rewording a message leaves its code alone, and
// retiring a condition reserves its code for ever: a retired code is never
// reused, because an old bug report would then point at a different problem.
// New conditions take the next free number in their area; existing numbers are
// never renumbered. That is deliberate.
//
// # Shape
//
// `E-<AREA>-<NAME>` for errors, `W-<AREA>-<NAME>` for warnings, matching
//
//	^[EW]-[A-Z0-9]+-[A-Z0-9]+(-[A-Z0-9]+)*$
//
// The area is a subsystem noun (TYPE, CALL, MATCH, MOD, LEX, PARSE, META, CONV,
// ENUM, CONST, CTOR, NAME, DIAG, CLI, TRAIT, WHERE, GENERIC). BORROW is retired:
// the borrow checker was removed, so no code in that area is emitted (chapter
// 07), and its numbers stay reserved for ever. The name is either a
// mnemonic (E-DIAG-UNREG) or a zero-padded number (E-TYPE-014), never both in
// one code: a mnemonic reads better for the handful of codes a user is expected
// to handle by hand, a number keeps the long tail collision-free.
//
// # Adding a code
//
// Add the constant and the registry entry in the same edit as the call site
// that emits it. A code with no call site fails the unused-code test, and a
// call site with an unregistered code produces E-DIAG-UNREG when it runs, so
// neither half can be forgotten silently.
package diagnostics

import (
	"fmt"
	"regexp"
	"sort"
)

// Code identifies a diagnosable condition. The zero value is not a valid code:
// every error and warning must name one.
type Code string

// SeverityName returns the severity word a code's prefix implies.
func (c Code) SeverityName() string {
	if len(c) > 0 && c[0] == 'W' {
		return "warning"
	}
	return "error"
}

// codeGrammar is the shape every code must match.
var codeGrammar = regexp.MustCompile(`^[EW]-[A-Z0-9]+-[A-Z0-9]+(-[A-Z0-9]+)*$`)

// Valid reports whether the code matches the documented grammar.
func (c Code) Valid() bool { return codeGrammar.MatchString(string(c)) }

// Entry is one row of the registry: the code, the severity it must carry, and
// a one-line summary of the condition it identifies.
type Entry struct {
	Code     Code
	Severity Severity
	Summary  string
}

// The registry. Every code the compiler can emit appears here exactly once.
const (
	// Four of the conditions PRD p1-08 section 12 names for traits and dynamic
	// dispatch. They carry the PRD's own spellings (rather than taking numbers in
	// the E-TYPE- series) because section 12 specifies the identifiers a user is
	// expected to cite when an impl does not line up with its trait, or when a
	// trait cannot be turned into a trait object at all.
	//
	// ETraitMethod : an impl omits a method the trait declares. The vtable slot
	//                for it would be null, so a dyn call would dispatch to
	//                nothing - the program compiled and printed a blank line.
	// ETraitImpl   : an impl method keeps the trait's name but not its
	//                signature. Before this code existed the impl's own return
	//                type was what the *dyn call site* was typed as, so a trait
	//                declaring `-> i32` with an impl returning a String printed
	//                the string: one trait object, two disagreeing types.
	// ETraitDefault: a trait method declares a body. Defaults are PRD p1-08
	//                section 20's open question and are not dispatched yet, so a
	//                body is rejected instead of silently ignored (an ignoring
	//                compiler leaves the vtable slot null, which is the same
	//                failure ETraitMethod exists to prevent).
	ETraitMethod  Code = "E-TRAIT-METHOD"
	ETraitImpl    Code = "E-TRAIT-IMPL"
	ETraitDefault Code = "E-TRAIT-DEFAULT"
	// ETraitObject: a trait declares a method with its own type parameters, so it
	// cannot be the type of a `dyn Trait` trait object. A vtable slot is one
	// fixed function pointer and a generic method has no single instantiation to
	// point it at. Without this check the trait object itself was accepted and
	// the failure surfaced from codegen as `:0:0: error[E-TYPE-039]: unknown type
	// T` - an internal type error at no source location, naming a parameter the
	// program never wrote at a location it cannot find.
	ETraitObject Code = "E-TRAIT-OBJECT"
	ECall001       Code = "E-CALL-001"
	ECall002       Code = "E-CALL-002"
	ECall003       Code = "E-CALL-003"
	ECall004       Code = "E-CALL-004"
	ECall005       Code = "E-CALL-005"
	ECall006       Code = "E-CALL-006"
	ECall007       Code = "E-CALL-007"
	ECall008       Code = "E-CALL-008"
	ECall009       Code = "E-CALL-009"
	ECall010       Code = "E-CALL-010"
	ECall011       Code = "E-CALL-011"
	ECall012       Code = "E-CALL-012"
	ECall013       Code = "E-CALL-013"
	ECall014       Code = "E-CALL-014"
	ECall015       Code = "E-CALL-015"
	ECall016       Code = "E-CALL-016"
	ECall017       Code = "E-CALL-017"
	ECall018       Code = "E-CALL-018"
	ECall019       Code = "E-CALL-019"
	ECall020       Code = "E-CALL-020"
	ECall021       Code = "E-CALL-021"
	ECall022       Code = "E-CALL-022"
	ECall023       Code = "E-CALL-023"
	ECall024       Code = "E-CALL-024"
	ECall025       Code = "E-CALL-025"
	ECall026       Code = "E-CALL-026"
	ECall027       Code = "E-CALL-027"
	ECall028       Code = "E-CALL-028"
	ECall029       Code = "E-CALL-029"
	ECall030       Code = "E-CALL-030"
	ECall031       Code = "E-CALL-031"
	ECall032       Code = "E-CALL-032"
	ECall033       Code = "E-CALL-033"
	ECall034       Code = "E-CALL-034"
	ECall035       Code = "E-CALL-035"
	ECall036       Code = "E-CALL-036"
	ECall037       Code = "E-CALL-037"
	ECall038       Code = "E-CALL-038"
	ECall039       Code = "E-CALL-039"
	ECall040       Code = "E-CALL-040"
	ECall041       Code = "E-CALL-041"
	ECall042       Code = "E-CALL-042"
	ECall043       Code = "E-CALL-043"
	ECall044       Code = "E-CALL-044"
	ECall045       Code = "E-CALL-045"
	ECall046       Code = "E-CALL-046"
	ECall047       Code = "E-CALL-047"
	ECall048       Code = "E-CALL-048"
	ECall049       Code = "E-CALL-049"
	ECall050       Code = "E-CALL-050"
	ECall051       Code = "E-CALL-051"
	ECall052       Code = "E-CALL-052"
	ECall053       Code = "E-CALL-053"
	ECall054       Code = "E-CALL-054"
	ECall055       Code = "E-CALL-055"
	ECall056       Code = "E-CALL-056"
	ECall057       Code = "E-CALL-057"
	ECall058       Code = "E-CALL-058"
	ECall059       Code = "E-CALL-059"
	ECall060       Code = "E-CALL-060"
	ECall061       Code = "E-CALL-061"
	ECall062       Code = "E-CALL-062"
	ECall063       Code = "E-CALL-063"
	ECall064       Code = "E-CALL-064"
	ECall065       Code = "E-CALL-065"
	ECall066       Code = "E-CALL-066"
	ECall067       Code = "E-CALL-067"
	ECall068       Code = "E-CALL-068"
	ECall069       Code = "E-CALL-069"
	ECall070       Code = "E-CALL-070"
	ECall071       Code = "E-CALL-071"
	ECall072       Code = "E-CALL-072"
	ECall073       Code = "E-CALL-073"
	ECall074       Code = "E-CALL-074"
	ECall075       Code = "E-CALL-075"
	ECall076       Code = "E-CALL-076"
	ECall077       Code = "E-CALL-077"
	ECall078       Code = "E-CALL-078"
	ECall079       Code = "E-CALL-079"
	ECall080       Code = "E-CALL-080"
	ECall081       Code = "E-CALL-081"
	ECall082       Code = "E-CALL-082"
	ECall083       Code = "E-CALL-083"
	ECall084       Code = "E-CALL-084"
	ECall085       Code = "E-CALL-085"
	ECall086       Code = "E-CALL-086"
	ECall087       Code = "E-CALL-087"
	ECall088       Code = "E-CALL-088"
	ECall089       Code = "E-CALL-089"
	ECall091       Code = "E-CALL-091"
	ECall092       Code = "E-CALL-092"
	ECall093       Code = "E-CALL-093"
	ECall094       Code = "E-CALL-094"
	ECall095       Code = "E-CALL-095"
	ECall096       Code = "E-CALL-096"
	ECall097       Code = "E-CALL-097"
	ECall098       Code = "E-CALL-098"
	ECall099       Code = "E-CALL-099"
	ECall100       Code = "E-CALL-100"
	ECall101       Code = "E-CALL-101"
	ECall102       Code = "E-CALL-102"
	ECall103       Code = "E-CALL-103"
	ECall104       Code = "E-CALL-104"
	ECall105       Code = "E-CALL-105"
	ECall106       Code = "E-CALL-106"
	ECall107       Code = "E-CALL-107"
	ECall108       Code = "E-CALL-108"
	ECall109       Code = "E-CALL-109"
	ECall110       Code = "E-CALL-110"
	ECall111       Code = "E-CALL-111"
	ECall112       Code = "E-CALL-112"
	ECall113       Code = "E-CALL-113"
	ECall114       Code = "E-CALL-114"
	ECall115       Code = "E-CALL-115"
	ECall116       Code = "E-CALL-116"
	ECall117       Code = "E-CALL-117"
	ECall118       Code = "E-CALL-118"
	ECall119       Code = "E-CALL-119"
	ECall120       Code = "E-CALL-120"
	ECall121       Code = "E-CALL-121"
	ECliInput      Code = "E-CLI-001"
	ECliInputRead  Code = "E-CLI-002"
	ECliModuleLoad Code = "E-CLI-003"
	ECliOutput     Code = "E-CLI-006"
	ECliRun        Code = "E-CLI-005"
	ECliToolchain  Code = "E-CLI-004"
	// ECliStd: $KOVA_STD is set (so it is an instruction, not a hint) but the
	// directory it names holds no standard-library sources. The lookup used to
	// skip a path it could not find and fall through to the repository's own
	// std/, so `KOVA_STD=/nonexistent/xyz kova run f.kova` compiled and ran
	// with exit status 0: an environment fault that read as a measurement.
	ECliStd        Code = "E-CLI-007"
	// ECodegenUnresolved: the checker accepted an expression but left its type
	// unresolved, so the backend has no width, layout or instruction for it.
	// Emitting nothing was how `println(a::x)` - a cross-module static whose
	// declared type had not been resolved - came to print just a newline with
	// no diagnostic and exit status 0. A value the source wrote can never be
	// dropped silently, so codegen records the construct and the CLI reports
	// this code instead of handing the module to llc.
	ECodegenUnresolved Code = "E-CG-001"
	EConst001      Code = "E-CONST-001"
	EConst002      Code = "E-CONST-002"
	EConst004      Code = "E-CONST-004"
	EConst005      Code = "E-CONST-005"
	EConst006      Code = "E-CONST-006"
	EConst007      Code = "E-CONST-007"
	EConstEval     Code = "E-CONST-EVAL"
	EConstMismatch Code = "E-CONST-MISMATCH"
	EConstRange    Code = "E-CONST-RANGE"
	EConstType     Code = "E-CONST-TYPE"
	EConstUnsupported Code = "E-CONST-UNSUPPORTED"
	EConv001       Code = "E-CONV-001"
	EConv002       Code = "E-CONV-002"
	EConv003       Code = "E-CONV-003"
	EConv004       Code = "E-CONV-004"
	EConv005       Code = "E-CONV-005"
	EConv006       Code = "E-CONV-006"
	EConv007       Code = "E-CONV-007"
	EConv008       Code = "E-CONV-008"
	EConv009       Code = "E-CONV-009"
	EConv010       Code = "E-CONV-010"
	EConv011       Code = "E-CONV-011"
	EConv012       Code = "E-CONV-012"
	EConv013       Code = "E-CONV-013"
	ECtor001       Code = "E-CTOR-001"
	ECtor002       Code = "E-CTOR-002"
	ECtor003       Code = "E-CTOR-003"
	ECtor004       Code = "E-CTOR-004"
	ECtor005       Code = "E-CTOR-005"
	EDiagDup       Code = "E-DIAG-DUP"
	EDiagFmt       Code = "E-DIAG-FMT"
	EDiagUnreg     Code = "E-DIAG-UNREG"
	EEnum001       Code = "E-ENUM-001"
	EEnum002       Code = "E-ENUM-002"
	EEnum003       Code = "E-ENUM-003"
	EEnum004       Code = "E-ENUM-004"
	EEnum005       Code = "E-ENUM-005"
	EEnum006       Code = "E-ENUM-006"
	EEnum007       Code = "E-ENUM-007"
	EEnum008       Code = "E-ENUM-008"
	EEnum009       Code = "E-ENUM-009"
	EEnum010       Code = "E-ENUM-010"
	EEnum011       Code = "E-ENUM-011"
	EEnum012       Code = "E-ENUM-012"
	EEnum013       Code = "E-ENUM-013"
	EEnum014       Code = "E-ENUM-014"
	EEnum015       Code = "E-ENUM-015"
	EEnum016       Code = "E-ENUM-016"
	EFmtBrace      Code = "E-FMT-BRACE"
	EFmtDisplay    Code = "E-FMT-DISPLAY"
	EFmtSpec       Code = "E-FMT-SPEC"
	// EGenericArity: a turbofish supplies the wrong number of explicit
	// arguments for the generic declaration it names. Struct and enum
	// turbofish already rejected this (E-CALL-101, E-ENUM-010); the function
	// path did not. Too few type arguments left the remaining type parameters
	// unbound, so the instantiated signature was resolved with a `B` still in
	// it and the call surfaced as `:0:0: error[E-TYPE-039]: unknown type B` -
	// an internal type error at no source location, naming a parameter the
	// caller wrote correctly. Too many were silently discarded, so
	// `id[i32, i64](1)` type-checked and the extra argument vanished. PRD
	// p1-03 section 12 and p3-05 section 12 both name this condition
	// E-GENERIC-ARITY.
	EGenericArity  Code = "E-GENERIC-ARITY"
	ELex001        Code = "E-LEX-001"
	ELex002        Code = "E-LEX-002"
	ELex003        Code = "E-LEX-003"
	ELex004        Code = "E-LEX-004"
	ELex005        Code = "E-LEX-005"
	ELex006        Code = "E-LEX-006"
	ELex007        Code = "E-LEX-007"
	ELex008        Code = "E-LEX-008"
	ELex009        Code = "E-LEX-009"
	ELex010        Code = "E-LEX-010"
	ELex011        Code = "E-LEX-011"
	EMatch001      Code = "E-MATCH-001"
	EMatch002      Code = "E-MATCH-002"
	EMatch003      Code = "E-MATCH-003"
	EMatch004      Code = "E-MATCH-004"
	EMeta001       Code = "E-META-001"
	EMeta002       Code = "E-META-002"
	EMeta003       Code = "E-META-003"
	EMeta004       Code = "E-META-004"
	EMeta005       Code = "E-META-005"
	EMeta006       Code = "E-META-006"
	EMeta007       Code = "E-META-007"
	EMeta008       Code = "E-META-008"
	EMeta009       Code = "E-META-009"
	EMeta010       Code = "E-META-010"
	EMeta011       Code = "E-META-011"
	EMeta012       Code = "E-META-012"
	EMeta013       Code = "E-META-013"
	EMod001        Code = "E-MOD-001"
	EMod002        Code = "E-MOD-002"
	EModCycle      Code = "E-MOD-CYCLE"
	EModDup        Code = "E-MOD-DUP"
	EModNotFound   Code = "E-MOD-NOTFOUND"
	EUsePrivate    Code = "E-USE-PRIVATE"
	EUseUnresolved Code = "E-USE-UNRESOLVED"
	EUseDup        Code = "E-USE-DUP"
	EUseVis        Code = "E-USE-VIS"
	EUseCycle      Code = "E-USE-CYCLE"
	EUseGlob       Code = "E-USE-GLOB"
	EName001       Code = "E-NAME-001"
	EName002       Code = "E-NAME-002"
	EName003       Code = "E-NAME-003"
	EName004       Code = "E-NAME-004"
	EName005       Code = "E-NAME-005"
	EName006       Code = "E-NAME-006"
	EName007       Code = "E-NAME-007"
	EName008       Code = "E-NAME-008"
	EParse002      Code = "E-PARSE-002"
	EParse003      Code = "E-PARSE-003"
	EParse004      Code = "E-PARSE-004"
	EParse005      Code = "E-PARSE-005"
	EParse006      Code = "E-PARSE-006"
	EParse007      Code = "E-PARSE-007"
	EParse008      Code = "E-PARSE-008"
	EParse009      Code = "E-PARSE-009"
	EParse010      Code = "E-PARSE-010"
	EParse011      Code = "E-PARSE-011"
	EParse012      Code = "E-PARSE-012"
	EParse013      Code = "E-PARSE-013"
	EParse014      Code = "E-PARSE-014"
	EParse015      Code = "E-PARSE-015"
	EParse016      Code = "E-PARSE-016"
	EParse017      Code = "E-PARSE-017"
	EParse018      Code = "E-PARSE-018"
	EParse019      Code = "E-PARSE-019"
	EParse020      Code = "E-PARSE-020"
	EParse021      Code = "E-PARSE-021"
	EParse022      Code = "E-PARSE-022"
	EParse023      Code = "E-PARSE-023"
	EParse024      Code = "E-PARSE-024"
	EParse025      Code = "E-PARSE-025"
	EParse026      Code = "E-PARSE-026"
	EParse027      Code = "E-PARSE-027"
	EParse028      Code = "E-PARSE-028"
	EPatOr         Code = "E-PAT-OR"
	ESliceBound    Code = "E-SLICE-BOUND"
	ESliceOrder    Code = "E-SLICE-ORDER"
	ESliceStep     Code = "E-SLICE-STEP"
	ESliceUTF8     Code = "E-SLICE-UTF8"
	EType001       Code = "E-TYPE-001"
	EType002       Code = "E-TYPE-002"
	ETryFinally    Code = "E-TRY-FINALLY"
	WTryNoErr      Code = "W-TRY-NOERR"
	ETryType       Code = "E-TRY-TYPE"
	ETryUnreach    Code = "E-TRY-UNREACH"
	// Context managers (PRD p3-09). `with` needs its own area because every
	// one of these names a *protocol* mistake rather than a wrong value: the
	// resource does not implement the trait, or it is used in a way the
	// protocol forbids. A reader who sees E-WITH-TRAIT knows to add an `impl`,
	// not to look at the expression's type.
	//
	// The PRD spells the unused binding `E-WITH-UNUSED`, but it also calls it
	// "(warning)"; Kova's p1-00 convention is that the severity is in the
	// prefix, so a warning is `W-`, exactly as W-TRY-NOERR resolved the same
	// tension in p3-08.
	EWithTrait  Code = "E-WITH-TRAIT"
	EWithEscape Code = "E-WITH-ESCAPE"
	EWithAsync  Code = "E-WITH-ASYNC"
	EWithParse  Code = "E-WITH-PARSE"
	WWithUnused Code = "W-WITH-UNUSED"

	// Decorators (PRD p3-10). A decorator reference on a function is resolved
	// like a name, has an argument list and expands into a wrapper, so each of
	// these names a different step of that expansion: the reference did not
	// resolve, its arguments do not fit its parameters, the function it returns
	// is not the signature it was given, or the decorations feed back into each
	// other. E-DEC-EFFECT from the PRD is deliberately absent: Kova has no
	// effect system until p4-04, so an entry here would be a code the compiler
	// could never emit, which p1-00's unused-code invariant rejects.
	EDecUnknown Code = "E-DEC-UNKNOWN"
	EDecArg     Code = "E-DEC-ARG"
	EDecSig     Code = "E-DEC-SIG"
	EDecCycle   Code = "E-DEC-CYCLE"

	// Archetype construction (PRD p4-09 section 11). The PRD names five
	// conditions. Three of them are conditions this implementation can observe,
	// and they are registered here with a call site each:
	//
	//   - E-ARCH-FIELD: the same field is written twice in one literal.
	//   - E-ARCH-MISSING: a field with no default is not written at all.
	//   - E-ARCH-DEFAULT: a field's declared default expression does not have
	//     the field's type, so omitting the field could not produce a value.
	//
	// E-ARCH-CYCLE is deliberately absent: "recursive value type has infinite
	// size" is already a condition with its own identity (`E-TYPE-027`, emitted
	// by checkInlineRecursiveTypes), and registering a second code for one
	// condition would let the same mistake be reported under two names.
	// E-ARCH-EQ is absent for the same reason at a different stage: structural
	// equality (section 7) is not implemented yet, so the code could never be
	// emitted. Section 21 of the PRD records both decisions.
	EArchField   Code = "E-ARCH-FIELD"
	EArchMissing Code = "E-ARCH-MISSING"
	EArchDefault Code = "E-ARCH-DEFAULT"

	// Async (PRD p4-01 section 12). The PRD names four conditions; two of them
	// are source conditions a checker can actually observe, and only those are
	// registered:
	//
	//   E-ASYNC-CTX  - `await` written where there is nothing to suspend.
	//   E-ASYNC-TYPE - `await` applied to a value that is not a `Future<T>`.
	//
	// E-ASYNC-POLL ("invalid poll state") and E-ASYNC-FFI ("async across
	// unsupported FFI") are deliberately absent. A poll state is an internal
	// property of the emitted state machine, not something a source program can
	// spell, and Kova exposes no FFI surface at all, so neither code has a call
	// site that could emit it - and p1-00's unused-code invariant rejects a code
	// the compiler can never emit. Section 21 of the PRD records the omission.
	EAsyncCtx  Code = "E-ASYNC-CTX"
	EAsyncType Code = "E-ASYNC-TYPE"

	EType003       Code = "E-TYPE-003"
	EType004       Code = "E-TYPE-004"
	EType005       Code = "E-TYPE-005"
	EType006       Code = "E-TYPE-006"
	EType007       Code = "E-TYPE-007"
	EType008       Code = "E-TYPE-008"
	EType009       Code = "E-TYPE-009"
	EType010       Code = "E-TYPE-010"
	EType011       Code = "E-TYPE-011"
	EType012       Code = "E-TYPE-012"
	EType013       Code = "E-TYPE-013"
	EType014       Code = "E-TYPE-014"
	EType015       Code = "E-TYPE-015"
	EType016       Code = "E-TYPE-016"
	EType017       Code = "E-TYPE-017"
	EType018       Code = "E-TYPE-018"
	EType020       Code = "E-TYPE-020"
	EType021       Code = "E-TYPE-021"
	EType022       Code = "E-TYPE-022"
	EType023       Code = "E-TYPE-023"
	EType024       Code = "E-TYPE-024"
	EType025       Code = "E-TYPE-025"
	EType026       Code = "E-TYPE-026"
	EType027       Code = "E-TYPE-027"
	EType028       Code = "E-TYPE-028"
	EType029       Code = "E-TYPE-029"
	EType030       Code = "E-TYPE-030"
	EType031       Code = "E-TYPE-031"
	EType032       Code = "E-TYPE-032"
	EType033       Code = "E-TYPE-033"
	EType034       Code = "E-TYPE-034"
	EType035       Code = "E-TYPE-035"
	EType036       Code = "E-TYPE-036"
	EType037       Code = "E-TYPE-037"
	EType038       Code = "E-TYPE-038"
	EType039       Code = "E-TYPE-039"
	EType040       Code = "E-TYPE-040"
	EType041       Code = "E-TYPE-041"
	EType042       Code = "E-TYPE-042"
	EType043       Code = "E-TYPE-043"
	EType044       Code = "E-TYPE-044"
	EType045       Code = "E-TYPE-045"
	EType046       Code = "E-TYPE-046"
	WCall001       Code = "W-CALL-001"
	WDiagUnused    Code = "W-DIAG-UNUSED"
	WMatch001      Code = "W-MATCH-001"
	WMatch002      Code = "W-MATCH-002"
	// The `if let` sugar's own warning (PRD p2-08 section 12). Its condition is
	// not W-MATCH-001's: the arm that can never run there is the user's `else`,
	// and naming the match arm instead would describe code the user never wrote.
	WLetExhaust Code = "W-LET-EXHAUST"
)

// Destructuring (PRD p2-05) has its own area rather than taking numbers in the
// E-TYPE- series: each code names one way a destructuring statement can be
// wrong - its arity, a struct field, a repeated binding, a misplaced rest - so a
// reader can tell those apart from an ordinary type error. The block is separate
// from the one above so that adding a code whose name is longer than the ones
// there does not realign every line of it.
const (
	EUnpackArity Code = "E-UNPACK-ARITY"
	EUnpackDup   Code = "E-UNPACK-DUP"
	EUnpackField Code = "E-UNPACK-FIELD"
	EUnpackRest  Code = "E-UNPACK-REST"
)

// Expression-oriented control flow (PRD p2-06) has one code of its own: the
// condition "this construct is being used where a value is consumed, but it
// cannot produce one". Both spellings - a `while`/`loop` in expression position
// and a `for` whose body yields nothing to collect - are that same mistake from
// the reader's point of view, so they share a code the way the p2-05 arity
// family does.
const (
	EExprEmpty Code = "E-EXPR-EMPTY"
	// EExprBreak is `break` followed by a value. `break` leaves the loop; it has
	// no channel to deliver a value through - a `for` expression's value is the
	// vector its body yields, and a statement loop produces nothing - so a
	// value written after `break` used to be type-checked and then dropped.
	EExprBreak Code = "E-EXPR-BREAK"
)

// `where` clauses (PRD p3-01) have their own area, and its four names are the
// four conditions section 12 asks for. They are kept apart from E-TYPE-* because
// every one of them points at a *constraint the user wrote* rather than at a
// value whose type is wrong: an unsatisfied bound is not a type error in the
// body, it is the declaration's promise being broken at an instantiation, and a
// reader who sees E-WHERE-BOUND knows to look at the signature rather than at
// the expression.
const (
	// EWhereParse is a `where` that states no constraint at all, e.g. `where T {`.
	EWhereParse Code = "E-WHERE-PARSE"
	// EWhereUnknown is a predicate whose target is not one of the declaration's
	// type parameters, or whose bound does not name a declared trait.
	EWhereUnknown Code = "E-WHERE-UNKNOWN"
	// EWhereBound is a bound the instantiation's type argument does not satisfy.
	EWhereBound Code = "E-WHERE-BOUND"
	// EWhereDup is the same predicate stated twice for one declaration.
	EWhereDup Code = "E-WHERE-DUP"
)

// Associated types (PRD p3-02) get their own area for the same reason: each code
// names one way a trait's associated-type contract can be broken - an impl that
// omits a declared type, one that supplies it twice, a binding that is not what
// the trait declared, a concrete type that does not satisfy the declared bound, a
// projection that cannot be reduced, and a trait object built from a trait whose
// associated types the object cannot bind.
const (
	// EAssocMissing is an impl that omits an associated type its trait declares.
	EAssocMissing Code = "E-ASSOC-MISSING"
	// EAssocDup is the same associated type declared or bound twice.
	EAssocDup Code = "E-ASSOC-DUP"
	// EAssocUnknown is an impl binding a type its trait does not declare.
	EAssocUnknown Code = "E-ASSOC-UNKNOWN"
	// EAssocBound is a bound type that does not satisfy the associated type's
	// declared bound.
	EAssocBound Code = "E-ASSOC-BOUND"
	// EAssocProject is a projection that cannot be reduced to a concrete type.
	EAssocProject Code = "E-ASSOC-PROJECT"
	// EAssocObject is a `dyn Trait` whose trait declares associated types.
	EAssocObject Code = "E-ASSOC-OBJECT"
)

// String literal forms (PRD p3-06) get their own area: each code names one way
// a raw or byte literal can be malformed, and none of them is a general lexing
// failure. `E-STR-UTF8`, which PRD p3-06 section 12 lists, is deliberately
// absent - see the deviations section of that PRD: `std/string.kova` exposes
// `is_valid_utf8(s: &str)`, `utf8_char_count(s: &str)` and
// `String::from_utf8(bytes: &str)`, and five fixtures feed those a `"\x80"` on
// purpose, so a normal string literal must keep carrying arbitrary bytes. A code
// with no call site is not registered (see TestEveryRegisteredCodeIsEmitted).
const (
	// EStrRawTerm is a raw string whose closing delimiter never appears.
	EStrRawTerm Code = "E-STR-RAWTERM"
	// EStrDelim is a raw string closed with a different number of '#' than it
	// opened with, so no matching delimiter exists.
	EStrDelim Code = "E-STR-DELIM"
	// EBytesType is a byte string used where text is required.
	EBytesType Code = "E-BYTES-TYPE"
)

// registryEntries is the single source of truth for code identity. It is a
// slice rather than a map so that a duplicate code value is a *detected* error
// (E-DIAG-DUP) instead of being silently collapsed by a map literal.
var registryEntries = []Entry{
	{Code: ETraitMethod, Severity: SeverityError, Summary: "`impl <text>` does not implement `<text>`: the trait declares `fn <text>` and every method a trait declares needs an implementation"},
	{Code: ETraitImpl, Severity: SeverityError, Summary: "`<text>` does not match the signature trait `<text>` declares for it: <text>"},
	{Code: ETraitDefault, Severity: SeverityError, Summary: "trait `<text>` declares a body for `<text>`: default method bodies are not dispatched yet, declare the signature and implement it in every impl"},
	{Code: ETraitObject, Severity: SeverityError, Summary: "trait `<text>` is not object-safe: `<text>`: a `dyn <text>` trait object cannot be built from it"},
	{Code: ECall001, Severity: SeverityError, Summary: "<text>"},
	{Code: ECall002, Severity: SeverityError, Summary: "<text> is not a struct"},
	{Code: ECall003, Severity: SeverityError, Summary: "Err pattern requires a Result<T, E> scrutinee, got <text>"},
	{Code: ECall004, Severity: SeverityError, Summary: "HashMap::new requires turbofish: HashMap::new[K,V]()"},
	{Code: ECall005, Severity: SeverityError, Summary: "None pattern requires an Option<T> scrutinee, got <text>"},
	{Code: ECall006, Severity: SeverityError, Summary: "Ok pattern requires a Result<T, E> scrutinee, got <text>"},
	{Code: ECall007, Severity: SeverityError, Summary: "Option.and_then closure must return Option<U>"},
	{Code: ECall008, Severity: SeverityError, Summary: "Option.and_then closure must take exactly one parameter"},
	{Code: ECall009, Severity: SeverityError, Summary: "Option.and_then closure parameter type <text> does not match element type <text>"},
	{Code: ECall010, Severity: SeverityError, Summary: "Option.and_then expects 1 closure argument"},
	{Code: ECall011, Severity: SeverityError, Summary: "Option.expect expects 1 argument (a message string)"},
	{Code: ECall012, Severity: SeverityError, Summary: "Option.map closure must take exactly one parameter"},
	{Code: ECall013, Severity: SeverityError, Summary: "Option.map closure parameter type <text> does not match element type <text>"},
	{Code: ECall014, Severity: SeverityError, Summary: "Option.map expects 1 closure argument"},
	{Code: ECall015, Severity: SeverityError, Summary: "Option.or_else closure must take no parameters"},
	{Code: ECall016, Severity: SeverityError, Summary: "Option.or_else closure return type <text> does not match Option type <text>"},
	{Code: ECall017, Severity: SeverityError, Summary: "Option.or_else expects 1 closure argument"},
	{Code: ECall018, Severity: SeverityError, Summary: "Option.unwrap_or default type <text> does not match element type <text>"},
	{Code: ECall019, Severity: SeverityError, Summary: "Option.unwrap_or expects 1 argument (default value)"},
	{Code: ECall020, Severity: SeverityError, Summary: "Option.unwrap_or_else closure must take no parameters"},
	{Code: ECall021, Severity: SeverityError, Summary: "Option.unwrap_or_else closure return type <text> does not match element type <text>"},
	{Code: ECall022, Severity: SeverityError, Summary: "Option.unwrap_or_else expects 1 argument (a closure)"},
	{Code: ECall023, Severity: SeverityError, Summary: "Result.and_then closure error type <text> does not match receiver error type <text>"},
	{Code: ECall024, Severity: SeverityError, Summary: "Result.and_then closure must return Result<U, E>"},
	{Code: ECall025, Severity: SeverityError, Summary: "Result.and_then closure must take exactly one parameter"},
	{Code: ECall026, Severity: SeverityError, Summary: "Result.and_then closure parameter type <text> does not match Ok type <text>"},
	{Code: ECall027, Severity: SeverityError, Summary: "Result.and_then expects 1 closure argument"},
	{Code: ECall028, Severity: SeverityError, Summary: "Result.expect expects 1 argument (a message string)"},
	{Code: ECall029, Severity: SeverityError, Summary: "Result.inspect closure must take exactly one parameter"},
	{Code: ECall030, Severity: SeverityError, Summary: "Result.inspect closure parameter type <text> does not match Ok type <text>"},
	{Code: ECall031, Severity: SeverityError, Summary: "Result.inspect expects 1 closure argument"},
	{Code: ECall032, Severity: SeverityError, Summary: "Result.inspect_err closure must take exactly one parameter"},
	{Code: ECall033, Severity: SeverityError, Summary: "Result.inspect_err closure parameter type <text> does not match Err type <text>"},
	{Code: ECall034, Severity: SeverityError, Summary: "Result.inspect_err expects 1 closure argument"},
	{Code: ECall035, Severity: SeverityError, Summary: "Result.map closure must take exactly one parameter"},
	{Code: ECall036, Severity: SeverityError, Summary: "Result.map closure parameter type <text> does not match Ok type <text>"},
	{Code: ECall037, Severity: SeverityError, Summary: "Result.map expects 1 closure argument"},
	{Code: ECall038, Severity: SeverityError, Summary: "Result.map_err closure must take exactly one parameter"},
	{Code: ECall039, Severity: SeverityError, Summary: "Result.map_err closure parameter type <text> does not match Err type <text>"},
	{Code: ECall040, Severity: SeverityError, Summary: "Result.map_err expects 1 closure argument"},
	{Code: ECall041, Severity: SeverityError, Summary: "Result.or_else closure must return Result<T, F>"},
	{Code: ECall042, Severity: SeverityError, Summary: "Result.or_else closure must take exactly one parameter"},
	{Code: ECall043, Severity: SeverityError, Summary: "Result.or_else closure ok type <text> does not match receiver ok type <text>"},
	{Code: ECall044, Severity: SeverityError, Summary: "Result.or_else closure parameter type <text> does not match Err type <text>"},
	{Code: ECall045, Severity: SeverityError, Summary: "Result.or_else expects 1 closure argument"},
	{Code: ECall046, Severity: SeverityError, Summary: "Result.unwrap_or default type <text> does not match Ok type <text>"},
	{Code: ECall047, Severity: SeverityError, Summary: "Result.unwrap_or expects 1 argument (default value)"},
	{Code: ECall048, Severity: SeverityError, Summary: "Result.unwrap_or_else closure must take exactly one parameter (the error)"},
	{Code: ECall049, Severity: SeverityError, Summary: "Result.unwrap_or_else closure parameter type <text> does not match Err type <text>"},
	{Code: ECall050, Severity: SeverityError, Summary: "Result.unwrap_or_else closure return type <text> does not match Ok type <text>"},
	{Code: ECall051, Severity: SeverityError, Summary: "Result.unwrap_or_else expects 1 argument (a closure)"},
	{Code: ECall052, Severity: SeverityError, Summary: "Set::new requires turbofish: Set::new[T]()"},
	{Code: ECall053, Severity: SeverityError, Summary: "Some pattern requires an Option<T> scrutinee, got <text>"},
	{Code: ECall054, Severity: SeverityError, Summary: "Vec.filter closure must return bool, got <text>"},
	{Code: ECall055, Severity: SeverityError, Summary: "Vec.filter closure must take exactly one parameter (the element)"},
	{Code: ECall056, Severity: SeverityError, Summary: "Vec.filter closure parameter type <text> does not match element type <text>"},
	{Code: ECall057, Severity: SeverityError, Summary: "Vec.filter expects exactly one closure argument"},
	{Code: ECall058, Severity: SeverityError, Summary: "Vec.fold closure must take (acc, x) parameters"},
	{Code: ECall059, Severity: SeverityError, Summary: "Vec.fold closure's accumulator type <text> does not match initial value type <text>"},
	{Code: ECall060, Severity: SeverityError, Summary: "Vec.fold closure's element parameter type <text> does not match element type <text>"},
	{Code: ECall061, Severity: SeverityError, Summary: "Vec.fold closure's return type <text> does not match accumulator type <text>"},
	{Code: ECall062, Severity: SeverityError, Summary: "Vec.fold expects an initial value and a closure"},
	{Code: ECall063, Severity: SeverityError, Summary: "Vec.map closure must take exactly one parameter (the element)"},
	{Code: ECall064, Severity: SeverityError, Summary: "Vec.map closure parameter type <text> does not match element type <text>"},
	{Code: ECall065, Severity: SeverityError, Summary: "Vec.map expects exactly one closure argument"},
	{Code: ECall066, Severity: SeverityError, Summary: "Vec::new requires turbofish: Vec::new[T]()"},
	{Code: ECall067, Severity: SeverityError, Summary: "`Self { .. }` is only valid inside an impl block"},
	{Code: ECall068, Severity: SeverityError, Summary: "ambiguous call to <text>: <number> impl methods accept the argument types (<text>); the arguments do not select one"},
	{Code: ECall069, Severity: SeverityError, Summary: "argument `<text>` was provided more than once in call to <text>"},
	{Code: ECall070, Severity: SeverityError, Summary: "array repeat count <text> is too large (maximum <number>)"},
	{Code: ECall071, Severity: SeverityError, Summary: "array repeat count must be an integer literal constant, but got <text>"},
	{Code: ECall072, Severity: SeverityError, Summary: "array repeat count must not be negative"},
	{Code: ECall073, Severity: SeverityError, Summary: "assert condition must be bool, got <text>"},
	{Code: ECall074, Severity: SeverityError, Summary: "assert expects 1 or 2 arguments (cond[, msg])"},
	{Code: ECall075, Severity: SeverityError, Summary: "block_on expects a Future<T>, got <text>"},
	{Code: ECall076, Severity: SeverityError, Summary: "block_on takes exactly one argument"},
	{Code: ECall077, Severity: SeverityError, Summary: "cannot index or slice type <text>"},
	{Code: ECall078, Severity: SeverityError, Summary: "cannot repeat a non-Copy element <number> times: the element type <text> owns heap storage, so every slot would share it; write the elements out explicitly (e.g. `[a, b, c]`) or use a count of 1"},
	{Code: ECall079, Severity: SeverityError, Summary: "a comprehension or a `for` expression requires an iterable type (array, Vec, slice, or string)"},
	{Code: ECall080, Severity: SeverityError, Summary: "could not infer type arguments for generic function <text>; use turbofish: <text>[type](args)"},
	{Code: ECall081, Severity: SeverityError, Summary: "debug_assert condition must be bool, got <text>"},
	{Code: ECall082, Severity: SeverityError, Summary: "debug_assert expects 1 or 2 arguments (cond[, msg])"},
	{Code: ECall083, Severity: SeverityError, Summary: "enum <text> has no variant <text>"},
	{Code: ECall084, Severity: SeverityError, Summary: "enum `<text>` expects <number> type argument(s), got <number>"},
	{Code: ECall085, Severity: SeverityError, Summary: "enum variant <text>::<text> binds <number> field(s), but the pattern has <number>"},
	{Code: ECall086, Severity: SeverityError, Summary: "fs_append_string_result takes 2 arguments (path, data)"},
	{Code: ECall087, Severity: SeverityError, Summary: "fs_read_file takes exactly 1 argument (path)"},
	{Code: ECall088, Severity: SeverityError, Summary: "fs_read_to_string_result takes exactly 1 argument (path)"},
	{Code: ECall089, Severity: SeverityError, Summary: "fs_write_string_result takes 2 arguments (path, data)"},
	{Code: ECall091, Severity: SeverityError, Summary: "index must be an integer, but got <text>"},
	{Code: ECall092, Severity: SeverityError, Summary: "len() takes exactly one argument"},
	{Code: ECall093, Severity: SeverityError, Summary: "make_future takes exactly one argument"},
	{Code: ECall094, Severity: SeverityError, Summary: "missing required argument `<text>` in call to <text>"},
	{Code: ECall095, Severity: SeverityError, Summary: "no field <text> on <text>"},
	{Code: ECall096, Severity: SeverityError, Summary: "no field <text> on type <text>"},
	{Code: ECall097, Severity: SeverityError, Summary: "no impl method <text> matches the argument types (<text>); candidates are <text>"},
	{Code: ECall098, Severity: SeverityError, Summary: "parameter `<text>` has no default, but follows a parameter with a default; required parameters must precede defaulted parameters"},
	{Code: ECall099, Severity: SeverityError, Summary: "positional argument follows named argument in call to <text>"},
	{Code: ECall100, Severity: SeverityError, Summary: "spawn takes exactly one argument"},
	{Code: ECall101, Severity: SeverityError, Summary: "struct `<text>` expects <number> type argument(s), got <number>"},
	{Code: ECall102, Severity: SeverityError, Summary: "struct pattern <text> binds <number> field(s), but <text> has <number> (use `..` to ignore the rest)"},
	{Code: ECall103, Severity: SeverityError, Summary: "struct pattern <text> binds <number> field(s), but <text> has only <number>"},
	{Code: ECall104, Severity: SeverityError, Summary: "too many arguments to <text> (expected <number>, got more)"},
	{Code: ECall105, Severity: SeverityError, Summary: "trait <text> has no method <text>"},
	{Code: ECall106, Severity: SeverityError, Summary: "tuple pattern binds <number> element(s), but the scrutinee is a <number>-tuple (the `..` stands for the remaining element(s))"},
	{Code: ECall107, Severity: SeverityError, Summary: "tuple pattern binds <number> element(s), but the scrutinee is a <number>-tuple (use `..` to ignore the tail)"},
	{Code: ECall108, Severity: SeverityError, Summary: "tuple pattern requires a tuple scrutinee, got <text>"},
	{Code: ECall109, Severity: SeverityError, Summary: "type <text> has no field <text>"},
	{Code: ECall110, Severity: SeverityError, Summary: "type mismatch in `<text>`: field `<text>` has type <text>, but the value has type <text>"},
	{Code: ECall111, Severity: SeverityError, Summary: "type mismatch in array literal: element <number> has type <text>, but the array's element type is <text>"},
	{Code: ECall112, Severity: SeverityError, Summary: "type mismatch in call to `<text>`: argument <number> has type <text>, but the parameter has type <text>"},
	{Code: ECall113, Severity: SeverityError, Summary: "unknown enum variant <text>"},
	{Code: ECall114, Severity: SeverityError, Summary: "unknown function <text>"},
	{Code: ECall115, Severity: SeverityError, Summary: "unknown macro <text>"},
	{Code: ECall116, Severity: SeverityError, Summary: "unknown method <text> on type <text>"},
	{Code: ECall117, Severity: SeverityError, Summary: "unknown named argument `<text>` in call to <text>"},
	{Code: ECall118, Severity: SeverityError, Summary: "unknown type <text>"},
	{Code: ECall119, Severity: SeverityError, Summary: "unsupported pattern form <text>"},
	{Code: ECall120, Severity: SeverityError, Summary: "the default value for parameter `<text>` has type <text>, but the parameter has type <text>"},
	{Code: ECall121, Severity: SeverityError, Summary: "an array literal's elements must all have the same type and, for a nested array, the same length: element <number> has type <text>, but element <number> has type <text>"},
	{Code: ECliInput, Severity: SeverityError, Summary: "the command line named no input file"},
	{Code: ECliInputRead, Severity: SeverityError, Summary: "the input file or directory could not be read"},
	{Code: ECliModuleLoad, Severity: SeverityError, Summary: "the module graph could not be loaded"},
	{Code: ECliToolchain, Severity: SeverityError, Summary: "an external build tool (llc, gcc, ar) failed"},
	{Code: ECodegenUnresolved, Severity: SeverityError, Summary: "codegen could not lower <text>: <text>"},
	{Code: ECliOutput, Severity: SeverityError, Summary: "an output or scratch file could not be created or written"},
	{Code: ECliRun, Severity: SeverityError, Summary: "the compiled program could not be executed"},
	{Code: ECliStd, Severity: SeverityError, Summary: "KOVA_STD names <text>, which holds no standard-library sources (a `<name>.kova` file, a `<name>/mod.kova` directory module, or `runtime/*.kova`); set it to the std/ directory or unset it"},
	{Code: EConst001, Severity: SeverityError, Summary: "constant <text> has no initializer"},
	{Code: EConst002, Severity: SeverityError, Summary: "constant <text> is defined in terms of itself"},
	{Code: EConst004, Severity: SeverityError, Summary: "constant <text> must be initialised with a constant expression: a literal, another constant, or arithmetic or comparison on those"},
	{Code: EConst005, Severity: SeverityError, Summary: "constant expression value <text> does not fit in <text>"},
	{Code: EConst006, Severity: SeverityError, Summary: "division by zero in constant expression"},
	{Code: EConst007, Severity: SeverityError, Summary: "constant <text> of type <text> cannot be a compile-time constant: the type owns heap storage and has to be allocated at run time"},
	{Code: EConstEval, Severity: SeverityError, Summary: "const generic argument cannot be evaluated at compile time: <text>"},
	{Code: EConstMismatch, Severity: SeverityError, Summary: "const generic arguments disagree for <text>: <number> and <number>"},
	{Code: EConstRange, Severity: SeverityError, Summary: "const generic value <number> is out of range for <text>"},
	{Code: EConstType, Severity: SeverityError, Summary: "const generic parameter <text> must have an integer type, not <text>"},
	{Code: EConstUnsupported, Severity: SeverityError, Summary: "unsupported const expression in an array length: <text>"},
	{Code: EConv001, Severity: SeverityError, Summary: "? operator error conversion from <text> to <text> is ambiguous: <number> `impl From` conversions match"},
	{Code: EConv002, Severity: SeverityError, Summary: "? operator error type <text> does not match the enclosing function's error type <text> and no `impl From<<text>> for <text>` conversion is declared"},
	{Code: EConv003, Severity: SeverityError, Summary: "`from` must not be an async function: the `?` operator calls it synchronously"},
	{Code: EConv004, Severity: SeverityError, Summary: "`from` must return the implementing type <text>, but it returns <text>"},
	{Code: EConv005, Severity: SeverityError, Summary: "`from` must take exactly one parameter, but this impl's `from` takes <number>"},
	{Code: EConv006, Severity: SeverityError, Summary: "`from` takes <text>, but this impl declares `From<<text>>`"},
	{Code: EConv007, Severity: SeverityError, Summary: "`impl <text>` must define a method `fn from(v: <text>) -> <text>` for the `?` operator to use it"},
	{Code: EConv008, Severity: SeverityError, Summary: "`impl From<<text>> for <text>` must define a method `fn from(v: <text>) -> <text>`"},
	{Code: EConv009, Severity: SeverityError, Summary: "the `From` trait takes exactly 1 type argument, but this impl provides <number>"},
	{Code: EConv010, Severity: SeverityError, Summary: "the generic conversion `impl <text>` cannot be instantiated for the source type <text>"},
	{Code: EConv011, Severity: SeverityError, Summary: "`from` must take <text>, but this impl's `from` takes <text>"},
	{Code: EConv012, Severity: SeverityError, Summary: "`from` must return the implementing type <text>, but it returns <text>"},
	{Code: EConv013, Severity: SeverityError, Summary: "the generic conversion `impl <text>` could not be given a callable symbol"},
	{Code: ECtor001, Severity: SeverityError, Summary: "`<text>` takes <number> payload argument(s), got <number>"},
	{Code: ECtor002, Severity: SeverityError, Summary: "cannot infer type arguments for `<text>()`: the constructor has no payload argument to infer from; write the turbofish form `<text>[<text>](value)`"},
	{Code: ECtor003, Severity: SeverityError, Summary: "generic constructor `<text>` expects <number> type argument(s), got <number>; write `<text>[<text>]` or omit the type arguments and let inference determine them"},
	{Code: ECtor004, Severity: SeverityError, Summary: "generic constructor `None` expects <number> type argument, got <number>"},
	{Code: ECtor005, Severity: SeverityError, Summary: "type argument mismatch in `<text>`: the constructor was given the type <text> for its payload, but the payload expression has type <text>"},
	{Code: EDiagDup, Severity: SeverityError, Summary: "two registry entries share a code, or a code prefix disagrees with its severity"},
	{Code: EDiagFmt, Severity: SeverityError, Summary: "a code literal does not match the code grammar"},
	{Code: EDiagUnreg, Severity: SeverityError, Summary: "a diagnostic was constructed with a code that is not in the registry"},
	{Code: EEnum001, Severity: SeverityError, Summary: "ambiguous enum variant `<text>`: it is declared by more than one enum; qualify it as `Enum::<text>(...)`"},
	{Code: EEnum002, Severity: SeverityError, Summary: "ambiguous enum variant `<text>`: it is declared by more than one enum; qualify it as `Enum::<text>`"},
	{Code: EEnum003, Severity: SeverityError, Summary: "ambiguous enum variant `<text>`; qualify it as `Enum::<text>`"},
	{Code: EEnum004, Severity: SeverityError, Summary: "cannot compute the layout of enum `<text>`: its variants contain it without indirection, so it has infinite size"},
	{Code: EEnum005, Severity: SeverityError, Summary: "cannot infer type arguments for generic enum `<text>`; use the turbofish form `<text>[types]`"},
	{Code: EEnum006, Severity: SeverityError, Summary: "enum `<text>` has no variant `<text>`"},
	{Code: EEnum007, Severity: SeverityError, Summary: "enum `<text>` is not generic and takes no type arguments"},
	{Code: EEnum008, Severity: SeverityError, Summary: "enum variant `<text>::<text>` takes <number> field argument(s), got <number>"},
	{Code: EEnum009, Severity: SeverityError, Summary: "enum variant `<text>::<text>` takes <number> field argument(s); write `<text>::<text>(...)`"},
	{Code: EEnum010, Severity: SeverityError, Summary: "generic enum `<text>` expects <number> type argument(s), got <number>"},
	{Code: EEnum011, Severity: SeverityError, Summary: "pattern `<text>` does not match scrutinee of type <text>"},
	{Code: EEnum012, Severity: SeverityError, Summary: "pattern `<text>` is an enum variant, but the scrutinee has type <text>"},
	{Code: EEnum013, Severity: SeverityError, Summary: "type mismatch in `<text>::<text>`: field <number> has type <text>, but the argument has type <text>"},
	{Code: EEnum014, Severity: SeverityError, Summary: "enum variant `<text>::<text>` has no field `<text>`"},
	{Code: EEnum015, Severity: SeverityError, Summary: "field `<text>` is given more than once in `<text>`"},
	{Code: EEnum016, Severity: SeverityError, Summary: "missing field `<text>` in `<text>`"},
	{Code: EFmtBrace, Severity: SeverityError, Summary: "a `}` in an f-string does not close an interpolation; write `}}` for a literal brace"},
	{Code: EFmtDisplay, Severity: SeverityError, Summary: "`<text>` has no text form, so it cannot be interpolated in an f-string"},
	{Code: EFmtSpec, Severity: SeverityError, Summary: "unsupported format spec in an f-string: <text>"},
	{Code: EGenericArity, Severity: SeverityError, Summary: "generic function `<text>` expects <number> explicit argument(s), got <number>"},
	{Code: ELex001, Severity: SeverityError, Summary: "\\\\u escape requires { ... }"},
	{Code: ELex002, Severity: SeverityError, Summary: "invalid \\\\u escape: <text>"},
	{Code: ELex003, Severity: SeverityError, Summary: "invalid \\\\x escape"},
	{Code: ELex004, Severity: SeverityError, Summary: "invalid rune literal"},
	{Code: ELex005, Severity: SeverityError, Summary: "unexpected character <quoted>"},
	{Code: ELex006, Severity: SeverityError, Summary: "unterminated \\\\u escape"},
	{Code: ELex007, Severity: SeverityError, Summary: "unterminated block comment"},
	{Code: ELex008, Severity: SeverityError, Summary: "unterminated escape in rune"},
	{Code: ELex009, Severity: SeverityError, Summary: "unterminated escape in string"},
	{Code: ELex010, Severity: SeverityError, Summary: "unterminated rune literal"},
	{Code: ELex011, Severity: SeverityError, Summary: "unterminated string literal"},
	{Code: EMatch001, Severity: SeverityError, Summary: "match arm result type <text> does not match the other arms' type <text>"},
	{Code: EMatch002, Severity: SeverityError, Summary: "match arm yields no value, but the other arms yield <text>"},
	{Code: EMatch003, Severity: SeverityError, Summary: "non-exhaustive match on <text>: <text>; add the missing arm(s) or a wildcard (`_`) arm"},
	{Code: EMatch004, Severity: SeverityError, Summary: "match guard must be bool, got <text>"},
	{Code: EMeta001, Severity: SeverityError, Summary: "<text>"},
	{Code: EMeta002, Severity: SeverityError, Summary: "<text> macro <text> generated <number> bytes of source (limit <number>)"},
	{Code: EMeta003, Severity: SeverityError, Summary: "<text> macro <text> generated <number> declarations (limit <number>)"},
	{Code: EMeta004, Severity: SeverityError, Summary: "<text> macro <text> generated invalid syntax: <text>"},
	{Code: EMeta005, Severity: SeverityError, Summary: "annotation processor for '@<text>' is not exported from module '<text>'"},
	{Code: EMeta006, Severity: SeverityError, Summary: "annotation processor name '<text>' does not follow convention 'process_<Name>'"},
	{Code: EMeta007, Severity: SeverityError, Summary: "derive macro '<text>' is not exported from module '<text>' (declared without pub)"},
	{Code: EMeta008, Severity: SeverityError, Summary: "derive: trait <text> not supported"},
	{Code: EMeta009, Severity: SeverityError, Summary: "func macro <text> generated invalid expression: <text>"},
	{Code: EMeta010, Severity: SeverityError, Summary: "no derive implementation found for <text> on enum"},
	{Code: EMeta011, Severity: SeverityError, Summary: "unknown derive target '<text>' (no user-defined or built-in derive matches)"},
	{Code: EMeta012, Severity: SeverityError, Summary: "unknown derive target (expected an identifier)"},
	{Code: EMeta013, Severity: SeverityError, Summary: "unknown derive target (no user-defined or built-in derive matches)"},
	{Code: EMod001, Severity: SeverityError, Summary: "failed to load module '<text>': <value>"},
	{Code: EMod002, Severity: SeverityError, Summary: "failed to load standard-library module 'std::<text>': <value>"},
	{Code: EModCycle, Severity: SeverityError, Summary: "import cycle detected: <text>"},
	{Code: EModDup, Severity: SeverityError, Summary: "duplicate module <quoted>: a module of that name is already declared"},
	{Code: EModNotFound, Severity: SeverityError, Summary: "module <text> not found: <value>"},
	{Code: EUsePrivate, Severity: SeverityError, Summary: "private item <text> is not accessible from module <text>"},
	{Code: EUseUnresolved, Severity: SeverityError, Summary: "use path `<text>` does not resolve: `<text>`"},
	{Code: EUseDup, Severity: SeverityError, Summary: "duplicate imported name `<text>`: already bound by another `use`"},
	{Code: EUseVis, Severity: SeverityError, Summary: "`<text>` is private, so importing it into module `<text>` is not allowed"},
	{Code: EUseCycle, Severity: SeverityError, Summary: "re-export cycle: `<text>` re-exports itself through `<text>`"},
	{Code: EUseGlob, Severity: SeverityError, Summary: "glob import `<text>` is not enabled; name the imported items explicitly"},
	{Code: EName001, Severity: SeverityError, Summary: "`<text>` is not a trait, so `impl <text><text>` cannot be checked"},
	{Code: EName002, Severity: SeverityError, Summary: "conflicting implementations of trait `<text>` for type `<text>`"},
	{Code: EName003, Severity: SeverityError, Summary: "duplicate type <text>"},
	{Code: EName004, Severity: SeverityError, Summary: "generic parameter `<text>` has no default, but follows a parameter with a default; required parameters must precede defaulted parameters"},
	{Code: EName005, Severity: SeverityError, Summary: "the `From` trait is not declared, so `impl <text><text>` cannot be used as an error conversion"},
	{Code: EName006, Severity: SeverityError, Summary: "unknown trait `<text>`: no trait named `<text>` is declared in this program"},
	{Code: EName007, Severity: SeverityError, Summary: "unresolved module path: <text>"},
	{Code: EName008, Severity: SeverityError, Summary: "`crate::` is not a Kova path prefix; write `nova::` for the nova root"},
	{Code: EParse002, Severity: SeverityError, Summary: "`..` rest pattern is only allowed inside a tuple or enum-variant pattern, e.g. `(first, ..)`"},
	{Code: EParse003, Severity: SeverityError, Summary: "`const` declarations are only allowed at item level; use `let` for a local binding"},
	{Code: EParse004, Severity: SeverityError, Summary: "a tuple pattern may contain at most one `..` rest element"},
	{Code: EParse005, Severity: SeverityError, Summary: "an enum payload pattern may contain at most one `..` rest element"},
	{Code: EParse006, Severity: SeverityError, Summary: "expected <text>, found <text>"},
	{Code: EParse007, Severity: SeverityError, Summary: "expected '(', '[', or '{' to start macro arguments"},
	{Code: EParse008, Severity: SeverityError, Summary: "expected '*' or '+' after repetition body"},
	{Code: EParse009, Severity: SeverityError, Summary: "expected '*' or '+' after repetition pattern"},
	{Code: EParse010, Severity: SeverityError, Summary: "expected 'fn' after 'async'"},
	{Code: EParse011, Severity: SeverityError, Summary: "expected 'fn' after 'extern'"},
	{Code: EParse012, Severity: SeverityError, Summary: "expected 'fn' in impl body"},
	{Code: EParse013, Severity: SeverityError, Summary: "expected 'fn', 'const', or 'let' after 'comptime'"},
	{Code: EParse014, Severity: SeverityError, Summary: "expected 'if' or '{' after 'else'"},
	{Code: EParse015, Severity: SeverityError, Summary: "expected 'let', 'if', or 'for' after 'comptime'"},
	{Code: EParse016, Severity: SeverityError, Summary: "expected expression, found <text>"},
	{Code: EParse017, Severity: SeverityError, Summary: "expected fn/const/type in trait body"},
	{Code: EParse018, Severity: SeverityError, Summary: "expected function body or ';'"},
	{Code: EParse019, Severity: SeverityError, Summary: "expected literal"},
	{Code: EParse020, Severity: SeverityError, Summary: "expected pattern, found <text>"},
	{Code: EParse021, Severity: SeverityError, Summary: "expected type, found <text>"},
	{Code: EParse022, Severity: SeverityError, Summary: "integer literal <text> is out of range for u64"},
	{Code: EParse023, Severity: SeverityError, Summary: "too many syntax errors (<number>); stopping"},
	{Code: EParse024, Severity: SeverityError, Summary: "type arguments in a pattern must follow an enum variant, e.g. `Enum::Variant[T]`"},
	{Code: EParse025, Severity: SeverityError, Summary: "unexpected <text> at top level"},
	{Code: EParse026, Severity: SeverityError, Summary: "unexpected <text> in module body"},
	{Code: EParse027, Severity: SeverityError, Summary: "unexpected token <text> at top level"},
	{Code: EParse028, Severity: SeverityError, Summary: "unterminated interpolation in f-string"},
	{Code: EPatOr, Severity: SeverityError, Summary: "or-pattern alternatives bind different names or types: <text>"},
	{Code: ESliceBound, Severity: SeverityError, Summary: "slice bound is not a valid index into this sequence: <text>"},
	{Code: ESliceOrder, Severity: SeverityError, Summary: "slice start <number> is greater than its end <number>"},
	{Code: ESliceStep, Severity: SeverityError, Summary: "invalid slice or for loop step <text>: a slice is contiguous, so its step must be 1, and a range's step must be positive"},
	{Code: ESliceUTF8, Severity: SeverityError, Summary: "string slice cuts through a UTF-8 code point: byte <number> is a continuation byte"},
	{Code: EType001, Severity: SeverityError, Summary: "<text>"},
	{Code: EType002, Severity: SeverityError, Summary: "? operator requires a Result<T, E> value, got <text>"},
	{Code: EType003, Severity: SeverityError, Summary: "? operator used in a function that does not return Result<_, _>"},
	{Code: EType004, Severity: SeverityError, Summary: "a for loop over a range binds a single loop variable, e.g. `for i in 0..n`"},
	{Code: EType005, Severity: SeverityError, Summary: "a range expression (`..`) is only supported as the iterable of a `for` loop, e.g. `for i in 0..n`"},
	{Code: EType006, Severity: SeverityError, Summary: "attr macro <text>: cannot serialize item of type <type>"},
	{Code: EType007, Severity: SeverityError, Summary: "cannot apply '<text>' to <text> and <text>: a string supports concatenation with '+' and the comparison operators only"},
	{Code: EType008, Severity: SeverityError, Summary: "cannot apply '<text>' to <text> and <text>: the operands have no common numeric type"},
	{Code: EType009, Severity: SeverityError, Summary: "cannot apply '<text>' to <text> and <text>: the operands have no common numeric type <text>"},
	{Code: EType010, Severity: SeverityError, Summary: "cannot apply '+' to <text> and <text>: string concatenation needs two strings"},
	{Code: EType011, Severity: SeverityError, Summary: "cannot explicitly supply argument for infer-only parameter in <text>"},
	{Code: EType012, Severity: SeverityError, Summary: "cannot compare <text> with <text>"},
	{Code: EType013, Severity: SeverityError, Summary: "cannot dereference <text>"},
	{Code: EType014, Severity: SeverityError, Summary: "cannot assign <text> to <text>"},
	{Code: EType015, Severity: SeverityError, Summary: "cannot return <text> from a <text> declared to return <text>"},
	{Code: EType016, Severity: SeverityError, Summary: "comptime for loop bounds could not be evaluated at compile time"},
	{Code: EType017, Severity: SeverityError, Summary: "comptime for loop exceeds 1024 iterations (limit)"},
	{Code: EType018, Severity: SeverityError, Summary: "comptime if condition could not be evaluated at compile time"},
	{Code: EType020, Severity: SeverityError, Summary: "for loop range bounds must be integers, but they have types <text> and <text>"},
	{Code: EType021, Severity: SeverityError, Summary: "if condition must be bool, got <text>"},
	{Code: EType022, Severity: SeverityError, Summary: "if/else <text> branch yields no value, but the other branch yields <text>"},
	{Code: EType023, Severity: SeverityError, Summary: "if/else branches have mismatched types: <text> vs <text>"},
	{Code: EType024, Severity: SeverityError, Summary: "integer expression evaluates to <text>, which does not fit in <text>"},
	{Code: EType025, Severity: SeverityError, Summary: "missing type argument for generic parameter `<text>` of <text>"},
	{Code: EType026, Severity: SeverityError, Summary: "missing type argument for generic parameter `<text>` of type alias `<text>`"},
	{Code: EType027, Severity: SeverityError, Summary: "recursive <text> `<text>` has infinite size (cycle: <text>): <text> stores `<text>` inline; indirect it through a reference/pointer (`&<text>`) or a heap container such as `Vec<<text>>`"},
	{Code: EType028, Severity: SeverityError, Summary: "tuple index out of range"},
	{Code: EType029, Severity: SeverityError, Summary: "type <text> has no associated constant <text>; the primitive integer types define MAX and MIN"},
	{Code: EType030, Severity: SeverityError, Summary: "type <text> is not a tuple, so it has no field <number>"},
	{Code: EType031, Severity: SeverityError, Summary: "type alias `<text>` does not take generic arguments"},
	{Code: EType032, Severity: SeverityError, Summary: "type alias `<text>` is cyclic and cannot be expanded"},
	{Code: EType033, Severity: SeverityError, Summary: "type alias `<text>` takes <number> type argument(s), got <number>"},
	{Code: EType034, Severity: SeverityError, Summary: "type parameter <text> does not take generic arguments"},
	{Code: EType035, Severity: SeverityError, Summary: "undefined name <text>"},
	{Code: EType036, Severity: SeverityError, Summary: "unknown binary op <text>"},
	{Code: EType037, Severity: SeverityError, Summary: "unknown integer type suffix <quoted> in literal <text>"},
	{Code: EType038, Severity: SeverityError, Summary: "unknown trait <text> for dyn"},
	{Code: EType039, Severity: SeverityError, Summary: "unknown type <text> (env depth=<number>)"},
	{Code: EType040, Severity: SeverityError, Summary: "unsupported expression <type>"},
	{Code: EType041, Severity: SeverityError, Summary: "where predicate in <text> could not be evaluated at compile time"},
	{Code: EType042, Severity: SeverityError, Summary: "where predicate in <text> evaluated to false"},
	{Code: EType043, Severity: SeverityError, Summary: "the suffix <text> is not a float literal suffix (only f32 and f64 are accepted), so <text> has type f64"},
	{Code: EType044, Severity: SeverityError, Summary: "the operator of a compound assignment <text> has no meaning for the type of its target, <text>, which has no arithmetic for it"},
	{Code: EType045, Severity: SeverityError, Summary: "cannot cast <text> to <text>: `as` converts numbers (every integer width, `char`, f16/f32/f64) and addresses (`&T`/`*T`) only, and the operand or the target is neither"},
	{Code: EType046, Severity: SeverityError, Summary: "<text> is a type, not a value: <text> is not a field access or a method call, and an associated item is reached with `::`, so write <text>"},
	{Code: EUnpackArity, Severity: SeverityError, Summary: "destructuring pattern or target list binds <number> element(s), but the value has <number>"},
	{Code: EUnpackDup, Severity: SeverityError, Summary: "duplicate binding `<text>` in one destructuring pattern or assignment"},
	{Code: EUnpackField, Severity: SeverityError, Summary: "struct pattern names an unknown field `<text>`, or omits fields without `..`"},
	{Code: EUnpackRest, Severity: SeverityError, Summary: "`..` rest element in an unsupported position"},
	{Code: EExprEmpty, Severity: SeverityError, Summary: "this construct is used where a value is consumed, but it produces none: <text>"},
	{Code: EExprBreak, Severity: SeverityError, Summary: "`break` carries no value, so <text> would be discarded"},
	{Code: EWhereParse, Severity: SeverityError, Summary: "a `where` clause needs a bound (`T: Trait`) or a compile-time predicate (`N > 0`)"},
	{Code: EWhereUnknown, Severity: SeverityError, Summary: "`where` names a type parameter or trait the declaration does not have: <text>"},
	{Code: EWhereBound, Severity: SeverityError, Summary: "type `<text>` does not satisfy the `<text>` bound on type parameter `<text>` of `<text>`"},
	{Code: EWhereDup, Severity: SeverityError, Summary: "duplicate `where` predicate `<text>`"},
	{Code: EAssocMissing, Severity: SeverityError, Summary: "`impl <text>` does not provide the associated type `<text>` that trait `<text>` declares"},
	{Code: EAssocDup, Severity: SeverityError, Summary: "duplicate associated type `<text>`"},
	{Code: EAssocUnknown, Severity: SeverityError, Summary: "trait `<text>` declares no associated type `<text>`"},
	{Code: EAssocBound, Severity: SeverityError, Summary: "associated type `<text>` is bound to `<text>`, which does not satisfy its declared bound `<text>`"},
	{Code: EAssocProject, Severity: SeverityError, Summary: "cannot resolve the projection `<text>`"},
	{Code: EAssocObject, Severity: SeverityError, Summary: "trait `<text>` declares associated type(s) (`<text>`), so `dyn <text>` cannot name a concrete layout"},
	{Code: WCall001, Severity: SeverityWarning, Summary: "spawn expects a Future<T>, got <text> (will still run)"},
	{Code: WDiagUnused, Severity: SeverityWarning, Summary: "a registered code is never emitted by any call site"},
	{Code: WMatch001, Severity: SeverityWarning, Summary: "unreachable match arm: an earlier arm already matches every value"},
	{Code: WMatch002, Severity: SeverityWarning, Summary: "unreachable match arm: variant `<text>` is already matched by an earlier arm"},
	{Code: WLetExhaust, Severity: SeverityWarning, Summary: "the `else` branch of this `if let` can never run: the pattern always matches"},
	{Code: EStrRawTerm, Severity: SeverityError, Summary: "unterminated raw string: the opening delimiter has no closing one"},
	{Code: EStrDelim, Severity: SeverityError, Summary: "mismatched raw string delimiter: opened with <number> '#' and closed with <number>"},
	{Code: EBytesType, Severity: SeverityError, Summary: "a byte string is bytes, not text: it cannot be used where <text> is required"},
	{Code: ETryFinally, Severity: SeverityError, Summary: "the `finally` block of a `try` cannot complete normally: it must not `return`, `break` or `continue`, and it yields no value"},
	{Code: WTryNoErr, Severity: SeverityWarning, Summary: "the `try` block cannot fail: it contains no operation that reports an error, so no `catch` clause can ever run"},
	{Code: ETryType, Severity: SeverityError, Summary: "`catch` clause binds <text>, which the `try` block cannot fail with; its errors are <text>"},
	{Code: ETryUnreach, Severity: SeverityError, Summary: "unreachable `catch` clause: an earlier clause already catches <text>"},
	{Code: EWithTrait, Severity: SeverityError, Summary: "`with` resource type `<text>` does not implement `<text>`, so there is no cleanup to run: add `impl <text> for <text> { fn close(self) { .. } }`"},
	{Code: EWithEscape, Severity: SeverityError, Summary: "`with` resource `<text>` escapes its own block: <text>, but the cleanup runs at the end of that block, so the escaped reference would outlive the resource it names"},
	{Code: EWithAsync, Severity: SeverityError, Summary: "`async with` is not supported: Kova has no suspending cleanup, so an asynchronous resource would not be released by `with`"},
	{Code: EWithParse, Severity: SeverityError, Summary: "malformed `with` statement: <text>"},
	{Code: WWithUnused, Severity: SeverityWarning, Summary: "`with` binds `<text>`, but the body never uses it, so the block only acquires and releases the resource"},
	{Code: EDecUnknown, Severity: SeverityError, Summary: "unknown decorator `<text>`: no function of that name is declared, and it is not a builtin attribute, an `@annotation` type or a macro"},
	{Code: EDecArg, Severity: SeverityError, Summary: "decorator `<text>` cannot be given those arguments: <text>"},
	{Code: EDecSig, Severity: SeverityError, Summary: "`<text>` cannot be used as a decorator here: <text>"},
	{Code: EDecCycle, Severity: SeverityError, Summary: "cyclic decoration: `<text>` is decorated with `<text>`, which is itself decorated (directly or transitively) by `<text>`"},
	{Code: EAsyncCtx, Severity: SeverityError, Summary: "`await` outside an async function or async closure: there is no suspendable body for it to suspend"},
	{Code: EAsyncType, Severity: SeverityError, Summary: "`await` expects a `Future<T>`, but this expression has type `<text>`, so there is nothing to poll"},
	{Code: EArchField, Severity: SeverityError, Summary: "field `<text>` is given more than once in this `<text>` construction: a literal sets each field exactly once"},
	{Code: EArchMissing, Severity: SeverityError, Summary: "`<text>` construction is missing required field `<text>`: give it a value, or declare a default on the field (`<text>: <text> = <text>`) so omitting it means something"},
	{Code: EArchDefault, Severity: SeverityError, Summary: "the default for field `<text>` of `<text>` has type `<text>`, but the field has type `<text>`"},

}

// registry is the validated lookup table used at emit time. mustRegistry lives
// in validate.go, together with the invariants it enforces.
var registry = mustRegistry(registryEntries)

// Lookup returns the registry entry for a code.
func Lookup(c Code) (Entry, bool) {
	e, ok := registry[c]
	return e, ok
}

// All returns every registry entry, ordered by code.
func All() []Entry {
	out := make([]Entry, 0, len(registry))
	for _, e := range registry {
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Code < out[j].Code })
	return out
}

// Line renders a diagnostic as a bare `severity[CODE]: message` line, which is
// the form the CLI uses for failures outside a compilation (a missing input
// file, a failing linker) and which therefore have no span to point at.
func Line(code Code, format string, args ...any) string {
	return fmt.Sprintf("%s[%s]: %s", code.SeverityName(), string(code), fmt.Sprintf(format, args...))
}
