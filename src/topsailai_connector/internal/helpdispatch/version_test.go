package helpdispatch

import (
	"strings"
	"testing"
)

// TestVersionPrefersTheInjectedValue checks the linker seam.
//
// The value is set here rather than through -ldflags because a test binary is built by
// `go test`, which does not run the Makefile. What this test proves is the precedence:
// when the linker stamped a version, that value is what the program reports. The
// end-to-end half — that the Makefile actually passes the flag — is proved by
// tests/version/binary_version_test.go, which builds a real binary and reads its
// output. Neither test alone is enough: this one would pass with a Makefile that never
// passes the flag, and that one would pass with a Version that ignored the value.
func TestVersionPrefersTheInjectedValue(t *testing.T) {
	original := injectedVersion
	t.Cleanup(func() { injectedVersion = original })

	injectedVersion = "9.9.9"
	line := Version("prog")

	if !strings.HasPrefix(line, "prog 9.9.9") {
		t.Fatalf("Version = %q, want it to start with %q", line, "prog 9.9.9")
	}
	if strings.Contains(line, "devel") {
		t.Errorf("Version = %q, want no devel placeholder when a version was injected", line)
	}
}

// TestVersionFallsBackToTheBuildInformation checks that an unstamped binary still
// reports something truthful.
//
// A plain `go build` passes no linker flag, and a program that printed an empty string
// there would be worse than one printing a placeholder: an operator would see a version
// line with nothing after the program name and have no way to tell a missing stamp from
// a broken build.
func TestVersionFallsBackToTheBuildInformation(t *testing.T) {
	original := injectedVersion
	t.Cleanup(func() { injectedVersion = original })

	injectedVersion = ""
	line := Version("prog")

	if !strings.HasPrefix(line, "prog ") {
		t.Fatalf("Version = %q, want it to start with the program name", line)
	}
	// A test binary is built from a working tree, so the build information reports
	// "(devel)" and the fallback must produce the placeholder rather than an empty
	// value. Asserting the exact placeholder would tie this test to the toolchain's
	// spelling; asserting that something follows the program name is the property that
	// matters.
	remainder := strings.TrimSpace(strings.TrimPrefix(line, "prog "))
	if remainder == "" {
		t.Fatalf("Version = %q, want a non-empty version after the program name", line)
	}
}

// TestVersionAppendsTheRevisionOnce checks that the commit is printed once.
//
// The injected value is the base version and carries no commit, so the revision suffix
// is the only place a commit appears. A future change that injected a value already
// ending in a commit would print it twice, and this test is what notices.
func TestVersionAppendsTheRevisionOnce(t *testing.T) {
	original := injectedVersion
	t.Cleanup(func() { injectedVersion = original })

	injectedVersion = "9.9.9"
	line := Version("prog")

	if count := strings.Count(line, "("); count > 1 {
		t.Errorf("Version = %q, want at most one parenthesised revision, found %d", line, count)
	}
	if strings.Count(line, "\n") != 1 || !strings.HasSuffix(line, "\n") {
		t.Errorf("Version = %q, want exactly one trailing newline", line)
	}
}
