// Author: DawsonLin
// Purpose: Verify the version contract by executing the scripts that implement
//          it, against scratch repositories built for each case.
//
// Why these tests build a repository instead of reading the project: a guard can
// only be trusted if it has been seen to refuse. A test that greps the Makefile or
// the script text proves that some words are present, not that a wrong shape is
// caught, and the defect this contract exists to prevent — a guard comparing a
// value against the caller's own claim — is invisible to a grep because the text
// looks correct.
//
// Every case therefore creates a throwaway git repository, puts it into one
// specific wrong shape, runs the real script against it, and asserts both the exit
// status and the reason. The scripts take --project-dir for exactly this reason.
//
// The tests are behind the `version` build tag so a plain `go test ./...` stays
// fast and needs no git or docker. They run with `make test-version`.
//
//go:build version

package version_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// projectRoot resolves the project folder from this test file's location, so the
// tests run from any working directory and never depend on the caller's cwd.
func projectRoot(t *testing.T) string {
	t.Helper()
	// tests/version -> tests -> project folder
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("resolve the project folder: %v", err)
	}
	return root
}

// scriptPath returns the absolute path of one script under scripts/.
func scriptPath(t *testing.T, name string) string {
	t.Helper()
	path := filepath.Join(projectRoot(t), "scripts", name)
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("script %s is missing: %v", path, err)
	}
	return path
}

// run executes a command and returns its combined output and exit code. A non-zero
// exit is a result, not a test failure, because most cases assert a refusal.
func run(t *testing.T, dir string, name string, args ...string) (string, int) {
	t.Helper()
	command := exec.Command(name, args...)
	command.Dir = dir
	// A fixed identity keeps the scratch commits reproducible and avoids depending
	// on the host's git configuration.
	command.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=version-test",
		"GIT_AUTHOR_EMAIL=version-test@example.invalid",
		"GIT_COMMITTER_NAME=version-test",
		"GIT_COMMITTER_EMAIL=version-test@example.invalid",
		"TZ=UTC",
	)
	output, err := command.CombinedOutput()
	code := 0
	if err != nil {
		var exitErr *exec.ExitError
		if ok := asExitError(err, &exitErr); ok {
			code = exitErr.ExitCode()
		} else {
			t.Fatalf("run %s %v: %v", name, args, err)
		}
	}
	return string(output), code
}

// asExitError reports whether err is an *exec.ExitError, without importing errors
// only for one type assertion.
func asExitError(err error, target **exec.ExitError) bool {
	if exitErr, ok := err.(*exec.ExitError); ok {
		*target = exitErr
		return true
	}
	return false
}

// scratchRepo creates a git repository holding a VERSION file and one commit, and
// returns its path. It is the baseline every case mutates.
func scratchRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if output, code := run(t, dir, "git", "init", "-q", "-b", "main", "."); code != 0 {
		t.Fatalf("git init failed: %s", output)
	}
	writeFile(t, filepath.Join(dir, "VERSION"), "0.1.0\n")
	writeFile(t, filepath.Join(dir, "README.md"), "scratch\n")
	if output, code := run(t, dir, "git", "add", "VERSION", "README.md"); code != 0 {
		t.Fatalf("git add failed: %s", output)
	}
	if output, code := run(t, dir, "git", "commit", "-qm", "initial"); code != 0 {
		t.Fatalf("git commit failed: %s", output)
	}
	return dir
}

// writeFile writes content to path, failing the test on error.
func writeFile(t *testing.T, path string, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// requireContains fails when output does not contain want, and prints the whole
// output so a failure is diagnosable without a rerun.
func requireContains(t *testing.T, output string, want string) {
	t.Helper()
	if !strings.Contains(output, want) {
		t.Fatalf("output does not contain %q\n--- output ---\n%s", want, output)
	}
}

// TestVersionDerivationMatchesTheContract checks the three strings the contract
// defines, derived from a scratch repository whose commit time is known.
func TestVersionDerivationMatchesTheContract(t *testing.T) {
	dir := scratchRepo(t)
	script := scriptPath(t, "version.sh")

	base, code := run(t, dir, "bash", script, "--project-dir", dir, "--print", "base")
	if code != 0 {
		t.Fatalf("--print base exited %d: %s", code, base)
	}
	if strings.TrimSpace(base) != "0.1.0" {
		t.Fatalf("base version = %q, want 0.1.0", strings.TrimSpace(base))
	}

	dev, code := run(t, dir, "bash", script, "--project-dir", dir, "--print", "dev")
	if code != 0 {
		t.Fatalf("--print dev exited %d: %s", code, dev)
	}
	dev = strings.TrimSpace(dev)
	// The development string is <base>-0.dev<UTC commit time>.<short commit>. The
	// commit time is read from the commit, so it is 14 digits and the short commit
	// is whatever git reports; no hash length is assumed here.
	if !strings.HasPrefix(dev, "0.1.0-0.dev") {
		t.Fatalf("dev version %q does not start with 0.1.0-0.dev", dev)
	}
	parts := strings.SplitN(strings.TrimPrefix(dev, "0.1.0-0.dev"), ".", 2)
	if len(parts) != 2 {
		t.Fatalf("dev version %q is not <time>.<commit>", dev)
	}
	if len(parts[0]) != 14 {
		t.Fatalf("dev version %q carries a commit time of %d characters, want 14", dev, len(parts[0]))
	}
	if parts[1] == "" {
		t.Fatalf("dev version %q carries no commit", dev)
	}

	release, code := run(t, dir, "bash", script, "--project-dir", dir, "--print", "release")
	if code != 0 {
		t.Fatalf("--print release exited %d: %s", code, release)
	}
	if strings.TrimSpace(release) != "0.1.0-1" {
		t.Fatalf("release version = %q, want 0.1.0-1", strings.TrimSpace(release))
	}

	// The revision is packaging metadata, so a second packaging of the same
	// upstream version changes the release string and nothing else.
	release2, code := run(t, dir, "bash", script, "--project-dir", dir, "--print", "release", "--revision", "2")
	if code != 0 {
		t.Fatalf("--print release --revision 2 exited %d: %s", code, release2)
	}
	if strings.TrimSpace(release2) != "0.1.0-2" {
		t.Fatalf("release version with revision 2 = %q, want 0.1.0-2", strings.TrimSpace(release2))
	}
}

// TestVersionRefusesACallerSuppliedExpectationThatDisagrees proves the guard
// compares the file against the caller's claim instead of substituting the claim.
// This is the self-certifying shape the contract forbids: if the caller's value
// replaced the file's, every later check would compare the claim against itself.
func TestVersionRefusesACallerSuppliedExpectationThatDisagrees(t *testing.T) {
	dir := scratchRepo(t)
	script := scriptPath(t, "version.sh")

	output, code := run(t, dir, "bash", script, "--project-dir", dir, "--print", "base", "--expect-base", "9.9.9")
	if code == 0 {
		t.Fatalf("a disagreeing --expect-base was accepted; output: %s", output)
	}
	requireContains(t, output, "the caller expected [9.9.9]")
	requireContains(t, output, "holds [0.1.0]")
}

// TestVersionRefusesAMalformedVersionFile checks the grammar, because a value such
// as 0.1 or 0.1.0.0 would produce a string no tag and no package can carry.
func TestVersionRefusesAMalformedVersionFile(t *testing.T) {
	cases := []struct {
		name    string
		content string
		reason  string
	}{
		{"two components", "0.1\n", "not a 0.x.y product version"},
		{"four components", "0.1.0.0\n", "more than three components"},
		{"non numeric", "zero.one.zero\n", "not a 0.x.y product version"},
		{"empty", "\n", "is empty"},
		{"major one", "1.0.0\n", "the major stays 0"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			dir := scratchRepo(t)
			writeFile(t, filepath.Join(dir, "VERSION"), testCase.content)
			output, code := run(t, dir, "bash", scriptPath(t, "version.sh"), "--project-dir", dir, "--print", "base")
			if code == 0 {
				t.Fatalf("a malformed VERSION was accepted; output: %s", output)
			}
			requireContains(t, output, testCase.reason)
		})
	}
}

// TestVersionRefusesABadRevision checks the revision grammar. A leading zero is
// refused because 0.1.0-01 and 0.1.0-1 compare equal under dpkg, so accepting both
// would give one version two spellings.
func TestVersionRefusesABadRevision(t *testing.T) {
	dir := scratchRepo(t)
	script := scriptPath(t, "version.sh")

	for _, revision := range []string{"0", "01", "abc", "-1"} {
		output, code := run(t, dir, "bash", script, "--project-dir", dir, "--print", "release", "--revision", revision)
		if code == 0 {
			t.Fatalf("revision %q was accepted; output: %s", revision, output)
		}
		requireContains(t, output, "REVISION")
	}
}

// TestVersionRefusesAMissingFile checks that a project without VERSION is refused
// rather than given an invented number.
func TestVersionRefusesAMissingFile(t *testing.T) {
	dir := scratchRepo(t)
	if err := os.Remove(filepath.Join(dir, "VERSION")); err != nil {
		t.Fatalf("remove VERSION: %v", err)
	}
	output, code := run(t, dir, "bash", scriptPath(t, "version.sh"), "--project-dir", dir, "--print", "base")
	if code == 0 {
		t.Fatalf("a missing VERSION was accepted; output: %s", output)
	}
	requireContains(t, output, "is missing")
}
