package helpdispatch

import (
	"encoding/json"
	"fmt"
	"runtime"
	"runtime/debug"
	"strings"
)

// injectedVersion is the product version stamped into the binary by the linker.
//
// It exists because the module build information cannot carry the product version.
// debug.ReadBuildInfo reports Main.Version, which the module system fills in for a
// binary installed from a module proxy; for a binary built from a working tree it is
// "(devel)", and it is a field of a struct the runtime populates rather than a
// package-level variable, so `-ldflags -X` cannot reach it. Without this variable the
// three binaries of a release report "devel" while VERSION says 0.1.0, and an operator
// holding a binary cannot tell which build it is.
//
// The value is the base product version, for example 0.1.0, and never the development
// stamp or the packaging revision. Those are artifact metadata: a binary claiming
// 0.1.0-1 would name a version no release ever had, and one claiming
// 0.1.0-0.dev<time>.<commit> would carry a second copy of the commit that the commit
// field already reports.
//
// It is empty in a plain `go build`, and the version is then reported as
// 0.0.0-unpackaged, which is not a plausible release number, so a local build cannot be
// mistaken for a shipped one.
var injectedVersion string

// injectedBuildDate is the moment the binary was built, stamped by the linker.
//
// The toolchain records vcs.time, which is the commit's own time, not the build time.
// A version query answers "which bytes am I running", and two builds of one commit are
// different bytes, so the build time is the fact worth reporting and it has to be
// injected. The value is RFC3339 in UTC, for example 2026-12-11T04:46:00Z.
//
// It is empty in a plain `go build`, and the field is then reported as unknown, which a
// consumer can tell apart from an empty string.
var injectedBuildDate string

// The two deliberate placeholders for a value the build did not record.
//
// 0.0.0-unpackaged is not a plausible release number, so a local build cannot be
// mistaken for a shipped version. unknown is distinct from a real hash and from an
// empty string, so a consumer can tell "not injected" from "injected but blank".
const (
	unpackagedVersion = "0.0.0-unpackaged"
	unknownValue      = "unknown"
)

// buildInfo is every fact a version query reports.
//
// It is a struct rather than a map because the JSON field order is part of the
// contract: a map would encode in an unspecified order, and a consumer diffing two
// outputs would see noise.
type buildInfo struct {
	component string
	version   string
	commit    string
	treeState string
	buildDate string
	toolchain string
	compiler  string
	goos      string
	goarch    string
}

// currentBuildInfo collects the facts about the running binary.
//
// The toolchain, the compiler, the operating system and the architecture come from the
// runtime, so they are always known. The version and the build date come from the
// linker. The commit and the tree state come from the build settings, which the
// toolchain records on its own whenever the build ran inside a checkout.
func currentBuildInfo(program string) buildInfo {
	info := buildInfo{
		component: program,
		version:   unpackagedVersion,
		commit:    unknownValue,
		treeState: unknownValue,
		buildDate: unknownValue,
		toolchain: runtime.Version(),
		compiler:  runtime.Compiler,
		goos:      runtime.GOOS,
		goarch:    runtime.GOARCH,
	}
	if info.toolchain == "" {
		info.toolchain = unknownValue
	}
	if info.compiler == "" {
		info.compiler = unknownValue
	}
	if injectedVersion != "" {
		info.version = injectedVersion
	}
	if injectedBuildDate != "" {
		info.buildDate = injectedBuildDate
	}

	if build, ok := debug.ReadBuildInfo(); ok {
		for _, setting := range build.Settings {
			switch setting.Key {
			case "vcs.revision":
				// The full hash, never truncated. The contract keeps commit a pure hash
				// that `git cat-file -t` accepts, and this repository uses SHA-256
				// objects, so the length is 64 here and 40 in a SHA-1 repository. The
				// value is reported as recorded rather than assumed to be one length.
				if setting.Value != "" {
					info.commit = setting.Value
				}
			case "vcs.modified":
				// A dirty tree is a field, never a `<hash>-dirty` suffix. The suffix
				// form would force every consumer to perform string surgery to read the
				// hash, and would point an investigation at source that does not match
				// the running bytes.
				switch setting.Value {
				case "true":
					info.treeState = "dirty"
				case "false":
					info.treeState = "clean"
				}
			}
		}
	}
	return info
}

// Version returns the human-readable version block for a program.
//
// The first line carries the component name and the version, because the two most
// common machine uses are `head -1` and `awk 'NR==1{print $2}'`. A layout that put the
// version last would force every caller into `tail -1` or a `grep`, which breaks when
// the detail lines change. The component name is required, because in a multi-binary
// product an operator who receives a pasted block must be able to tell which program
// produced it.
//
// The detail lines follow the rustc -vV precedent: an operator diagnosing a build needs
// the commit, the tree state, the build time and the toolchain without piping through a
// parser. Labels are padded so every value starts in the same column; the longest label
// fixes that column, so adding a longer label later requires re-padding every line
// rather than only the new one.
//
// It lives here rather than in each binary because three copies of one format drift
// apart, and the drift shows up as two binaries reporting the same build differently.
func Version(program string) string {
	info := currentBuildInfo(program)

	var builder strings.Builder
	fmt.Fprintf(&builder, "%s %s\n", info.component, info.version)
	writeVersionField(&builder, "commit", info.commit)
	writeVersionField(&builder, "treeState", info.treeState)
	writeVersionField(&builder, "buildDate", info.buildDate)
	// The platform belongs only in the human-readable line. JSON carries os and arch as
	// separate keys, so repeating them inside toolchain would give one fact two homes.
	writeVersionField(&builder, "toolchain", info.toolchain+" "+info.goos+"/"+info.goarch)
	writeVersionField(&builder, "compiler", info.compiler)
	return builder.String()
}

// writeVersionField writes one padded detail line.
//
// The width is the longest label plus its colon, so every value starts in the same
// column. A hardcoded width would silently misalign the block the first time a longer
// label was added.
func writeVersionField(builder *strings.Builder, label, value string) {
	fmt.Fprintf(builder, "  %-*s %s\n", versionLabelWidth, label+":", value)
}

// versionLabelWidth is the column every value starts in.
//
// It is the length of the longest label plus its colon. treeState and buildDate are both
// ten characters with the colon, so the value column is eleven.
const versionLabelWidth = len("treeState:")

// versionJSON is the stable contract for scripts.
//
// The field order is fixed by declaring a struct rather than a map, and the keys are the
// ones the version contract names. toolchain never repeats the platform: os and arch are
// separate keys, so `go1.25.14 linux/amd64` belongs only in the human-readable line.
type versionJSON struct {
	Component string `json:"component"`
	Version   string `json:"version"`
	Commit    string `json:"commit"`
	TreeState string `json:"treeState"`
	BuildDate string `json:"buildDate"`
	Toolchain string `json:"toolchain"`
	Compiler  string `json:"compiler"`
	OS        string `json:"os"`
	Arch      string `json:"arch"`
}

// VersionJSON returns the one-line JSON version object for a program.
//
// It is a single line so `grep`, `cut` and `jq -r` all work, and it replaces the
// human-readable output rather than appending to it: a caller that asked for JSON wants
// one parseable object, and a block followed by an object is neither.
func VersionJSON(program string) string {
	info := currentBuildInfo(program)
	payload := versionJSON{
		Component: info.component,
		Version:   info.version,
		Commit:    info.commit,
		TreeState: info.treeState,
		BuildDate: info.buildDate,
		Toolchain: info.toolchain,
		Compiler:  info.compiler,
		OS:        info.goos,
		Arch:      info.goarch,
	}

	encoded, err := json.Marshal(payload)
	if err != nil {
		// A struct of strings cannot fail to encode, so this branch is unreachable
		// today. It exists because silently ignoring the error would hide a future
		// field whose type can fail, and a version query that printed nothing would be
		// worse than one that printed the human-readable form.
		return Version(program)
	}
	return string(encoded) + "\n"
}
