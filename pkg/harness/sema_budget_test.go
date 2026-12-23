// The sema sweep's wall-clock budget is computed, not a bare number.
//
// Three cards reported a whole-corpus sweep that exceeded the old fixed
// four-minute ceiling while the classification was fine - a loaded machine,
// not a divergence. These tests pin the computation and the knob that raises
// it, so the guard stays a guard against a hung driver instead of becoming a
// flake.
package harness

import (
	"testing"
	"time"
)

func TestSemaParityBudgetScalesWithTheCorpus(t *testing.T) {
	// Today's corpus is 872 fixtures; the budget must be at least the
	// per-fixture allowance for that many, and the floor for a tiny one.
	for _, n := range []int{1, 100, 872} {
		got, err := semaParityBudgetFor(n)
		if err != nil {
			t.Fatalf("semaParityBudgetFor(%d): %v", n, err)
		}
		want := time.Duration(n) * semaParityPerFixtureAllowance
		if want < semaParityMinBudget {
			want = semaParityMinBudget
		}
		if got != want {
			t.Errorf("semaParityBudgetFor(%d) = %s, want %s", n, got, want)
		}
	}
	if got, _ := semaParityBudgetFor(872); got < 872*semaParityPerFixtureAllowance {
		t.Errorf("the budget for today's corpus is %s, under 872 x %s",
			got, semaParityPerFixtureAllowance)
	}
}

func TestSemaParityBudgetEnvOverride(t *testing.T) {
	t.Setenv(semaParityBudgetEnv, "9m")
	got, err := semaParityBudgetFor(872)
	if err != nil {
		t.Fatalf("a valid override was rejected: %v", err)
	}
	if got != 9*time.Minute {
		t.Errorf("override gave %s, want 9m", got)
	}
}

func TestSemaParityBudgetRejectsABadOverride(t *testing.T) {
	for _, raw := range []string{"soon", "-1m"} {
		t.Setenv(semaParityBudgetEnv, raw)
		if _, err := semaParityBudgetFor(872); err == nil {
			t.Errorf("%s=%q was accepted, want an error", semaParityBudgetEnv, raw)
		}
	}
}
