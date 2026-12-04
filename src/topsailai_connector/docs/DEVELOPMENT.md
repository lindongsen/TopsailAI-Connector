# Development

Setup, build, run and test for TopsailAI Connector.

The project workspace is `src/topsailai_connector/`. Every command below runs
from that directory.

## Requirements

- Go 1.25 or newer.
- `make`.
- A POSIX shell. Windows builds are cross-compiled from a POSIX host; the
  packaging scripts also ship PowerShell launchers for the recipient.

## Layout

```text
src/topsailai_connector/
├── cmd/
│   ├── connector-server/   cloud-side entry point, also carries the CLI
│   ├── connector-node/     personal-computer entry point
│   └── connector-cli/      CLI entry point
├── internal/
│   ├── protocol/           wire contract shared by both sides
│   ├── security/           permission vocabulary shared by both sides
│   ├── server/             cloud-side implementation
│   ├── node/               personal-computer implementation
│   ├── envfile/            environment file loading
│   ├── helpdispatch/       help routing
│   ├── nodehelp/           node help text
│   └── serverhelp/         server help text
├── docker/                 container build resources
├── docs/                   development guide, design documents and test cases
├── features/               user-visible behaviour
├── issues/                 pending, resolved and ignored issues
├── packaging/              bundle scripts and the recipient's instructions
├── skills/                 one guide per audience
└── tests/                  unit, integration, bdd, e2e and shared fixtures
```

`internal/` is deliberate: the Go compiler refuses an import from outside the
module, so the node binary cannot accidentally carry server code and the server
binary cannot carry node code. `internal/protocol` and `internal/security` are
the only packages both sides import, and they must stay free of IO so the two
binaries can never disagree about the contract.

## Build

```bash
make build          # connector-server, connector-node and connector-cli into bin/
make build-server
make build-node
make build-cli
```

Binaries are written to `bin/`. Test artifacts are written to `.tmp/`, which is
ignored by git.

## Test

```bash
make test-unit      # unit tests per component
make test-server
make test-node
make test-shared
make test-race      # unit and integration under the race detector
make coverage       # per-package coverage
make integration    # build the binaries, then run the integration suite
make bdd            # Gherkin scenarios in tests/bdd/
make e2e            # drive real processes and a real bundle
make check          # vet, unit, coverage, race, integration, bdd, e2e, Windows compile
```

`make help` lists every target with a one-line description.

## First run

Three things are generated before the first request, in this order: the server's
client credential, the node's identity, and the node's credential. Each step
needs the previous step's output.

```text
1. Create the server's client credential
2. Start the server with its tunnel token and that credential file
3. Create the node's identity
4. Write the node's policy file, the only place a folder is shared
5. Start the node with the tunnel token
6. Point the CLI at the node and run an operation
```

A missing policy file is a startup failure, not an implicit allow-everything, so
a node refuses to start until its owner has said what may be served.

The node must run once before anyone can address it, because the server never
assigns an identifier. That identifier is an address, not a credential: knowing
it grants nothing without the other two.

The exact commands for all six steps are in `src/topsailai_connector/README.md`.
`src/topsailai_connector/skills/` carries one self-contained guide per audience:
the person calling a node, the person running one, and the person operating the
server.

## Package a node for someone else

```bash
make package PACKAGE_SERVER_URL=wss://cloud.example.com:8443/channel \
             PACKAGE_SCOPES='project=/home/me/project tool=/opt/tool' \
             PACKAGE_TUNNEL_TOKEN=<tunnel_token> \
             PACKAGE_NODE_KEY_ID=bundle-caller
```

`make package` produces one executable with the configuration compiled in. The
recipient runs it and the node connects with no configuration file and no
environment variable.

The binary carries the tunnel token, so hand it over the way you would hand over
a password: a leaked binary opens a channel to the server for every node on it.

Add `PACKAGE_EMBED_IDENTITY=1` to decide the identity and the credential at
packaging time. Packaging generates both, compiles them in, and records them in
`bin/env.<YYYYMMDDHHMMSS>` with mode `0600`, so the recipient never has to report
them. The embedded values are seeds, not authorities: on first start the node
writes them to its own files, and from then on the files win, so revoking a
credential still works and a restart does not restore what was removed.

One package is for one recipient. Two machines running the same binary share one
node id, and the server keeps one connection per id, so they evict each other.

`make package-windows` builds the same executable for Windows. `make package-zip`
produces the older zip instead, for a recipient who must edit the scopes
themselves or reload the policy; it carries the node id and one node credential
rather than the server-wide tunnel token, so a leak exposes one node. See
`packaging/bundle-README.md` for what the recipient does with a zip.

## Container deployment

`docker/Dockerfile` and `docker/docker-compose.yaml` deploy the server as a
container. The binary is built outside the image and copied in, because a
`golang:` builder stage would fail at the pull on a host without registry access.
The base image is a build argument, so a host with registry access can pass
`BASE_IMAGE=alpine:3.20` and get the same image from the same file.

The container runs as a non-root user with a read-only root filesystem, a tmpfs
at `/tmp`, and `no-new-privileges`. Both secrets arrive through `env_file`, never
through the compose file, so a committed compose file cannot leak one.

## Documents

| Document | Contents |
|---|---|
| `docs/DEVELOPMENT.md` | This guide: setup, build, run, test, packaging and deployment |
| `docs/permission-design.md` | The three credentials, the node identity and credential split, the path fence, the policy file |
| `docs/API.md` | CLI HTTP API: endpoint, both proof headers, error codes, routing |
| `docs/Environment_Variables.md` | Configuration surface and the accepted trade-off of the tunnel token in the environment |
| `docs/cases/` | Test cases, including the adversarial ones |
| `docs/resource-baseline.md` | Measured resource baseline |

## Skills

| Skill | Audience | Answers |
|---|---|---|
| `skills/connector-client/` | The person calling a node | The `cli` command, its flags, the three read operations, every error code |
| `skills/connector-server-operations/` | The server operator | Deploy, configure, expose the two surfaces differently, rotate a credential, troubleshoot |
| `skills/connector-node-setup/` | The person running a node | First-run order, the policy file, scope path rules, start, add and remove a credential |

The server has two skills rather than one because the two audiences are different
people with different questions. A client never needs to know how to rotate a
secret, and an operator never needs the client's flag syntax.
