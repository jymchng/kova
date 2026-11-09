package harness

// Guards on .github/workflows/ci.yml.
//
// The workflow is the only place a change is validated on a machine that is
// not the author's, so it is worth as much scrutiny as the suites it runs. The
// two properties that make a green run meaningful are pinned here:
//
//  1. It runs every suite. A workflow that quietly stops calling
//     `make test-integration` still reports success, and nobody notices until a
//     broken commit reaches main.
//
//  2. It installs and checks every tool the suites need. The helpers in this
//     package skip a test when a tool is missing (`requireTool`), and
//     tests/run_integration.sh calls `llc-19` by name. A runner without those
//     tools would therefore go green while testing less, which is the failure
//     mode the workflow's "Verify the toolchain" step exists to prevent. This
//     test keeps that step's tool list in step with `requireTool`'s.
//
// The workflow is read as text on purpose: the assertions are about the shape
// of the file a human edits, and a YAML round-trip would silently normalise
// exactly the details (a missing `run:` key, a renamed step) under test.

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const ciWorkflowPath = ".github/workflows/ci.yml"

// readCIWorkflow returns the workflow source, failing the test if it is absent.
func readCIWorkflow(t *testing.T) string {
	t.Helper()
	path := filepath.Join(repoRoot(t), ciWorkflowPath)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("cannot read %s: %v", ciWorkflowPath, err)
	}
	if strings.TrimSpace(string(data)) == "" {
		t.Fatalf("%s is empty", ciWorkflowPath)
	}
	return string(data)
}

// TestCIWorkflowRunsEverySuite pins the commands the workflow must execute.
//
// Each entry is the command as written in a `run:` line. The assertion is not
// "the string appears somewhere" — the workflow's comments mention two of
// these commands — it requires the command on a line that is a `run:` value, so
// a command demoted to a comment or a step that loses its `run:` fails here.
func TestCIWorkflowRunsEverySuite(t *testing.T) {
	workflow := readCIWorkflow(t)

	for _, want := range []string{
		"make build",
		"make test",
		"make test-integration",
		"make test-acceptance",
		"spec/check.sh",
	} {
		if !hasRunCommand(workflow, want) {
			comment := "a `run:` line must execute it: a suite nobody runs cannot fail\n"
			if strings.Contains(workflow, want) {
				comment = "the string appears only as prose; a comment is not a runnable step\n"
			}
			t.Errorf("%s does not run %q.\n%s", ciWorkflowPath, want, comment)
		}
	}
}

// hasRunCommand reports whether cmd appears as (part of) a `run:` value in the
// workflow, either inline (`run: cmd`) or as the body of a `run: |` block.
func hasRunCommand(workflow, cmd string) bool {
	lines := strings.Split(workflow, "\n")
	blockIndent := -1 // >0 while inside a `run: |` block
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		indent := len(line) - len(strings.TrimLeft(line, " "))

		if blockIndent >= 0 {
			if trimmed == "" {
				continue
			}
			if indent > blockIndent {
				if strings.Contains(line, cmd) {
					return true
				}
				continue
			}
			blockIndent = -1
		}

		if inline, ok := strings.CutPrefix(trimmed, "- "); ok {
			trimmed = strings.TrimSpace(inline)
		}
		if rest, ok := strings.CutPrefix(trimmed, "run:"); ok {
			rest = strings.TrimSpace(rest)
			if rest == "|" || rest == ">" || rest == "|-" || rest == ">-" {
				blockIndent = indent
				continue
			}
			if strings.Contains(rest, cmd) {
				return true
			}
		}
	}
	return false
}

// TestCIWorkflowTriggersOnPushAndPullRequest pins the events, so a workflow
// that only runs on one of them cannot pass for CI.
func TestCIWorkflowTriggersOnPushAndPullRequest(t *testing.T) {
	workflow := readCIWorkflow(t)
	if !regexp.MustCompile(`(?m)^on:\s*$`).MatchString(workflow) {
		t.Fatalf("%s does not start an `on:` block; triggers cannot be checked", ciWorkflowPath)
	}
	// Within the trigger block, both event names must appear as keys.
	trigger := sectionOf(workflow, "on:")
	for _, event := range []string{"push:", "pull_request:"} {
		if !strings.Contains(trigger, event) {
			t.Errorf("%s does not trigger on %q:\n%s", ciWorkflowPath, strings.TrimSuffix(event, ":"), trigger)
		}
	}
}

// sectionOf returns the top-level block introduced by key (up to the next
// line that starts at column zero), so assertions about triggers do not match
// the same words in a step's `uses:` or a comment elsewhere.
func sectionOf(workflow, key string) string {
	lines := strings.Split(workflow, "\n")
	var out []string
	in := false
	for _, line := range lines {
		if !in {
			if strings.HasPrefix(line, key) {
				in = true
				out = append(out, line)
			}
			continue
		}
		if line != "" && !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "#") {
			break
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

// TestCIWorkflowChecksEveryToolTheSuitesRequire ties the workflow's tool check
// to this package's own requirements.
//
// `requireTool(t, "bash", "make", "go", "gcc", "llc-19")` is a promise that the
// test skips rather than fails when a tool is absent. The workflow can only
// convert that skip into a failure if it verifies the same names, so every name
// passed to requireTool must appear in the workflow's tool list. Adding a new
// dependency to a harness test without adding it here now fails this test
// instead of quietly weakening CI.
func TestCIWorkflowChecksEveryToolTheSuitesRequire(t *testing.T) {
	workflow := readCIWorkflow(t)
	tools := requireToolNames(t)
	if len(tools) == 0 {
		t.Fatal("found no requireTool(...) calls in pkg/harness; the scanner is broken, not the workflow")
	}

	verify := sectionOf(workflow, "      - name: Verify the toolchain")
	if verify == "" {
		t.Fatalf("%s has no \"Verify the toolchain\" step; nothing converts a missing tool into a failure", ciWorkflowPath)
	}
	// llc-19 and gcc are named directly by the shell suites as well, so they are
	// required even if no Go test mentions them.
	tools["llc-19"] = true
	tools["gcc"] = true

	for _, tool := range sortedKeys(tools) {
		if !regexp.MustCompile(`(^|[\s"'])` + regexp.QuoteMeta(tool) + `([\s"']|$)`).MatchString(verify) {
			t.Errorf("%s: the toolchain check never verifies %q, but a suite requires it.\n"+
				"pkg/harness skips a test whose tool is missing, so an unchecked tool means a green run that tested less.",
				ciWorkflowPath, tool)
		}
	}
}

// requireToolNames collects every tool name passed to requireTool anywhere in
// the harness package's test sources.
func requireToolNames(t *testing.T) map[string]bool {
	t.Helper()
	root := filepath.Join(repoRoot(t), "pkg", "harness")
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatalf("cannot read pkg/harness: %v", err)
	}
	call := regexp.MustCompile(`requireTool\([^)]*\)`)
	quoted := regexp.MustCompile(`"([^"]+)"`)

	names := map[string]bool{}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(root, entry.Name()))
		if err != nil {
			t.Fatalf("cannot read %s: %v", entry.Name(), err)
		}
		for _, call := range call.FindAllString(string(data), -1) {
			for _, m := range quoted.FindAllStringSubmatch(call, -1) {
				names[m[1]] = true
			}
		}
	}
	return names
}

// sortedKeys returns the keys of set in a stable order, so a failure message
// does not change between runs.
func sortedKeys(set map[string]bool) []string {
	keys := make([]string, 0, len(set))
	for key := range set {
		keys = append(keys, key)
	}
	for i := 1; i < len(keys); i++ {
		for j := i; j > 0 && keys[j] < keys[j-1]; j-- {
			keys[j], keys[j-1] = keys[j-1], keys[j]
		}
	}
	return keys
}
