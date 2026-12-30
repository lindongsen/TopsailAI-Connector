---
maintainer: AI
author: DawsonLin
status: done
severity: medium
created: 2026-12-30
platform: all
---

# The release guard test still asserts the contract the guard no longer has

## Symptom

`make check` fails at `test-version` on a repository whose release conditions all
hold:

```
--- FAIL: TestGuardRefusesAnExistingTag (0.11s)
    release_guard_test.go:142: the guard accepted an existing tag; output:
    release-guard: tag [v0.1.0] already points at HEAD [9bee22fc...];
    release is idempotent, skipping
FAIL    topsailai_connector/tests/version  6.588s
make: *** [Makefile:438: test-version] Error 1
```

The guard did the right thing. The test expected the wrong thing.

## Root cause

`scripts/release-guard.sh` gained an idempotent branch in `d74095e` "release: add
idempotent release logic to skip when tag points at HEAD". When the tag for the
version already exists and names HEAD, the release is finished, so the guard prints
`already points at HEAD ... idempotent, skipping` and exits `0`.

`TestGuardRefusesAnExistingTag` was written against the earlier contract, where any
existing tag was a refusal. It creates a scratch repository whose `VERSION` is
`0.1.0` at HEAD, tags `v0.1.0`, and then asserts a non-zero exit and the text
`already exists`. The scratch repository puts the tag exactly at HEAD, so the guard
takes the new idempotent branch and the assertion fails.

The detection gap is that the guard's behaviour changed without the test changing
with it, and nothing between the two runs both. `make check` is the only place the
pair is exercised together, so the drift survived every commit in between and
surfaced only when an unrelated change ran the full gate.

## Fix

The test now covers both halves of the branch the guard actually has:

- `TestGuardSkipsAReleaseAlreadyDoneAtHead` — the tag exists at HEAD, so the guard
  exits `0` and says `already points at HEAD` and `idempotent`.
- `TestGuardRefusesATagThatNamesAnotherCommit` — a second commit moves HEAD away
  from the tag, so the guard refuses, says `a tag is never moved` and names the
  remedy `REVISION=2`.

The guard script is unchanged. Its behaviour was correct; only the assertion was
stale.

## Evidence

```
$ go test -count=1 -tags version ./tests/version/...
ok      topsailai_connector/tests/version  8.015s
```

## Prevention rule

When a script's exit contract changes, the test that pins that contract changes in
the same commit. A guard that starts succeeding where it used to fail is a
behaviour change, and the test is the only place that records which behaviour was
intended.