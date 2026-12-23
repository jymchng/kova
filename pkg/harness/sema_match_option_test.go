// A `match` on an `Option`/`Result` subject, pinned one rule at a time.
//
// The subject used to be refused outright (`a match on an Option or Result
// subject`), so none of these programs was ever compared. Option and Result
// have a finite, declared variant set, so the slice can now decide what
// stage-0 decides for them: each variant pattern binds its payload in the arm's
// scope, the arm result types are joined, and the exhaustiveness pass reports
// the same E-MATCH-003 / W-MATCH-001 / W-MATCH-002 lines. What needs a nested
// payload analysis (e.g. `Ok(true)` and `Ok(false)` with no `Ok(_)`) refuses by
// name instead of guessing.
//
// Every deciding case goes through runSemaScopeFixture (sema_scope_test.go), so
// the message and span are compared with stage-0's own body rather than written
// here twice. The refusal half must exit 2 naming compiler/PARITY-SEMA.md with
// no block at all.
package harness

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestSemaMatchOptionVariants is the plain exhaustive shape over Option, with
// the payload bound in the `Some` arm.
func TestSemaMatchOptionVariants(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `fn f(o: Option<i32>) -> i32 {
    return match o {
        Some(x) => x,
        None => 0,
    }
}
`
	want, got := runSemaScopeFixture(t, root, driver, "match_option_variants.kova", src)
	if len(want) != 0 || len(got) != 0 {
		t.Fatalf("an exhaustive Option match must be accepted by both sides; stage-0: %v, analyzer: %v", want, got)
	}
}

// TestSemaMatchResultVariants covers the Result pair and the two distinct
// payload types (an i32 value and a String error).
func TestSemaMatchResultVariants(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `fn f(r: Result<i32, String>) -> i32 {
    return match r {
        Ok(v) => v,
        Err(e) => 0,
    }
}
`
	want, got := runSemaScopeFixture(t, root, driver, "match_result_variants.kova", src)
	if len(want) != 0 || len(got) != 0 {
		t.Fatalf("an exhaustive Result match must be accepted by both sides; stage-0: %v, analyzer: %v", want, got)
	}
}

// TestSemaMatchOptionMissingVariant pins stage-0's non-exhaustive report.
func TestSemaMatchOptionMissingVariant(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `fn f(o: Option<i32>) -> i32 {
    return match o {
        Some(x) => x,
    }
}
`
	want, got := runSemaScopeFixture(t, root, driver, "match_option_missing.kova", src)
	if len(got) != 1 || len(want) != 1 {
		t.Fatalf("expected exactly one diagnostic on both sides, got stage-0 %d and analyzer %d:\n  stage-0: %v\n  analyzer: %v",
			len(want), len(got), want, got)
	}
	if !strings.Contains(got[0], "E-MATCH-003") || !strings.Contains(got[0], "missing variant `None`") {
		t.Fatalf("the missing Option variant is not reported as E-MATCH-003:\n  %s", got[0])
	}
}

// TestSemaMatchOptionUnreachableAfterWildcard pins W-MATCH-001, which stage-0
// reports at the arm after a catch-all.
func TestSemaMatchOptionUnreachableAfterWildcard(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `fn f(o: Option<i32>) -> i32 {
    return match o {
        Some(_) => 1,
        _ => 0,
        None => 2,
    }
}
`
	want, got := runSemaScopeFixture(t, root, driver, "match_option_unreachable.kova", src)
	if len(got) != 1 || len(want) != 1 {
		t.Fatalf("expected exactly one diagnostic on both sides, got stage-0 %d and analyzer %d:\n  stage-0: %v\n  analyzer: %v",
			len(want), len(got), want, got)
	}
	if !strings.Contains(got[0], "W-MATCH-001") || !strings.Contains(got[0], "an earlier arm already matches every value") {
		t.Fatalf("the arm after the wildcard is not reported as W-MATCH-001:\n  %s", got[0])
	}
}

// TestSemaMatchOptionDuplicateVariant pins W-MATCH-002, which names the variant
// an earlier arm already matched in full.
func TestSemaMatchOptionDuplicateVariant(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `fn f(o: Option<i32>) -> i32 {
    return match o {
        Some(_) => 1,
        Some(x) => x,
        None => 0,
    }
}
`
	want, got := runSemaScopeFixture(t, root, driver, "match_option_duplicate.kova", src)
	if len(got) != 1 || len(want) != 1 {
		t.Fatalf("expected exactly one diagnostic on both sides, got stage-0 %d and analyzer %d:\n  stage-0: %v\n  analyzer: %v",
			len(want), len(got), want, got)
	}
	if !strings.Contains(got[0], "W-MATCH-002") || !strings.Contains(got[0], "variant `Some` is already matched") {
		t.Fatalf("the duplicate Some arm is not reported as W-MATCH-002:\n  %s", got[0])
	}
}

// TestSemaMatchOptionNestedRefuses holds the boundary: `Ok(true)` and
// `Ok(false)` together cover every bool, but deciding that needs a payload
// analysis the slice does not model, so it refuses by name rather than report a
// missing variant stage-0 never prints.
func TestSemaMatchOptionNestedRefuses(t *testing.T) {
	root := repoRoot(t)
	driver := frontendDriver(t)

	src := `fn f(r: Result<bool, String>) -> i32 {
    return match r {
        Ok(true) => 1,
        Ok(false) => 2,
        Err(_) => 3,
    }
}
`
	dir := semaScopeTempDir(t)
	path := filepath.Join(dir, "match_result_bool_refuse.kova")
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatalf("write the match fixture %s: %v", path, err)
	}
	drive := runSemaDriver(root, driver, path)
	if drive.err == nil {
		t.Fatalf("this exhaustiveness needs a nested payload analysis the slice does not model, so it must refuse:\n%s", drive.stdout)
	}
	if drive.stdout != "" {
		t.Fatalf("refused but still printed a block; a refusal must print nothing:\n%s", drive.stdout)
	}
	if !strings.Contains(drive.stderr, "PARITY-SEMA.md") ||
		!strings.Contains(drive.stderr, "a match whose exhaustiveness needs a nested pattern") {
		t.Fatalf("the refusal does not name the nested-exhaustiveness arm and compiler/PARITY-SEMA.md:\n%s", drive.stderr)
	}
}
