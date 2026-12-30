---
maintainer: AI
author: DawsonLin
status: open
severity: medium
created: 2026-12-31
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
