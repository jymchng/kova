package diagnostics

// The registry invariants.
//
// A code registry can lie in ways no compiler check catches: a literal with a
// typo, the same code claimed by two conditions, or an entry whose E-/W- prefix
// disagrees with the severity it is registered under. Each of those makes the
// code useless as an identifier, and each is silent at run time unless
// something looks for it, so the invariants live in code with tests behind
// them rather than in a comment asking reviewers to be careful.

import "fmt"

// mustRegistry builds the lookup table and refuses to start the compiler on an
// invalid registry: a malformed, duplicated or severity-mismatched code is a
// bug in the compiler, so it fails loudly at package initialisation instead of
// producing misleading output later.
func mustRegistry(entries []Entry) map[Code]Entry {
	table, problems := BuildRegistry(entries)
	if len(problems) > 0 {
		panic("diagnostics: invalid code registry: " + problems[0].Message)
	}
	return table
}

// BuildRegistry validates entries and returns the lookup table plus one
// diagnostic per problem found. It never panics, so tests can feed it broken
// input and assert exactly which codes it reports.
//
// It detects the ways the registry can lie:
//
//   - a code literal that does not match the grammar, including the empty
//     string (E-DIAG-FMT);
//   - two entries claiming the same code (E-DIAG-DUP);
//   - an entry whose E-/W- prefix disagrees with the severity it is registered
//     under (E-DIAG-DUP).
func BuildRegistry(entries []Entry) (map[Code]Entry, []Diagnostic) {
	table := make(map[Code]Entry, len(entries))
	var problems []Diagnostic
	for _, e := range entries {
		if !e.Code.Valid() {
			problems = append(problems, Diagnostic{
				Severity: SeverityError,
				Code:     EDiagFmt,
				Message:  fmt.Sprintf("code literal %q does not match E-<AREA>-<NAME> / W-<AREA>-<NAME>", string(e.Code)),
			})
			continue
		}
		if _, dup := table[e.Code]; dup {
			problems = append(problems, Diagnostic{
				Severity: SeverityError,
				Code:     EDiagDup,
				Message:  fmt.Sprintf("code %s is registered more than once", string(e.Code)),
			})
			continue
		}
		if want := e.Code.SeverityName(); want != e.Severity.String() {
			problems = append(problems, Diagnostic{
				Severity: SeverityError,
				Code:     EDiagDup,
				Message:  fmt.Sprintf("code %s is registered as %s but its prefix means %s", string(e.Code), e.Severity, want),
			})
			continue
		}
		table[e.Code] = e
	}
	return table, problems
}

// UnusedCodes reports one W-DIAG-UNUSED warning per registered code that no
// call site emits.
//
// "Emitted" cannot be decided at run time - a code that only fires on an input
// nobody compiled would look unused - so the caller passes the set of codes it
// found referenced in the compiler's source (codes_test.go derives that set with
// go/ast). An unused code means the registry has grown an entry that documents
// a diagnostic the compiler does not actually produce, which is exactly the
// drift this PRD exists to prevent.
func UnusedCodes(used map[Code]bool) []Diagnostic {
	var out []Diagnostic
	for _, e := range All() {
		if !used[e.Code] {
			out = append(out, Diagnostic{
				Severity: SeverityWarning,
				Code:     WDiagUnused,
				Message:  fmt.Sprintf("registered code %s is never emitted by any call site (%s)", string(e.Code), e.Summary),
			})
		}
	}
	return out
}
