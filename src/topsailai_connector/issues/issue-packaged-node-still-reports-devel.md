---
maintainer: AI
author: DawsonLin
severity: medium
status: resolved
created: 2026-12-12
resolved: 2026-12-13
---

# A packaged node still reports `devel`

## Symptom

`make build` stamps the product version into all three binaries, so
`connector-node --version` prints `connector-node 0.1.0` followed by the build
metadata block.

A node built by `packaging/build-package.sh` did not. That script composes its own
`-ldflags` for the embedded build and passed nothing for the version, so the binary
fell back to `debug.ReadBuildInfo()` and printed:

```
connector-node devel (827b4697465e)
```

The packaged node is the artifact an operator actually deploys, so the one binary
that most needs to identify itself was the one still outside the contract.

## Cause

`packaging/build-package.sh` has two build sites for `connector-node`:

- the embedded build, which passes `-ldflags "$LDFLAGS"` where `LDFLAGS` is
  assembled from `embedded.ServerURL`, `PolicyBase64`, `TunnelToken`, `NodeID`,
  `Credential` and `Stateless`;
- the plain build, which passed no `-ldflags` at all.

Neither included `topsailai_connector/internal/helpdispatch.injectedVersion`, and
the script did not read the Makefile's `VERSION_LDFLAGS`.

## Why it matters

The version contract's purpose is that one string means one thing across the
product. A release can be tagged and its bundle deployed while the node inside it
reports `devel`, and the operator cannot tell which build they are running. This
is the same class as the original binary-version defect, surviving in the one path
that produces deployable artifacts.

## Fix

`PACKAGE_VERSION` and `PACKAGE_BUILD_DATE` arrive from the Makefile's `package`
target, which is the single place a caller looks for the knobs, and a
`version_ldflags` helper appends them to both build sites. The value is the base
product version, never the development or release version, because the revision
belongs to packaging and is never injected into a binary; the commit already
arrives through `vcs.revision`.

A caller that runs the script directly without the Makefile gets an unstamped
binary reporting `0.0.0-unpackaged`, which is truthful, rather than a build that
fails for a reason unrelated to packaging.

## Verification

Both directions were run with the real script, with artifacts under `/tmp`:

- with `PACKAGE_VERSION=0.1.0 PACKAGE_BUILD_DATE=2026-12-13T17:30:00Z`, the
  packaged node printed `connector-node 0.1.0` and the recorded commit;
- with both unset, the same script printed `connector-node 0.0.0-unpackaged`.

The second run is what proves the flags are the cause rather than something else
in the environment.

## Detection gap

`tests/version` builds through the Makefile, so it proves the Makefile path and
nothing about the packaging path. No test builds a bundle and reads the node's
`--version`. The gap is invisible because the suite exercises the path that was
already fixed.

## Scope note

Found while fixing the binary version defect, whose boundary was `internal/`,
`cmd/`, `Makefile`, `tests/` and `docs/`. `packaging/` was excluded then, so this
was recorded rather than folded into that change. The follow-up task widened the
boundary to include `packaging/`.
