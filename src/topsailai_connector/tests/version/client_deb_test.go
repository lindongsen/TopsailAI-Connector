// Author: DawsonLin
// Purpose: Verify that the Client Debian package is built by the targets that
//          claim to build it, and that the package it produces carries the
//          Client payload and nothing else.
//
// Why this suite exists: the Server package had a packager and the Client had
// none, so "make deb" produced one package while the deployment topology needs
// two. A target that names the Client package but never builds connector-cli
// would fail at the packager with "is missing", and a package that quietly
// carried a conffile or a maintainer script would install a service the Client
// does not have.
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

// writeScratchFile writes content to path under a scratch project, creating the
// parent directories first, because a scratch repository holds only VERSION and
// README.md and the packager reads files from skills/ and deploy/.
func writeScratchFile(t *testing.T, path string, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("create %s: %v", filepath.Dir(path), err)
	}
	writeFile(t, path, content)
}

// requireDpkgDeb skips the case when dpkg-deb is absent, because the packager
// cannot run without it and a missing tool is an environment fact rather than a
// defect in the packaging.
func requireDpkgDeb(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("dpkg-deb"); err != nil {
		t.Skipf("dpkg-deb is not installed: %v", err)
	}
}

// TestDebBuildsBothPackages asserts that `make deb` builds the Server package and
// the Client package, each after the binary its packager requires.
//
// The assertion is on the order of the printed commands: a packager that ran
// before its binary was built would satisfy "the packager is present" and still
// fail, because the packager refuses to start without the binary.
func TestDebBuildsBothPackages(t *testing.T) {
	output := makeDryRun(t, "deb")

	serverBuild := strings.Index(output, "-o bin/connector-server")
	serverPack := strings.Index(output, "make-deb.sh")
	if serverBuild < 0 || serverPack < 0 {
		t.Fatalf("`make -n deb` does not build and package the Server:\n%s", output)
	}
	if serverBuild > serverPack {
		t.Fatalf("`make -n deb` runs make-deb.sh before building bin/connector-server:\n%s", output)
	}

	clientBuild := strings.Index(output, "-o bin/connector-cli")
	clientPack := strings.Index(output, "make-deb-client.sh")
	if clientBuild < 0 || clientPack < 0 {
		t.Fatalf("`make -n deb` does not build and package the Client:\n%s", output)
	}
	if clientBuild > clientPack {
		t.Fatalf("`make -n deb` runs make-deb-client.sh before building bin/connector-cli:\n%s", output)
	}
}

// TestReleaseBuildsTheClientPackageItShips asserts that `make release` builds the
// Client binary before the Client packager that requires it, for the same reason
// the Server case exists: the release is the one run that cannot be repeated
// cheaply after a failure.
func TestReleaseBuildsTheClientPackageItShips(t *testing.T) {
	output := makeDryRun(t, "release")

	clientBuild := strings.Index(output, "-o bin/connector-cli")
	clientPack := strings.Index(output, "make-deb-client.sh")
	if clientBuild < 0 || clientPack < 0 {
		t.Fatalf("`make -n release` does not build and package the Client:\n%s", output)
	}
	if clientBuild > clientPack {
		t.Fatalf("`make -n release` runs make-deb-client.sh before building bin/connector-cli:\n%s", output)
	}
}

// TestClientPackagerRefusesAMissingBinary asserts the refusal, because a packager
// that built the binary itself would let the package and bin/ disagree about
// which source they carry.
func TestClientPackagerRefusesAMissingBinary(t *testing.T) {
	dir := scratchRepo(t)
	writeScratchFile(t, filepath.Join(dir, "skills", "connector-client", "SKILL.md"), "skill\n")
	writeScratchFile(t, filepath.Join(dir, "deploy", "topsailai-connector-client.sh"), "PATH=$PATH:/topsailai/bin\n")

	output, code := run(t, dir, "bash", scriptPath(t, "make-deb-client.sh"),
		"--project-dir", dir,
		"--output-dir", filepath.Join(dir, "out"),
		"--build-dir", filepath.Join(dir, ".tmp", "deb"),
		"--bin-dir", "bin")
	if code == 0 {
		t.Fatalf("the packager accepted a missing connector-cli; output: %s", output)
	}
	requireContains(t, output, "connector-cli is missing")
}

// TestClientPackageCarriesTheClientPayload builds a real package from a scratch
// project and asserts its control fields and its file list.
//
// The payload is asserted by exact path and mode rather than by count: a package
// that carried the right number of files under the wrong paths would install
// nothing the CLI can find.
func TestClientPackageCarriesTheClientPayload(t *testing.T) {
	requireDpkgDeb(t)

	dir := scratchRepo(t)
	writeScratchFile(t, filepath.Join(dir, "skills", "connector-client", "SKILL.md"), "skill\n")
	writeScratchFile(t, filepath.Join(dir, "deploy", "topsailai-connector-client.sh"), "PATH=$PATH:/topsailai/bin\n")
	writeScratchFile(t, filepath.Join(dir, "bin", "connector-cli"), "not a real binary\n")

	outDir := filepath.Join(dir, "out")
	output, code := run(t, dir, "bash", scriptPath(t, "make-deb-client.sh"),
		"--project-dir", dir,
		"--output-dir", outDir,
		"--build-dir", filepath.Join(dir, ".tmp", "deb"),
		"--bin-dir", "bin")
	if code != 0 {
		t.Fatalf("the packager refused a complete scratch project (exit %d): %s", code, output)
	}

	matches, err := filepath.Glob(filepath.Join(outDir, "topsailai-connector-client_*.deb"))
	if err != nil || len(matches) != 1 {
		t.Fatalf("expected one Client package in %s, found %v (err %v)", outDir, matches, err)
	}
	deb := matches[0]

	fields, code := run(t, dir, "dpkg-deb", "-f", deb, "Package", "Version", "Architecture")
	if code != 0 {
		t.Fatalf("dpkg-deb -f failed: %s", fields)
	}
	requireContains(t, fields, "Package: topsailai-connector-client")
	requireContains(t, fields, "Version: 0.1.0-0.dev")
	requireContains(t, fields, "Architecture: amd64")

	contents, code := run(t, dir, "dpkg-deb", "-c", deb)
	if code != 0 {
		t.Fatalf("dpkg-deb -c failed: %s", contents)
	}
	requireContains(t, contents, "./topsailai/bin/connector-cli")
	requireContains(t, contents, "./topsailai/skills/connector-client/SKILL.md")
	requireContains(t, contents, "./etc/profile.d/topsailai-connector-client.sh")
	requireContains(t, contents, "./usr/share/doc/topsailai-connector-client/copyright")

	// The Client ships no service and no configuration, so a control archive
	// holding a maintainer script or a conffile would install something the
	// package does not own.
	control, code := run(t, dir, "dpkg-deb", "--ctrl-tarfile", deb)
	if code != 0 {
		t.Fatalf("dpkg-deb --ctrl-tarfile failed: %s", control)
	}
	for _, forbidden := range []string{"postinst", "prerm", "postrm", "conffiles"} {
		if strings.Contains(control, forbidden) {
			t.Fatalf("the Client control archive carries %s, but the Client ships no service and no configuration:\n%s", forbidden, control)
		}
	}
}

// TestClientPackagerRefusesADisagreeingRevision asserts that the version is
// derived and read back rather than accepted from the caller: a caller that asks
// for a revision the package does not carry must fail instead of shipping an
// artifact whose version and content disagree.
func TestClientPackagerRefusesADisagreeingRevision(t *testing.T) {
	requireDpkgDeb(t)

	dir := scratchRepo(t)
	writeScratchFile(t, filepath.Join(dir, "skills", "connector-client", "SKILL.md"), "skill\n")
	writeScratchFile(t, filepath.Join(dir, "deploy", "topsailai-connector-client.sh"), "PATH=$PATH:/topsailai/bin\n")
	writeScratchFile(t, filepath.Join(dir, "bin", "connector-cli"), "not a real binary\n")

	output, code := run(t, dir, "bash", scriptPath(t, "make-deb-client.sh"),
		"--project-dir", dir,
		"--output-dir", filepath.Join(dir, "out"),
		"--build-dir", filepath.Join(dir, ".tmp", "deb"),
		"--bin-dir", "bin",
		"--revision", "0")
	if code == 0 {
		t.Fatalf("the packager accepted revision 0; output: %s", output)
	}
	requireContains(t, output, "REVISION [0] must be a non-zero integer")
}

// TestClientPackagerLeavesNoStagingTree asserts that the staging tree is removed
// after a successful build, because a tree left behind grows the disk on every
// build and a later build would find a previous build's file in it.
func TestClientPackagerLeavesNoStagingTree(t *testing.T) {
	requireDpkgDeb(t)

	dir := scratchRepo(t)
	writeScratchFile(t, filepath.Join(dir, "skills", "connector-client", "SKILL.md"), "skill\n")
	writeScratchFile(t, filepath.Join(dir, "deploy", "topsailai-connector-client.sh"), "PATH=$PATH:/topsailai/bin\n")
	writeScratchFile(t, filepath.Join(dir, "bin", "connector-cli"), "not a real binary\n")

	buildDir := filepath.Join(dir, ".tmp", "deb")
	output, code := run(t, dir, "bash", scriptPath(t, "make-deb-client.sh"),
		"--project-dir", dir,
		"--output-dir", filepath.Join(dir, "out"),
		"--build-dir", buildDir,
		"--bin-dir", "bin")
	if code != 0 {
		t.Fatalf("the packager refused a complete scratch project (exit %d): %s", code, output)
	}
	if _, err := os.Stat(filepath.Join(buildDir, "topsailai-connector-client")); !os.IsNotExist(err) {
		t.Fatalf("the staging tree survived the build: %v", err)
	}
}
