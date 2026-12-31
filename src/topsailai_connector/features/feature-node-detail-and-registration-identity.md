---
maintainer: AI
author: DawsonLin
---

# Node Detail and Registration Identity

## What an operator sees

Two additions, one on each side of the channel.

The Server can now answer what it knows about a Node. `connector-server cli ...
node detail --node-id <id>` prints the node id, the derived hash, the hostname and
address the Node reported, when that Node's process started, how each of those two
values was obtained, the generation, how long the channel has been up, and the
operations and scope names the Node advertises. `--json` prints the same facts as
one object for a script.

A Node can now report a derived identity when it registers. With
`CONNECTOR_NODE_REGISTER_IDENTITY=1` the Node tries to read its hostname and its
address, fills either value it could not read with the time its process started,
takes a SHA-256 hash of those values, and sends the hash together with them in the
`hello` frame. The Server keeps the pair and answers a detail query from it.

## Behaviour

- The hostname and address lookups are a try. A failure to read either is an
  ordinary outcome, never a refusal, and registration succeeds either way. A rule
  that refused an empty value would turn a best-effort lookup into a requirement.
- The fallback is the process start time, recorded once in memory when the process
  starts. It is not read from a clock at registration time, so the value describes
  the process rather than the moment it happened to register.
- Each value carries its own source: `host`, `address`, or `start_time` for the
  fallback. The source is reported because a hash alone cannot tell an operator why
  two nodes that look alike hash differently.
- The hash is a plain SHA-256 over a version tag, the node id, the hostname, the
  address and the start time, joined by a separator none of them can contain. It is
  not an HMAC over a secret, because the value is published and a keyed
  construction would make it impossible to reproduce from the facts it describes.
- The hash is not a credential and never derives from one. It is derived from facts
  about a machine, so registering it gives the Server nothing it could use to forge
  a node proof.
- The Server keys a live connection by the pair `(node id, hash)`, not by the node
  id alone. One package installed on several machines therefore no longer has those
  machines evict each other, which is the problem the node id alone had.
- A Node that reports no hash keys by its node id alone, which is the behaviour
  every Node had before the field existed. An absent hash is never refused.
- A detail query's registration half is answered from the Server's own registry. The
  operations and scopes half is the Node's authority, so the Server forwards a
  `node.detail` question to the Node over the HMAC-authenticated path and merges
  the answer. The Server stores neither half.
- A Node built before `node.detail` answers `unsupported_operation`. That is a
  version gap rather than a refusal of the caller, so the Server answers the
  registration half it holds and reports the node-sourced half as unavailable:
  `node_state` is `unavailable`, and `operations` and `scopes` are absent rather
  than empty. Every other Node refusal is still relayed as a whole.
- Both proofs are required. The client proof authenticates the caller to the
  Server; the node proof authenticates the forwarded question to the Node. A
  request with no node proof is refused with `unauthenticated` before anything is
  forwarded.
- An unknown node id answers `node_offline`. A malformed node id is refused before
  any proof is checked, so a bad address cannot be used to probe the gate.
- The detail payload names scope names only. It never carries a scope path, a
  credential, a proof or a secret.
- A lookup that matches two live connections under one node id is refused rather
  than answered with one of them, because answering either would be a guess.
- `CONNECTOR_NODE_REGISTER_IDENTITY` defaults off. `1` turns the behaviour on, `0`
  and empty leave it unchanged, and any other spelling is a startup failure rather
  than a silent off.

## Why the mode is off by default

The hash changes what the Server keys a connection by. Turning it on by default
would change the identity of every existing deployment at once, and an operator
reading a detail payload would see a hostname and an address that the Node chose
to publish. The value is not secret, but publishing a machine name is still a
choice an operator makes, so the mode is opt-in and the default is the behaviour
that existed before.

## What this feature does not do

- It does not make the Server an identity authority. The Node still generates its
  own node id, and the hash describes a machine rather than granting an identity.
- It does not authenticate the hash. A Node that lies about its hostname sends a
  hash of the lie, and the Server has no way to check it, because checking it would
  mean the Server knew the machine.
- It does not persist anything. The registry is memory only, as it always was, so a
  restart forgets every detail and the endpoint adds no record of which Nodes exist.
- It does not list Nodes. There is still no endpoint that enumerates connections,
  because an enumeration endpoint would let any caller discover which Nodes exist.
- It does not verify that a hostname or an address is real. The lookup is a read of
  what the machine reports, and a machine that reports nothing gets the fallback.