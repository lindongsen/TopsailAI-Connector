package helpdispatch

import (
	"encoding/json"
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
// The injected value is the base version and carries no commit, and the commit is a
// field of its own rather than a suffix on the version line. A future change that
// injected a value already ending in a commit, or that appended the revision to the
// version line as well as reporting it as a field, would print it twice, and this test
// is what notices.
func TestVersionAppendsTheRevisionOnce(t *testing.T) {
	original := injectedVersion
	t.Cleanup(func() { injectedVersion = original })

	injectedVersion = "9.9.9"
	block := Version("prog")

	if count := strings.Count(block, "("); count > 1 {
		t.Errorf("Version = %q, want at most one parenthesised revision, found %d", block, count)
	}
	// The block is several lines by contract, so the shape check is that it ends with
	// exactly one newline rather than that it is one line. A trailing blank line would
	// break a caller that reads the block into a fixed number of fields.
	if !strings.HasSuffix(block, "\n") || strings.HasSuffix(block, "\n\n") {
		t.Errorf("Version = %q, want exactly one trailing newline", block)
	}
	// The commit is reported once, in its own field, and never repeated on the first
	// line: the first line is `component version` so `awk 'NR==1{print $2}'` reads the
	// version and nothing else.
	firstLine := strings.SplitN(block, "\n", 2)[0]
	if strings.Count(firstLine, " ") != 1 {
		t.Errorf("first line = %q, want exactly `component version`", firstLine)
	}
}

// TestVersionJSONIsOneObjectOnOneLine checks the shape the contract fixes.
//
// The JSON form is the stable contract for scripts, so its shape is not cosmetic: it is
// a single line so `grep`, `cut` and `jq -r` all work, and it replaces the human block
// rather than following it. A version query that printed the block and then the object
// would parse as neither.
//
// This test exists because the binary suite was the only thing checking the JSON shape.
// Measured 2026-12-13: breaking VersionJSON to emit the object twice left the unit suite
// green and only the slower binary suite went red, so a defect in this function could
// reach a commit through the fast path.
func TestVersionJSONIsOneObjectOnOneLine(t *testing.T) {
	original := injectedVersion
	t.Cleanup(func() { injectedVersion = original })
	injectedVersion = "9.9.9"

	printed := VersionJSON("prog")

	if !strings.HasSuffix(printed, "\n") {
		t.Fatalf("VersionJSON = %q, want a trailing newline", printed)
	}
	if strings.HasSuffix(printed, "\n\n") {
		t.Errorf("VersionJSON = %q, want exactly one trailing newline", printed)
	}
	if count := strings.Count(printed, "\n"); count != 1 {
		t.Fatalf("VersionJSON = %q, want exactly one line, found %d newlines", printed, count)
	}

	var payload map[string]any
	if err := json.Unmarshal([]byte(printed), &payload); err != nil {
		t.Fatalf("VersionJSON is not one JSON object: %v: %q", err, printed)
	}
	if len(payload) != 9 {
		t.Errorf("VersionJSON has %d keys, want the 9 the contract names: %v", len(payload), payload)
	}
}

// TestVersionJSONCarriesEveryContractKey checks the key set and the two value rules.
//
// The keys are the contract, not a convenience: a consumer reads `treeState` to know
// whether the running bytes match HEAD and `toolchain` to know which compiler produced
// them. `toolchain` never repeats the platform in JSON, because `os` and `arch` are
// separate keys and one fact must not have two homes.
func TestVersionJSONCarriesEveryContractKey(t *testing.T) {
	original := injectedVersion
	t.Cleanup(func() { injectedVersion = original })
	injectedVersion = "9.9.9"

	var payload map[string]any
	if err := json.Unmarshal([]byte(VersionJSON("prog")), &payload); err != nil {
		t.Fatalf("VersionJSON is not one JSON object: %v", err)
	}

	for _, key := range []string{"component", "version", "commit", "treeState", "buildDate", "toolchain", "compiler", "os", "arch"} {
		if _, present := payload[key]; !present {
			t.Errorf("VersionJSON has no %q key: %v", key, payload)
		}
	}
	if payload["component"] != "prog" {
		t.Errorf("component = %v, want prog", payload["component"])
	}
	if payload["version"] != "9.9.9" {
		t.Errorf("version = %v, want the injected value", payload["version"])
	}
	if toolchain, ok := payload["toolchain"].(string); ok && strings.Contains(toolchain, "/") {
		t.Errorf("toolchain = %q, want no platform: os and arch are separate keys", toolchain)
	}
}

// TestVersionJSONUsesTheDeliberatePlaceholders checks the absent-value spellings.
//
// 0.0.0-unpackaged is not a plausible release number, so a local build cannot be
// mistaken for a shipped one, and unknown is distinct from an empty string, so a
// consumer can tell "not injected" from "injected but blank".
func TestVersionJSONUsesTheDeliberatePlaceholders(t *testing.T) {
	originalVersion, originalDate := injectedVersion, injectedBuildDate
	t.Cleanup(func() {
		injectedVersion = originalVersion
		injectedBuildDate = originalDate
	})
	injectedVersion = ""
	injectedBuildDate = ""

	var payload map[string]any
	if err := json.Unmarshal([]byte(VersionJSON("prog")), &payload); err != nil {
		t.Fatalf("VersionJSON is not one JSON object: %v", err)
	}
	if payload["version"] != "0.0.0-unpackaged" {
		t.Errorf("version = %v, want 0.0.0-unpackaged when nothing was injected", payload["version"])
	}
	if payload["buildDate"] != "unknown" {
		t.Errorf("buildDate = %v, want unknown when nothing was injected", payload["buildDate"])
	}
}

// TestVersionJSONReportsTheInjectedBuildDate checks the second linker seam.
//
// The toolchain records vcs.time, which is the commit's own time, so two builds of one
// commit would report the same instant. The build time has to be injected, and this test
// is what notices if the field stops reading the injected value.
func TestVersionJSONReportsTheInjectedBuildDate(t *testing.T) {
	original := injectedBuildDate
	t.Cleanup(func() { injectedBuildDate = original })
	injectedBuildDate = "2026-12-11T04:46:00Z"

	var payload map[string]any
	if err := json.Unmarshal([]byte(VersionJSON("prog")), &payload); err != nil {
		t.Fatalf("VersionJSON is not one JSON object: %v", err)
	}
	if payload["buildDate"] != "2026-12-11T04:46:00Z" {
		t.Errorf("buildDate = %v, want the injected value", payload["buildDate"])
	}
}

// TestVersionBlockCarriesTheSameFactsAsTheJSON checks the two forms cannot disagree.
//
// The human block and the JSON object read one source, so a fact present in one must be
// present in the other. A binary that wired only one form would report the sentinel in
// one and the placeholder in the other, and an operator comparing a pasted block with a
// script's output would see two different builds.
func TestVersionBlockCarriesTheSameFactsAsTheJSON(t *testing.T) {
	originalVersion, originalDate := injectedVersion, injectedBuildDate
	t.Cleanup(func() {
		injectedVersion = originalVersion
		injectedBuildDate = originalDate
	})
	injectedVersion = "9.9.9"
	injectedBuildDate = "2026-12-11T04:46:00Z"

	block := Version("prog")
	var payload map[string]any
	if err := json.Unmarshal([]byte(VersionJSON("prog")), &payload); err != nil {
		t.Fatalf("VersionJSON is not one JSON object: %v", err)
	}

	for _, fact := range []string{"commit:", "treeState:", "buildDate:", "toolchain:", "compiler:"} {
		if !strings.Contains(block, fact) {
			t.Errorf("Version block has no %q line: %q", fact, block)
		}
	}
	if !strings.Contains(block, "buildDate: 2026-12-11T04:46:00Z") {
		t.Errorf("Version block does not carry the injected build date: %q", block)
	}
	// The platform belongs only in the human-readable line, so the block must carry it
	// while the JSON must not repeat it inside toolchain.
	if !strings.Contains(block, "/") {
		t.Errorf("Version block has no platform: %q", block)
	}
	if toolchain, ok := payload["toolchain"].(string); ok && strings.Contains(toolchain, "/") {
		t.Errorf("toolchain = %q, want no platform in JSON", toolchain)
	}
}
