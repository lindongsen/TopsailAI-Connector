---
maintainer: AI
author: DawsonLin
status: fixed
severity: medium
created: 2026-12-31
fixed: 2026-12-31
---

# `node detail` is refused outright by a Node built before `node.detail`

## Symptom

`GET /v1/nodes/{node_id}/detail` forwards a `node.detail` question to the Node and
relays the Node's refusal as a whole. A Node whose binary predates the
`node.detail` operation answers `unsupported_operation`, so the caller receives no
detail at all — not even the registration half the Server already holds.

Measured on gd-dev against the two live Nodes after the Server was upgraded to
`0.1.2-0.dev20261230234236.90d281e`:

```
connector-server cli ... node detail --node-id node_4m2iauzwltha36lezdh4hywcae
  -> connector-server cli: unsupported_operation: the operation is not supported in this version
     exit 1
```

The Server log shows the refusal came from the Node, not from the Server:

```
level=WARN msg="connector-server refused a request" code=unsupported_operation
  reason="the node refused the detail"
```

Both live Nodes (`node_4m2iauzwltha36lezdh4hywcae`, `node_5ihvbqsmf4aebf6ms6xoo745jy`)
advertise `operations="[file.read file.list file.stat command.exec]"` in `hello`,
which is the pre-`node.detail` vocabulary.

## Cause

`node.detail` is a new operation in the wire vocabulary. A Node that does not know
it answers `unsupported_operation` through the same path an unimplemented
operation takes (`Authority.AuthorizeOperation`), and the Server relays that code
unchanged because it does not hold the Node credential and cannot answer for the
Node.

## Why it matters

The detail surface is the operator's way to see what a Node reports. After a
Server-only upgrade, every Node that has not been rebuilt answers the detail query
with a refusal, so the operator loses the registration half too — the node id, the
hash, the hostname, the generation — which the Server does hold and could answer
without the Node.

The two halves are independent: the registration half is the Server's own
observation, the operations and scopes half is the Node's authority. Refusing the
whole answer couples them, so a Node that cannot answer the second half also hides
the first.

## Options

| Option | Effect | Cost |
|---|---|---|
| Upgrade every Node to a build containing `node.detail` | The detail answers in full | Every Node must be rebuilt and redeployed; a mixed fleet stays broken until the last one is done |
| Answer the registration half and report the node-sourced half as unavailable | The operator keeps what the Server knows; the refusal is visible per field | The answer shape gains a "node did not answer" state, which the current contract does not define |
| Keep the whole-answer refusal and document the upgrade order | No code change | An operator who upgrades only the Server sees a refusal and cannot tell an old Node from a refused credential without reading the Server log |

The second option is the one that matches the design's own split ("the Server
answers what it observed, the Node answers what it is the authority for"), but it
changes the detail contract, so it needs a decision before implementation.

## Verification required

- A test that a Node answering `unsupported_operation` to `node.detail` produces the
  chosen behaviour, whichever option is picked.
- A test that a Node answering `unauthenticated` is still refused as a whole, so a
  credential refusal is not softened into a partial answer.
- `docs/API.md` and `docs/cases/TestCase_node-detail-and-registration-identity.md`
  must state the behaviour for a Node that does not implement `node.detail`.

## Resolution

Fixed on 2026-12-31 by taking option 2, approved by the human on 2026-12-31 16:05
("1075 同意推荐"). A Node answering `unsupported_operation` to `node.detail` is a
version gap rather than a refusal of the caller, so the Server now answers the
registration half it holds and reports the node-sourced half as unavailable.

- `internal/server/handler.go`: `ServeDetail` takes the partial path only when the
  Node's code is `unsupported_operation`. Every other refusal (`unauthenticated`,
  `denied`, `node_timeout`, …) is still relayed as a whole with its code unchanged,
  so a credential refusal is never softened into a partial answer. The partial path
  logs a warning naming the node id, the code and the reason.
- The answer shape gains `node_state`, always present, with the values `answered`
  and `unavailable`. `operations` and `scopes` stay `omitempty`, so on the partial
  path they are absent rather than an empty list that would read as a Node with
  nothing to report. `registrationDetail` builds that answer from the registry.
- `internal/server/cli/client.go` and `internal/server/cli/nodedetail.go`: the CLI
  decodes and prints `node_state` between `generation` and `operations`.

### Tests added

| Test | Property |
|---|---|
| `TestHandlerDetailAnswersTheRegistrationHalfForAnOlderNode` | `unsupported_operation` yields `code` `0`, HTTP 200, the registration half filled, `node_state` `unavailable`, `operations`/`scopes` absent, and the log naming the node |
| `TestHandlerDetailAnswersWithTheRegistration` | a normal answer carries `node_state` `answered` |
| `TestHandlerDetailRelaysANodeRefusal` | an `unauthenticated` refusal is still relayed as a whole |
| `TestRunNodeDetailPrintsAnUnavailableNodeHalf` | the CLI prints the registration half and reports the node-sourced half as unavailable, exit `0` |

### Documentation updated

- `docs/API.md`: the payload table gains `node_state` and states that `operations`
  and `scopes` are absent when it is `unavailable`; the rules state the version-gap
  behaviour and that every other refusal is relayed whole; the printed-fields
  example gains `node_state`.
- `docs/cases/TestCase_node-detail-and-registration-identity.md`: `TC-NID-60`
  rewritten for the partial answer; `TC-NID-61` keeps the whole refusal for
  `unauthenticated`.
- `docs/cases/README.md`: the `TC-NID-` count and the total were corrected.
- `features/feature-node-detail-and-registration-identity.md`: the behaviour bullet
  for a Node built before `node.detail`.

### Verification

`gofmt -l` clean on the changed files, `go vet ./...` clean, `go test ./...` green.
