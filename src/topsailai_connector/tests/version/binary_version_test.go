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
	"encoding/json"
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

// versionBlock runs a binary with --version and returns its lines.
//
// The contract's human-readable layout is a block: the first line carries the component
// and the version, and the detail lines carry the commit, the tree state, the build date,
// the toolchain and the compiler. This helper used to require exactly one line, which
// pinned the deviation the contract forbids: a binary that printed only `name version`
// passed, and the missing build metadata was invisible.
func versionBlock(t *testing.T, binary string) []string {
	t.Helper()
	command := exec.Command(binary, "--version")
	combined, err := command.Output()
	if err != nil {
		t.Fatalf("%s --version failed: %v", binary, err)
	}
	if len(combined) == 0 {
		t.Fatalf("%s --version printed nothing", binary)
	}
	if !strings.HasSuffix(string(combined), "\n") {
		t.Fatalf("%s --version does not end with a newline: %q", binary, combined)
	}
	if strings.HasSuffix(string(combined), "\n\n") {
		t.Fatalf("%s --version ends with a blank line: %q", binary, combined)
	}
	return strings.Split(strings.TrimRight(string(combined), "\n"), "\n")
}

// versionLine runs a binary with --version and returns its first line.
func versionLine(t *testing.T, binary string) string {
	t.Helper()
	return versionBlock(t, binary)[0]
}

// versionJSON runs a binary with --version --json and returns the parsed object.
func versionJSON(t *testing.T, binary string) map[string]any {
	t.Helper()
	command := exec.Command(binary, "--version", "--json")
	combined, err := command.Output()
	if err != nil {
		t.Fatalf("%s --version --json failed: %v", binary, err)
	}
	printed := string(combined)
	if strings.Count(printed, "\n") != 1 || !strings.HasSuffix(printed, "\n") {
		t.Fatalf("%s --version --json = %q, want exactly one line", binary, printed)
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(printed), &payload); err != nil {
		t.Fatalf("%s --version --json is not one JSON object: %v: %q", binary, err, printed)
	}
	return payload
}

// requireVersionContractKeys checks the JSON object carries every key the contract names.
//
// The key set is the contract, not a convenience: a consumer reads `treeState` to know
// whether the running bytes match HEAD, and `toolchain` to know which compiler produced
// them. A missing key is a fact the binary cannot answer.
func requireVersionContractKeys(t *testing.T, binary string, payload map[string]any) {
	t.Helper()
	for _, key := range []string{"component", "version", "commit", "treeState", "buildDate", "toolchain", "compiler", "os", "arch"} {
		if _, present := payload[key]; !present {
			t.Errorf("%s --version --json has no %q key: %v", binary, key, payload)
		}
	}
	if payload["component"] != filepath.Base(binary) {
		t.Errorf("%s --version --json component = %v, want %s", binary, payload["component"], filepath.Base(binary))
	}
	// toolchain never repeats the platform in JSON; os and arch are separate keys.
	if toolchain, ok := payload["toolchain"].(string); ok && strings.Contains(toolchain, "/") {
		t.Errorf("%s --version --json toolchain = %q, want no platform", binary, toolchain)
	}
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

	// The JSON object reads the same seam, so a binary that wired only the human
	// block would report the sentinel in one form and the placeholder in the other.
	payload := versionJSON(t, binary)
	requireVersionContractKeys(t, binary, payload)
	if payload["version"] != "9.9.9-sentinel" {
		t.Errorf("--version --json version = %v, want the injected sentinel", payload["version"])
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

		// The JSON object is the stable contract for scripts, so it is checked for
		// every binary rather than for one representative: a binary whose catalog
		// entry was forgotten would print an empty object and still pass the human
		// check above.
		payload := versionJSON(t, binary)
		requireVersionContractKeys(t, binary, payload)
		if payload["version"] != productVersion {
			t.Errorf("%s --version --json version = %v, want %q from VERSION", name, payload["version"], productVersion)
		}
		if payload["commit"] == "unknown" {
			t.Errorf("%s --version --json commit = unknown, want the recorded revision", name)
		}
		if payload["treeState"] != "clean" && payload["treeState"] != "dirty" {
			t.Errorf("%s --version --json treeState = %v, want clean or dirty", name, payload["treeState"])
		}
		if payload["buildDate"] == "unknown" {
			t.Errorf("%s --version --json buildDate = unknown, want the injected build time", name)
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

	// The JSON object must carry the same deliberate placeholder, not an empty
	// string: a consumer has to be able to tell "not injected" from "injected but
	// blank", and an empty version would read as the latter.
	payload := versionJSON(t, binary)
	requireVersionContractKeys(t, binary, payload)
	if payload["version"] != "0.0.0-unpackaged" {
		t.Errorf("--version --json version = %v, want 0.0.0-unpackaged", payload["version"])
	}
	if payload["buildDate"] != "unknown" {
		t.Errorf("--version --json buildDate = %v, want unknown when nothing was injected", payload["buildDate"])
	}
}
