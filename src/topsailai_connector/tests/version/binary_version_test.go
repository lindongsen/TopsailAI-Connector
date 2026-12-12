// Author: DawsonLin
// Purpose: Verify that the three binaries report the product version, by building
//          them and reading what they print.
//
// Why this suite exists: the version contract was implemented and verified while
// every binary still printed "devel", because no test read a binary's --version
// output. The unit tests cover helpdispatch with whatever debug.ReadBuildInfo
// returns in a test binary, which is always "(devel)", so a binary that reported
// the placeholder passed every check. The gap was invisible precisely because the
// test environment produced the same placeholder as the defect.
//
// Two cases, and neither alone is enough:
//
//   * a build with a sentinel value proves the linker seam is wired to the variable
//     the program reads;
//   * a real `make build` proves the Makefile passes the flag, and that all three
//     binaries agree with VERSION rather than with each other.
//
//go:build version

package version_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// goBinary resolves the go command, so the test does not depend on the caller's PATH.
//
// `go test` implies a toolchain exists, but the test invokes `go` as a subprocess and
// a PATH that lacks it would fail with "executable file not found" rather than with a
// useful message. GOROOT is the toolchain that is running this test, so its bin
// directory is the right fallback.
func goBinary(t *testing.T) string {
	t.Helper()
	if path, err := exec.LookPath("go"); err == nil {
		return path
	}
	candidate := filepath.Join(runtime.GOROOT(), "bin", "go")
	if _, err := os.Stat(candidate); err != nil {
		t.Fatalf("no go command on PATH and none at %s: %v", candidate, err)
	}
	return candidate
}

// scratchDir creates a directory under the project's .tmp and removes it afterwards.
//
// The artifacts of this suite are build outputs, so they belong in .tmp beside every
// other test artifact rather than in the source tree. The removal is logged because a
// silent delete is indistinguishable from a directory that was never there.
func scratchDir(t *testing.T, name string) string {
	t.Helper()
	dir := filepath.Join(projectRoot(t), ".tmp", name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("create %s: %v", dir, err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(dir); err != nil {
			t.Logf("removing %s: %v", dir, err)
			return
		}
		t.Logf("removed %s", dir)
	})
	return dir
}

// buildWithSentinel compiles one command with an injected version and returns the
// path of the binary.
func buildWithSentinel(t *testing.T, dir string, command string, sentinel string) string {
	t.Helper()
	output := filepath.Join(dir, filepath.Base(command))
	build := exec.Command(goBinary(t), "build",
		"-ldflags", "-X topsailai_connector/internal/helpdispatch.injectedVersion="+sentinel,
		"-o", output, "./cmd/"+filepath.Base(command))
	build.Dir = projectRoot(t)
	if combined, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build %s failed: %v\n%s", command, err, combined)
	}
	return output
}

// versionLine runs a binary with --version and returns its first line.
func versionLine(t *testing.T, binary string) string {
	t.Helper()
	command := exec.Command(binary, "--version")
	combined, err := command.Output()
	if err != nil {
		t.Fatalf("%s --version failed: %v", binary, err)
	}
	lines := strings.Split(strings.TrimRight(string(combined), "\n"), "\n")
	if len(lines) != 1 {
		t.Fatalf("%s --version printed %d lines, want 1: %q", binary, len(lines), combined)
	}
	return lines[0]
}

// TestBinaryReportsTheInjectedVersion proves the linker seam reaches the program.
//
// The sentinel is deliberately not a plausible product version, so a binary that
// ignored the injection and fell back to the build information cannot accidentally
// print it.
func TestBinaryReportsTheInjectedVersion(t *testing.T) {
	dir := scratchDir(t, "binary-version-sentinel")
	binary := buildWithSentinel(t, dir, "connector-cli", "9.9.9-sentinel")

	line := versionLine(t, binary)
	if !strings.HasPrefix(line, "connector-cli 9.9.9-sentinel") {
		t.Fatalf("--version = %q, want it to start with %q", line, "connector-cli 9.9.9-sentinel")
	}
	if strings.Contains(line, "devel") {
		t.Errorf("--version = %q, want no devel placeholder when a version was injected", line)
	}
}

// TestEveryBinaryReportsTheProductVersion is the case the defect needed.
//
// It runs the real `make build`, so it fails when a build recipe stops passing the
// flag, and it compares each binary against the VERSION file rather than against the
// other binaries: three binaries agreeing on "devel" is exactly the state that passed
// every earlier check.
func TestEveryBinaryReportsTheProductVersion(t *testing.T) {
	root := projectRoot(t)
	versionBytes, err := os.ReadFile(filepath.Join(root, "VERSION"))
	if err != nil {
		t.Fatalf("read VERSION: %v", err)
	}
	productVersion := strings.TrimSpace(string(versionBytes))
	if productVersion == "" {
		t.Fatal("VERSION is empty")
	}

	binDir := scratchDir(t, "binary-version-build")
	build := exec.Command("make", "--no-print-directory", "build", "BIN_DIR="+binDir)
	build.Dir = root
	build.Env = append(os.Environ(), "PATH="+filepath.Dir(goBinary(t))+":"+os.Getenv("PATH"))
	if combined, err := build.CombinedOutput(); err != nil {
		t.Fatalf("make build failed: %v\n%s", err, combined)
	}

	for _, name := range []string{"connector-server", "connector-node", "connector-cli"} {
		binary := filepath.Join(binDir, name)
		if _, err := os.Stat(binary); err != nil {
			t.Fatalf("%s was not built: %v", name, err)
		}
		line := versionLine(t, binary)
		fields := strings.Fields(line)
		if len(fields) < 2 {
			t.Fatalf("%s --version = %q, want at least a program name and a version", name, line)
		}
		if fields[0] != name {
			t.Errorf("%s --version = %q, want it to name the program", name, line)
		}
		// The second field is the machine-readable version, which is the contract's
		// documented use: `awk 'NR==1{print $2}'`.
		if fields[1] != productVersion {
			t.Errorf("%s --version reports %q, want the product version %q from VERSION; full line %q",
				name, fields[1], productVersion, line)
		}
		if strings.Contains(line, "devel") {
			t.Errorf("%s --version = %q, want no devel placeholder", name, line)
		}
	}
}

// TestUnstampedBuildDoesNotClaimARelease checks the fallback.
//
// A plain `go build` passes no flag. The binary must then report something truthful
// rather than the product version, because a binary nobody stamped has no evidence
// that it came from this VERSION file. Printing 0.1.0 there would be a claim the build
// cannot support.
func TestUnstampedBuildDoesNotClaimARelease(t *testing.T) {
	root := projectRoot(t)
	versionBytes, err := os.ReadFile(filepath.Join(root, "VERSION"))
	if err != nil {
		t.Fatalf("read VERSION: %v", err)
	}
	productVersion := strings.TrimSpace(string(versionBytes))

	dir := scratchDir(t, "binary-version-unstamped")
	binary := filepath.Join(dir, "connector-cli")
	build := exec.Command(goBinary(t), "build", "-o", binary, "./cmd/connector-cli")
	build.Dir = root
	if combined, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build failed: %v\n%s", err, combined)
	}

	line := versionLine(t, binary)
	fields := strings.Fields(line)
	if len(fields) < 2 {
		t.Fatalf("--version = %q, want at least a program name and a version", line)
	}
	if fields[1] == productVersion {
		t.Errorf("an unstamped build reports %q, which is the product version; it has no evidence for that claim", fields[1])
	}
	if fields[1] == "" {
		t.Errorf("--version = %q, want a non-empty version", line)
	}
}
