package harness

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// An array's length is part of its type, so a literal and a declared array type
// have to agree. That has been true since 437513b: `let a: [i32; 2] = [1, 2, 3]`
// is `E-TYPE-014: cannot assign [i32; 3] to [i32; 2]` at check time, with no
// object file and no `llc` in the picture.
//
// Chapter 04 §13 nevertheless kept a deviation reading "Array literal length is
// not checked against a declared array type. A `[i32; 3]` literal assigned to
// `[i32; 2]` passes `check` and fails in `llc`" long after the same sentence had
// been withdrawn from chapter 11's deviation 15 and from chapter 04 §8.3. That is
// the failure mode this guard is for, and it is the reason the borrow-check
// residue guard and the pointer-store guard exist: a deviation is one sentence
// among twenty, it is written once and read by everyone, and no compiler run
// looks at it. When the rule changes, the chapter that states the rule gets
// updated and the chapter that lists what is *not* implemented quietly keeps
// telling readers that a diagnosed error is a backend crash.
//
// Two things are checked. The negative half fails on any chapter that presents
// the length check as missing or as a late failure, in the present tense. The
// positive half fails if chapter 04 stops stating the rule the deviation was
// withdrawn in favour of, because a guard that only forbids the wrong sentence is
// satisfied by deleting both sentences.

// arrayLengthSubject names the rule's subject matter: a sentence has to be about
// an array literal (or about a length written in an array type) before its
// wording is judged. Array words alone are too broad - "array and slice indexing
// are unchecked" (chapters 07 and 11) is a true statement about run-time bounds
// checks and a different rule.
var arrayLengthSubject = regexp.MustCompile(`(?i)(array literal|array-litera|literal's length|literal length|\[\s*i32\s*;\s*\d+\s*\]|\[T; N\])`)

// lengthWord keeps the subject from being "array literals are indexed from 0".
var lengthWord = regexp.MustCompile(`(?i)(length|\blen\b|lengths)`)

// missingLengthCheckClaims present the literal-versus-type check as absent.
var missingLengthCheckClaims = regexp.MustCompile(`(?i)(` +
	`not (checked|validated|verified|enforced|compared)|` +
	`unchecked|no (length )?check|no length validation|` +
	`no check against|is not part of)`)

// declaredArrayTypeWord narrows the unchecked claim to this rule: "unchecked"
// about a length is a different statement from "a literal is unchecked against
// the declared type". A sentence needs one of these to be about this deviation.
var declaredArrayTypeWord = regexp.MustCompile(`(?i)(declared array type|declared type|annotat|array type|\[\s*\w+\s*;\s*\d+\s*\])`)

// backendFailureClaims are the second half of the deviation: "passes `check` and
// fails in `llc`". Presenting a diagnosed error as a backend failure is the same
// wrong claim written from the other end.
var backendFailureClaims = regexp.MustCompile(`(?i)(pass(es|ed)? ` + "`?check`?" + `|fails? in|dies in|reaches? (the )?` + "`?" + `llc|rejected by ` + "`?" + `llc|llc (error|crash))`)

// arrayLengthPastTense makes a sentence a record of how things were rather than a
// claim about how they are. Chapter 04 §8.3 and chapter 11's deviation list both
// keep the history - "was typed as `[[i32; 2]; 2]` ... is now `E-CALL-121`" - and
// keeping the history is what stops a reader rediscovering the bug report.
var arrayLengthPastTense = regexp.MustCompile(`(?i)(\bwas\b|\bwere\b|\bused to\b|\bformerly\b|\bpreviously\b|` +
	`\bno longer\b|\bis now\b|\bare now\b|\bnow reports?\b|\bfixed\b|\bwithdrawn\b|\bhad been\b)`)

// TestSpecDoesNotClaimArrayLiteralLengthIsUnchecked fails when a chapter says an
// array literal's length is not checked against a declared array type, or that a
// mismatch survives `check` and only fails in the backend.
func TestSpecDoesNotClaimArrayLiteralLengthIsUnchecked(t *testing.T) {
	root := repoRoot(t)
	chapters, err := filepath.Glob(filepath.Join(root, "spec", "*.md"))
	if err != nil {
		t.Fatalf("glob spec/: %v", err)
	}
	if len(chapters) < 12 {
		t.Fatalf("found %d spec chapters, expected at least 12", len(chapters))
	}
	judged := 0
	for _, path := range chapters {
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		rel, _ := filepath.Rel(root, path)
		for _, claim := range claimsOf(string(body)) {
			if !arrayLengthSubject.MatchString(claim) || !lengthWord.MatchString(claim) {
				continue
			}
			judged++
			if !missingLengthCheckClaims.MatchString(claim) && !backendFailureClaims.MatchString(claim) {
				continue
			}
			// A claim about this rule has to name an array type somewhere, even
			// when it is the unchecked half being written down.
			if !declaredArrayTypeWord.MatchString(claim) {
				continue
			}
			if arrayLengthPastTense.MatchString(claim) {
				continue
			}
			t.Errorf("%s: presents an array literal's length as unchecked against a declared array "+
				"type, or as failing only in the backend (%s):\n  %s\n\n"+
				"A literal's length MUST equal the length of a declared array type, in a `let`, an "+
				"assignment, a `return`, a field initializer and a call argument: `let a: [i32; 2] = "+
				"[1, 2, 3]` is `E-TYPE-014: cannot assign [i32; 3] to [i32; 2]` (chapter 04 §8.3). "+
				"Delete the deviation or record it in the past tense.",
				filepath.ToSlash(rel),
				firstMatch(claim, missingLengthCheckClaims, backendFailureClaims),
				strings.TrimSpace(claim))
		}
	}
	if judged < 3 {
		t.Fatalf("only %d spec sentences were about an array literal's length; the walk is not reaching the chapters", judged)
	}
}

// TestSpecStatesArrayLiteralLengthRule is the positive half: chapter 04 has to
// keep the sentence the deviation was withdrawn in favour of, and §13 has to stay
// free of it. Withdrawing a deviation by deleting the surrounding prose would
// otherwise pass the guard above while leaving the reader with no rule at all.
func TestSpecStatesArrayLiteralLengthRule(t *testing.T) {
	root := repoRoot(t)
	body, err := os.ReadFile(filepath.Join(root, "spec", "04-expressions.md"))
	if err != nil {
		t.Fatalf("read spec/04-expressions.md: %v", err)
	}
	text := string(body)
	for _, want := range []string{
		"length MUST equal the length of a declared array type",
		"E-TYPE-014",
		"E-CALL-112",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("spec/04-expressions.md no longer states %q. The length rule lives in §8.3; "+
				"a comparison that is checked at `let`, assignment, `return`, field initializer and "+
				"call argument is what makes `let a: [i32; 2] = [1, 2, 3]` an `E-TYPE-014` rather than "+
				"an `llc` failure.", want)
		}
	}

	// The deviation itself must not come back. §13 is a numbered list, so a
	// re-added item is a claim like any other and must not describe this rule.
	start := strings.Index(text, "## 13. Deviations and known limits")
	if start < 0 {
		t.Fatalf("spec/04-expressions.md no longer has a §13 deviations section")
	}
	end := strings.Index(text[start:], "\n## 14.")
	if end < 0 {
		t.Fatalf("spec/04-expressions.md §13 is not followed by §14")
	}
	for _, claim := range claimsOf(text[start : start+end]) {
		if arrayLengthSubject.MatchString(claim) && lengthWord.MatchString(claim) &&
			(missingLengthCheckClaims.MatchString(claim) || backendFailureClaims.MatchString(claim)) &&
			!arrayLengthPastTense.MatchString(claim) {
			t.Errorf("spec/04-expressions.md §13 still lists an array-literal-length deviation:\n  %s\n\n"+
				"§8.3 states the rule and `E-TYPE-014`/`E-CALL-112` enforce it, so this is not a limit.",
				strings.TrimSpace(claim))
		}
	}
}
