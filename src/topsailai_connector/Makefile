# Author: DawsonLin
# Purpose: Build, verify and test the TopsailAI Connector locally.
#
# Binaries are written to bin/ so a launcher script can find them by a stable
# path. Every test artifact is written to .tmp/, which is ignored by git, so a
# test run never leaves output in the source tree.

SHELL := /bin/bash

# `.SHELLFLAGS` is the special variable Make uses to build the shell command
# line; the leading dot is required. A plain `SHELLFLAGS` is an ordinary
# variable that Make silently ignores, which is how the first attempt at this
# fix did nothing.
#
# `-o pipefail` makes a recipe fail when any stage of a pipeline fails. Without
# it the exit status of `go test ... | tee log` is tee's status, so a failing
# suite reported success as long as tee could write the log. That defect hid a
# real BDD failure for three commits; see
# issues/issue-make-check-masks-suite-failures.md.
#
# Only `pipefail` is added. `-e` and `-u` would change nothing here: every recipe
# line already runs in its own shell, so Make stops at the first failing line
# without help, and no recipe uses a shell variable that could be unset.
.SHELLFLAGS := -o pipefail -c

# BIN_DIR and TMP_DIR are overridable from the command line, so a release build
# can write somewhere other than bin/ without editing this file:
#
#   make build BIN_DIR=/usr/local/bin
#   make build BIN_DIR=/tmp/release
#
# `?=` rather than `:=` is what makes that work: a command-line assignment wins
# over a `?=` default, and a plain `:=` would silently ignore it.
BIN_DIR ?= bin
TMP_DIR ?= .tmp
# ENV_DIR is where the packaging credential record (env.<timestamp>) is written.
# It follows BIN_DIR by default, so an operator finds it beside the artifact, and
# it is a separate knob because a test that ran `make package` would otherwise
# leave a never-expiring credential in the folder artifacts are copied from.
ENV_DIR ?= $(BIN_DIR)
SERVER_PKG := ./cmd/connector-server
NODE_PKG := ./cmd/connector-node
CLI_PKG := ./cmd/connector-cli


# Component package groups. A component-level test target runs only the packages
# that belong to that component, so a change to the Node can be verified without
# waiting for the Server suite and vice versa. The three groups are disjoint and
# together cover every package under cmd/ and internal/, which is where all unit
# tests live. The suites under tests/ are not in any group: they are tagged and
# have their own targets (integration, bdd, e2e), so a component run never
# silently skips them by pretending to include them.
SERVER_PKGS := ./internal/server/... ./cmd/connector-server/...
NODE_PKGS := ./internal/node/... ./cmd/connector-node/...
SHARED_PKGS := ./internal/protocol/... ./internal/security/...

COVERAGE_FILE := $(TMP_DIR)/coverage.out
COVERAGE_HTML := $(TMP_DIR)/coverage.html

# Packaging inputs. `make package` builds one executable with the configuration
# compiled in, and that the operator can address with the CLI immediately. Set
# PACKAGE_EMBED_CONFIG=0, or run `make package-zip`, for a zip that a user unzips
# and starts instead.
#
# The two required inputs are the Server address and the folders to expose:
#
#   make package \
#     PACKAGE_SERVER_URL=https://connector.example.com:8443 \
#     PACKAGE_SCOPES='project=/home/me/project tool=/opt/tool'
#
# PACKAGE_SCOPES takes one or more `name=path` entries. The paths are the paths
# on the machine that will run the Node, not on this build host, because the
# bundle turns them into a policy file when it starts. A path containing spaces
# is easier to supply through PACKAGE_SCOPES_FILE, which takes a file with the
# same `name=path` lines.
#
# PACKAGE_TUNNEL_TOKEN is optional. When it is set, the bundle carries the token
# in a 0600 file so the user needs no further configuration; when it is unset,
# the bundle requires CONNECTOR_NODE_TUNNEL_TOKEN in the environment.
#
# PACKAGE_ALLOW_FILESYSTEM_ROOT is off by default and is the only way a bundle
# can expose a whole volume. When it is set to 1, the bundle's start script
# accepts a scope whose path is a drive root (`C:\`) or `/`, and the generated
# policy carries `allow_filesystem_root: true`. The Node still refuses such a
# scope unless that key is present, so the decision is written down at packaging
# time by the operator who understands the blast radius, rather than by whoever
# receives the bundle and edits scopes.txt. The bundle's own config directory
# stays unreadable through such a scope: the Node denies it by resolved path and
# omits it from a listing.
#
# PACKAGE_EMBED_CONFIG selects the packaging mode, and it defaults to 1: `make
# package` produces one executable instead of a zip. The Server URL, the policy
# and, when PACKAGE_TUNNEL_TOKEN is set, the tunnel token are compiled into the
# binary, so the recipient runs it and the Node connects with no configuration
# file and no environment variable.
#
# Set PACKAGE_EMBED_CONFIG=0 to get the zip instead. The zip is the mode to pick
# when the recipient must edit the scopes themselves, when the policy must be
# reloadable on SIGHUP, or when one artifact must not carry the Server-wide
# tunnel token.
#
# The identity is not embedded by default. It is generated on first start,
# polled every second and rewritten by `regenerate`, and two copies of one binary
# would share a node-id, which makes the Server's registry evict the first.
#
# PACKAGE_EMBED_IDENTITY=1 embeds it anyway, because an operator who ships a Node
# to someone else must otherwise ask that person to run two commands and report a
# secret before the CLI can address the machine. The embedded values are seeds,
# not authorities: the binary writes them on first start when the file does not
# exist, and the file wins once it does, so `regenerate` and `credential remove`
# keep working. The values are recorded in bin/env.<timestamp> at mode 0600.
#
# One package is for one recipient. Two copies share one node id and one
# credential, so the second copy to connect evicts the first and revoking one
# recipient revokes both.
#
# A binary built this way carries a credential, so the Node adds its own
# executable to the deny list: a scope that contains the binary cannot serve it.
# The values are stored as plain text in the binary, so `strings` recovers them.
# A leaked zip exposes one Node's identity; a leaked embedded binary exposes the
# tunnel token, which gates every Node on that Server.
#
# PACKAGE_GOOS and PACKAGE_GOARCH default to this host, so a bundle for the
# operator's own machine needs no platform argument. `make package-windows`
# sets them to windows/amd64.
PACKAGE_NAME ?= connector-node-$(PACKAGE_GOOS)-$(PACKAGE_GOARCH)
PACKAGE_GOOS ?= $(shell go env GOOS)
PACKAGE_GOARCH ?= $(shell go env GOARCH)
PACKAGE_SERVER_URL ?=
PACKAGE_SCOPES ?=
PACKAGE_SCOPES_FILE ?=
PACKAGE_TUNNEL_TOKEN ?=
PACKAGE_ALLOW_FILESYSTEM_ROOT ?=
PACKAGE_EMBED_CONFIG ?= 1
PACKAGE_EMBED_IDENTITY ?=
PACKAGE_NODE_KEY_ID ?= bundle-caller
PACKAGE_EMBED_STATELESS ?=
PACKAGE_PERMISSIONS ?= read list stat

# ---- Version contract -------------------------------------------------------
# VERSION at the project folder is the single source of truth for the product
# version. It holds the base version only, for example 0.1.0, and it does not move
# during development; only a release changes it.
#
# The contract is the same one the three TopsailAI repositories implement, so one
# version string means one thing across the product:
#
#   base        0.1.0                                  what VERSION holds
#   development 0.1.0-0.dev<UTC commit time>.<short>    what a plain build produces
#   release     0.1.0-<revision>                        what `make release` produces
#
# The revision is a Debian-style packaging revision, not a build number and not a
# release counter: -1 is the first packaging of upstream 0.1.0, and -2 means the
# same upstream version was repackaged because the packaging itself was wrong. It
# resets to 1 whenever the upstream version changes. It is carried by the artifact
# name and the image tag and is never injected into a binary or an image label,
# because an artifact claiming 0.1.0-1 would name a version no release ever had.
#
# The product version is never derived from `git describe`: that command answers
# "which tag is nearest", which varies by checkout, by fetched tags and by tree
# state, so it cannot be the product version.
#
# Every string is derived by scripts/version.sh and nowhere else. A second
# derivation would be a second answer to a question the file already answers, and
# the two would eventually disagree about what a valid version is.
VERSION_FILE := $(CURDIR)/VERSION
VERSION_SCRIPT := $(CURDIR)/scripts/version.sh
RELEASE_GUARD := $(CURDIR)/scripts/release-guard.sh
IMAGE_BUILDER := $(CURDIR)/scripts/build-image.sh

# VERSION is read from the file and from nowhere else. A command-line or
# environment VERSION is refused rather than honoured: the artifact would then
# carry a string this Makefile never printed, and the tag and the artifact of one
# release would disagree. `override` keeps the file's value authoritative even when
# the variable was set elsewhere, and check-version refuses the override out loud
# so it is never silently ignored.
VERSION_ORIGIN := $(origin VERSION)
override VERSION := $(shell cat $(VERSION_FILE) 2>/dev/null)

# The commit and the commit's own time identify the source. The timestamp is read
# from the commit rather than from the clock, so one commit produces one version on
# every machine and a clock step cannot invert the ordering. TZ=UTC keeps the value
# independent of the builder's time zone.
#
# Nothing here assumes a hash length. This repository uses SHA-256 objects, so a
# full commit is 64 hexadecimal characters and `--short` yields 7; a sibling
# repository uses SHA-1 and yields 40 and 7. Every hash comes from git.
COMMIT ?= $(shell git rev-parse HEAD 2>/dev/null)
SHORT_COMMIT ?= $(shell git rev-parse --short HEAD 2>/dev/null)
COMMIT_TIME ?= $(shell TZ=UTC git show -s --format=%cd --date=format:%Y%m%d%H%M%S HEAD 2>/dev/null)

# The shared development version string. The image tag and the bundle name are this
# exact string, because two spellings for one build is a divergence waiting to
# happen. It carries no '~' and no '+': both are legal in a Debian version and both
# are rejected by Docker as an invalid reference format, so the dot-and-hyphen form
# is the intersection of the two grammars. The revision starts with '0' so a
# development build sorts below its own release, whose revision starts with a
# non-zero digit.
DEV_VERSION := $(VERSION)-0.dev$(COMMIT_TIME).$(SHORT_COMMIT)

# The release revision. It defaults to 1 and is stated only when it differs.
REVISION ?= 1
RELEASE_VERSION := $(VERSION)-$(REVISION)

# The linker flag that stamps the product version into a binary.
#
# It carries the BASE version, not DEV_VERSION and not RELEASE_VERSION. The
# development stamp and the packaging revision are artifact metadata: a binary
# claiming 0.1.0-1 would name a version no release ever had, and one claiming
# 0.1.0-0.dev<time>.<commit> would repeat the commit that the revision suffix
# already prints. The image label carries the base version for the same reason, so
# the binary and the image of one build agree.
#
# The value is injected rather than read at run time because the module build
# information cannot carry it: debug.ReadBuildInfo reports Main.Version, which is
# "(devel)" for a working-tree build and is a struct field the runtime fills in, so
# -ldflags cannot reach it. internal/helpdispatch.injectedVersion is the seam.
#
# A plain `go build` passes no flag and the binary falls back to the build
# information, so an unstamped binary still reports something truthful instead of an
# empty string. That is why this is a variable a recipe passes rather than a
# requirement baked into the source.
#
# BUILD_DATE is the moment the bytes were produced, in RFC3339 UTC with the Z offset,
# which is the shape the version contract names. It is injected rather than read from
# the toolchain because the toolchain records vcs.time, the commit's own time: two
# builds of one commit are different bytes, so the commit time cannot answer "which
# bytes am I running".
#
# SOURCE_DATE_EPOCH is honoured when it is set, because a reproducible build must be
# able to pin the stamp; otherwise the current time is used. The value is computed
# once per make invocation so every binary of one build reports the same instant.
BUILD_DATE := $(shell if [ -n "$$SOURCE_DATE_EPOCH" ]; then \
	date -u -d "@$$SOURCE_DATE_EPOCH" +%Y-%m-%dT%H:%M:%SZ; \
	else date -u +%Y-%m-%dT%H:%M:%SZ; fi)

VERSION_LDFLAGS := -X topsailai_connector/internal/helpdispatch.injectedVersion=$(VERSION)
VERSION_LDFLAGS += -X topsailai_connector/internal/helpdispatch.injectedBuildDate=$(BUILD_DATE)

# The version scheme a development build must use. Locked with `override` on
# purpose: `make image VERSION_SCHEME=semver-release` must not turn a development
# build into a release. The release path is `make release` and nothing else, so the
# public targets carry no parameter that decides a release.
override VERSION_SCHEME := semver-dev

# The version a development build must produce, derived from VERSION and the commit
# time. Locked for the same reason: a caller-supplied expectation would make the
# guard compare the artifact against the caller's own claim, which proves nothing
# about what was built.
override EXPECTED_VERSION := $(DEV_VERSION)

# The release target's own channel into the build recipes. These are private: they
# are not a public interface, they are not documented as one, and a development
# build ignores them. The release target sets them on the sub-make command line,
# which is the only place they are ever assigned.
_RELEASE_SCHEME =
_RELEASE_EXPECTED =

# The values the recipes actually use. A development build falls back to the locked
# development values above; the release target supplies its own.
_EFFECTIVE_SCHEME = $(if $(_RELEASE_SCHEME),$(_RELEASE_SCHEME),$(VERSION_SCHEME))
_EFFECTIVE_EXPECTED = $(if $(_RELEASE_EXPECTED),$(_RELEASE_EXPECTED),$(EXPECTED_VERSION))

# The image coordinates. IMAGE_NAME and IMAGE_TAG are overridable so a deployment
# can push to its own registry without editing this file. IMAGE_TAG defaults to the
# development version, so a plain `make image` never produces a release tag.
IMAGE_NAME ?= connector-server
IMAGE_TAG ?= $(DEV_VERSION)
BASE_IMAGE ?= alpine:latest

# The Debian package coordinates. The package is the host deployment artifact:
# the image is for a container runtime, the package is for a machine that runs
# the Server under systemd. Both carry the same binary and the same version
# string, so an operator can match a running container to an installed package
# without a lookup table.
#
# DEB_OUTPUT_DIR and DEB_BUILD_DIR are overridable so a release build can write
# the artifact outside the source tree, for example into a mounted volume or a CI
# artifact directory. Both default under the project folder, which is git-ignored.
#
# The staging tree is kept separate from the output directory on purpose: a
# staging tree inside the output directory would be swept by `deb-clean` and
# would also be picked up by a `dpkg -i *.deb` glob if it ever held a package.
DEB_OUTPUT_DIR ?= $(CURDIR)/build/output
DEB_BUILD_DIR ?= $(CURDIR)/.tmp/deb
DEB_BUILDER := $(CURDIR)/scripts/make-deb.sh
DEB_CLIENT_BUILDER := $(CURDIR)/scripts/make-deb-client.sh

# The unit suite is what `go test ./...` runs. Integration and BDD suites are
# behind build tags so a plain unit run stays fast and needs no built binary.
UNIT_TAGS :=
INTEGRATION_TAGS := integration
BDD_TAGS := bdd
.PHONY: help build build-server build-node build-cli vet test test-unit test-server test-node test-shared test-version test-race coverage coverage-html integration bdd e2e measure measure-optin check fmt clean build-windows test-windows-compile package package-windows version check-version image deb deb-client deb-inspect deb-clean release release-check

help:
	@echo "Targets:"
	@echo "  build           Build connector-server, connector-node and connector-cli into $(BIN_DIR)/"
	@echo "  build-server    Build only connector-server into $(BIN_DIR)/"
	@echo "  build-node      Build only connector-node into $(BIN_DIR)/"
	@echo "  build-cli       Build only connector-cli into $(BIN_DIR)/"
	@echo "  vet             Run go vet on every package"
	@echo "  test            Run the unit test suite"
	@echo "  test-unit       Run the unit test suite"
	@echo "  test-server     Run the unit tests of the Server component only"
	@echo "  test-node       Run the unit tests of the Node component only"
	@echo "  test-shared     Run the unit tests of the shared packages only"
	@echo "  test-version    Run the version-contract suite against scratch repositories"
	@echo "  test-race       Run the unit and integration suites under the race detector"
	@echo "  coverage        Run the unit suite and report per-package coverage"
	@echo "  coverage-html   Write an HTML coverage report to $(COVERAGE_HTML)"
	@echo "  integration     Build the binaries, then run the integration suite"
	@echo "  bdd             Run the Gherkin scenarios in tests/bdd/"
	@echo "  e2e             Build the binaries, then drive real processes and a real bundle"
	@echo "  measure         Measure one file.read on both sides and fail on a budget regression"
	@echo "  measure-optin   Measure the raw byte stream against the JSON envelope on one process pair"
	@echo "  check           vet, unit, coverage, race, integration, bdd and e2e in that order"
	@echo "  fmt             Format every Go source file"
	@echo "  build-windows   Cross-compile the Node for windows/amd64, arm64 and 386"
	@echo "  test-windows-compile  Compile the windows test binaries and run vet for windows"
	@echo "  package         Build a zip a user unzips and starts; needs PACKAGE_SERVER_URL and PACKAGE_SCOPES"
	@echo "  package-windows Build that zip for windows/amd64"
	@echo "  version         Print the base, development and release versions of this checkout"
	@echo "  check-version   Refuse to build when VERSION is missing, malformed or overridden"
	@echo "  image           Build the Server image for this checkout as a development build"
	@echo "  deb             Build the Server and Client Debian packages into $(DEB_OUTPUT_DIR)"
	@echo "  deb-client      Build the Client Debian package into $(DEB_OUTPUT_DIR)"
	@echo "  deb-inspect     Report the package's control fields, conffiles and file list"
	@echo "  deb-clean       Remove the package output and staging trees"
	@echo "  release-check   Verify the release conditions without building or touching a ref"
	@echo "  release         Verify, build and verify the image and package, then tag and push v<VERSION>"
	@echo "  clean           Remove build and test artifacts"
	@echo ""
	@echo "Variables:"
	@echo "  BIN_DIR         Where binaries are written. Default bin. Override with"
	@echo "                  'make build BIN_DIR=/somewhere/else'"
	@echo "  TMP_DIR         Where test artifacts are written. Default .tmp"
	@echo "  ENV_DIR         Where the packaging credential record is written."
	@echo "                  Default follows BIN_DIR. A test that runs 'make"
	@echo "                  package' sets it to a scratch folder so a live"
	@echo "                  secret never lands in the folder artifacts are"
	@echo "                  copied from"
	@echo "  PACKAGE_SERVER_URL  Server address the bundle dials. Required by package."
	@echo "                      http/https is accepted and converted to ws/wss"
	@echo "  PACKAGE_SCOPES      Folders to expose, as name=path entries. Required"
	@echo "                      by package. Example:"
	@echo "                      'PACKAGE_SCOPES=project=/home/me/project tool=/opt/tool'"
	@echo "  PACKAGE_SCOPES_FILE A file of name=path lines, for paths with spaces"
	@echo "  PACKAGE_ALLOW_FILESYSTEM_ROOT  Set to 1 to let a bundle expose a whole"
	@echo "                      volume (C:\\ or /). Off by default. The Node still"
	@echo "                      denies the bundle's own config directory"
	@echo "  PACKAGE_TUNNEL_TOKEN Optional tunnel_token to embed in the bundle"
	@echo "  PACKAGE_EMBED_CONFIG  Packaging mode. Default 1: one executable with"
	@echo "                      the configuration compiled in, needing no file and"
	@echo "                      no environment variable. Set to 0 for a zip, which"
	@echo "                      the recipient can edit and reload. The executable"
	@echo "                      carries the tunnel token, so treat it as a"
	@echo "                      credential: a leak exposes every Node on the Server"
	@echo "  PACKAGE_EMBED_IDENTITY  Set to 1 to generate the node id and the node"
	@echo "                      credential at packaging time and compile them in, so"
	@echo "                      the CLI can address the Node without asking the"
	@echo "                      recipient. Off by default. The values are recorded"
	@echo "                      in bin/env.<timestamp> at mode 0600. One package is"
	@echo "                      for one recipient: two copies share one node id and"
	@echo "                      one credential. The file on the target machine wins"
	@echo "                      once it exists, so regenerate and credential remove"
	@echo "                      still work"
	@echo "  PACKAGE_NODE_KEY_ID Key id of the generated credential. Default"
	@echo "                      bundle-caller. Public, so it may appear in a ticket"
	@echo "  PACKAGE_NAME        Bundle name. Default connector-node-<goos>-<goarch>"
	@echo "  PACKAGE_GOOS        Target OS. Default this host"
	@echo "  PACKAGE_GOARCH      Target architecture. Default this host"

build: build-server build-node build-cli

# Every build path passes VERSION_LDFLAGS, so no binary of one build reports a
# different version from its siblings. A path that forgot it would produce a binary
# printing "devel" beside two printing 0.1.0, which is the defect this seam exists to
# remove; tests/version/binary_version_test.go runs `make build` and compares all
# three, so a forgotten flag fails the suite rather than shipping.
#
# The Server binary is built statically, because the only consumer of this path is
# the container image and that image is alpine, which links musl rather than glibc.
# Measured 2026-12-14: the default build links libc, libresolv and libpthread, and
# running it in alpine:latest fails with "exec /cs: no such file or directory" --
# a message that names the binary and hides the real cause, a missing interpreter.
# The static build reports "statically linked" and runs in the same image. This is
# the same CGO value the deb and release recipes already pass, so every artifact of
# one build now carries one binary rather than two that differ in linkage.
build-server:
	@mkdir -p $(BIN_DIR)
	CGO_ENABLED=0 go build -ldflags '$(VERSION_LDFLAGS)' -o $(BIN_DIR)/connector-server $(SERVER_PKG)

build-node:
	@mkdir -p $(BIN_DIR)
	go build -ldflags '$(VERSION_LDFLAGS)' -o $(BIN_DIR)/connector-node $(NODE_PKG)

build-cli:
	@mkdir -p $(BIN_DIR)
	go build -ldflags '$(VERSION_LDFLAGS)' -o $(BIN_DIR)/connector-cli $(CLI_PKG)

vet:
	go vet ./...

test: test-unit

test-unit:
	@mkdir -p $(TMP_DIR)
	go test -count=1 -tags '$(UNIT_TAGS)' ./... 2>&1 | tee $(TMP_DIR)/unit-test.log

# Component-level unit runs. Each one covers a disjoint package group, so a
# failure names the component that broke instead of leaving the reader to work it
# out from a package path. `make test` remains the full run and is what `check`
# uses, because a component run alone would not notice a change that broke the
# other side.
test-server:
	@mkdir -p $(TMP_DIR)
	go test -count=1 -tags '$(UNIT_TAGS)' $(SERVER_PKGS) 2>&1 | tee $(TMP_DIR)/unit-test-server.log

test-node:
	@mkdir -p $(TMP_DIR)
	go test -count=1 -tags '$(UNIT_TAGS)' $(NODE_PKGS) 2>&1 | tee $(TMP_DIR)/unit-test-node.log

test-shared:
	@mkdir -p $(TMP_DIR)
	go test -count=1 -tags '$(UNIT_TAGS)' $(SHARED_PKGS) 2>&1 | tee $(TMP_DIR)/unit-test-shared.log

# The version-contract suite. It is a separate target because it is behind the
# `version` build tag, and `go test ./...` silently skips a directory whose files
# are all excluded by build constraints: measured 2026-12-12, `go test ./...`
# exited 0 while `go test ./tests/version/` failed with "build constraints exclude
# all Go files". A suite that `check` never runs is a suite that rots, so this
# target is wired into `check` explicitly rather than left to the wildcard.
#
# The suite needs git, because every case builds a scratch repository and runs the
# real scripts against it. It needs no docker and no built binary, so it stays fast
# enough to run on every check.
test-version:
	@mkdir -p $(TMP_DIR)
	go test -count=1 -tags 'version' ./tests/version/... 2>&1 | tee $(TMP_DIR)/version-test.log

# The race detector is a separate target rather than a flag on test-unit,
# because it needs cgo and roughly doubles the run time, and because a data race
# is invisible to an ordinary run: the Server keeps its routing registry behind a
# mutex and the Node watches its identity file from a goroutine, so a plain
# `go test` reports success whether or not those two are correct. `check` depends
# on this target so a race cannot reach a commit.
#
# The integration suite is included because it is the only suite that drives the
# listener and the dialer at the same time. It builds its own Node binary into a
# temporary directory, so this target needs no `build` dependency and cannot
# overwrite a binary an operator is using.
#
# What this target does not cover: the Node process the integration suite spawns
# is built without `-race`, so only the in-process Server and Node code is
# instrumented. A race inside the spawned binary would still be missed, and
# closing that gap would mean building the test binary with `-race` as well.
#
# `-race` requires cgo, so this target needs a C toolchain. That is a real
# requirement rather than a preference: a host without one cannot run the race
# detector at all, and silently skipping it would restore the blind spot this
# target exists to close.
test-race:
	@mkdir -p $(TMP_DIR)
	go test -count=1 -race -tags '$(UNIT_TAGS)' ./... 2>&1 | tee $(TMP_DIR)/race-unit.log
	go test -count=1 -race -tags '$(INTEGRATION_TAGS)' ./tests/integration/... 2>&1 | tee $(TMP_DIR)/race-integration.log

# Coverage is reported per package rather than as one number, because a single
# total hides the package that is actually untested. The profile is written to
# .tmp/ so a coverage run leaves nothing in the source tree.
coverage:
	@mkdir -p $(TMP_DIR)
	go test -count=1 -tags '$(UNIT_TAGS)' -coverprofile=$(COVERAGE_FILE) ./... 2>&1 | tee $(TMP_DIR)/coverage.log
	@go tool cover -func=$(COVERAGE_FILE) | tail -1

coverage-html: coverage
	@go tool cover -html=$(COVERAGE_FILE) -o $(COVERAGE_HTML)
	@echo "wrote $(COVERAGE_HTML)"

# The integration suite runs the real binaries, so it builds them first. It is
# tagged so `go test ./...` does not try to run it without a binary present.
integration: build
	@mkdir -p $(TMP_DIR)
	go test -count=1 -tags '$(INTEGRATION_TAGS)' ./tests/integration/... 2>&1 | tee $(TMP_DIR)/integration-test.log

# The BDD suite reads the Gherkin files in tests/bdd/ and runs the steps they
# name. It needs no built binary, because every scenario drives a library call.
bdd:
	@mkdir -p $(TMP_DIR)
	go test -count=1 -tags '$(BDD_TAGS)' ./tests/bdd/... 2>&1 | tee $(TMP_DIR)/bdd-test.log

# The end-to-end suite drives two real processes over a real socket, so it builds
# the binaries first. Depending on build is what stops a stale binary in bin/ from
# answering for source that has since changed, which would make a green run a lie.
#
# run.sh proves one read and the three refusals. reconnect.sh proves what a single
# connection cannot show: that a dead Node is refused instead of hanging, that a
# restarted Node recovers, that concurrent reads keep their own answers, and that a
# second Node with the same identity replaces the first without the first evicting
# it on the way out. long_run.sh restarts the real Node twenty times and asserts the
# Server's own log balances established against closed channels, which is the
# process-level evidence that no registration is left behind.
#
# deep_nesting.sh proves depth does not weaken the fence across the wire: it reads,
# stats and lists at nine depths up to 200, refuses a symlink planted at depth 20,
# reports that symlink without following it, and refuses a path over the grammar
# limit. The unit test proves the same property in-process, but a depth limit could
# also come from the frame cap, the JSON encoding or the CLI's own argument parsing,
# none of which the unit test touches.
#
# manual_probe.sh is the only script that asserts the secrets never reach a log: it
# greps the Server log for the node credential secret, the client credential secret
# and the tunnel token, and asserts the node credential secret appears exactly once
# in the Node log, from the first-run print. It also covers a dot component being
# refused rather than normalised, which no other script asserts. It is named
# "manual" because it was written to be read
# line by line, not because it needs a human: it picks its own port, starts and stops
# its own processes by exact PID, and exits non-zero on failure, so it runs here.
#
# windows_deep_nesting.sh is deliberately absent. It exercises the Windows path rules
# and cannot run on this host: wine resolves paths through the Linux filesystem, so it
# does not enforce MAX_PATH and a tree Windows refuses would pass there. The Windows
# coverage that does run here is test-windows-compile, which compiles the Windows test
# binaries; the live Windows evidence is recorded in docs/permission-design.md.
#
# verify_package.sh is the only check that exercises the delivery path: it builds a
# real zip, unzips it, and starts the bundle with the bundle's own start script
# rather than with a command written for the test. A bundle that is well formed but
# cannot start is exactly the failure the other scripts cannot see, because they
# never run the artifact that is handed to another person. It also asserts the
# filesystem-root opt-in: off by default, on only when the packaging operator asked
# for it, and never a way to allow the home directory.
e2e: build
	@mkdir -p $(TMP_DIR)
	bash tests/e2e/start.sh 2>&1 | tee $(TMP_DIR)/e2e-test.log
	bash tests/e2e/run.sh 2>&1 | tee -a $(TMP_DIR)/e2e-test.log
	bash tests/e2e/reconnect.sh 2>&1 | tee -a $(TMP_DIR)/e2e-test.log
	bash tests/e2e/long_run.sh 2>&1 | tee -a $(TMP_DIR)/e2e-test.log
	bash tests/e2e/deep_nesting.sh 2>&1 | tee -a $(TMP_DIR)/e2e-test.log
	bash tests/e2e/manual_probe.sh 2>&1 | tee -a $(TMP_DIR)/e2e-test.log
	bash tests/e2e/verify_package.sh 2>&1 | tee -a $(TMP_DIR)/e2e-test.log

# `measure` is the resource check, and it is deliberately not part of `check`.
#
# A 64 MiB measurement takes minutes and its absolute numbers move with host load,
# so putting it in `check` would make the standard suite slow and flaky. It is a
# separate target so it is discoverable in `help` and runnable on demand and in a
# release check.
#
# The two scripts are separate on purpose. `measure_read.sh` measures and reports;
# it does not judge, because a threshold with no baseline is a guess with a test
# around it. `check_budget.sh` reads that report and compares it with the rule in
# `docs/resource-baseline.md`. Merging them would make the report unusable as raw
# evidence and would put the threshold somewhere other than next to the baseline it
# implements.
#
# No cleanup is added here. `measure_read.sh` already stops the exact PIDs that
# `start.sh` recorded, through its own EXIT trap. A second cleanup path in this
# recipe could disagree with that one, and a cleanup that reports success is not a
# cleanup that happened.
#
# Sizes are overridable so a quick run and a release run can differ without editing
# this file: `make measure MEASURE_SIZES="1 16 64"`.
MEASURE_SIZES ?= 1 16 64
measure: build
	@mkdir -p $(TMP_DIR)
	bash tests/e2e/start.sh 2>&1 | tee $(TMP_DIR)/measure.log
	bash tests/e2e/measure_read.sh $(MEASURE_SIZES) 2>&1 | tee -a $(TMP_DIR)/measure.log
	bash tests/e2e/check_budget.sh 2>&1 | tee -a $(TMP_DIR)/measure.log

# `measure-optin` measures the raw byte stream against the JSON envelope on the
# same two processes, so the difference between the two reports is the cost of the
# envelope and nothing else.
#
# It is a separate target rather than a mode of `measure` because it answers a
# different question. `measure` asks "does one file.read stay inside the budget";
# this asks "did opting in to the raw stream actually remove the envelope". Merging
# them would make the budget report contain two ratios that mean different things.
#
# The wrapper owns the process lifetime. `measure_optin.sh` deliberately does not,
# because it must run twice against one pair of processes, so a target calling it
# directly would leak the Server and the Node on every run.
MEASURE_OPTIN_SIZE ?= 16
measure-optin: build
	@mkdir -p $(TMP_DIR)
	bash tests/e2e/measure_optin_pair.sh $(MEASURE_OPTIN_SIZE) 2>&1 | tee $(TMP_DIR)/measure-optin.log

# Windows is a supported platform for the Node, so the Node must be compiled for
# it on every check. The Server is deployed on Linux and is not built here: a
# Windows Server binary would be a build nobody runs, and a target that produces
# one invites the belief that the Server is supported there.
#
# The cross build is not a substitute for running the suite on Windows, but it is
# the only check that catches a POSIX-only import or a syscall that does not exist
# on Windows. Without it nothing in this repository ever compiles for Windows.
build-windows:
	@mkdir -p $(TMP_DIR)/xbuild
	GOOS=windows GOARCH=amd64 go build -ldflags '$(VERSION_LDFLAGS)' -o $(TMP_DIR)/xbuild/connector-node-amd64.exe $(NODE_PKG)
	GOOS=windows GOARCH=arm64 go build -ldflags '$(VERSION_LDFLAGS)' -o $(TMP_DIR)/xbuild/connector-node-arm64.exe $(NODE_PKG)
	GOOS=windows GOARCH=386 go build -ldflags '$(VERSION_LDFLAGS)' -o $(TMP_DIR)/xbuild/connector-node-386.exe $(NODE_PKG)
	@echo "built the Node for windows/amd64, windows/arm64 and windows/386"

# Compiling the test binaries proves the test code is portable too. A test that
# imports syscall or calls Mkfifo compiles on Linux and breaks the Windows build,
# so the test sources are part of the platform contract rather than a local
# convenience.
test-windows-compile:
	@mkdir -p $(TMP_DIR)/xbuild
	GOOS=windows GOARCH=amd64 go vet ./...
	GOOS=windows GOARCH=amd64 go test -c -o $(TMP_DIR)/xbuild/node.test.exe ./internal/node/
	GOOS=windows GOARCH=amd64 go test -c -o $(TMP_DIR)/xbuild/policy.test.exe ./internal/node/policy/
	GOOS=windows GOARCH=amd64 go test -c -o $(TMP_DIR)/xbuild/protocol.test.exe ./internal/protocol/
	GOOS=windows GOARCH=amd64 go test -c -o $(TMP_DIR)/xbuild/security.test.exe ./internal/security/
	GOOS=windows GOARCH=amd64 go test -c -o $(TMP_DIR)/xbuild/connector-node.test.exe ./cmd/connector-node/
	@echo "compiled the windows test binaries"

# package builds one executable with the configuration compiled in, and that the
# operator can address with the CLI immediately. Set PACKAGE_EMBED_CONFIG=0, or
# run `make package-zip`, for a zip that a user unzips and starts instead.
#
# It depends on build-node because the zip mode generates the node id and the node
# credential with the host build of the Node. Generating either with a second
# implementation here would be a second definition of the credential format, and
# the two would eventually disagree about what a valid credential is. The default
# mode does not read the host binary, because the id and the credential are created
# on the target machine, so the dependency is only load-bearing for the zip.
#
# The scope paths are not baked into a policy file. A policy requires absolute
# paths, and the build host's paths are not the user's paths, so the bundle
# carries an editable scopes.txt and its start script writes policy.yaml on the
# machine that will serve the files. That is what makes the same zip usable on a
# machine whose folders this host has never seen.
#
# The artifact is a credential artifact either way. The default mode compiles the
# configuration into one executable, so the file carries the tunnel token and a
# leak exposes every Node on that Server. The zip mode carries the Node's identity
# pair, and the tunnel token when PACKAGE_TUNNEL_TOKEN is set, so a leak exposes
# one Node. The script prints what the artifact carries and says so rather than
# leaving it to be discovered.
package: build-node
	@PACKAGE_NAME='$(PACKAGE_NAME)' \
	PACKAGE_GOOS='$(PACKAGE_GOOS)' \
	PACKAGE_GOARCH='$(PACKAGE_GOARCH)' \
	PACKAGE_SERVER_URL='$(PACKAGE_SERVER_URL)' \
	PACKAGE_SCOPES='$(PACKAGE_SCOPES)' \
	PACKAGE_SCOPES_FILE='$(PACKAGE_SCOPES_FILE)' \
	PACKAGE_TUNNEL_TOKEN='$(PACKAGE_TUNNEL_TOKEN)' \
	PACKAGE_ALLOW_FILESYSTEM_ROOT='$(PACKAGE_ALLOW_FILESYSTEM_ROOT)' \
	PACKAGE_EMBED_CONFIG='$(PACKAGE_EMBED_CONFIG)' \
	PACKAGE_EMBED_IDENTITY='$(PACKAGE_EMBED_IDENTITY)' \
	PACKAGE_EMBED_STATELESS='$(PACKAGE_EMBED_STATELESS)' \
	PACKAGE_PERMISSIONS='$(PACKAGE_PERMISSIONS)' \
	PACKAGE_NODE_KEY_ID='$(PACKAGE_NODE_KEY_ID)' \
	PACKAGE_VERSION='$(VERSION)' \
	PACKAGE_BUILD_DATE='$(BUILD_DATE)' \
	BIN_DIR='$(BIN_DIR)' \
	ENV_DIR='$(ENV_DIR)' \
	TMP_DIR='$(TMP_DIR)' \
	bash packaging/build-package.sh

# package-windows is the same bundle for windows/amd64, which is the platform the
# Node is most often handed to a user on. It is a separate target rather than a
# variable the caller must remember, because forgetting it produces a Linux
# binary in a zip that a Windows user cannot run, and the failure appears on
# their machine rather than here.
package-windows:
	@$(MAKE) --no-print-directory package PACKAGE_GOOS=windows PACKAGE_GOARCH=amd64

# package-embedded is kept as an explicit spelling of the default mode: one
# executable with the Server URL, the policy and, when PACKAGE_TUNNEL_TOKEN is
# set, the tunnel token compiled in. It now only restates the default, so a
# script that already calls it keeps working after the default changed.
#
# The identity is not embedded by default, so the recipient runs the binary once
# with `id` to create it. PACKAGE_EMBED_IDENTITY=1 embeds it as a seed instead,
# and the summary the script prints says which of the two happened.
package-embedded:
	@$(MAKE) --no-print-directory package PACKAGE_EMBED_CONFIG=1

# package-embedded-windows is package-embedded for windows/amd64.
package-embedded-windows:
	@$(MAKE) --no-print-directory package PACKAGE_EMBED_CONFIG=1 PACKAGE_GOOS=windows PACKAGE_GOARCH=amd64

# package-zip is the opt-out: a zip with a start script, an editable scopes.txt
# and a policy the Node reloads on SIGHUP. It exists as a named target so a
# caller who wants the zip does not have to remember the variable.
package-zip:
	@$(MAKE) --no-print-directory package PACKAGE_EMBED_CONFIG=0

# package-zip-windows is package-zip for windows/amd64.
package-zip-windows:
	@$(MAKE) --no-print-directory package PACKAGE_EMBED_CONFIG=0 PACKAGE_GOOS=windows PACKAGE_GOARCH=amd64

# package-stateless builds one executable that runs with no file at all: the
# Server URL, the policy, the tunnel token, the node id, the credential and the
# stateless mode are compiled in, so the recipient runs it and the Node connects.
#
# The scope set is chosen by PACKAGE_GOOS, because a policy naming both C:\ and /
# cannot start. filepath.IsAbs is platform-specific, so on Linux the Windows entry
# is a relative path, and a relative path is a startup failure rather than a
# tolerated absence. Measured:
#
#   connector-node: load authority: scope "windows": path "C:\\" is relative;
#   a relative path resolves differently per launch
#
# Linux therefore gets one scope rooted at /, and Windows gets one scope per drive
# letter, a=A:\ through z=Z:\. A drive with no volume behind it is tolerated: the
# scope stays defined, keeps its grant, and answers not_found until the volume
# appears and the Node restarts. That is what makes one artifact usable on a
# machine whose drive letters differ from the build host's.
#
# allow_filesystem_root is set, because every default scope is a filesystem root.
# The artifact therefore exposes the whole machine, and the deny list is what keeps
# the Node's own config directory unreadable. That is a deliberate decision for a
# delivery whose purpose is "reach this machine", and it is stated in the summary
# the packaging script prints.
#
# Every permission is granted, but only read, list and stat are implemented in this
# version: file.write and command.exec are refused at dispatch, before the policy is
# consulted, so granting them changes nothing a caller can observe.
#
# The node id, the key id and the secret are generated here and compiled in, and
# the same values are written to an env file beside the artifact at mode 0600, so
# the operator can configure the CLI without asking the recipient for anything.
STATELESS_SCOPES ?= $(shell if [ '$(PACKAGE_GOOS)' = windows ]; then \
	for d in a b c d e f g h i j k l m n o p q r s t u v w x y z; do \
		printf '%s=%s:\\ ' "$$d" "$$(printf '%s' "$$d" | tr 'a-z' 'A-Z')"; done; \
	else printf 'linux=/'; fi)

package-stateless:
	@$(MAKE) --no-print-directory package \
		PACKAGE_EMBED_CONFIG=1 \
		PACKAGE_EMBED_IDENTITY=1 \
		PACKAGE_EMBED_STATELESS=1 \
		PACKAGE_ALLOW_FILESYSTEM_ROOT=1 \
		PACKAGE_PERMISSIONS='read write list stat exec' \
		PACKAGE_SCOPES='$(STATELESS_SCOPES)'

# package-stateless-windows is package-stateless for windows/amd64, with the drive
# letter scopes. It is a separate target rather than a variable the caller must
# remember, because forgetting it produces a Linux binary whose policy names /,
# and the failure appears on the recipient's machine.
package-stateless-windows:
	@$(MAKE) --no-print-directory package-stateless PACKAGE_GOOS=windows PACKAGE_GOARCH=amd64


# ---- Version targets --------------------------------------------------------

# Print the version strings this checkout would produce, so a wrong value is
# visible before an artifact exists. It is the only place a human reads the
# version, and it reads the same derivation the build uses.
version: check-version
	@bash $(VERSION_SCRIPT) --project-dir $(CURDIR) --revision $(REVISION)

# Refuse to build when VERSION is missing, is not a 0.x.y product version, or was
# supplied from outside the file. A build that cannot read the single source of
# truth must not invent a number, because an invented number is a second answer to
# a question the file already answers.
#
# The override is refused rather than honoured. The artifact would otherwise carry
# a string this Makefile never printed, and the tag and the artifact of one release
# would disagree. The refusal names the file, because the file is the only place
# the value may come from.
check-version:
	@case "$(VERSION_ORIGIN)" in \
		undefined) ;; \
		*) echo "error: VERSION was set on the command line or in the environment, but $(VERSION_FILE) is the only source of the product version; edit the file instead of overriding it" >&2; exit 1 ;; \
	esac
	@bash $(VERSION_SCRIPT) --project-dir $(CURDIR) --revision $(REVISION) --print base >/dev/null

# Build the Server container image for this checkout. This is a development build:
# it carries the immutable development tag and does not move `latest`. Only
# `make release` produces a release version.
#
# The image is built from a staged context, because docker/Dockerfile copies
# `connector-server` from the context root while the binary lives in bin/. Staging
# keeps the tracked Dockerfile untouched; copying the binary into docker/ and
# deleting it afterwards would be a workaround a SIGKILL leaves behind.
#
# The tag is derived, not chosen. A caller that passes IMAGE_TAG a value other than
# the development version is refused, because an artifact whose tag disagrees with
# its content is the defect this path exists to prevent.
image: check-version build-server
	@bash $(IMAGE_BUILDER) \
		--project-dir $(CURDIR) \
		--tag '$(IMAGE_TAG)' \
		--image-name '$(IMAGE_NAME)' \
		--base-image '$(BASE_IMAGE)' \
		--bin-dir '$(BIN_DIR)' \
		--tmp-dir '$(TMP_DIR)'

# Build the Server Debian package for this checkout. This is a development build:
# it carries the timestamped development version and does not take a release
# version. Only `make release` produces a release package.
#
# The package is the host deployment artifact, and the image is the container one.
# They are separate targets rather than one because a host that runs the Server
# under systemd needs no container runtime, and a container host needs no dpkg.
# Both carry the same binary and the same version string, so the two artifacts of
# one build agree about what they are.
#
# The binary is built statically here rather than by depending on build-server,
# because build-server produces the dynamically linked binary the image uses and
# a package that installed it would need a libc the target may not have. Measured
# 2026-12-13: the default build links libresolv, libpthread and libc; the static
# build reports `not a dynamic executable`. The static build is written to the
# same bin/ path so the packager has one place to look, and `make image` rebuilds
# the dynamic one when it needs it.
#
# The version is derived by the packager from VERSION and the commit, and the
# produced package is the authority: `make deb` prints the version read back from
# the package it just built.
#
# Both packages are built here: the Server package and the Client package. They
# are two packages rather than one because the two roles install onto different
# hosts: a Server host needs the unit and the conffile, a client host needs only
# the CLI, and one package carrying both would put a systemd unit on every
# client machine. `deb-client` builds the Client package alone.
deb: check-version
	@echo "==> Clearing the packaging output so no stale package survives"
	@$(DEB_CLEAN_COMMANDS)
	@mkdir -p $(BIN_DIR)
	CGO_ENABLED=0 go build -ldflags '$(VERSION_LDFLAGS)' -o $(BIN_DIR)/connector-server $(SERVER_PKG)
	@bash $(DEB_BUILDER) \
		--project-dir $(CURDIR) \
		--output-dir '$(DEB_OUTPUT_DIR)' \
		--build-dir '$(DEB_BUILD_DIR)' \
		--revision $(REVISION) \
		--bin-dir '$(BIN_DIR)'
	CGO_ENABLED=0 go build -ldflags '$(VERSION_LDFLAGS)' -o $(BIN_DIR)/connector-cli $(CLI_PKG)
	@bash $(DEB_CLIENT_BUILDER) \
		--project-dir $(CURDIR) \
		--output-dir '$(DEB_OUTPUT_DIR)' \
		--build-dir '$(DEB_BUILD_DIR)' \
		--revision $(REVISION) \
		--bin-dir '$(BIN_DIR)'
	@ls -lh $(DEB_OUTPUT_DIR)/*.deb

# Build the Client package alone. Only the Client package's own output is cleared,
# so a Server package built a moment earlier in the same output directory survives:
# clearing the whole directory here would delete the artifact the operator just
# built and leave a release with one package instead of two.
deb-client: check-version
	@[ -n "$(DEB_OUTPUT_DIR)" ] || { echo "DEB_OUTPUT_DIR is empty; refusing to clean" >&2; exit 1; }
	@rm -f "$(DEB_OUTPUT_DIR)"/topsailai-connector-client_*.deb
	@mkdir -p $(BIN_DIR)
	CGO_ENABLED=0 go build -ldflags '$(VERSION_LDFLAGS)' -o $(BIN_DIR)/connector-cli $(CLI_PKG)
	@bash $(DEB_CLIENT_BUILDER) \
		--project-dir $(CURDIR) \
		--output-dir '$(DEB_OUTPUT_DIR)' \
		--build-dir '$(DEB_BUILD_DIR)' \
		--revision $(REVISION) \
		--bin-dir '$(BIN_DIR)'
	@ls -lh $(DEB_OUTPUT_DIR)/*.deb

# Report what the package contains and how it is declared, which is the check that
# matters before handing a package to a host. conffiles is a separate control file
# rather than a control field, so it is read from the control archive; dpkg-deb -f
# cannot report it.
deb-inspect:
	@for package in $(DEB_OUTPUT_DIR)/*.deb; do \
		[ -f "$${package}" ] || continue; \
		echo "=== $${package} ==="; \
		dpkg-deb -f "$${package}" Package Version Architecture Depends Recommends; \
		echo "--- conffiles ---"; \
		dpkg-deb --ctrl-tarfile "$${package}" | tar -xO ./conffiles 2>/dev/null \
			|| echo "(none)"; \
		echo "--- contents ---"; \
		dpkg-deb -c "$${package}" | awk '{print $$1, $$6, $$7, $$8}'; \
		echo ""; \
	done

# Remove the staging tree and the built packages. Keeping the packages would leave
# a stale version behind for the next `dpkg -i *.deb`.
#
# Both paths are guarded against an empty value: an empty override would turn the
# removal into a path relative to the filesystem root, which is never what the
# caller meant.
#
# The commands live in a variable because `release` must clear the same two paths
# before it builds, and the release recipe may not contain `$(MAKE)`: make executes
# a recipe line containing it even under -n, so a dry run would delete the output it
# was only meant to preview. One variable is one implementation, so the two targets
# cannot drift into clearing different things.
#
# The guard runs first and the removal second, in one shell block, so a failed guard
# stops the removal rather than reporting it afterwards.
define DEB_CLEAN_COMMANDS
[ -n "$(DEB_OUTPUT_DIR)" ] || { echo "DEB_OUTPUT_DIR is empty; refusing to clean" >&2; exit 1; }; \
[ -n "$(DEB_BUILD_DIR)" ] || { echo "DEB_BUILD_DIR is empty; refusing to clean" >&2; exit 1; }; \
rm -rf "$(DEB_BUILD_DIR)"; \
rm -f "$(DEB_OUTPUT_DIR)"/topsailai-connector-server_*.deb; \
rm -f "$(DEB_OUTPUT_DIR)"/topsailai-connector-client_*.deb; \
echo "removed $(DEB_BUILD_DIR) and $(DEB_OUTPUT_DIR)/*.deb"
endef

deb-clean:
	@$(DEB_CLEAN_COMMANDS)

# Verify the mechanical half of the release conditions without building anything
# and without touching a ref. It is a separate target so an operator can check a
# checkout before committing to a release, and so a test can run it directly.
#
# It proves the tree is releasable, not that the release is authorised: a REVISION
# variable proves only that someone typed it, not who.
release-check:
	@bash $(RELEASE_GUARD) --project-dir $(CURDIR) --revision $(REVISION)

# Release one version: verify the tree, build the image with the release version,
# verify the artifact, then create and push the tag.
#
# This is the only release entry point. `make image` is a development build and no
# flag turns it into a release, because VERSION_SCHEME and EXPECTED_VERSION are
# locked with `override` and the release path supplies its own values through the
# private _RELEASE_* channel.
#
# REVISION is the packaging revision and defaults to 1: `0.x.y-1` is the first
# packaging of upstream `0.x.y`, and `-2` means the same upstream version was
# repackaged because the packaging itself was wrong. It resets to 1 when the
# upstream version changes. It is not a build number and not a release counter.
#
# A wrong default is caught rather than silent: the tag is `v0.x.y` and carries no
# revision, so a second releaser is refused by the tag-exists guard, which names the
# next revision as the remedy.
#
# The tag and the push live in one shell block that contains no $(MAKE), because
# make executes a recipe line containing $(MAKE) even under -n, so a dry run would
# create and push the tag it was only meant to preview. Measured 2026-12-12: a
# scratch recipe printed SIDE-EFFECT-RAN under `make -n` for exactly that reason.
# With no $(MAKE) anywhere in this recipe, `make -n release` prints every command
# and executes none of them.
#
# The artifact is verified before the tag is created, because a tag names a release
# and a release whose artifact disagrees with it cannot be rolled back to a single
# pair. The verification is a script rather than a block here so that a test can
# execute it.
release: build-server
	@bash $(RELEASE_GUARD) --project-dir $(CURDIR) --revision $(REVISION) --check-remote
	@echo "==> Clearing the packaging output so no stale package survives"
	@$(DEB_CLEAN_COMMANDS)
	@echo "==> Releasing $(RELEASE_VERSION) from commit $(COMMIT)"
	@echo "==> Tag will be v$(VERSION)"
	@bash $(IMAGE_BUILDER) \
		--project-dir $(CURDIR) \
		--release \
		--revision $(REVISION) \
		--image-name '$(IMAGE_NAME)' \
		--base-image '$(BASE_IMAGE)' \
		--bin-dir '$(BIN_DIR)' \
		--tmp-dir '$(TMP_DIR)'
	@echo "==> Building the release package $(RELEASE_VERSION)"
	CGO_ENABLED=0 go build -ldflags '$(VERSION_LDFLAGS)' -o $(BIN_DIR)/connector-server $(SERVER_PKG)
	@bash $(DEB_BUILDER) \
		--project-dir $(CURDIR) \
		--output-dir '$(DEB_OUTPUT_DIR)' \
		--build-dir '$(DEB_BUILD_DIR)' \
		--release \
		--revision $(REVISION) \
		--bin-dir '$(BIN_DIR)'
	@echo "==> Building the release client package $(RELEASE_VERSION)"
	CGO_ENABLED=0 go build -ldflags '$(VERSION_LDFLAGS)' -o $(BIN_DIR)/connector-cli $(CLI_PKG)
	@bash $(DEB_CLIENT_BUILDER) \
		--project-dir $(CURDIR) \
		--output-dir '$(DEB_OUTPUT_DIR)' \
		--build-dir '$(DEB_BUILD_DIR)' \
		--release \
		--revision $(REVISION) \
		--bin-dir '$(BIN_DIR)'
	@echo "==> Packages built and their versions read back"
	@docker tag '$(IMAGE_NAME):$(RELEASE_VERSION)' '$(IMAGE_NAME):sha-$(SHORT_COMMIT)'
	@docker tag '$(IMAGE_NAME):$(RELEASE_VERSION)' '$(IMAGE_NAME):latest'
	@echo "==> Tagged $(IMAGE_NAME):sha-$(SHORT_COMMIT) and $(IMAGE_NAME):latest"
	@version=$$(cat $(VERSION_FILE)); \
	release_tag="v$$version"; \
	git tag -a "$$release_tag" -m "Release $$release_tag" || exit 1; \
	git push origin "$$release_tag" || exit 1; \
	remote_commit=$$(git ls-remote --tags origin "refs/tags/$$release_tag^{}" | awk '{print $$1}'); \
	if [ -z "$$remote_commit" ]; then \
		echo "ERROR: tag $$release_tag is not visible on origin" >&2; \
		exit 1; \
	fi; \
	if [ "$$remote_commit" != "$$(git rev-parse HEAD)" ]; then \
		echo "ERROR: tag $$release_tag on origin points at [$$remote_commit], not at HEAD [$$(git rev-parse HEAD)]" >&2; \
		exit 1; \
	fi; \
	echo "==> Verified on origin: tag $$release_tag points at $$remote_commit"
	@echo "==> Released $(RELEASE_VERSION); tag v$(VERSION) is on origin"
	@echo "==> Note: this proves someone ran the command, not who approved it."
check: vet test-unit test-version coverage test-race integration bdd e2e build-windows test-windows-compile

fmt:
	go fmt ./...

# Remove build and test artifacts, including the Debian package output.
#
# The package output is removed here for the same reason the binary is: a stale
# artifact beside a fresh one is how a "newest file in the directory" lookup reads
# the wrong build, and how a `dpkg -i *.deb` glob installs a version nobody meant
# to ship. Measured 2026-12-13: before this line existed, `build/output` was not
# even git-ignored, so a build also showed up as a source change.
#
# The staging tree is removed too. It is regenerated on every build and never
# reused, so keeping it only grows the disk.
clean:
	@echo "removing $(BIN_DIR), $(TMP_DIR) and $(DEB_OUTPUT_DIR)"
	rm -rf $(BIN_DIR) $(TMP_DIR)
	rm -rf $(DEB_OUTPUT_DIR)
