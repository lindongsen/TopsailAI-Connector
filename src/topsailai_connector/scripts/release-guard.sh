#!/usr/bin/env bash
# Author: DawsonLin
# Purpose: Verify the mechanical half of the release conditions, and refuse when
#          any of them fails. This is a pre-tag gate: it runs before the tag
#          exists, because the release sequence tags the commit only after the
#          artifacts are built and verified. A gate that required HEAD to be
#          already tagged could only pass after the tag existed, so it could never
#          stop a bad release.
#
# What it cannot check is the other half: that a human approved this release. A
# REVISION variable proves only that someone typed it, not who, so approval is the
# act of running `make release` itself and is never presented as machine
# guaranteed. This script therefore proves the tree is releasable, not that the
# release is authorised.
#
# Why the cleanliness check is two checks rather than one:
#
#   * A modification of any tracked file anywhere in the repository is refused,
#     because the artifacts would then contain code that is not in the commit the
#     tag points at, so the tag would name source that does not match the bytes.
#   * An untracked file inside the project folder is refused, because the build
#     reads source from that folder and an untracked file there could be compiled
#     into the artifact.
#   * An untracked file elsewhere in the repository is tolerated, because it is a
#     property of the checkout rather than of the product. Measured 2026-12-12:
#     the repository root holds an untracked `.tmp/` written by the agent launcher,
#     so a repo-wide `git status --porcelain` refuses every release on this host
#     for a reason that has nothing to do with the release. A guard that is always
#     red is a guard everyone learns to bypass.
#
# Exit status:
#   0  the release conditions hold
#   1  a condition failed; the message names it and the remedy
#   2  a usage error

set -euo pipefail

usage() {
    cat <<'USAGE'
Verify the mechanical release conditions of this project.

Usage:
  release-guard.sh [options]

Options:
  --project-dir DIR   The project folder holding VERSION. Defaults to the parent
                      of the folder this script lives in.
  --revision N        The packaging revision. Default 1.
  --expect-base V     Refuse unless VERSION holds exactly V. The value is compared
                      against the file, never used in place of it.
  --check-remote      Also refuse when the tag is already visible on origin. Off by
                      default, because a dry run must not require network access;
                      the release target turns it on for the real run.

Exit status: 0 releasable, 1 refused, 2 usage error.
USAGE
}

fail() {
    echo "release-guard: $*" >&2
    exit 1
}

usage_error() {
    echo "release-guard: $*" >&2
    usage >&2
    exit 2
}

script_dir=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
project_dir=$(cd "$script_dir/.." && pwd)
revision=1
expect_base=
check_remote=0

while [ "$#" -gt 0 ]; do
    case "$1" in
    --project-dir)
        [ "$#" -ge 2 ] || usage_error "--project-dir needs a value"
        project_dir=$2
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
    --check-remote)
        check_remote=1
        shift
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

# --- The version, through the one derivation ---------------------------------
# The guard does not re-derive the version. A second derivation is a second answer
# to a question the file already answers, and the two would eventually disagree
# about what a valid version is. It asks the derivation script instead, which also
# validates the grammar, the revision and the commit.
version_args=(--project-dir "$project_dir" --revision "$revision")
if [ -n "$expect_base" ]; then
    version_args+=(--expect-base "$expect_base")
fi

base_version=$(bash "$script_dir/version.sh" "${version_args[@]}" --print base) ||
    fail "the version derivation refused this project; see the message above"
release_version=$(bash "$script_dir/version.sh" "${version_args[@]}" --print release) ||
    fail "the release version could not be derived; see the message above"

# --- The version must be committed ------------------------------------------
# A tag names a commit. If VERSION is not in that commit, the tag would name a
# release whose own source does not state the version it released.
#
# VERSION is a relative symlink to the repository-root file, because the
# repository is the release unit and the version has one home. The comparison
# therefore has to be made against the file the link resolves to, not against
# the link: `git show HEAD:<path>` on a symlink returns the link text
# (`../../VERSION`), so comparing it with the version would refuse every
# releasable tree. Measured 2026-12-13 in a scratch repository.
#
# Both paths are checked, because both are part of the commit: the real file
# holds the version, and the link is what makes the project folder answer with
# it. A commit that tracked only one of them would leave the other absent from
# the tagged source.
version_link="$project_dir/VERSION"
version_real=$(realpath "$version_link" 2>/dev/null) || version_real=
[ -n "$version_real" ] ||
    fail "$version_link does not resolve; it must point at the repository-root VERSION file"

repo_root=$(git -C "$project_dir" rev-parse --show-toplevel 2>/dev/null) || repo_root=
[ -n "$repo_root" ] ||
    fail "cannot find the repository root of $project_dir"

version_path=$(git -C "$repo_root" ls-files --full-name -- "$version_real" 2>/dev/null) ||
    fail "cannot list the tracked files of $repo_root"
[ -n "$version_path" ] ||
    fail "VERSION is not tracked by git, so no commit contains it; add and commit it before releasing"

link_path=$(git -C "$repo_root" ls-files --full-name -- "$version_link" 2>/dev/null) || link_path=
[ -n "$link_path" ] ||
    fail "$version_link is not tracked by git, so the project folder would have no version in the tagged commit; add and commit it before releasing"

head_version=$(git -C "$repo_root" show "HEAD:$version_path" 2>/dev/null) || head_version=
[ -n "$head_version" ] ||
    fail "HEAD does not contain [$version_path]; commit VERSION before releasing"

head_version=$(printf '%s' "$head_version" | tr -d '[:space:]')
if [ "$head_version" != "$base_version" ]; then
    fail "VERSION in the working tree [$base_version] differs from HEAD [$head_version]; commit the VERSION change first"
fi

# --- The tree must be releasable --------------------------------------------
# A tracked file modified anywhere in the repository means the artifacts would
# contain code that is not in the tagged commit.
tracked_changes=$(git -C "$project_dir" status --porcelain --untracked-files=no 2>/dev/null) ||
    fail "cannot read the working tree state of $project_dir"
if [ -n "$tracked_changes" ]; then
    echo "release-guard: the working tree has modified tracked files; a release is built from a commit" >&2
    printf '%s\n' "$tracked_changes" >&2
    exit 1
fi

# An untracked file inside the project folder could be compiled into the artifact.
untracked_here=$(git -C "$project_dir" status --porcelain --untracked-files=all -- . 2>/dev/null |
    grep -E '^\?\?' || true)
if [ -n "$untracked_here" ]; then
    echo "release-guard: the project folder holds untracked files; the build reads source from here, so they must be committed or removed" >&2
    printf '%s\n' "$untracked_here" >&2
    exit 1
fi

# --- The tag must not exist -------------------------------------------------
# A tag is never moved, so an existing tag means this version is already released
# and a second release of it would rewrite what the tag means. The refusal names
# the remedy, because repackaging an already-released version is a legitimate
# need: it takes a higher revision and no second tag.
#
# Idempotent release: if the tag already exists and points at HEAD, the release
# is already done and we skip. If the tag exists but points at a different commit,
# that is an error (the tag names a different version).
release_tag="v$base_version"
if git -C "$project_dir" rev-parse -q --verify "refs/tags/$release_tag" >/dev/null 2>&1; then
    tag_commit=$(git -C "$project_dir" rev-parse -q --verify "refs/tags/${release_tag}^{commit}" 2>/dev/null || true)
    head_commit=$(git -C "$project_dir" rev-parse HEAD)
    if [ "$tag_commit" = "$head_commit" ]; then
        echo "release-guard: tag [$release_tag] already points at HEAD [$head_commit]; release is idempotent, skipping"
        exit 0
    else
        fail "tag [$release_tag] exists but points at [$tag_commit], not HEAD [$head_commit]; a tag is never moved. To repackage the already-released version $base_version, run: make release REVISION=$((revision + 1))"
    fi
fi

if [ "$check_remote" = "1" ]; then
    # A local-only check proves nothing about what other checkouts can see. The
    # peeled form is asked for because a ref that merely exists may point at a
    # different commit, for example a tag left by an earlier attempt.
    remote_tag=$(git -C "$project_dir" ls-remote --tags origin "refs/tags/$release_tag" 2>/dev/null |
        awk '{print $2}' | head -1) || remote_tag=
    if [ -n "$remote_tag" ]; then
        next_revision=$((revision + 1))
        fail "tag [$release_tag] already exists on origin; a tag is never moved. To repackage the already-released version $base_version, run: make release REVISION=$next_revision"
    fi
fi

# --- Report -----------------------------------------------------------------
# Printed before anything irreversible happens, so a wrong value is visible while
# it is still reversible.
commit=$(bash "$script_dir/version.sh" --project-dir "$project_dir" --print commit)
echo "release-guard: release conditions hold for $release_version"
echo "release-guard: tag $release_tag does not exist yet"
echo "release-guard: commit $commit"
echo "release-guard: this proves the tree is releasable, not that the release is authorised"
