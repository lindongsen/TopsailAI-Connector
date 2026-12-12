# Author: DawsonLin
# Purpose: The repository-root entry point for building, verifying and releasing
#          the Connector.
#
# The repository is the release unit: one repository, one product, one version,
# one tag. `src/topsailai_connector/` is code organisation, not a release
# boundary, so the version file and the release entry point live here and the
# build logic stays beside the code it builds.
#
# This file forwards every target to the project Makefile and adds no logic of
# its own. A second copy of the build rules would be a second answer to
# questions the project Makefile already answers, and the two would eventually
# disagree about what a build produces.
#
# Why forwarding is safe under `make -n`:
#
#   Make executes a recipe line that contains `$(MAKE)` even when `-n` is given,
#   because the line is how a recursive build is started. That is not a dry-run
#   hole here: make exports `-n` through `MAKEFLAGS`, so the sub-make also runs
#   dry and prints the commands instead of running them. Measured 2026-12-13: a
#   probe recipe whose sub-make ran `touch` printed the command under
#   `make -n release` and created no file.
#
#   Command-line variables travel the same way. `make build BIN_DIR=/tmp/x` at
#   this root reaches the project Makefile with `BIN_DIR` set, because a
#   command-line assignment is exported to the sub-make through `MAKEFLAGS`.
#
# The project folder is derived from this file's own location rather than from
# the caller's working directory, so `make -C <repo> ...` and a `make` run from
# inside the repository both reach the same project.

SHELL := /bin/bash

# The folder holding this Makefile, with a trailing slash removed. `abspath`
# makes it independent of how the caller spelled the path, and `lastword
# MAKEFILE_LIST` is this file because it is the first one read.
REPO_ROOT := $(patsubst %/,%,$(dir $(abspath $(lastword $(MAKEFILE_LIST)))))
PROJECT_DIR := $(REPO_ROOT)/src/topsailai_connector
PROJECT_MAKEFILE := $(PROJECT_DIR)/Makefile

# `make` with no target shows the project's help, which is the only target list
# that stays correct without being maintained twice.
.DEFAULT_GOAL := help

.PHONY: FORCE
FORCE:

# Stop make from trying to remake this file through the catch-all below. Without
# this line make considers `Makefile` a target with no rule, matches `%`, and
# forwards a target named "Makefile" to the sub-make on every run.
Makefile: ;

# Every target is forwarded, including one this file has never heard of, so a
# target added to the project Makefile is reachable from the root immediately.
# `FORCE` makes the rule always applicable, so a directory or file in the
# repository root that happens to share a target's name cannot shadow it.
%: FORCE
	@if [ ! -f "$(PROJECT_MAKEFILE)" ]; then \
		echo "error: $(PROJECT_MAKEFILE) is missing; this root Makefile only forwards to it" >&2; \
		exit 1; \
	fi
	@$(MAKE) --no-print-directory -C "$(PROJECT_DIR)" $@
