---
maintainer: AI
author: DawsonLin
severity: medium
status: open
created: 2026-12-12
---

# The binaries cannot report the product version

## Symptom

The version contract makes `VERSION` the single source of truth, and `make version`
prints it correctly:

```
product version: 0.1.0
dev version:     0.1.0-0.dev20261204182357.bad9dc8
release version: 0.1.0-1
```

The binaries do not. A build of the current tree reports:

```
$ connector-cli --version
connector-cli devel (069bc2bd5949)
```

`devel` is not a version. An operator holding a binary cannot tell whether it is
`0.1.0`, a development build of `0.1.0`, or a build of some other tree entirely,
and cannot compare it with the `VERSION` file or with a release tag.

## Cause

`internal/helpdispatch/version.go` reads `debug.ReadBuildInfo()`:

```go
if info.Main.Version != "" && info.Main.Version != "(devel)" {
    version = info.Main.Version
} else {
    version = "devel"
}
```

`Main.Version` is populated by the module system for a binary installed from a
module proxy. For a binary built from a working tree it is `(devel)`, and it is
**not** settable through `-ldflags -X`: the linker can set a string variable, but
`Main.Version` is a field of a struct the runtime fills in, not a package-level
variable. There is therefore no linker seam in the current code.

The revision half of the line does work, because `vcs.revision` is a build setting
that the toolchain records automatically. That is why the output carries a commit
but no version.

## Why it matters

The contract's purpose is that one string means one thing across the product. The
Connector now derives that string correctly and stamps it on the image, but the
three binaries — the artifacts an operator actually runs — are outside the
contract. A release can be tagged, packaged and deployed while every binary in it
still says `devel`, and nothing in the pipeline would notice.

This is the same class as the packaging summary that contradicted itself: a
printed claim that no check compares with a measurement.

## Fix

Add a linker seam and have `Version` prefer it:

1. Declare a package-level variable in `helpdispatch`, for example
   `var injectedVersion string`, settable with
   `-ldflags "-X .../internal/helpdispatch.injectedVersion=$(DEV_VERSION)"`.
2. In `Version`, use `injectedVersion` when it is non-empty, and fall back to
   `debug.ReadBuildInfo()` otherwise, so a plain `go build` still reports
   something truthful.
3. Pass the value from the Makefile's `build` target, using the already-derived
   `DEV_VERSION`, and from `release` using `RELEASE_VERSION`.
4. Add a test that builds a binary with the flag and asserts the printed version
   equals the derived value, so the seam cannot silently stop being wired.

The revision suffix must not be duplicated: `DEV_VERSION` already ends with the
short commit, so the `vcs.revision` suffix should be suppressed when the injected
value is used.

## Detection gap

No test reads a binary's `--version` output. The version suite tests the
derivation scripts and the image labels, and the unit tests cover `helpdispatch`
with whatever `debug.ReadBuildInfo()` returns in a test binary, which is always
`(devel)`. A binary that reports `devel` therefore passes every check, and the
gap is invisible precisely because the test environment produces the same
placeholder as the defect.

## Scope note

This was found while implementing the version contract, whose boundary excluded
`internal/` and `cmd/`. The fix touches product code, so it is recorded here
rather than folded into that change.
