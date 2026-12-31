---
maintainer: AI
author: DawsonLin
---

# AI-added features

## Container deployment for the Server

`docker/Dockerfile` and `docker/docker-compose.yaml` deploy the Server as a
container. The binary is built outside the image and copied in, because the
deployment host cannot reach Docker Hub and a `golang:` builder stage would fail
at the pull rather than at the build. The base image is a build argument so a
host with registry access can pass `BASE_IMAGE=alpine:3.20` and get the same
image from the same file.

The container runs as a non-root user with a read-only root filesystem, a tmpfs
at `/tmp`, and `no-new-privileges`. The Server holds no state, so a writable
root would only be a place for a future change to start persisting something the
design forbids. Both secrets arrive through `env_file`, never through the compose
file, so a committed compose file cannot leak one.

One port is published, because one listener serves both the channel at `/channel`
and the CLI API at `/v1/`.

## An explicit opt-in for a whole-volume scope

A policy may carry `allow_filesystem_root: true`, which lets one scope map to a
filesystem root such as `C:\` or `/`. Without the key the Node refuses such a
scope at startup, so a policy written before the key existed behaves exactly as
it did before.

The key relaxes exactly two startup refusals: the volume-root refusal and the
refusal of a scope that overlaps the Node's own config directory. The second
follows from the first rather than being a separate permission, because a scope
rooted at `C:\` necessarily contains the config directory, so keeping the overlap
refusal would make the opt-in unusable. The home-directory refusal is never
relaxed, because the Node refuses it unconditionally and a bundle that allowed it
would fail on the recipient's machine instead of at packaging time.

The decision belongs to whoever packages the bundle, not to whoever receives it.
The bundle's start script writes the key only when the bundle was built with
`PACKAGE_ALLOW_FILESYSTEM_ROOT=1`, and the value is recorded in an
`allow_filesystem_root` file beside the bundle so the decision is visible rather
than implied. The variable accepts only `1`, `0` or an empty value; `true` and
`yes` are refused, because a typo silently treated as "off" would produce a
bundle that rejects the volume root the operator asked for.

The protection does not disappear when the key is set. A whole-volume scope
necessarily contains the config directory, so the Node denies that directory by
resolved path, omits it from a listing, and refuses a junction or symlink that
resolves to it. Measured on the live Windows deployment: reading
`config\identity`, `config\tunnel_token` and `config\policy.yaml` through the
volume scope all return `denied`, listing the config directory returns `denied`,
and the directory does not appear in its parent's listing.

## A packaging mode that embeds the configuration in the binary

`make package` builds one executable that starts and connects with no
configuration file and no environment variable. The Server URL, the policy
document and the `tunnel_token` are compiled in with `-ldflags -X`, so the
recipient runs the binary and the Node is reachable. This is the default
packaging mode; `make package-zip` produces the older zip instead.

The node id and the node credential are deliberately not embedded. The id is
generated on first start, polled every second and rewritten by `regenerate`, so an
embedded id would have no file to watch or rewrite; and two machines running the
same binary would share one node id, which the Server's `node_id -> connection`
registry would resolve by evicting the first. The credential is excluded for the
same two reasons plus a third: it is a secret, and a secret compiled into a binary
is readable by anyone holding the file. The binary therefore still creates its own
id and its own credential on first start, and every `run` prints both in its
startup summary so the operator can read them off the terminal at any time.

Environment variables win over embedded values field by field, so an operator can
repoint the same binary without a rebuild. The policy is the exception: a build
that embedded a policy refuses `CONNECTOR_NODE_POLICY_FILE`, because an embedded
policy is a whole document and a file path would silently replace every scope and
grant.

Embedding the `tunnel_token` makes the binary a Server-wide credential, so a build
that carries it adds its own executable to the deny list. Without that entry a
scope containing the binary would serve it: the live Windows deployment maps one
scope to `C:\`, which contains the install directory, so a remote caller could read
the token out of the file. The entry uses `os.Executable()` rather than
`os.Args[0]`, because the deny list compares by file identity and the latter is
whatever the launcher typed. It is conditional on the token being present, so a
normal build still serves its own install directory.

The embedded policy is decoded by `policy.ParseBytes`, the same strict decoder the
file path uses, and the scope-opening rules live in one function shared by both
paths, so the fence cannot be configured differently depending on how the policy
arrived. Scope paths are written exactly as the packaging step received them and
are never resolved on the build host, because the binary runs on another machine.

`-X` stores the value as plain text, so `strings` recovers the token. That is
documented rather than encoded away: base64, compression and obfuscation all decode
with the same command, and encryption would need a key the binary must also carry.
The protection that matters is the deny list, which stops a remote caller; a local
user holding the file already has the secret.

## Whole-file read with `-o` in the CLI

`connector-server cli` accepts `-o` / `--output`, which turns `file.read` from one
capped request into a loop that fetches the whole file. `-o -` writes the raw bytes
to stdout and `-o /path/out.bin` writes them to a local file, so a caller no longer
has to hand-write an offset loop to retrieve a file larger than the Node's 256 KiB
response cap.

The loop is driven by the response rather than by a hardcoded step size, so a change
to the Node's cap does not require a change in the CLI. It stops on end of file, on a
zero-byte response, or when the caller's `--length` budget is spent. `truncated` is
trusted only in the safe direction: a `false` value always means end of file, and the
loop does not treat a `true` value as proof of lost data, so a Node older than the fix
in `a5b580e3` still yields a complete result at the cost of one extra request.

A destination that exists always holds a complete result: the CLI writes to a
temporary file in the destination's directory and renames it into place only after
every chunk arrived, so a failure part way through leaves the destination untouched.
An existing destination is refused unless `--force` is given, because replacing a
local file is a destructive act the caller did not ask for by naming a path.

`-o` applies to `file.list` and `file.stat` as well, so the flag means one thing
across the three operations. `--json` and `-o` are refused together, and `--force`
without `-o` is refused, because each combination names two incompatible outputs.

The change is confined to the CLI. The Node's cap is a denial-of-service boundary and
is not relaxed, and each chunk is a separately signed request with its own nonce, so
no protocol change was needed and no replay weakness was introduced.

## A local command that prints the scope names a policy defines

`connector-node scope list` prints the scope names the policy defines, one per line,
sorted, and nothing else. It exists because `--scope` is required on every CLI
request and no API lists the names: the Node answers `denied` for a scope the policy
does not define and for a scope without a grant alike, so a caller cannot enumerate
names by guessing, and the Server holds no scope list by design.

The command reads the policy document only. It does not dial the Server, so it needs
no `CONNECTOR_NODE_SERVER_URL` and no `CONNECTOR_NODE_TUNNEL_TOKEN`; it does not open
a scope, so it works before the first start and on a machine where a scope directory
has not been created yet. It prints names and never paths, because a path is the
Node's own filesystem layout and does not help anyone fill `--scope`.

It uses the same strict decoder the Node uses at startup, so a malformed policy fails
here with the message the Node would print and the command doubles as a policy check.
That sharing is what exposed a real gap: the absolute-path rule for a scope path lived
only in the fence, so the listing path never applied it and printed a name `run`
refuses to serve. The rule moved into the decoder, so every reader applies it; see
`issues/done/issue-scope-list-skips-the-absolute-path-rule.md`.

The command adds no authority and no wire surface. The operator already owns the
policy file, so printing its scope names grants nothing that opening the file does not
already grant, and the Node stays the only authority for permissions.

## The printed CLI address uses the scheme the channel actually speaks

The startup summary prints `CONNECTOR_CLI_SERVER_URL` with a scheme derived from the
channel address instead of a fixed `https://`: a `ws://` channel prints `http://`
and a `wss://` channel prints `https://`, with `https://` as the default when the
address carries no scheme. Before this, a Node dialling a plaintext Server printed
an `https://` address, and copying that line failed with `http: server gave HTTP
response to HTTPS client`, which reads as a certificate problem rather than as a
wrong address. The mapping is what makes the printed block copyable as printed,
which is the only reason the block exists; see
`issues/issue-startup-summary-prints-https-for-a-plaintext-server.md`.

## Packaging can decide the node identity and credential

`make package PACKAGE_EMBED_IDENTITY=1` generates a node id and one credential at
packaging time, compiles them into the Node binary, and records both in
`bin/env.<YYYYMMDDHHMMSS>` with mode `0600`. The operator reads the values from that
file instead of asking the recipient, which removes the round trip that previously
followed every handover.

The embedded values are seeds, not authorities. On first start the Node writes them
to its identity and credential files, and from then on the files win, so
`regenerate`, `credential add` and `credential remove` behave exactly as they do on a
build with nothing embedded and a removed credential is not restored by a restart.
The feature is off by default because one package is for one recipient: two machines
running one binary share one node id and evict each other in the Server's registry,
and revoking one recipient of a shared binary revokes every recipient. A build that
carries a credential also joins the deny list, because a node credential is a secret
that never expires. See `docs/packaging-identity-prd.md`.

## A packaging target for a stateless Node that reaches the whole machine

`make package-stateless` builds one executable that carries the Server URL, the
policy, the `tunnel_token`, the node id, the credential and stateless mode, so the
recipient runs it and the Node connects with no file and no environment variable.
The scope set is chosen by `PACKAGE_GOOS` because a policy naming both `C:\` and `/`
cannot start: `filepath.IsAbs` is platform-specific, so on Linux the Windows entry is
a relative path and a relative path is a startup failure. Linux therefore gets one
scope rooted at `/`, and Windows gets one scope per drive letter `a=A:\` through
`z=Z:\`, where an absent volume is tolerated and answers `not_found` until it
appears. `allow_filesystem_root: true` is set because every default scope is a
filesystem root, so the artifact exposes the whole machine and the deny list is what
keeps the Node's own config directory and the running executable unreadable. The
node id, the key id and the secret are generated during packaging, compiled in as
seeds and written to an env file beside the artifact at mode `0600`, so the operator
can configure the CLI without asking the recipient for anything. `PACKAGE_PERMISSIONS`
defaults to `read list stat` and refuses a word outside the vocabulary, a duplicate
and an empty list; the target grants all five, but `file.write` is refused at
dispatch, so the grant promises more than the binary delivers and the packaging
summary says so. `command.exec` is dispatched, so the `exec` grant in that artifact
runs commands as the Node's user. `PACKAGE_EMBED_STATELESS` compiles the mode in as a
default rather than an authority, so `CONNECTOR_NODE_STATELESS=0` still runs the same
file file-backed.

The interactive console gained a `server` command, so the Server address can be
changed from inside a running Node without a rebuild and without a restart.
`server` with no argument prints the address in force; `server ws://host/channel`
replaces it, drops the live channel and dials the new address on the next attempt.
The address is validated by the same rule the startup path uses, so a console
cannot accept an address the process would refuse to start with, and a refusal
leaves the address unchanged. The change is deliberately not persisted, because the
Node has no configuration file of its own and a silent revert would look like the
change never happened, so the console says so. The tunnel token and the policy
remain unchangeable from the console: the address is public, the token is a secret,
and a secret typed at a terminal is a secret in a scrollback buffer. The drop signal
carries a reason, so a repoint logs `reason="the server address changed"` and an
identity change logs `reason="the node id changed"`; reporting one as the other
would send an operator looking for a change that never happened.
## A file-download surface on the Server's existing listener

The Server serves files for download from a directory named by
`CONNECTOR_SERVER_DOWNLOAD_DIR`, under `GET /downloads/{name}`, on the same
listener and the same port as the channel and the CLI API. It exists so an
operator can drop a package into a folder on the Server host and hand out a URL,
without opening a second port and without running a second HTTP server.

The surface is registered only when the variable is set; unset means the prefix
is not routed at all and a request under it receives the same 404 a request for
any unknown path receives. A value that is set must be an absolute path to an
existing directory; a relative path is refused, because it would resolve
differently depending on the directory the Server was started from.

The surface carries no authentication. The two existing surfaces authenticate
because each one is a gate on an authority: the channel gates which Node may
connect, and the CLI API gates which caller may operate a Node. The download
surface gates nothing. It serves a folder the Server operator filled, and the
Server holds no policy that could decide who may read it: the policy that
answers "may this caller read this" lives on a Node, and a download is not a
Node operation. Requiring a client proof would therefore not add an authority,
it would add a signing step to a path whose only job is `curl -O`. The exposure
is bounded by the directory the operator chose, and that is the control: put
nothing in the folder that must not be readable by anyone who can reach the
port.

The path is checked twice: the grammar refuses a traversal, an absolute path, a
backslash and a colon before the filesystem is touched, and the open goes
through a root handle that refuses any resolution that leaves the root. Only
regular files are served; a directory is refused with 404 and never listed,
because a listing would disclose every file in the folder. The content is
streamed, so the Server's memory does not depend on the size of what it serves.

## Running the Node in the background on Windows

`packaging/run-node-background.ps1` registers the Node executable with the Windows
Task Scheduler so it runs with no window, survives logout and reboot, and is
restarted after a crash. It is the only background-run support in the repository:
the binary itself has no service mode and no daemon flag, and the Node is a
console program that dies with the window that started it.

The script installs, uninstalls, reports status, starts, stops, restarts and
rotates. Install needs an elevated session; the rest do not. The task starts at
boot rather than at logon, runs as the installing account without storing a
password, has no execution time limit, and restarts up to three times, one minute
apart, after a failure.

The Node writes every log line to standard error and writes no log file, so the
generated launcher redirects it into `logs\connector-node.log` beside the
executable. The log is rolled over at every start once it reached a size bound
(default 100 MB) and archived logs past a count bound (default 10) or an age bound
(default 30 days) are removed, with every removal printed. One long run still
writes one growing file, because the binary does not rotate its own log; the
`rotate` action bounds it by hand.

Two consequences are stated rather than hidden. A background process has no
terminal, so the interactive console does not attach and the address cannot be
changed or a caller revoked while the Node runs in the background. And the stop is
not graceful: the process ends rather than closing the channel, so the Server sees
a dropped connection and the Node reconnects on the next start.

## Optional payload encryption between the Node and the CLI

A caller may set `encrypt` on a request to ask the Node to seal the response
payload with a key derived from the node credential, and the CLI opens it locally
with the same credential. The mode is opt-in per request; a request without the
flag is unchanged byte for byte, and the canonical form of every existing request
stays identical because the flag is appended to the node proof only when true.

The Server never receives the node credential secret, so a key derived from it is
invisible to the relay. The key is HKDF-SHA256 over the secret with the node id as
the salt and a fixed domain-separation string plus the key id as the info; the
AEAD is AES-256-GCM with a fresh random nonce per message and the node id, key id
and request id as associated data. The sealed blob travels in the response `data`
as `{"encrypted":"<base64url>"}`, so an encrypted answer always uses the JSON
envelope and the Server's content validation is untouched.

A mismatch in either direction is a refusal rather than a fallback: a caller that
asked for encryption and received plaintext refuses, and a caller that did not ask
and received a sealed payload refuses. A wrong key fails the GCM authentication
and is reported as a refusal, never as data. The mode does not hide request
metadata, does not protect against a compromised Node, and is not a replacement
for TLS.

## Client Debian package

`make deb` now builds two packages from one checkout: the existing
`topsailai-connector-server` and a new `topsailai-connector-client`. The Client
package carries the standalone `connector-cli` binary, the client skill and its
own `/etc/profile.d` PATH entry, and ships no maintainer script, no conffile and
no service, because the CLI reads its settings from the environment, from
`--env-file`, or from `.env.local` beside the executable. `make deb-client`
builds that package alone and clears only its own output, so a Server package
built a moment earlier survives; `make release` builds both with the release
version. The packager derives the version from `VERSION` and the commit and
reads it back out of the package, so a disagreeing caller fails instead of
shipping an artifact that lies.

## A scope path that names the executable's own directory

A policy scope path may be the token `{{exe_dir}}` instead of an absolute path.
The Node resolves it once at startup from `os.Executable()` and opens the
directory the running executable sits in, so a package can expose "the folder
the program runs from" without naming a path that only exists on the packaging
host.

The token must be the whole path: a path that mixes it with other text is
refused at startup, because a partially substituted path would resolve to a
directory nobody named. Every other path keeps the absolute-path rule, and the
fence applies its usual checks to the resolved directory, so a symlink, a
filesystem root, the home directory or the config directory is still refused
unless the policy opted in.

The resolution happens at startup rather than per request, so a scope means the
same directory for the life of the process even if the binary is replaced
underneath it. `os.Executable()` is used rather than `os.Args[0]`, because the
latter is whatever the launcher typed: a relative path, a symlink or a bare
name found on `PATH`.
