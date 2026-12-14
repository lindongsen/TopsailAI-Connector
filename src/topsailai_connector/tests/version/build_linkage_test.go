// Author: DawsonLin
// Purpose: Verify that `make release` builds the binary it packages, and that the
//          binary it builds is the one the container image can actually run.
//
// Why this suite exists: two defects shipped together and neither was visible from
// a passing build.
//
//   * `release` declared no prerequisites while `build-image.sh` refuses to run
//     without bin/connector-server. `make clean` removes that binary, so the
//     documented first step of a build made the release fail with "is missing; run
//     make build-server first". The recipe built the binary only after the image
//     step that needed it, so the order was wrong as well as the dependency.
//
//   * `build-server` used the default CGO_ENABLED=1 and produced a glibc binary,
//     while the image base is alpine and links musl. The image built successfully
//     and failed at run time with "exec /cs: no such file or directory", which
//     names the binary and hides the cause. Measured 2026-12-14: the dynamic build
//     links libc, libresolv and libpthread; the static build runs in alpine.
//
// Both cases assert a property of the Makefile rather than of a binary, because a
// binary that happens to be static today proves nothing about the next build.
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

// toolchainPath returns a PATH that contains the go command, so a make recipe that
// invokes go works regardless of the caller's environment.
//
// The path is derived from the toolchain running this test rather than written as a
// literal, because a literal would name one host's install prefix and fail on every
// other machine.
func toolchainPath(t *testing.T) string {
	t.Helper()
	return filepath.Dir(goBinary(t)) + string(os.PathListSeparator) + os.Getenv("PATH")
}

// makeDryRun returns the commands `make -n <target>` would run, without running any
// of them.
//
// A dry run is the only way to inspect the release recipe: executing it would create
// and push a tag. The recipe is written to contain no $(MAKE) precisely so that -n
// prints every command and executes none, which is what makes this assertion safe.
func makeDryRun(t *testing.T, target string, extra ...string) string {
	t.Helper()
	args := append([]string{"--no-print-directory", "-n", target}, extra...)
	command := exec.Command("make", args...)
	command.Dir = projectRoot(t)
	// A dry run still evaluates the shell functions that read VERSION, and those
	// invoke the toolchain.
	command.Env = append(os.Environ(), "PATH="+toolchainPath(t))
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("make -n %s failed: %v\n%s", target, err, output)
	}
	return string(output)
}

// TestReleaseBuildsTheBinaryItPackages asserts that a release builds the Server
// binary before the image step that requires it.
//
// The assertion is on the order of the printed commands, not on their presence: a
// dependency that ran after the image step would satisfy "the binary is built" and
// still fail the release, because build-image.sh checks for the file when it starts.
func TestReleaseBuildsTheBinaryItPackages(t *testing.T) {
	output := makeDryRun(t, "release")

	buildIndex := strings.Index(output, "-o bin/connector-server")
	if buildIndex < 0 {
		t.Fatalf("`make -n release` never builds bin/connector-server, so the image step has no binary to package:\n%s", output)
	}

	imageIndex := strings.Index(output, "build-image.sh")
	if imageIndex < 0 {
		t.Fatalf("`make -n release` never runs build-image.sh:\n%s", output)
	}

	if buildIndex > imageIndex {
		t.Fatalf("`make -n release` runs build-image.sh before building bin/connector-server, but build-image.sh refuses to start without that file:\n%s", output)
	}
}

// TestBuildServerProducesAStaticBinary asserts that the Server binary carries no
// shared-library dependency.
//
// The check reads the ELF header rather than running `ldd`, because ldd reports
// "not a dynamic executable" for a static binary and an error for a missing one, so
// a test that parsed its output could not tell the two apart. The interpreter field
// is the fact that matters: a binary that names an interpreter needs that
// interpreter, and alpine has a different one.
func TestBuildServerProducesAStaticBinary(t *testing.T) {
	binDir := scratchDir(t, "static-binary-check")

	build := exec.Command("make", "--no-print-directory", "build-server", "BIN_DIR="+binDir)
	build.Dir = projectRoot(t)
	build.Env = append(os.Environ(), "PATH="+toolchainPath(t))
	if combined, err := build.CombinedOutput(); err != nil {
		t.Fatalf("make build-server failed: %v\n%s", err, combined)
	}

	binary := filepath.Join(binDir, "connector-server")
	header, err := os.ReadFile(binary)
	if err != nil {
		t.Fatalf("read %s: %v", binary, err)
	}
	if len(header) < 4 || string(header[0:4]) != "\x7fELF" {
		t.Fatalf("%s is not an ELF binary", binary)
	}

	// The dynamic interpreter path appears verbatim in the ELF header of a
	// dynamically linked binary and nowhere in a static one.
	if interpreter := "/lib64/ld-linux"; strings.Contains(string(header), interpreter) {
		t.Fatalf("bin/connector-server names the interpreter %s, so it is dynamically linked and cannot run in the alpine image base; build-server must pass CGO_ENABLED=0", interpreter)
	}
}
