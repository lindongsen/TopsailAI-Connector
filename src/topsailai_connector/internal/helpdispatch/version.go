package helpdispatch

import (
	"fmt"
	"runtime/debug"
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
// 0.1.0-0.dev<time>.<commit> would carry a second copy of the commit that the revision
// suffix below already prints.
//
// It is empty in a plain `go build`, and Version then falls back to the build
// information, so a binary nobody stamped still reports something truthful instead of
// an empty string.
var injectedVersion string

// Version returns the one-line version text for a program.
//
// The value comes from the linker when the build stamped one, and from the build
// information otherwise, so it describes the binary that is running rather than a
// hand-maintained constant that drifts from the build the first time someone forgets
// to bump it.
//
// The revision is appended when the build recorded one, truncated to twelve characters
// because a full hash is noise in a line a person reads. It is appended in both cases:
// the injected value is the base version and carries no commit, so the two never
// repeat each other. The toolchain records the revision independently of any linker
// flag, so it is read from the build settings rather than passed in.
//
// It lives here rather than in each binary because three copies of one format drift
// apart, and the drift shows up as two binaries reporting the same build differently.
// The CLI used to carry its own copy of this function; it now calls this one.
func Version(program string) string {
	version := "(unknown)"
	revision := ""

	if info, ok := debug.ReadBuildInfo(); ok {
		if info.Main.Version != "" && info.Main.Version != "(devel)" {
			version = info.Main.Version
		} else {
			version = "devel"
		}
		for _, setting := range info.Settings {
			if setting.Key == "vcs.revision" && setting.Value != "" {
				revision = setting.Value
				if len(revision) > 12 {
					revision = revision[:12]
				}
				break
			}
		}
	}

	// The injected value wins over the build information, because the build information
	// answers "which module version is this", which is "(devel)" for every working-tree
	// build, and the injected value answers "which product version is this".
	if injectedVersion != "" {
		version = injectedVersion
	}

	// A build with no recorded revision, such as one made outside a git checkout,
	// prints the version alone rather than a dangling pair of parentheses.
	if revision != "" {
		version += " (" + revision + ")"
	}
	return fmt.Sprintf("%s %s\n", program, version)
}
