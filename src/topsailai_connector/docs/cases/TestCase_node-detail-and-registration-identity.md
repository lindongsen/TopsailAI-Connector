---
maintainer: AI
author: DawsonLin
---

# Test Cases: Node Detail and Registration Identity

Cases for the two additions in `features/feature-node-detail-and-registration-identity.md`:
the Server endpoint that answers what it knows about a Node, and the registration
mode that reports a derived identity.

Every case names the layer that proves it. A case with no layer is a case nobody
runs.

## The derived hash

| ID | Precondition | Action | Expected result | Layer |
|---|---|---|---|---|
| TC-NID-01 | A registration with a hostname, an address and a start time | Hash it twice | Both hashes are equal, so the derivation is deterministic | `internal/security` |
| TC-NID-02 | Any registration | Hash it | The value starts with `hash_` and is followed by 64 lowercase hex characters | `internal/security` |
| TC-NID-03 | Two registrations differing only in the hostname | Hash both | The two hashes differ, so the hostname is inside the derivation | `internal/security` |
| TC-NID-04 | Two registrations differing only in the address | Hash both | The two hashes differ | `internal/security` |
| TC-NID-05 | Two registrations differing only in the start time | Hash both | The two hashes differ | `internal/security` |
| TC-NID-06 | Two registrations differing only in the node id | Hash both | The two hashes differ | `internal/security` |
| TC-NID-07 | A hostname `ab` with address `c`, and a hostname `a` with address `bc` | Hash both | The two hashes differ, so a field boundary cannot be shifted | `internal/security` |
| TC-NID-08 | An empty registration | Hash it | The result is still well formed, so a node that read nothing still gets a usable value | `internal/security` |
| TC-NID-09 | A hash with no prefix, wrong length, upper-case hex, or extra text | Validate each | Every spelling is refused with a message naming the grammar | `internal/security` |
| TC-NID-10 | An empty hash | Validate it | The absence is reported distinctly from a malformed value, because an absent hash is legal and a malformed one is not | `internal/security` |

## The registration a Node sends

| ID | Precondition | Action | Expected result | Layer |
|---|---|---|---|---|
| TC-NID-11 | A Node process that has been running | Read the recorded start time twice | Both reads return the same instant, so the value is recorded once and not re-read | `internal/node` |
| TC-NID-12 | The hostname read succeeds | Build a registration | `hostname_source` is `host` and the hostname is the value read | `internal/node` |
| TC-NID-13 | The hostname read fails | Build a registration | `hostname_source` is `start_time`, the hostname is empty, and the start time is inside the hash | `internal/node` |
| TC-NID-14 | The address read fails | Build a registration | `address_source` is `start_time` and registration still succeeds | `internal/node` |
| TC-NID-15 | Both reads fail | Build a registration | Both sources are `start_time`, the hash is well formed, and no error is returned | `internal/node` |
| TC-NID-16 | Two calls to build a registration on one machine | Compare the two | The two hashes are equal, so the value is stable across calls within one process | `internal/node` |
| TC-NID-17 | Two machines with the same node id | Build both registrations | The two hashes differ, so the pair separates them | `internal/node` |
| TC-NID-18 | A hostname with surrounding spaces and one over the length limit | Build a registration | The value is trimmed, and an over-long value is dropped rather than truncated into a different machine | `internal/node` |
| TC-NID-19 | The hostname read returns an error | Build a registration | No error propagates; the fallback is used and registration succeeds | `internal/node` |
| TC-NID-20 | The address read returns an error | Build a registration | No error propagates; the fallback is used and registration succeeds | `internal/node` |
| TC-NID-21 | `CONNECTOR_NODE_REGISTER_IDENTITY` is `1` | Resolve the setting | The mode is on | `internal/node` |
| TC-NID-22 | The setting is `0` or empty | Resolve it | The mode is off and the registration carries no hash | `internal/node` |
| TC-NID-23 | The setting is `yes`, `true`, `2` or a space | Resolve it | The Node refuses to start, naming the accepted spellings, rather than reading an unknown value as off | `internal/node` |

## The Server registry

| ID | Precondition | Action | Expected result | Layer |
|---|---|---|---|---|
| TC-NID-24 | A channel registered with a full registration | Ask for its detail | The answer carries the node id, the hash, the hostname, the address, the start time, both sources, the generation and the connect time | `internal/server` |
| TC-NID-25 | A channel registered with no registration | Ask for its detail | The answer carries the node id and the generation, and no hash, hostname or address | `internal/server` |
| TC-NID-26 | An unknown node id | Ask for its detail | `node_offline`, code `1003` | `internal/server` |
| TC-NID-27 | Two channels with the same node id and different hashes | Register both | Both stay live, so neither evicts the other | `internal/server` |
| TC-NID-28 | Two channels with the same node id and different hashes | Look one up by node id alone | The lookup is refused as ambiguous rather than answering one of the two | `internal/server` |
| TC-NID-29 | One channel keyed by node id alone and one keyed by the pair | Look up the node id | The plain entry is preferred, so a node that reports no hash is still reachable the old way | `internal/server` |
| TC-NID-30 | A registration carrying a malformed hash | Register it | The registration is refused, because a value that cannot be checked cannot be routed on | `internal/server` |
| TC-NID-31 | A channel replaced by a newer one under the same pair | Unregister the older generation | The newer connection survives, so a reconnect does not delete its own successor | `internal/server` |

## The detail endpoint

| ID | Precondition | Action | Expected result | Layer |
|---|---|---|---|---|
| TC-NID-32 | A live channel with a registration, a valid client proof and a valid node proof | `GET /v1/nodes/{node_id}/detail` | `code` `0`, and `data` holds the registration the Node sent plus the operations and scopes the Node answered | `internal/server` |
| TC-NID-33 | A valid node id and no client proof | Send the request | Refused as unauthenticated; the endpoint does not answer an unsigned request | `internal/server` |
| TC-NID-34 | A valid client proof and a `POST` to the detail path | Send the request | Refused, because the surface is read-only | `internal/server` |
| TC-NID-35 | An offline node id and a valid client proof | Send the request | `node_offline`, code `1003` | `internal/server` |
| TC-NID-36 | A malformed node id in the path | Send the request | Refused before the proof is checked, so a bad address cannot probe the gate | `internal/server` |
| TC-NID-37 | A live channel advertising operations and scopes | Ask for its detail | The answer names the operations and the scope **names** only, and carries no scope path | `internal/server` |
| TC-NID-38 | Any detail answer | Inspect the payload | It holds no credential, no secret, no proof signature and no token | `internal/server` |
| TC-NID-55 | A valid client proof and no node proof | Send the request | Refused as unauthenticated before anything is forwarded, because the operations and scopes half is the Node's authority | `internal/server` |
| TC-NID-56 | A valid client proof and a node proof the Node refuses | Send the request | The Node's refusal is relayed with its code, and no half detail is returned | `internal/server` |
| TC-NID-57 | A node answer naming a different node id | Merge the answer | Refused, because an answer from another node is not this node's detail | `internal/server` |
| TC-NID-60 | A Node built before `node.detail` answers `unsupported_operation` | Send the request | `code` `0` with the registration half filled, `node_state` `unavailable`, `operations` and `scopes` absent rather than empty, and the Server log names the Node as the one that did not answer | `internal/server` |
| TC-NID-61 | A Node answering `unauthenticated` to `node.detail` | Send the request | The refusal is relayed as a whole, so a credential refusal is not softened into a partial answer | `internal/server` |

## The CLI command

| ID | Precondition | Action | Expected result | Layer |
|---|---|---|---|---|
| TC-NID-39 | `node detail` as the first two arguments | Recognise the command | It is recognised as a detail request | `internal/server/cli` |
| TC-NID-40 | `--node-id`, `--server`, `--client-credential`, `--node-credential`, `--request-id` | Parse the arguments | Each value is read into the options | `internal/server/cli` |
| TC-NID-41 | No `--node-id` | Parse the arguments | Refused with a usage message and exit `2` | `internal/server/cli` |
| TC-NID-42 | `--scope`, `--path`, `-o`, `--force` or `--encrypt` | Parse the arguments | Each is refused rather than ignored, because a silently ignored flag is a flag the operator believes worked | `internal/server/cli` |
| TC-NID-43 | A positional argument after the subcommand | Parse the arguments | Refused with a usage message and exit `2` | `internal/server/cli` |
| TC-NID-44 | A valid client credential, node credential and node id | Send the request | The request is a `GET` signed with both the client proof and the node proof for `node.detail` | `internal/server/cli` |
| TC-NID-45 | A malformed key id or secret | Send the request | Refused as a usage error before any request is made | `internal/server/cli` |
| TC-NID-46 | A malformed node id | Send the request | Refused as a usage error before any request is made | `internal/server/cli` |
| TC-NID-47 | A well-formed answer | Decode it | Every field is read, and an absent optional field decodes as empty rather than as an error | `internal/server/cli` |
| TC-NID-48 | An answer with an empty payload | Decode it | Refused, because an empty answer is not a detail | `internal/server/cli` |
| TC-NID-49 | A decoded detail | Print it | Every field is printed, and an empty value prints as `-` rather than as a blank line | `internal/server/cli` |
| TC-NID-50 | The Server refuses the query | Run the command | The refusal is printed and the exit code is `1`, not `0` | `internal/server/cli` |
| TC-NID-51 | No `--node-id` | Run the command | Exit `2` with a usage message, and no request is sent | `internal/server/cli` |
| TC-NID-52 | `-h` after the subcommand | Run the command | The subcommand help is printed and the exit code is `0` | `internal/server/cli` |
| TC-NID-53 | Any invocation | Read the help | The help names the environment variables the command reads | `internal/server/cli` |
| TC-NID-54 | The top-level help | Read it | It names `node detail` among the subcommands | `internal/server/cli` |
| TC-NID-58 | No `--node-credential` | Parse the arguments | Refused with a usage message naming `--node-credential` and exit `2` | `internal/server/cli` |
| TC-NID-59 | A malformed node credential | Send the request | Refused as a usage error before any request is made | `internal/server/cli` |

## What is not covered

- Whether a hostname or an address is real. The lookup reads what the machine
  reports, and a test that asserted a specific hostname would fail on every machine
  but the one it was written on.
- The hash as an authentication mechanism. It is not one, so there is no case for
  it; `AdversarialCase_secrets.md` covers what a published value cannot do.
- Persistence across a Server restart. The registry is memory only by decision, so
  a case asserting a detail survives a restart would assert a behaviour the design
  refuses.