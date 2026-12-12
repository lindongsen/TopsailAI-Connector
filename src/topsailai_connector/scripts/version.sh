#!/usr/bin/env bash
# Author: DawsonLin
# Purpose: Derive every version string this project can produce, from the VERSION
#          file and the commit, and from nothing else.
#
# Why this is a script and not a block of Makefile text: a guard written inline in
# a recipe can only be tested by grepping the recipe, and a grep cannot notice that
# the two sides of a comparison are different kinds of version. That is exactly how
# a release check in a sibling repository compared an image's product-version label
# against a package's release version — two fields defined to differ — so the check
# could never pass and the release path was unreachable while every grep-based test
# stayed green. The derivation therefore has a seam a test can execute.
#
# The contract, which is the same one the three TopsailAI repositories implement:
#
#   * VERSION holds the bare product version, for example 0.1.0. It is the single
#     source of truth and it does not move during development; only a release
#     changes it.
#   * A development build is <VERSION>-0.dev<UTC commit time>.<short commit>. The
#     timestamp is read from the commit rather than from the clock, so one commit
#     produces one string on every machine and a clock step cannot invert the
#     ordering. The revision starts with 0 so a development build sorts below its
#     own release.
#   * A release is <VERSION>-<revision>. The revision is a Debian-style packaging
#     revision, not a build number and not a release counter: -1 is the first
#     packaging of upstream 0.x.y, and -2 means the same upstream version was
#     repackaged because the packaging itself was wrong. It resets to 1 whenever
#     the upstream version changes.
#   * The revision is packaging metadata and is never injected into a binary or an
#     image label. A binary that reported 0.1.0-1 would claim a version no release
#     ever had, and an operator comparing it against a tag would find no such tag.
#
# The product version is never derived from `git describe`. That command answers
# "which tag is nearest", which varies by checkout, by fetched tags and by tree
# state, so it cannot be the product version.
#
# Nothing here assumes a hash length. This repository uses SHA-256 objects, so a
# full commit is 64 hexadecimal characters and `--short` yields 7; a sibling
# repository uses SHA-1 and yields 40 and 7. Every hash is obtained from git and
# never sliced to a fixed width.
#
# Exit status:
#   0  the requested value was derived
#   1  a refusal: the project is not in a state that has a version
#   2  a usage error

set -euo pipefail

usage() {
    cat <<'USAGE'
Derive the version strings of this project from VERSION and the commit.

Usage:
  version.sh [options]

Options:
  --project-dir DIR   The project folder holding VERSION. Defaults to the parent
                      of the folder this script lives in, so a caller that runs it
                      from anywhere gets the project it belongs to.
  --print FIELD       What to print. One of: base, dev, release, commit,
                      short-commit, commit-time, tree-state, all. Default: all.
  --revision N        The packaging revision used for the release string.
                      Default 1. It must be a positive integer without a leading
                      zero, because 0.1.0-01 and 0.1.0-1 compare equal under dpkg
                      and one version must not have two spellings.
  --expect-base V     Refuse unless VERSION holds exactly V. This is how a caller
                      states the version it believes it is building, so a
                      disagreement is a failure instead of a silent substitution.
                      The value is compared against the file, never used in place
                      of it: a caller-supplied expectation that replaced the file
                      would make every later check compare the caller's claim
                      against itself.

Exit status: 0 derived, 1 refused, 2 usage error.
USAGE
}

fail() {
    echo "version: $*" >&2
    exit 1
}

usage_error() {
    echo "version: $*" >&2
    usage >&2
    exit 2
}

script_dir=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
project_dir=$(cd "$script_dir/.." && pwd)
print_field=all
revision=1
expect_base=

while [ "$#" -gt 0 ]; do
    case "$1" in
    --project-dir)
        [ "$#" -ge 2 ] || usage_error "--project-dir needs a value"
        project_dir=$2
        shift 2
        ;;
    --print)
        [ "$#" -ge 2 ] || usage_error "--print needs a value"
        print_field=$2
        shift 2
        ;;
    --revision)
        [ "$#" -ge 2 ] || usage_error "--revision needs a value"
        revision=$2
        shift 2
        ;;
    --expect-base)
        [ "$#" -ge 2 ] || usage_error "--expect-base needs a value"
        expect_base=$2
        shift 2
        ;;
    -h | --help)
        usage
        exit 0
        ;;
    *)
        usage_error "unknown argument [$1]"
        ;;
    esac
done

[ -d "$project_dir" ] || fail "the project folder [$project_dir] does not exist"
project_dir=$(cd "$project_dir" && pwd)

version_file="$project_dir/VERSION"

# --- The base version -------------------------------------------------------
# Read from the file and from nowhere else. An environment or command-line value
# is refused by the Makefile before this script runs, and this script refuses a
# disagreement through --expect-base, so the file stays the only authority.
[ -f "$version_file" ] || fail "$version_file is missing; the product version has one source and this is it"

base_version=$(tr -d '[:space:]' <"$version_file")
[ -n "$base_version" ] || fail "$version_file is empty; it must hold a 0.x.y product version"

# The grammar is checked rather than assumed, because a value such as 0.1 or
# 0.1.0.0 would produce a version string that no tag and no package can carry.
case "$base_version" in
*[!0-9.]*)
    fail "$version_file holds [$base_version], which is not a 0.x.y product version"
    ;;
esac
case "$base_version" in
*.*.*.*)
    fail "$version_file holds [$base_version], which has more than three components"
    ;;
esac
if ! printf '%s' "$base_version" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+$'; then
    fail "$version_file holds [$base_version], which is not a 0.x.y product version"
fi

# The major stays 0 until 1.0.0 is authorised. This is a product decision, not a
# formatting rule, so it is refused out loud rather than left to convention.
case "$base_version" in
0.*) ;;
*)
    fail "$version_file holds [$base_version]; the scheme is 0.x.y and the major stays 0 until 1.0.0 is authorised"
    ;;
esac

if [ -n "$expect_base" ] && [ "$expect_base" != "$base_version" ]; then
    fail "the caller expected [$expect_base] but $version_file holds [$base_version]; the file is the only source of the product version"
fi

# --- The revision -----------------------------------------------------------
# Validated here rather than at the point of use, because a non-numeric revision
# would otherwise reach an artifact name and fail after the artifact existed,
# leaving a half-finished release.
case "$revision" in
'' | *[!0-9]*)
    fail "REVISION [$revision] must be a positive integer"
    ;;
0 | 0*)
    fail "REVISION [$revision] must be a non-zero integer without a leading zero, so a release sorts above every development build"
    ;;
esac

# --- The commit -------------------------------------------------------------
# Every value comes from git, so a checkout that is not a repository is refused
# instead of producing a version with an empty commit field.
git -C "$project_dir" rev-parse --git-dir >/dev/null 2>&1 ||
    fail "$project_dir is not inside a git repository, so the commit that identifies this build cannot be read"

commit=$(git -C "$project_dir" rev-parse HEAD 2>/dev/null) ||
    fail "cannot read the commit of HEAD in $project_dir"
short_commit=$(git -C "$project_dir" rev-parse --short HEAD 2>/dev/null) ||
    fail "cannot read the short commit of HEAD in $project_dir"
commit_time=$(TZ=UTC git -C "$project_dir" show -s --format=%cd --date=format:%Y%m%d%H%M%S HEAD 2>/dev/null) ||
    fail "cannot read the commit time of HEAD in $project_dir"

[ -n "$commit" ] || fail "the commit of HEAD is empty"
[ -n "$short_commit" ] || fail "the short commit of HEAD is empty"
[ -n "$commit_time" ] || fail "the commit time of HEAD is empty"

# The tree state is reported as its own field, never as a `<hash>-dirty` suffix,
# so the commit stays a pure hash that `git cat-file -t` accepts. It is scoped to
# the project folder because that is where the build reads source from; a scratch
# directory elsewhere in the repository is a property of the checkout, not of the
# product, and the release guard states that distinction separately.
#
# The resolved VERSION file is added to the scope, because the version has one
# home at the repository root and the project folder reaches it through a
# relative symlink. A scope of `.` alone cannot see a change to a file outside
# the project folder, so an edited VERSION would be reported as `clean` while the
# build would stamp a different version. Measured 2026-12-13: with the root
# VERSION modified, `git status --porcelain -- .` from the project folder printed
# nothing, while the same command scoped to the file printed ` M VERSION`.
#
# When VERSION is a real file inside the project folder, as it is in the scratch
# repositories the version suite builds, the resolved path is already inside the
# scope and naming it again changes nothing.
version_real=$(realpath "$version_file" 2>/dev/null) || version_real=
if [ -n "$(git -C "$project_dir" status --porcelain -- . "$version_real" 2>/dev/null)" ]; then
    tree_state=dirty
else
    tree_state=clean
fi

# --- The derived strings ----------------------------------------------------
dev_version="$base_version-0.dev$commit_time.$short_commit"
release_version="$base_version-$revision"

case "$print_field" in
base) printf '%s\n' "$base_version" ;;
dev) printf '%s\n' "$dev_version" ;;
release) printf '%s\n' "$release_version" ;;
commit) printf '%s\n' "$commit" ;;
short-commit) printf '%s\n' "$short_commit" ;;
commit-time) printf '%s\n' "$commit_time" ;;
tree-state) printf '%s\n' "$tree_state" ;;
all)
    printf 'product version: %s\n' "$base_version"
    printf 'dev version:     %s\n' "$dev_version"
    printf 'release version: %s\n' "$release_version"
    printf 'commit:          %s\n' "$commit"
    printf 'short commit:    %s\n' "$short_commit"
    printf 'commit time:     %s\n' "$commit_time"
    printf 'tree state:      %s\n' "$tree_state"
    ;;
*)
    usage_error "unknown --print field [$print_field]"
    ;;
esac
