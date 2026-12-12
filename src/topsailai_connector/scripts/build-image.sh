#!/usr/bin/env bash
# Author: DawsonLin
# Purpose: Build the Connector Server container image for one build, and verify
#          that the image describes that build consistently.
#
# Why the image build is a script rather than a recipe block: the release target
# must be safe to preview with `make -n`. Measured 2026-12-12: make executes a
# recipe line that contains `$(MAKE)` even under `-n`, and any `&&` tail after it
# runs for real, so a release recipe built on recursive make would create and push
# the tag it was only meant to preview. With the build in a script, the release
# recipe contains no `$(MAKE)` at all, so a dry run prints every command and
# executes none of them.
#
# Why the image is built from a staged context: docker/Dockerfile copies
# `connector-server` from the context root, and the binary lives in bin/. Staging
# the Dockerfile and the binary into a scratch folder keeps the tracked Dockerfile
# untouched. Copying the binary into docker/ and deleting it afterwards would be a
# workaround that a SIGKILL leaves behind, and a trap does not run on SIGKILL.
#
# Why the expectation is derived here rather than accepted from the caller: a guard
# that compares the artifact against the caller's own claim proves nothing about
# what was built. This script derives the version the build must produce from
# VERSION and the commit, builds with the tag the caller asked for, and then
# refuses when the two disagree. A caller that passes a wrong tag therefore gets a
# failure instead of an artifact that lies.
#
# Exit status:
#   0  the image was built and describes the build consistently
#   1  a refusal or a verification failure
#   2  a usage error

set -euo pipefail

usage() {
    cat <<'USAGE'
Build the Connector Server image for one build and verify it.

Usage:
  build-image.sh [options]

Options:
  --project-dir DIR   The project folder. Defaults to the parent of the folder this
                      script lives in.
  --tag V             The image tag to build. Defaults to the derived development
                      version. The built image is then verified against the version
                      this script derives, so a wrong tag fails instead of shipping.
  --revision N        The packaging revision used when --release is given. Default 1.
  --release           Build a release image. The derived expectation is then
                      <base>-<revision> instead of the development string.
  --image-name NAME   The image repository. Default connector-server.
  --base-image IMG    The base image for the Dockerfile. Default alpine:latest.
  --bin-dir DIR       Where connector-server was built. Default bin.
  --tmp-dir DIR       Where the staged context is written. Default .tmp.

Exit status: 0 built and verified, 1 refused, 2 usage error.
USAGE
}

fail() {
    echo "build-image: $*" >&2
    exit 1
}

usage_error() {
    echo "build-image: $*" >&2
    usage >&2
    exit 2
}

script_dir=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
project_dir=$(cd "$script_dir/.." && pwd)
tag=
revision=1
is_release=0
image_name=connector-server
base_image=alpine:latest
bin_dir=bin
tmp_dir=.tmp

while [ "$#" -gt 0 ]; do
    case "$1" in
    --project-dir)
        [ "$#" -ge 2 ] || usage_error "--project-dir needs a value"
        project_dir=$2
        shift 2
        ;;
    --tag)
        [ "$#" -ge 2 ] || usage_error "--tag needs a value"
        tag=$2
        shift 2
        ;;
    --revision)
        [ "$#" -ge 2 ] || usage_error "--revision needs a value"
        revision=$2
        shift 2
        ;;
    --release)
        is_release=1
        shift
        ;;
    --image-name)
        [ "$#" -ge 2 ] || usage_error "--image-name needs a value"
        image_name=$2
        shift 2
        ;;
    --base-image)
        [ "$#" -ge 2 ] || usage_error "--base-image needs a value"
        base_image=$2
        shift 2
        ;;
    --bin-dir)
        [ "$#" -ge 2 ] || usage_error "--bin-dir needs a value"
        bin_dir=$2
        shift 2
        ;;
    --tmp-dir)
        [ "$#" -ge 2 ] || usage_error "--tmp-dir needs a value"
        tmp_dir=$2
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

# --- Derive what this build must produce ------------------------------------
# The derivation is the single source of the version strings; this script does not
# re-derive them, because a second derivation is a second answer to a question the
# file already answers.
version_args=(--project-dir "$project_dir" --revision "$revision")
base_version=$(bash "$script_dir/version.sh" "${version_args[@]}" --print base) ||
    fail "the version derivation refused this project; see the message above"
commit=$(bash "$script_dir/version.sh" --project-dir "$project_dir" --print commit) ||
    fail "the commit could not be derived"

if [ "$is_release" = "1" ]; then
    expected_tag=$(bash "$script_dir/version.sh" "${version_args[@]}" --print release) ||
        fail "the release version could not be derived"
else
    expected_tag=$(bash "$script_dir/version.sh" "${version_args[@]}" --print dev) ||
        fail "the development version could not be derived"
fi

# The tag defaults to the derived value, so a caller that does not care gets the
# right string without typing one.
[ -n "$tag" ] || tag=$expected_tag

# --- Stage the build context ------------------------------------------------
# The binary must exist. A missing binary is refused rather than built here,
# because this script's job is to package what the build produced, and a second
# build path would let the image and bin/ disagree about which source they carry.
binary="$project_dir/$bin_dir/connector-server"
[ -f "$binary" ] || fail "$binary is missing; run make build-server first"

context="$project_dir/$tmp_dir/image-context"
# A stale context would let a previous build's binary answer for this one, which is
# the kind of mistake that surfaces as an image nobody can explain. The removal is
# logged because a silent delete is indistinguishable from a folder that was never
# there.
if [ -e "$context" ]; then
    echo "build-image: removing the previous staged context $context" >&2
    rm -rf "$context"
fi
mkdir -p "$context"
cp -f "$project_dir/docker/Dockerfile" "$context/Dockerfile"
cp -f "$binary" "$context/connector-server"

# The tag defaults to the derived value, so a caller that does not care gets the
# right string without typing one. A caller that passes a different tag is refused
# before anything is built, because the tag is derived from VERSION and the commit
# rather than chosen, and an artifact whose tag disagrees with its content is the
# defect this whole path exists to prevent.
[ -n "$tag" ] || tag=$expected_tag
if [ "$tag" != "$expected_tag" ]; then
    fail "the requested tag [$tag] is not the version this build must produce [$expected_tag]; the tag is derived from VERSION and the commit, not chosen"
fi
image_ref="$image_name:$tag"

# --- Build ------------------------------------------------------------------
# The labels carry two different fields on purpose. The version label is the
# product version, because it is the string a binary would report about itself;
# injecting the packaging revision there would make the artifact claim a version no
# release ever had. The revision label is the commit, which is the source identity a
# reader needs to find the code.
echo "build-image: building $image_ref (product version $base_version)" >&2
docker build -f "$context/Dockerfile" \
    --build-arg BASE_IMAGE="$base_image" \
    --label "org.opencontainers.image.version=$base_version" \
    --label "org.opencontainers.image.revision=$commit" \
    -t "$image_ref" "$context" >&2 ||
    fail "docker build failed for $image_ref"

# --- Verify against the derived expectation ---------------------------------
# The expectation is the value derived above, never the tag the caller passed. A
# caller that asked for a different tag therefore fails here instead of shipping an
# artifact whose tag and content disagree.
verify_args=(
    --image-ref "$image_ref"
    --expected-tag "$expected_tag"
    --base-version "$base_version"
)
if [ "$is_release" = "1" ]; then
    verify_args+=(--release)
fi
bash "$script_dir/verify-release-artifacts.sh" "${verify_args[@]}" ||
    fail "the image does not describe the build it was made from"

echo "build-image: built $image_ref"
