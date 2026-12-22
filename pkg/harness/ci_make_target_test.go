package harness

// Drift guard for `make ci`.
//
// The `ci` target in the Makefile exists so a red workflow can be reproduced
// with one command, which only holds while the target runs the same steps as
// .github/workflows/ci.yml. Nothing in either file makes that true by itself:
// a step can be added to the workflow (or removed from the Makefile) and both
// files still read plausibly. This test is the link.
//
// It reads the workflow's steps in order, takes every `run:` line that is a
// check on the tree, and requires it in the `ci` recipe, in the same order. It
// also checks the other direction -- every target the recipe invokes must be
// one the workflow names -- so `make ci` cannot quietly grow work CI does not
// do. The two environment-provisioning steps are excluded by name, with the
// reason, rather than by a pattern: installing LLVM and asserting the runner
// has the tools is the runner's setup, not a check on the sources, and a
// developer reproducing a run already has that environment.

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// ciSetupSteps are the workflow steps that provision or inspect the runner
// rather than check the tree. Their commands are deliberately not part of
// `make ci`; the reason is printed when the test has to explain an exclusion.
var ciSetupSteps = map[string]string{
	"Install LLVM 19":      "installs the runner's LLVM toolchain with apt-get; a developer tree already has llc-19",
	"Verify the toolchain": "asserts the runner has every tool the suites look for; it checks the machine, not the sources",
}

// ciCheckFloor is the number of checking steps the workflow must have. It is
// what keeps this test from passing when the parser stops seeing the steps:
// build, vet, unit, integration, acceptance and the specification check.
const ciCheckFloor = 6

// ciWorkflowStep is one entry of the workflow job's `steps:` list.
type ciWorkflowStep struct {
	name string
	run  []string
}

// TestCIMakeTargetRunsWorkflowSteps holds `make ci` and the CI workflow to the
// same sequence of commands.
func TestCIMakeTargetRunsWorkflowSteps(t *testing.T) {
	workflow := readCIWorkflow(t)
	recipe := ciMakeRecipe(t)
	// The recipe spells the script `./spec/check.sh`; the workflow spells it
	// `spec/check.sh`. Compare the command, not the relative-path prefix. The
	// recipe also asks sub-makes for quiet output, which is presentation and
	// not part of the command it runs.
	normalized := strings.ReplaceAll(recipe, "./spec/check.sh", "spec/check.sh")
	normalized = strings.ReplaceAll(normalized, "--no-print-directory ", "")
	normalized = strings.ReplaceAll(normalized, "$(MAKE)", "make")

	want := ciCheckCommands(t, workflow)

	// Forward: each workflow command runs, in the workflow's order. The match
	// is bounded on both sides so `make test` cannot be satisfied by
	// `make test-integration`.
	pos := 0
	for _, cmd := range want {
		loc := ciCommandRE(cmd).FindStringIndex(normalized[pos:])
		if loc == nil {
			t.Errorf("`make ci` does not run %q, or runs it out of order.\n"+
				"The workflow's checks must be reproducible with one command; add the step to the ci target in the Makefile.",
				cmd)
			continue
		}
		pos += loc[1]
	}

	// Reverse: the recipe may not run a target the workflow does not name.
	for _, m := range regexp.MustCompile(`(?:^|[\s;])(?:\$\(MAKE\)|make) ([A-Za-z0-9_.-]+)`).FindAllStringSubmatch(normalized, -1) {
		if !containsString(want, "make "+m[1]) {
			t.Errorf("`make ci` runs `make %s`, but %s does not: the target is meant to reproduce the workflow, not extend it",
				m[1], ciWorkflowPath)
		}
	}
	if strings.Contains(recipe, "spec/check.sh") && !hasCommandPrefix(want, "spec/check.sh") {
		t.Errorf("`make ci` runs spec/check.sh, but %s does not", ciWorkflowPath)
	}
}

// ciCheckCommands returns the run lines of the workflow's checking steps, in
// workflow order, with the provisioning steps left out.
func ciCheckCommands(t *testing.T, workflow string) []string {
	t.Helper()
	var cmds []string
	checks := 0
	for _, step := range ciWorkflowSteps(t, workflow) {
		if len(step.run) == 0 {
			continue // a `uses:` step such as checkout
		}
		if _, ok := ciSetupSteps[step.name]; ok {
			continue
		}
		checks++
		for _, line := range step.run {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			cmds = append(cmds, line)
		}
	}
	if checks < ciCheckFloor {
		t.Fatalf("%s has %d checking steps, fewer than the %d this test is written for: the parser or the workflow shrank",
			ciWorkflowPath, checks, ciCheckFloor)
	}
	if len(cmds) == 0 {
		t.Fatalf("%s has no runnable check commands", ciWorkflowPath)
	}
	return cmds
}

// ciWorkflowSteps parses the job's `steps:` list into names and run lines. It
// is a line reader rather than a YAML decode for the same reason
// ci_workflow_test.go is: the shape a human edits is what is under test.
func ciWorkflowSteps(t *testing.T, workflow string) []ciWorkflowStep {
	t.Helper()
	lines := strings.Split(workflow, "\n")
	var steps []ciWorkflowStep
	for i := 0; i < len(lines); i++ {
		trimmed := strings.TrimSpace(lines[i])
		name, ok := strings.CutPrefix(trimmed, "- name: ")
		if !ok {
			continue
		}
		step := ciWorkflowStep{name: strings.TrimSpace(name)}
		for i++; i < len(lines); i++ {
			line := lines[i]
			if strings.HasPrefix(strings.TrimSpace(line), "- name: ") {
				i-- // the outer loop reads this line as the next step
				break
			}
			rest, ok := strings.CutPrefix(strings.TrimSpace(line), "run:")
			if !ok {
				continue
			}
			rest = strings.TrimSpace(rest)
			if rest != "|" && rest != ">" && rest != "|-" && rest != ">-" {
				step.run = append(step.run, rest)
				continue
			}
			indent := len(line) - len(strings.TrimLeft(line, " "))
			for i++; i < len(lines); i++ {
				body := lines[i]
				if strings.TrimSpace(body) == "" {
					continue
				}
				if len(body)-len(strings.TrimLeft(body, " ")) <= indent {
					i-- // a dedent ends the run block
					break
				}
				step.run = append(step.run, body)
			}
		}
		steps = append(steps, step)
	}
	if len(steps) == 0 {
		t.Fatalf("%s has no steps: nothing to compare the ci target with", ciWorkflowPath)
	}
	return steps
}

// ciMakeRecipe returns the recipe of the Makefile's `ci` target.
func ciMakeRecipe(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(repoRoot(t), "Makefile"))
	if err != nil {
		t.Fatalf("cannot read Makefile: %v", err)
	}
	var recipe []string
	in := false
	for _, line := range strings.Split(string(data), "\n") {
		if !in {
			if strings.HasPrefix(line, "ci:") && !strings.HasPrefix(line, "\t") {
				in = true
			}
			continue
		}
		if strings.HasPrefix(line, "\t") {
			recipe = append(recipe, line)
			continue
		}
		break // the recipe ends at the first line that is not a tab-indented command
	}
	if len(recipe) == 0 {
		t.Fatal("the Makefile has no `ci` target (or its recipe is empty)")
	}
	return strings.Join(recipe, "\n")
}

// ciCommandRE matches one workflow command inside the recipe, bounded so a
// prefix cannot stand in for the command itself.
func ciCommandRE(cmd string) *regexp.Regexp {
	return regexp.MustCompile(`(?:^|[\s;])` + regexp.QuoteMeta(cmd) + `(?:$|[\s;])`)
}

// containsString reports whether list holds want.
func containsString(list []string, want string) bool {
	for _, item := range list {
		if item == want {
			return true
		}
	}
	return false
}

// hasCommandPrefix reports whether list holds a command starting with prefix,
// so `spec/check.sh --spec` still answers for `spec/check.sh`.
func hasCommandPrefix(list []string, prefix string) bool {
	for _, item := range list {
		if strings.HasPrefix(item, prefix) {
			return true
		}
	}
	return false
}
