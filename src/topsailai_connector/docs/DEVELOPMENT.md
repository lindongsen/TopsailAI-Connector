# Development

Setup, build, run and test for TopsailAI Connector.

The repository is the release unit: one repository, one product, one version,
one tag. `VERSION` and the release `Makefile` therefore live at the repository
root, and every command below runs from there. The build logic itself stays in
`src/topsailai_connector/`, which is code organisation rather than a release
boundary; the root `Makefile` forwards each target to it, so `make build` from
the root and `make build` from the project folder do the same thing.

## Requirements

- Go 1.25 or newer.
- `make`.
- A POSIX shell. Windows builds are cross-compiled from a POSIX host; the
  packaging scripts also ship PowerShell launchers for the recipient.

## Layout

```text
TopsailAI-Connector/          repository root, the release unit
├── VERSION                   base product version, the single source of truth
├── Makefile                  forwards every target to src/topsailai_connector/
└── src/topsailai_connector/  the Go module
    ├── VERSION               relative symlink to ../../VERSION
    ├── Makefile              the real build logic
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

`src/topsailai_connector/VERSION` is a relative symlink, not a second copy, so
the version still has exactly one home. The link is relative so a checkout works
at any path, and the build resolves it before reading, so a tool that opens the
project-folder path gets the root value.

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
make test-version   # version-contract suite, against scratch repositories
make test-race      # unit and integration under the race detector
make coverage       # per-package coverage
make integration    # build the binaries, then run the integration suite
make bdd            # Gherkin scenarios in tests/bdd/
make e2e            # drive real processes and a real bundle
make check          # vet, unit, version, coverage, race, integration, bdd, e2e, Windows compile
```

`make help` lists every target with a one-line description.

`make test-version` is a separate target rather than part of `go test ./...`
because the suite is behind the `version` build tag, and `go test ./...` silently
skips a directory whose files are all excluded by build constraints. It is wired
into `check` explicitly so it cannot rot.

## Version

`VERSION` at the repository root holds the base product version and nothing
else, for example `0.1.0`. It is the single source of truth: no script, no recipe
and no build flag derives the product version from anywhere else, and
`git describe` is never used because it answers "which tag is nearest", which
varies by checkout and by fetched tags.

The project folder reaches that one file through the relative symlink
`src/topsailai_connector/VERSION -> ../../VERSION`, so a tool that opens the
project-folder path reads the root value and no second copy exists. The build
resolves the link before reading, and the release guard compares the resolved
file against `HEAD`, so a broken or retargeted link is refused rather than
silently stamping a different version.

Three strings come from that one file:

| String | Shape | Produced by |
| --- | --- | --- |
| base | `0.1.0` | the value in `VERSION` |
| development | `0.1.0-0.dev<UTC commit time>.<short commit>` | every plain build |
| release | `0.1.0-<revision>` | `make release` only |

The revision is a Debian-style packaging revision, not a build number and not a
release counter: `-1` is the first packaging of upstream `0.1.0`, and `-2` means
the same upstream version was repackaged because the packaging itself was wrong.
It resets to 1 when the upstream version changes. It is carried by the artifact
name and the image tag and is never injected into a binary or an image label,
because an artifact claiming `0.1.0-1` would name a version no release ever had.

```bash
make version        # print the base, development and release versions
make check-version  # refuse to build when VERSION is missing, malformed or overridden
make image          # build the Server image as a development build
make release-check  # verify the release conditions; builds nothing, touches no ref
make -n release     # preview a release; creates no tag and pushes nothing
make release        # verify, build and verify the image, then tag and push v<VERSION>
```

`make image` is always a development build. `VERSION_SCHEME` and
`EXPECTED_VERSION` are locked with `override`, so no flag turns a development
build into a release; the release path supplies its own values through a private
channel and `make release` is the only entry point.

`make release` refuses to run unless the tree is clean, `VERSION` is tracked and
committed and matches `HEAD`, and the tag does not already exist. It verifies the
image before creating the tag, because a tag names a release and a release whose
artifact disagrees with it cannot be rolled back to a single pair. It proves the
tree is releasable, not that the release is authorised.

The tag and the push live in a shell block that contains no `$(MAKE)`, because
make executes a recipe line containing `$(MAKE)` even under `-n`, so a dry run
would create and push the tag it was only meant to preview.

The binaries report the product version. `internal/helpdispatch` exposes two
package-level variables, `injectedVersion` and `injectedBuildDate`, which the
linker sets through `VERSION_LDFLAGS`; `Version` and `VersionJSON` prefer those
values and fall back to `debug.ReadBuildInfo()` when they are empty, so an
unstamped `go build` still prints something rather than nothing. The injected
version is the base product version from `VERSION`, never the development or
release version, because the revision belongs to packaging and is never injected
into a binary. The commit and the tree state come from the `vcs.revision` and
`vcs.modified` build settings, which the toolchain records on its own.

`--version` and `-v` print the human-readable block, and `--version --json`
prints one JSON object on one line. The JSON form replaces the block rather than
following it, so a caller that asked for JSON receives one parseable object:

```text
$ connector-cli --version
connector-cli 0.1.0
  commit:    878c698a83db36a3038f1e66bf4602079b7cf1ca63302a7178921155e1c8b545
  treeState: dirty
  buildDate: 2026-12-13T17:39:12Z
  toolchain: go1.25.14 linux/amd64
  compiler:  gc

$ connector-cli --version --json
{"component":"connector-cli","version":"0.1.0","commit":"878c698a83db36a3038f1e66bf4602079b7cf1ca63302a7178921155e1c8b545","treeState":"dirty","buildDate":"2026-12-13T17:39:12Z","toolchain":"go1.25.14","compiler":"gc","os":"linux","arch":"amd64"}
```

`awk 'NR==1{print $2}'` yields `0.1.0`, which is the machine-readable use the
version contract documents, and `jq -r .version` reads the same value from the
JSON form. A dirty tree is reported as a `treeState` field rather than as a
`<hash>-dirty` suffix, so `commit` stays a pure hash that `git cat-file -t`
accepts. `toolchain` never repeats the platform in JSON, because `os` and `arch`
are separate keys.

`tests/version` builds real binaries and asserts both forms against `VERSION`, so
a build that loses the linker flag fails the suite instead of silently reporting
`devel`. `packaging/build-package.sh` stamps the same two values, because the
packaged node is the binary an operator actually runs.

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

## Run the Node in the background on Windows

The Node is a console program. Started by hand it owns a console window and dies
when that window closes or the session ends. `packaging/run-node-background.ps1`
registers the same executable with the Windows Task Scheduler, so it runs with no
window, survives logout and reboot, and is restarted after a crash.

The script is the only thing needed on the Windows machine: copy the executable
and the script to the same folder, then run one command from an elevated
PowerShell.

```
powershell -ExecutionPolicy Bypass -File run-node-background.ps1 -Action install -Executable C:\connector\connector-node.exe
```

Install registers a task named `TopsailAI-Connector-Node`, writes a generated
launcher beside the executable, and starts the Node once. The other actions are
`status`, `start`, `stop`, `restart`, `rotate` and `uninstall`; `status`, `start`,
`stop` and `rotate` do not need an elevated session.

The log is `connector-node.log` in a `logs` folder beside the executable, or in
the folder `-LogDir` names. The Node writes to standard error and writes no log
file of its own, so the launcher redirects it. The log is rolled over at every
start when it reached `-MaxLogSizeMB` (default 100) and archived logs past
`-MaxLogBackups` (default 10) or `-MaxLogAgeDays` (default 30) are removed, with
every removal printed. One long run writes one file that grows for as long as that
run lasts, because the binary does not rotate its own log; `-Action rotate` bounds
it by hand.

The task runs as the installing account without storing a password. `-RunAs
System` runs it as the local machine account instead, which reads every file on
the machine and is a wider grant than the installer intended; use it only when the
Node must read a folder the installing account cannot.

A stateless build keeps the same node id and the same credential across restarts,
because both are compiled in as seeds, so a restart does not change what the CLI
addresses. A build without an embedded identity generates a new one on every
start, so a supervised restart changes the address the CLI must use.

The interactive console is not available in this shape: it attaches only when
standard output is a terminal, and a background process has none. Changing the
address or revoking a caller means editing the environment or rebuilding.

Install records the executable path in `%ProgramData%\topsailai-connector\node-executable.txt`,
so `status`, `stop` and `rotate` find the installation without being told where it
is. The generated launcher calls back into the script by its absolute path, so
keep the script where it was when install ran; moving it means running install
again.

## Debian packages

Two packages are built from one checkout, one per side of the Connector:

```bash
make deb          # both packages into build/output/
make deb-client   # the Client package alone
make deb-inspect  # control fields, conffiles and file list of every package
make deb-clean    # remove the package output and the staging trees
```

| Package | Carries | Installs |
| --- | --- | --- |
| `topsailai-connector-server` | `connector-server`, the operator skill, the systemd unit, the environment file | `/topsailai/bin/connector-server`, `/topsailai/skills/connector-server-operations/SKILL.md`, `/lib/systemd/system/topsailai-connector-server.service`, `/etc/topsailai/connector-server.env` |
| `topsailai-connector-client` | `connector-cli`, the client skill, a PATH entry | `/topsailai/bin/connector-cli`, `/topsailai/skills/connector-client/SKILL.md`, `/etc/profile.d/topsailai-connector-client.sh` |

Each package is assembled by its own script, `scripts/make-deb.sh` and
`scripts/make-deb-client.sh`, and each script derives the version from `VERSION`
and the commit through `scripts/version.sh` and then reads the version back out
of the package it produced. A caller that passes a disagreeing revision gets a
failure rather than an artifact that lies.

The Client package ships no maintainer script, no conffile and no service: the
CLI reads its settings from the environment, from `--env-file`, or from
`.env.local` beside the executable, so a credential never travels inside a
package. Its binary is built with `CGO_ENABLED=0`, so the package installs on a
host whose libc differs from the build host's. Each package owns its own
`/etc/profile.d` file, so removing one never removes the other's PATH entry.

`make release` builds both packages with the release version, and `make deb`
builds both with the development version. `make clean` removes `build/output`,
so a package that is about to be installed must be rebuilt after a clean.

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
| `skills/connector-server-operations/` | The server operator | Deploy, configure, expose the three surfaces differently, serve a file for download, rotate a credential, troubleshoot |
| `skills/connector-node-setup/` | The person running a node | First-run order, the policy file, scope path rules, start, add and remove a credential |

The server has two skills rather than one because the two audiences are different
people with different questions. A client never needs to know how to rotate a
secret, and an operator never needs the client's flag syntax.
