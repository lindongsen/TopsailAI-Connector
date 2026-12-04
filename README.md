# TopsailAI Connector

Reach the files and commands on your own computers from anywhere, without
publishing those computers to the internet.

[繁體中文](README.zh-TW.md)

## The problem

Almost everyone has a machine they want to reach from somewhere else: a desktop
at home, a build box in the office, a laptop left running in a lab. The usual
answers all ask for something uncomfortable.

- Open a port and forward it. Now the machine has a public address, and every
  scanner on the internet can knock on it.
- Rent a VPN. It works, but it puts the whole machine on a network rather than
  exposing the one folder you actually needed, and someone has to run the
  concentrator.
- Install a remote-desktop tool. You get a screen, not a file, and you inherit
  whatever the logged-in user can do.

Each of them trades away more than the task required. You wanted to read one
file. You ended up publishing a host.

## What Connector does

Connector gives one machine a narrow, revocable door to another machine, and
nothing more.

- **The machine you want to reach dials out.** It opens one outbound connection
  and keeps it open. There is no inbound port, no public address, no firewall
  change, and no dynamic DNS. A machine behind carrier-grade NAT works the same
  as one with a static address.
- **Only what the owner allowed is reachable.** The owner writes a policy file
  naming the folders that may be served and the actions allowed in each. A
  request outside that file is refused by the machine itself.
- **The cloud side cannot widen the door.** The relay in the middle holds no list
  of folders and no list of permissions. Changing its configuration never
  expands what a machine serves.
- **Every door can be closed.** Credentials are issued per caller and can be
  revoked one at a time, without touching the machine's identity or the other
  callers.

## Who it is for

| You are | You want | Connector gives you |
|---|---|---|
| A developer with a workstation at home | To read a log or a config file from a laptop elsewhere | One command that prints the file, with no port opened on the workstation |
| A person supporting someone else's machine | To look at a file without taking over the screen | Read-only access to the folders that person chose to share |
| An operator running a small fleet | To reach a handful of machines from one place | One relay, one credential per caller, one policy file per machine |
| A team handing a machine to a colleague | To let them in without sending them a password | A single executable with its configuration already inside |

## What you can do today

The first release is deliberately read-only for files.

| Operation | What it does | Permission |
|---|---|---|
| `file.list` | List a directory inside a shared folder | `list` |
| `file.stat` | Report size, mode and modification time | `stat` |
| `file.read` | Return the contents of a file | `read` |
| `command.exec` | Run one command line inside a shared folder | `exec` |
| `file.write` | Declared, and refused | `write` |

`file.write` is refused at dispatch rather than merely unimplemented, so the
refusal does not depend on what a machine advertises. Writing is the operation
that turns a read-only door into a way to change a machine, and it will be
released only with its own design.

`command.exec` is a separate grant, not part of `read`. A child process runs with
the privileges of the account that started the machine and is not contained by
the folder boundary, so an owner who shares a folder for reading has not thereby
agreed to run programs in it. The command is an argument list with no shell, so
the same request means the same thing on Linux, macOS and Windows.

## Why the security model looks like this

Three credentials guard three different questions, and each one is checked by the
party that issued it.

| Credential | Issued by | Checked by | Answers |
|---|---|---|---|
| Tunnel token | Relay operator | Relay | May this machine connect at all |
| Client credential | Relay operator | Relay | May this caller use the relay |
| Node credential | The machine itself | The machine itself | May this caller act on this machine |

Two properties follow, and they are the reason for the split.

**No credential carries a permission.** A credential answers "you may talk to
me". The policy file answers "and you may do this". Keeping them apart is what
stops a stolen credential from also being a stolen permission.

**The relay never receives the credential of the machine it relays for.** It
forwards a signature and keeps no copy, so it cannot mint one, cannot check one,
and cannot recognise one later. A relay that merely promised not to store the
secret would still hold it for the length of every request; a relay that never
receives it has nothing to leak. The visible consequence is honest: the relay
cannot tell a valid signature from an invalid one, so it passes the machine's
refusal back instead of claiming a check it never performed.

Credentials are never transmitted. Each request carries a signature over a
timestamp and a nonce, and each checker remembers the nonces it has accepted, so
a captured request cannot be replayed. Signing protects the credential and the
request, not the file contents, so TLS is still what keeps a response private.

## Supported platforms

Linux, macOS and Windows. The folder boundary is enforced with the Go standard
library's `os.Root`, which holds on all three, so the platform difference is a
set of path rules rather than a second implementation. Windows adds rules for
reserved device names, alternate data streams, trailing dots and
case-insensitive deny-list comparison.

## Getting started

Three things are generated before the first request, in this order: the relay's
client credential, the machine's identity, and the machine's credential. Each
step needs the previous step's output.

```text
1. Create the relay's client credential
2. Start the relay with its tunnel token and that credential file
3. Create the machine's identity
4. Write the machine's policy file, the only place a folder is shared
5. Start the machine with the tunnel token
6. Point the CLI at the machine and run an operation
```

A missing policy file is a startup failure, not an implicit allow-everything, so
a machine refuses to start until its owner has said what may be served.

The machine must run once before anyone can address it, because the relay never
assigns an identifier. That identifier is an address, not a credential: knowing
it grants nothing without the other two.

`src/topsailai_connector/README.md` walks through all six steps with the exact
commands, and `src/topsailai_connector/skills/` carries one self-contained guide
per audience: the person calling a machine, the person running one, and the
person operating the relay.

## Handing a machine to someone else

`make package` produces one executable with the configuration compiled in. The
recipient runs it and the machine connects with no configuration file and no
environment variable, so the operator can reach it as soon as it appears.

The identity and the credential can also be decided at packaging time, so the
operator never has to ask the recipient to read values off a terminal. The
embedded values are seeds, not authorities: on first start they are written to
the machine's own files, and from then on the files win, so revoking a credential
still works and a restart does not restore what was removed.

One package is for one recipient. Two machines running the same binary share one
identity, and the relay keeps one connection per identity, so they evict each
other.

## Status

The relay, the dialer, the handshake, the CLI and the three read operations are
implemented and covered by unit, integration, end-to-end and adversarial tests.
The permission model, the CLI interface and the configuration surface are
recorded as design documents rather than an approved final specification.

The design documents under `src/topsailai_connector/docs/` include four draft
product requirements for work that is not released: replay protection for the
client and machine credentials, packaging-time identity, a read-only-filesystem
mode with an in-process console, and a resource-efficient whole-file read. They
describe intended behaviour and are not a promise of the current build.

## Repository layout

```text
.
├── LICENSE
├── README.md
├── README.zh-TW.md
└── src/
    └── topsailai_connector/    the project workspace
        ├── cmd/                relay, machine and CLI entry points
        ├── internal/           protocol, security, relay and machine packages
        ├── docs/               design documents and test cases
        ├── features/           user-visible behaviour
        ├── issues/             defect and gap records
        ├── packaging/          bundle scripts and the recipient's instructions
        ├── skills/             one guide per audience
        ├── tests/              integration, BDD and shared fixtures
        └── Makefile            build, test, package and check
```

All commands run from `src/topsailai_connector/`.

## Build and test

```bash
make build      # relay, machine and CLI binaries into bin/
make test-unit  # unit tests per component
make integration
make bdd
make check      # vet, unit, coverage, race, integration, bdd, e2e, Windows compile
```

`make help` lists every target with a one-line description.

## Documentation

| Document | Contents |
|---|---|
| `docs/permission-design.md` | The three credentials, the identity and credential split, the folder boundary, the policy file |
| `docs/API.md` | CLI HTTP API: endpoint, both proof headers, error codes, routing |
| `docs/Environment_Variables.md` | Every configuration key |
| `docs/cases/` | Test cases, including the adversarial ones |

## License

MIT. See `LICENSE`.
