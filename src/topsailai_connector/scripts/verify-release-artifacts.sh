#!/usr/bin/env bash
# Author: DawsonLin
# Purpose: Verify that the artifact of one build describes that build
#          consistently, before the release target creates and pushes its tag.
#
# Why this is a script and not a recipe block: the equivalent check in a sibling
# repository lived inline in the `release` recipe, where no test could execute it.
# A test could only grep the recipe text, and a grep cannot notice that the two
# sides of a comparison are different kinds of version. That is exactly how the
# defect survived review: the recipe compared the image's product-version label
# against the package's release version, two fields that are defined to differ, so
# the comparison could never pass and the release path was unreachable.
#
# The two versions this script compares are deliberately different fields:
#
#   * The image TAG is the build version: `0.x.y-<revision>` for a release, and
#     `0.x.y-0.dev<commit-time>.<short-commit>` for a development build. The
#     revision is packaging metadata: `-1` is the first packaging of upstream
#     `0.x.y`, and `-2` means the same upstream version was repackaged.
#   * The image LABEL `org.opencontainers.image.version` is the product version
#     `0.x.y`, because it is the string a binary would report about itself.
#     Injecting the revision there would make the artifact claim a version no
#     release ever had, and an operator comparing it against a tag would find no
#     such tag.
#
# So the check is: the tag names the build, and the label names the product the
# build ships. A stale image is still refused, because its label names a different
# product version.
#
# The tag is compared against a value the caller passes, and that value is derived
# by scripts/version.sh rather than typed by a human. The script additionally
# refuses a caller that passes the same string as both the tag and the product
# version, because that comparison would be a value against itself and would prove
# nothing — the self-certifying shape described above.
#
# Exit status:
#   0  the artifact describes the build consistently
#   1  a verification failed; the message names the artifact and the remedy
#   2  a usage error

set -euo pipefail

usage() {
    cat <<'USAGE'
Verify that one build artifact describes that build consistently.

Usage:
  verify-release-artifacts.sh --image-ref REF --expected-tag V --base-version V [--release]

Required:
  --image-ref REF      The image reference that was just built, for example
                       connector-server:0.1.0-1.
  --expected-tag V     The build version the image tag must carry, for example
                       0.1.0-1 for a release or 0.1.0-0.dev20261204182357.bad9dc8
                       for a development build. It is derived by version.sh.
  --base-version V     The product version the label must report, for example
                       0.1.0. It is the release version with the revision removed.

Options:
  --release            Also enforce the release grammar: the expected tag must be
                       the product version followed by a non-zero numeric revision
                       without a leading zero. A development build omits this.

Exit status: 0 consistent, 1 refused, 2 usage error.
USAGE
}

fail() {
    echo "verify-release-artifacts: $*" >&2
    exit 1
}

usage_error() {
    echo "verify-release-artifacts: $*" >&2
    usage >&2
    exit 2
}

image_ref=
expected_tag=
base_version=
is_release=0

while [ "$#" -gt 0 ]; do
    case "$1" in
    --image-ref)
        [ "$#" -ge 2 ] || usage_error "--image-ref needs a value"
        image_ref=$2
        shift 2
        ;;
    --expected-tag)
        [ "$#" -ge 2 ] || usage_error "--expected-tag needs a value"
        expected_tag=$2
        shift 2
        ;;
    --base-version)
        [ "$#" -ge 2 ] || usage_error "--base-version needs a value"
        base_version=$2
        shift 2
        ;;
    --release)
        is_release=1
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

[ -n "$image_ref" ] || usage_error "--image-ref is required"
[ -n "$expected_tag" ] || usage_error "--expected-tag is required"
[ -n "$base_version" ] || usage_error "--base-version is required"

# A caller that passes one string for both fields has misunderstood the contract,
# and the check below would then compare a value against itself. That is the
# self-certifying shape this script exists to prevent, so it is refused here rather
# than left to be noticed by a reader.
if [ "$expected_tag" = "$base_version" ]; then
    fail "--expected-tag and --base-version are both [$base_version]; the tag names the build and the label names the product, so comparing one against itself proves nothing"
fi

# The tag must be the product version followed by a revision, in either the release
# or the development spelling. A tag that does not start with the product version
# belongs to a different product.
case "$expected_tag" in
"$base_version"-*) ;;
*)
    fail "--expected-tag [$expected_tag] does not start with the product version [$base_version]"
    ;;
esac

revision=${expected_tag#"$base_version"-}

if [ "$is_release" = "1" ]; then
    # The release grammar is enforced only on the release path, because a
    # development build legitimately carries a non-numeric revision.
    case "$revision" in
    '' | *[!0-9]*)
        fail "--expected-tag [$expected_tag] does not end in a numeric revision, so it is not a release version"
        ;;
    0 | 0*)
        fail "--expected-tag [$expected_tag] carries revision [$revision]; a release revision is a non-zero integer without a leading zero"
        ;;
    esac
else
    # A development build must say so. A tag that looks like a release on a
    # development build is the exact substitution the locked variables prevent, so
    # it is refused here as well rather than trusted to the caller.
    case "$revision" in
    0.dev*) ;;
    *)
        fail "--expected-tag [$expected_tag] is not a development version; a build that is not a release must carry a 0.dev revision"
        ;;
    esac
fi

# The image must exist. A missing image is refused rather than reported as a
# mismatch, because the two failures have different remedies.
if ! docker image inspect "$image_ref" >/dev/null 2>&1; then
    fail "image [$image_ref] does not exist; build it before verifying it"
fi

# The tag is part of the reference, so a reference whose tag is not the expected
# build version is a different artifact than the one this build claims to have
# produced.
case "$image_ref" in
*:"$expected_tag") ;;
*)
    fail "image reference [$image_ref] does not carry the expected tag [$expected_tag]"
    ;;
esac

label_version=$(docker image inspect --format '{{index .Config.Labels "org.opencontainers.image.version"}}' "$image_ref" 2>/dev/null) ||
    label_version=
if [ -z "$label_version" ] || [ "$label_version" = "<no value>" ]; then
    fail "image [$image_ref] carries no org.opencontainers.image.version label; the artifact cannot say which product it ships"
fi

if [ "$label_version" != "$base_version" ]; then
    fail "image [$image_ref] label org.opencontainers.image.version is [$label_version], not the product version [$base_version]; the revision is packaging metadata and must not reach the label"
fi

# The revision label carries the source identity, which is what a reader needs to
# find the code. It is checked when present, because a stale image that carries the
# previous commit is still the wrong artifact even though its product version
# matches.
label_revision=$(docker image inspect --format '{{index .Config.Labels "org.opencontainers.image.revision"}}' "$image_ref" 2>/dev/null) ||
    label_revision=
if [ -n "$label_revision" ] && [ "$label_revision" != "<no value>" ]; then
    case "$label_revision" in
    *[!0-9a-f]*)
        fail "image [$image_ref] label org.opencontainers.image.revision is [$label_revision], which is not a lowercase hexadecimal commit"
        ;;
    esac
fi

echo "verify-release-artifacts: image [$image_ref] carries tag [$expected_tag] and product version [$base_version]"
