// Author: DawsonLin
// Purpose: Verify that the pre-tag release guard refuses every wrong shape, by
//          building a scratch repository in that shape and running the real guard.
//
// The guard is the only thing standing between a checkout and a tag that names
// source it does not match, so each refusal is asserted by its reason rather than
// by its exit status alone: a guard that fails for the wrong reason is a guard that
// will pass for the wrong reason later.
//
//go:build version

package version_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestGuardAcceptsAReleasableTree is the control. Without it, every refusal below
// could be satisfied by a guard that refuses everything, which would be a guard
// nobody could use and therefore one everybody would bypass.
func TestGuardAcceptsAReleasableTree(t *testing.T) {
	dir := scratchRepo(t)
	output, code := run(t, dir, "bash", scriptPath(t, "release-guard.sh"), "--project-dir", dir)
	if code != 0 {
		t.Fatalf("the guard refused a releasable tree (exit %d): %s", code, output)
	}
	requireContains(t, output, "release conditions hold for 0.1.0-1")
	requireContains(t, output, "tag v0.1.0 does not exist yet")
	requireContains(t, output, "not that the release is authorised")
}

// TestGuardRefusesAModifiedTrackedFile checks the condition that makes a tag name
// source it does not match.
func TestGuardRefusesAModifiedTrackedFile(t *testing.T) {
	dir := scratchRepo(t)
	writeFile(t, filepath.Join(dir, "README.md"), "changed after the commit\n")

	output, code := run(t, dir, "bash", scriptPath(t, "release-guard.sh"), "--project-dir", dir)
	if code == 0 {
		t.Fatalf("the guard accepted a modified tracked file; output: %s", output)
	}
	requireContains(t, output, "modified tracked files")
}

// TestGuardRefusesAnUntrackedFileInTheProjectFolder checks the second half of the
// cleanliness rule: an untracked file where the build reads source from could be
// compiled into the artifact.
func TestGuardRefusesAnUntrackedFileInTheProjectFolder(t *testing.T) {
	dir := scratchRepo(t)
	writeFile(t, filepath.Join(dir, "stray.go"), "package stray\n")

	output, code := run(t, dir, "bash", scriptPath(t, "release-guard.sh"), "--project-dir", dir)
	if code == 0 {
		t.Fatalf("the guard accepted an untracked file in the project folder; output: %s", output)
	}
	requireContains(t, output, "untracked files")
}

// TestGuardToleratesAnUntrackedFileOutsideTheProjectFolder is the deliberate
// exception. Measured 2026-12-12: the repository root of this project holds an
// untracked .tmp/ written by the agent launcher, so a repo-wide cleanliness check
// refuses every release on this host for a reason unrelated to the release. A guard
// that is always red is a guard everyone learns to bypass.
func TestGuardToleratesAnUntrackedFileOutsideTheProjectFolder(t *testing.T) {
	parent := t.TempDir()
	if output, code := run(t, parent, "git", "init", "-q", "-b", "main", "."); code != 0 {
		t.Fatalf("git init failed: %s", output)
	}
	project := filepath.Join(parent, "project")
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatalf("create the project folder: %v", err)
	}
	writeFile(t, filepath.Join(project, "VERSION"), "0.1.0\n")
	if output, code := run(t, parent, "git", "add", "project/VERSION"); code != 0 {
		t.Fatalf("git add failed: %s", output)
	}
	if output, code := run(t, parent, "git", "commit", "-qm", "initial"); code != 0 {
		t.Fatalf("git commit failed: %s", output)
	}
	// A scratch directory beside the project, which is what the launcher writes.
	if err := os.MkdirAll(filepath.Join(parent, ".tmp"), 0o755); err != nil {
		t.Fatalf("create the scratch folder: %v", err)
	}
	writeFile(t, filepath.Join(parent, ".tmp", "scratch.data"), "not part of the product\n")

	output, code := run(t, parent, "bash", scriptPath(t, "release-guard.sh"), "--project-dir", project)
	if code != 0 {
		t.Fatalf("the guard refused a tree whose only untracked file is outside the project folder (exit %d): %s", code, output)
	}
	requireContains(t, output, "release conditions hold")
}

// TestGuardRefusesAnUncommittedVersionChange checks that the tag would name a
// commit whose own source does not state the released version.
func TestGuardRefusesAnUncommittedVersionChange(t *testing.T) {
	dir := scratchRepo(t)
	writeFile(t, filepath.Join(dir, "VERSION"), "0.2.0\n")

	output, code := run(t, dir, "bash", scriptPath(t, "release-guard.sh"), "--project-dir", dir)
	if code == 0 {
		t.Fatalf("the guard accepted an uncommitted VERSION change; output: %s", output)
	}
	requireContains(t, output, "differs from HEAD")
}

// TestGuardRefusesAnUntrackedVersionFile checks the case where VERSION exists but
// no commit contains it.
func TestGuardRefusesAnUntrackedVersionFile(t *testing.T) {
	dir := t.TempDir()
	if output, code := run(t, dir, "git", "init", "-q", "-b", "main", "."); code != 0 {
		t.Fatalf("git init failed: %s", output)
	}
	writeFile(t, filepath.Join(dir, "README.md"), "scratch\n")
	if output, code := run(t, dir, "git", "add", "README.md"); code != 0 {
		t.Fatalf("git add failed: %s", output)
	}
	if output, code := run(t, dir, "git", "commit", "-qm", "initial"); code != 0 {
		t.Fatalf("git commit failed: %s", output)
	}
	writeFile(t, filepath.Join(dir, "VERSION"), "0.1.0\n")

	output, code := run(t, dir, "bash", scriptPath(t, "release-guard.sh"), "--project-dir", dir)
	if code == 0 {
		t.Fatalf("the guard accepted an untracked VERSION; output: %s", output)
	}
	requireContains(t, output, "not tracked by git")
}

// TestGuardSkipsAReleaseAlreadyDoneAtHead checks the idempotent case: the tag for
// this version already exists and points at HEAD, so the release is finished and a
// second run must succeed without touching anything.
//
// It replaces a test that expected a refusal here. The guard changed to skip rather
// than refuse, and the test still asserted the old contract, so `make check` failed
// on a repository that was in fact releasable.
func TestGuardSkipsAReleaseAlreadyDoneAtHead(t *testing.T) {
	dir := scratchRepo(t)
	if output, code := run(t, dir, "git", "tag", "-a", "v0.1.0", "-m", "Release v0.1.0"); code != 0 {
		t.Fatalf("git tag failed: %s", output)
	}

	output, code := run(t, dir, "bash", scriptPath(t, "release-guard.sh"), "--project-dir", dir)
	if code != 0 {
		t.Fatalf("the guard refused an already-finished release; output: %s", output)
	}
	requireContains(t, output, "already points at HEAD")
	requireContains(t, output, "idempotent")
}

// TestGuardRefusesATagThatNamesAnotherCommit checks the other half of the same
// branch: a tag is never moved, so a tag that exists but names a different commit
// is refused, and the refusal names the remedy rather than only the problem.
func TestGuardRefusesATagThatNamesAnotherCommit(t *testing.T) {
	dir := scratchRepo(t)
	if output, code := run(t, dir, "git", "tag", "-a", "v0.1.0", "-m", "Release v0.1.0"); code != 0 {
		t.Fatalf("git tag failed: %s", output)
	}
	// A second commit moves HEAD away from the tag without moving the tag.
	writeFile(t, filepath.Join(dir, "NOTE.md"), "after the release\n")
	if output, code := run(t, dir, "git", "add", "NOTE.md"); code != 0 {
		t.Fatalf("git add failed: %s", output)
	}
	if output, code := run(t, dir, "git", "commit", "-qm", "after the release"); code != 0 {
		t.Fatalf("git commit failed: %s", output)
	}

	output, code := run(t, dir, "bash", scriptPath(t, "release-guard.sh"), "--project-dir", dir)
	if code == 0 {
		t.Fatalf("the guard accepted a tag that names another commit; output: %s", output)
	}
	requireContains(t, output, "a tag is never moved")
	requireContains(t, output, "REVISION=2")
}

// TestGuardRefusesABadRevision checks that the revision is validated before an
// artifact exists, so a non-numeric value cannot reach a tag name.
func TestGuardRefusesABadRevision(t *testing.T) {
	dir := scratchRepo(t)
	for _, revision := range []string{"0", "01", "abc"} {
		output, code := run(t, dir, "bash", scriptPath(t, "release-guard.sh"), "--project-dir", dir, "--revision", revision)
		if code == 0 {
			t.Fatalf("revision %q was accepted; output: %s", revision, output)
		}
		requireContains(t, output, "REVISION")
	}
}

// TestGuardRefusesADisagreeingExpectation proves the guard does not accept the
// caller's claim in place of the file's value.
func TestGuardRefusesADisagreeingExpectation(t *testing.T) {
	dir := scratchRepo(t)
	output, code := run(t, dir, "bash", scriptPath(t, "release-guard.sh"), "--project-dir", dir, "--expect-base", "9.9.9")
	if code == 0 {
		t.Fatalf("a disagreeing --expect-base was accepted; output: %s", output)
	}
	requireContains(t, output, "the caller expected [9.9.9]")
}

// TestGuardRefusesAProjectOutsideGit checks that a checkout which is not a
// repository is refused instead of producing a version with an empty commit.
func TestGuardRefusesAProjectOutsideGit(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "VERSION"), "0.1.0\n")

	output, code := run(t, dir, "bash", scriptPath(t, "release-guard.sh"), "--project-dir", dir)
	if code == 0 {
		t.Fatalf("the guard accepted a folder outside git; output: %s", output)
	}
	requireContains(t, output, "not inside a git repository")
}

// TestGuardRefusesAnUnknownArgument checks that a typo is a usage error rather than
// a silently ignored option. A guard that ignores an option it does not understand
// is a guard whose behaviour depends on which options the caller happened to spell
// correctly.
func TestGuardRefusesAnUnknownArgument(t *testing.T) {
	dir := scratchRepo(t)
	output, code := run(t, dir, "bash", scriptPath(t, "release-guard.sh"), "--project-dir", dir, "--check-remotee")
	if code != 2 {
		t.Fatalf("an unknown argument exited %d, want 2; output: %s", code, output)
	}
	requireContains(t, output, "unknown argument")
}

// TestGuardDoesNotCreateATag is the property that makes the guard safe to run at
// any time: it inspects and refuses, and never mutates a ref.
func TestGuardDoesNotCreateATag(t *testing.T) {
	dir := scratchRepo(t)
	if output, code := run(t, dir, "bash", scriptPath(t, "release-guard.sh"), "--project-dir", dir); code != 0 {
		t.Fatalf("the guard refused a releasable tree: %s", output)
	}
	tags, code := run(t, dir, "git", "tag", "--list")
	if code != 0 {
		t.Fatalf("git tag --list failed: %s", tags)
	}
	if strings.TrimSpace(tags) != "" {
		t.Fatalf("the guard created a tag: %q", tags)
	}
}
