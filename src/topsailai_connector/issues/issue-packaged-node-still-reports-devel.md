---
maintainer: AI
author: DawsonLin
severity: medium
status: open
created: 2026-12-12
---

# A packaged node still reports `devel`

## Symptom

`make build` now stamps the product version into all three binaries, so
`connector-node --version` prints `connector-node 0.1.0 (827b4697465e)`.

A node built by `packaging/build-package.sh` does not. That script composes its own
`-ldflags` for the embedded build and passes nothing for the version, so the
binary falls back to `debug.ReadBuildInfo()` and prints:

```
connector-node devel (827b4697465e)
```

The packaged node is the artifact an operator actually deploys, so the one binary
that most needs to identify itself is the one still outside the contract.

## Cause

`packaging/build-package.sh` has two build sites for `connector-node`:

- line 537, the embedded build, which passes `-ldflags "$LDFLAGS"` where `LDFLAGS`
  is assembled at lines 521-534 from `embedded.ServerURL`, `PolicyBase64`,
  `TunnelToken`, `NodeID`, `Credential` and `Stateless`;
- line 544, the plain build, which passes no `-ldflags` at all.

Neither includes `topsailai_connector/internal/helpdispatch.injectedVersion`, and
the script does not read the Makefile's `VERSION_LDFLAGS`.

## Why it matters

The version contract's purpose is that one string means one thing across the
product. A release can be tagged and its bundle deployed while the node inside it
reports `devel`, and the operator cannot tell which build they are running. This
is the same class as the original binary-version defect, surviving in the one path
that produces deployable artifacts.

## Fix

Pass the base product version from `VERSION` into both build sites, as the
Makefile does. The value is the base version, never the development or release
version, because the revision belongs to packaging and is never injected into a
binary; the commit already arrives through `vcs.revision`.

The script should read `VERSION` rather than duplicate the derivation, and the
plain build at line 544 needs the flag too, not only the embedded one.

## Detection gap

`tests/version` builds through the Makefile, so it proves the Makefile path and
nothing about the packaging path. No test builds a bundle and reads the node's
`--version`. The gap is invisible because the suite exercises the path that was
already fixed.

## Scope note

Found while fixing the binary version defect, whose boundary was `internal/`,
`cmd/`, `Makefile`, `tests/` and `docs/`. `packaging/` was excluded, so this is
recorded rather than folded into that change.
