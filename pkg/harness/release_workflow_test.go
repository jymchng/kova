package harness

// Guards on .github/workflows/release.yml and the script that does its work.
//
// A release workflow is the one piece of automation whose output a user
// downloads, so it is worth the same scrutiny as the suites. The properties
// pinned here are the ones whose absence would produce a release that looks
// fine and is not:
//
//  1. It is triggered by a version tag and by nothing else. A release built from
//     a branch push names a commit that can move.
//
//  2. It may write to the repository (that is what `gh release create` needs)
//     and no more than that.
//
//  3. It runs the suites before publishing. A tag can point at a commit that was
//     never pushed to a branch, so a release must not be the first build of it.
//
//  4. It publishes through scripts/release.sh rather than assembling artifacts
//     in YAML, and it verifies the published bytes by downloading them again
//     instead of trusting the upload's exit status.
//
//  5. The script itself ships a checksum file that covers every asset it
//     produces -- checked in pkg/harness by reading the script, because a
//     SHA256SUMS built from a glob silently includes or omits the wrong files.
//
// The workflow and the script are read as text on purpose, for the reason
// ci_workflow_test.go gives: a YAML round-trip normalises exactly the details
// under test, and the assertions are about the file a human edits.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const releaseWorkflowPath = ".github/workflows/release.yml"
const releaseScriptPath = "scripts/release.sh"

// readRepoFile returns the contents of a repository-relative file.
func readRepoFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(repoRoot(t), path))
	if err != nil {
		t.Fatalf("cannot read %s: %v", path, err)
	}
	if strings.TrimSpace(string(data)) == "" {
		t.Fatalf("%s is empty", path)
	}
	return string(data)
}

// TestReleaseWorkflowIsTagTriggered pins the trigger.
//
// Only `tags:` may appear in the push trigger: adding `branches:` would make
// every push to main publish a release, which is the mistake that cannot be
// undone because a published release is public from the moment it exists.
func TestReleaseWorkflowIsTagTriggered(t *testing.T) {
	workflow := readRepoFile(t, releaseWorkflowPath)

	trigger := sectionOf(workflow, "on:")
	if trigger == "" {
		t.Fatalf("%s has no `on:` block", releaseWorkflowPath)
	}
	if !strings.Contains(trigger, "tags:") {
		t.Fatalf("%s does not trigger on a tag:\n%s", releaseWorkflowPath, trigger)
	}
	if !strings.Contains(trigger, "v*") {
		t.Errorf("%s does not restrict the tag pattern to version tags (`v*`):\n%s", releaseWorkflowPath, trigger)
	}
	if strings.Contains(trigger, "branches:") {
		t.Errorf("%s triggers on a branch as well as a tag; a release must name one commit:\n%s",
			releaseWorkflowPath, trigger)
	}
	if strings.Contains(trigger, "pull_request:") {
		t.Errorf("%s triggers on pull_request, which has no tag to release:\n%s", releaseWorkflowPath, trigger)
	}
}

// TestReleaseWorkflowPinsItsPermissions keeps the write scope to the one the
// release needs. `contents: write` is required; anything broader is not.
func TestReleaseWorkflowPinsItsPermissions(t *testing.T) {
	workflow := readRepoFile(t, releaseWorkflowPath)

	permissions := sectionOf(workflow, "permissions:")
	if permissions == "" {
		t.Fatalf("%s declares no `permissions:`; the default token scope is broader than a release needs",
			releaseWorkflowPath)
	}
	if !strings.Contains(permissions, "contents: write") {
		t.Errorf("%s does not grant `contents: write`, which `gh release create` needs:\n%s",
			releaseWorkflowPath, permissions)
	}
	for _, forbidden := range []string{"write-all", "packages: write", "actions: write", "id-token: write"} {
		if strings.Contains(permissions, forbidden) {
			t.Errorf("%s grants %q, which publishing a release does not need:\n%s",
				releaseWorkflowPath, forbidden, permissions)
		}
	}
}

// TestReleaseWorkflowRunsTheSuitesBeforePublishing pins the gate.
func TestReleaseWorkflowRunsTheSuitesBeforePublishing(t *testing.T) {
	workflow := readRepoFile(t, releaseWorkflowPath)

	for _, want := range []string{"make test", "make test-integration", "make test-acceptance", "spec/check.sh"} {
		if !hasRunCommand(workflow, want) {
			t.Errorf("%s does not run %q as a `run:` command; a tag can point at a commit no branch ever ran.\n"+
				"The release must not be the first build of the commit it publishes.", releaseWorkflowPath, want)
		}
	}
}

// TestReleaseWorkflowPublishesThroughTheScript pins the single-source-of-truth
// property: the artifact set is built by scripts/release.sh, which can be run
// locally, not by YAML that only a tag push can exercise.
func TestReleaseWorkflowPublishesThroughTheScript(t *testing.T) {
	workflow := readRepoFile(t, releaseWorkflowPath)

	if !hasRunCommand(workflow, "scripts/release.sh") {
		t.Fatalf("%s never runs %s; the artifact set would then only exist as YAML", releaseWorkflowPath, releaseScriptPath)
	}
	if !hasRunCommand(workflow, "--publish") {
		t.Errorf("%s runs the script but never asks it to publish; nothing would create the release", releaseWorkflowPath)
	}
	if !hasRunCommand(workflow, "gh release view") {
		t.Errorf("%s never reads the published release back; the uploaded state is then assumed, not measured",
			releaseWorkflowPath)
	}
	if !hasRunCommand(workflow, "sha256sum -c") {
		t.Errorf("%s never verifies the published assets against SHA256SUMS; an upload that returned 0 "+
			"is not evidence that the downloadable bytes are the built bytes", releaseWorkflowPath)
	}
	if !hasRunCommand(workflow, "gh release download") {
		t.Errorf("%s verifies checksums without downloading the published assets", releaseWorkflowPath)
	}
}

// TestReleaseScriptChecksumsEveryArtifact pins the checksum contract in the
// script: SHA256SUMS must be built from the artifact list, verified before
// upload, and written over every asset the script produces.
func TestReleaseScriptChecksumsEveryArtifact(t *testing.T) {
	script := readRepoFile(t, releaseScriptPath)

	for _, want := range []struct{ text, why string }{
		{"SHA256SUMS", "the asset that carries the digests"},
		{"sha256sum -c SHA256SUMS", "the script must verify its own checksum file before uploading it"},
		{"${ARTIFACTS[@]}", "the checksums must be taken over the artifact list, not over a glob"},
		{"tar czf", "the compiler must ship with std/, which is the runtime; a binary alone cannot build anything"},
		{"./std", "the tarball layout must keep std/ beside the binary"},
		{"--publish", "the publish path must be part of this script, not of the workflow"},
		{"gh release create", "publishing must go through gh"},
		{"--verify-tag", "a release must not be created for a tag that does not exist"},
	} {
		if !strings.Contains(script, want.text) {
			t.Errorf("%s does not contain %q (%s)", releaseScriptPath, want.text, want.why)
		}
	}

	// Every compiler stage the release can ship must appear in the artifact loop;
	// a stage that is built but never packaged is silently dropped from the
	// release, which is how an archive ends up missing a file.
	for _, stage := range []string{"stage0", "stage1", "stage2"} {
		if !strings.Contains(script, stage) {
			t.Errorf("%s never mentions %q; the release would drop that stage", releaseScriptPath, stage)
		}
	}
}

// TestReleaseScriptRefusesADirtyTree stops a release from being built out of
// work that is not in the tag: the assets would then be unreproducible from the
// commit the release names.
func TestReleaseScriptRefusesADirtyTree(t *testing.T) {
	script := readRepoFile(t, releaseScriptPath)
	if !strings.Contains(script, "git status --porcelain") {
		t.Errorf("%s does not check for uncommitted changes; a release built from them cannot be rebuilt from its tag",
			releaseScriptPath)
	}
	if !strings.Contains(script, "git rev-list -n 1") {
		t.Errorf("%s does not check that the tag points at HEAD; publishing a later commit than the tag names is "+
			"a release nobody can reproduce", releaseScriptPath)
	}
}

// TestReleaseScriptIsExecutable keeps the workflow from failing on a script that
// was committed without its mode bit.
func TestReleaseScriptIsExecutable(t *testing.T) {
	info, err := os.Stat(filepath.Join(repoRoot(t), releaseScriptPath))
	if err != nil {
		t.Fatalf("cannot stat %s: %v", releaseScriptPath, err)
	}
	if info.Mode()&0o111 == 0 {
		t.Fatalf("%s is not executable; the workflow calls it directly", releaseScriptPath)
	}
}
