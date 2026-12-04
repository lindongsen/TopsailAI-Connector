[繁體中文](README.zh-TW.md)

# TopsailAI Connector

Reach the files and commands on your own computers from anywhere, without
publishing those computers to the internet.

## Who it is for

| You are | You want | Connector gives you |
|---|---|---|
| A developer with a workstation at home | To read a log or a settings file from a laptop elsewhere | One command that prints the file, with no port opened on the workstation |
| A person helping someone with their computer | To look at a file without taking over the screen | Read-only access to the folders that person chose to share |
| An operator looking after a small set of computers | To reach several of them from one place | One relay, one access grant per person, one list of shared folders per computer |
| A team handing a computer to a colleague | To let them in without sending them a password | A single program with its settings already inside |

## The problem

Almost everyone has a computer they want to reach from somewhere else: a desktop
at home, a build machine in the office, a laptop left running in a lab. The usual
answers all ask for more than the task needed.

- Open a port and forward it. The computer now has a public address, and every
  scanner on the internet can knock on it.
- Rent a private network. It works, but it puts the whole computer on a network
  rather than exposing the one folder you actually needed, and someone has to
  keep that network running.
- Install a remote-desktop tool. You get a screen, not a file, and you inherit
  everything the person logged in there can do.

You wanted to read one file. You ended up publishing a computer.

## What Connector does

Connector has three parts: a small program on the computer you want to reach, a
small program on the computer you are using, and a middle service, the relay,
that passes messages between them. Only the relay needs a public address.

- **The computer you want to reach dials out.** It opens one connection to the
  outside and keeps it open. There is no inbound port, no public address, no
  firewall change and no dynamic name service. A computer behind a shared
  household or mobile connection works exactly like one with a fixed address.
- **Only what the owner allowed is reachable.** The owner writes down which
  folders may be served and what may be done in each. A request outside that
  list is refused by the computer itself, not by anything in the middle.
- **The relay cannot widen the door.** It holds no list of folders and no list
  of permissions. Changing its settings never expands what a computer serves.
- **Every door can be closed.** Access is issued per person and can be withdrawn
  one person at a time, without touching the computer's own identity or anyone
  else's access.

## Three ways people use it

**Reading a file from somewhere else.** You are on a laptop in a café and the log
you need is on the desktop at home. You ask for that one file and it prints on
your screen. Nothing on the desktop became reachable to the café network, and
nothing was opened on it.

**Helping someone with their computer.** A relative says something is broken.
They share one folder, you read the file inside it, and you tell them what to
change. You never see their screen and you cannot touch anything they did not
share.

**Handing a computer to a colleague.** You prepare a single program with the
settings already inside and give it to them. They run it, the computer appears to
you, and you can reach it. They never handle a password, and you never ask them
to read values off a screen.

## The journey

```mermaid
flowchart LR
    A["You, somewhere else"] --> B["Ask for one file"]
    B --> C["The owner already chose which folder is shared"]
    C --> D["The computer at home answers"]
    D --> E["You get the file"]
    E --> F["Nothing else on that computer was reachable"]
```

## What makes it different

- **Nothing is published.** The computer you reach never gets a public address,
  so there is nothing for a scanner to find.
- **The limit is set by the owner, not by the middle.** Whoever runs the relay
  cannot grant themselves a folder the owner did not share.
- **Access is not a permission.** Being allowed to talk to a computer is a
  separate question from being allowed to do something on it, so a stolen access
  grant does not also carry a stolen permission.
- **One program, no setup for the recipient.** A prepared program carries its
  settings inside, so the person receiving it does not configure anything.

## What you can do today

The first release is deliberately read-only for files.

- See what is inside a shared folder.
- Check a file's size, its permissions and when it last changed.
- Read a file's contents.
- Run one command inside a shared folder, if the owner granted that separately.
- Writing is refused. It is refused on purpose rather than left unfinished, so
  the answer does not depend on what a computer claims to support.

Running a command is a separate grant, not part of reading. A command runs with
the rights of the account that started the program and is not held inside the
shared folder, so an owner who shares a folder for reading has not thereby agreed
to run programs in it.

## Why the door is built this way

Three separate grants guard three different questions, and each one is checked by
the party that issued it.

| Grant | Issued by | Checked by | Answers |
|---|---|---|---|
| Connection grant | The relay operator | The relay | May this computer connect at all |
| Caller grant | The relay operator | The relay | May this person use the relay |
| Computer grant | The computer itself | The computer itself | May this person act on this computer |

Two properties follow, and they are the reason for the split.

**No grant carries a permission.** A grant answers "you may talk to me". The
owner's list answers "and you may do this". Keeping them apart is what stops a
stolen grant from also being a stolen permission.

**The relay never receives the grant of the computer it relays for.** It forwards
the proof and keeps no copy, so it cannot create one, cannot check one and cannot
recognise one later. A relay that merely promised not to store the secret would
still hold it for the length of every request; one that never receives it has
nothing to leak. The visible consequence is honest: the relay cannot tell a valid
proof from an invalid one, so it passes the computer's refusal back instead of
claiming a check it never performed.

Grants are never sent over the wire. Each request carries a one-time proof tied
to the moment it was made, and each checker remembers the proofs it has already
accepted, so a captured request cannot be used twice. The proof protects the
grant and the request, not the file contents, so the connection itself is what
keeps a response private.

## Supported platforms

Linux, macOS and Windows. The folder limit works the same way on all three, so
the difference between platforms is a set of path rules rather than a second
implementation. Windows adds its own rules for names the system reserves, for
extra data that can be attached to a file, and for comparing names regardless of
letter case.

## Status

Available, and read-only for files. The relay, the program that dials out, the
exchange between them, the command you run and the three read operations are
implemented and tested at every level, including deliberately hostile cases.

The rules about who may do what, what a command may do, and which settings exist
are recorded as design documents rather than an approved final specification.
Several improvements are designed but not released; they describe intended
behaviour and are not a promise of the current build.

## License

MIT. See LICENSE. Questions and reports are welcome through the repository's
issue tracker.

Developers: see src/topsailai_connector/docs/DEVELOPMENT.md.
