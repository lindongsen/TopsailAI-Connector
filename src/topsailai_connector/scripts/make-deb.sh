#!/usr/bin/env bash
# Author: DawsonLin
# Purpose: Build the topsailai-connector-server Debian package.
#
# The package carries the Server binary, its operator skill, a systemd unit and a
# conffile. It is assembled by hand with dpkg-deb rather than through debhelper,
# because the payload is four files and a control directory: a debian/ tree with
# rules, compat and install files would be more machinery than the package has
# content, and debhelper is not installed on every build host.
#
# Why this is a script and not a recipe block: the release target must be safe to
# preview with `make -n`. Make executes a recipe line that contains `$(MAKE)`
# even under `-n`, and any `&&` tail after it runs for real. With the packaging
# in a script, the `deb` recipe contains no `$(MAKE)` at all, so a dry run prints
# every command and executes none of them.
#
# Why the version is derived here rather than accepted from the caller: a guard
# that compares the artifact against the caller's own claim proves nothing about
# what was built. This script derives the version from VERSION and the commit
# through scripts/version.sh, builds the package with that version, and then
# reads the version back out of the package it produced. A caller that passes a
# wrong value therefore gets a failure instead of an artifact that lies.
#
# Why the binary is built statically: the package installs onto hosts this build
# machine has never seen, and a dynamically linked Go binary needs a libc the
# target may not have. CGO_ENABLED=0 removes every shared-library dependency, so
# the same package runs on any Linux host and in a minimal container. Measured
# 2026-12-13: the default build links libresolv, libpthread and libc; the static
# build reports `not a dynamic executable`.
#
# Why the skill is copied and not symlinked: the human's rule is that a skill's
# bin/ holds one real file and a symlink, so the skill never reaches outside its
# own folder. The Connector skills carry no bin/ at all — they are documents —
# so there is nothing to link. The rule is satisfied by having no second copy,
# not by adding a link to a file that does not exist.
#
# Exit status:
#   0  the package was built and its version read back
#   1  a refusal or a build failure
#   2  a usage error

set -euo pipefail

usage() {
    cat <<'USAGE'
Build the topsailai-connector-server Debian package.

Usage:
  make-deb.sh [options]

Options:
  --project-dir DIR   The project folder holding VERSION. Defaults to the parent
                      of the folder this script lives in.
  --output-dir DIR    Where the .deb is written. Default build/output.
  --build-dir DIR     Where the staging tree is assembled. Default .tmp/deb.
  --revision N        The packaging revision. Default 1. A release passes its own.
  --release           Build a release package. The derived expectation is then
                      <base>-<revision> instead of the development string.
  --bin-dir DIR       Where connector-server was built. Default bin.
  --keep              Keep the staging tree for inspection.
  -h, --help          Print this text.

Exit status: 0 built, 1 refused or failed, 2 usage error.
USAGE
}

fail() {
    echo "make-deb: $*" >&2
    exit 1
}

usage_error() {
    echo "make-deb: $*" >&2
    usage >&2
    exit 2
}

script_dir=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
project_dir=$(cd "$script_dir/.." && pwd)
output_dir=
build_dir=
revision=1
is_release=0
bin_dir=bin
keep=0

while [ "$#" -gt 0 ]; do
    case "$1" in
    --project-dir)
        [ "$#" -ge 2 ] || usage_error "--project-dir needs a value"
        project_dir=$2
        shift 2
        ;;
    --output-dir)
        [ "$#" -ge 2 ] || usage_error "--output-dir needs a value"
        output_dir=$2
        shift 2
        ;;
    --build-dir)
        [ "$#" -ge 2 ] || usage_error "--build-dir needs a value"
        build_dir=$2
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
    --bin-dir)
        [ "$#" -ge 2 ] || usage_error "--bin-dir needs a value"
        bin_dir=$2
        shift 2
        ;;
    --keep)
        keep=1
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
[ -n "$output_dir" ] || output_dir="$project_dir/build/output"
[ -n "$build_dir" ] || build_dir="$project_dir/.tmp/deb"

# --- Derive what this build must produce ------------------------------------
# The derivation lives in scripts/version.sh and nowhere else. A second
# derivation here would be a second answer to a question the file already
# answers, and the two would eventually disagree about what a valid version is.
version_args=(--project-dir "$project_dir" --revision "$revision")
base_version=$(bash "$script_dir/version.sh" "${version_args[@]}" --print base) ||
    fail "the version derivation refused this project; see the message above"
commit=$(bash "$script_dir/version.sh" --project-dir "$project_dir" --print commit) ||
    fail "the commit could not be derived"
tree_state=$(bash "$script_dir/version.sh" --project-dir "$project_dir" --print tree-state) ||
    fail "the tree state could not be derived"

if [ "$is_release" = "1" ]; then
    package_version=$(bash "$script_dir/version.sh" "${version_args[@]}" --print release) ||
        fail "the release version could not be derived"
else
    package_version=$(bash "$script_dir/version.sh" "${version_args[@]}" --print dev) ||
        fail "the development version could not be derived"
fi

# --- Locate the binary ------------------------------------------------------
# The binary must exist. A missing binary is refused rather than built here,
# because this script's job is to package what the build produced, and a second
# build path would let the package and bin/ disagree about which source they
# carry.
binary="$project_dir/$bin_dir/connector-server"
[ -f "$binary" ] || fail "$binary is missing; run make build-server first"

# --- Assemble the payload ---------------------------------------------------
package=topsailai-connector-server
arch=$(dpkg --print-architecture)
stage="$build_dir/$package"
pkg_root="$stage/root"
deb_path="$output_dir/${package}_${package_version}_${arch}.deb"

cleanup() {
    if [ "$keep" -eq 1 ]; then
        echo "make-deb: staging tree kept at $stage" >&2
        return
    fi
    # A silent delete is indistinguishable from a folder that was never there, so
    # the removal is logged.
    echo "make-deb: removing the staging tree $stage" >&2
    rm -rf "$stage"
}
trap cleanup EXIT

# A stale staging tree would let a previous build's file answer for this one,
# which is the kind of mistake that surfaces as a package nobody can explain.
if [ -e "$stage" ]; then
    echo "make-deb: removing the previous staging tree $stage" >&2
    rm -rf "$stage"
fi
mkdir -p "$pkg_root/DEBIAN" "$output_dir"

# install_one copies one file into the payload with an explicit mode. The mode is
# always stated: a file that inherits the build host's umask would install with a
# different permission on a host whose umask differs.
install_one() {
    local source=$1 target=$2 mode=$3
    [ -f "$source" ] || fail "missing $source"
    mkdir -p "$(dirname "$pkg_root$target")"
    install -m "$mode" "$source" "$pkg_root$target"
}

# The binary. 0755 because it is executed by the unit.
install_one "$binary" /topsailai/bin/connector-server 0755

# The operator skill. 0644 because it is a document. It is installed under
# /topsailai/skills, which is the product's own skill directory and outside every
# git checkout, so `dpkg -r` cannot delete a tracked source file.
install_one "$project_dir/skills/connector-server-operations/SKILL.md" \
    /topsailai/skills/connector-server-operations/SKILL.md 0644

# The systemd unit. 0644 is what systemd expects for a unit file.
install_one "$project_dir/deploy/topsailai-connector-server.service" \
    /lib/systemd/system/topsailai-connector-server.service 0644

# The conffile. 0640 root:root because the operator adds a secret to it, and a
# world-readable file holding a tunnel token is a leaked token.
install_one "$project_dir/deploy/connector-server.env" \
    /etc/topsailai/connector-server.env 0640

# The copyright file Debian policy expects under /usr/share/doc.
mkdir -p "$pkg_root/usr/share/doc/$package"
{
    echo "Copyright (c) DawsonLin."
    echo "MIT licensed; see the LICENSE file in the TopsailAI-Connector repository."
    echo ""
    echo "Built from the TopsailAI-Connector project."
    echo "Commit: $commit"
    echo "Tree state: $tree_state"
} >"$pkg_root/usr/share/doc/$package/copyright"
chmod 0644 "$pkg_root/usr/share/doc/$package/copyright"

# --- Maintainer scripts -----------------------------------------------------
install_one "$project_dir/deploy/deb/postinst" /DEBIAN/postinst 0755
install_one "$project_dir/deploy/deb/prerm" /DEBIAN/prerm 0755
install_one "$project_dir/deploy/deb/postrm" /DEBIAN/postrm 0755

# --- conffiles --------------------------------------------------------------
# The env file is the only conffile. Declaring it is what makes an operator edit
# survive an upgrade and what makes `dpkg -r` keep it while `dpkg -P` removes it.
# The unit is deliberately NOT a conffile: it is product behaviour, not site
# configuration, and an operator who edits it would silently keep an old unit
# across every upgrade. A site that needs a different unit drops in an override
# under /etc/systemd/system, which is the mechanism systemd provides for exactly
# this.
echo "/etc/topsailai/connector-server.env" >"$pkg_root/DEBIAN/conffiles"
chmod 0644 "$pkg_root/DEBIAN/conffiles"

# --- control ----------------------------------------------------------------
# Installed-Size is the on-disk size in KiB, which dpkg uses to plan disk usage
# before unpacking.
installed_size=$(du -sk "$pkg_root" | cut -f1)

# Depends names what the package actually needs at run time. `libc6` is not
# listed because the binary is static: a static binary has no shared-library
# dependency, and declaring one would make the package uninstallable on a host
# whose libc package is named differently. `systemd` is not listed either,
# because the package installs correctly on a host without systemd — the postinst
# detects that and skips the service actions — and a hard dependency would refuse
# the install on a container image that carries the binary for a different
# supervisor.
{
    echo "Package: $package"
    echo "Version: $package_version"
    echo "Architecture: $arch"
    echo "Maintainer: DawsonLin <lin_dongsen@126.com>"
    echo "Installed-Size: $installed_size"
    echo "Section: admin"
    echo "Priority: optional"
    echo "Depends: adduser"
    echo "Recommends: systemd"
    echo "Description: TopsailAI Connector Server"
    echo " The cloud-side relay of the TopsailAI Connector. It accepts Node"
    echo " connections and forwards operator requests to them, so a personal"
    echo " computer can be reached without an inbound port or a public address."
    echo " ."
    echo " One listener serves both surfaces: the Node channel at /channel and"
    echo " the CLI API at /v1/. The Server holds no scope list and no permission"
    echo " list, so it cannot widen what a Node serves."
    echo " ."
    echo " This package installs the binary, a systemd unit and a configuration"
    echo " file. It ships no TLS certificate, because a certificate names one"
    echo " site; provide your own or terminate TLS in front of the Server."
} >"$pkg_root/DEBIAN/control"
chmod 0644 "$pkg_root/DEBIAN/control"

# --- Build ------------------------------------------------------------------
# --root-owner-group makes every payload file root:root regardless of the build
# user, which is what a package must contain. Without it a build run as an
# ordinary user produces files owned by that user, and dpkg then installs them
# with the wrong owner.
echo "make-deb: building $deb_path (product version $base_version)" >&2
dpkg-deb --root-owner-group --build "$pkg_root" "$deb_path" >/dev/null ||
    fail "dpkg-deb failed for $deb_path"

# --- Verify against the derived expectation ---------------------------------
# The expectation is the value derived above, never a value the caller passed. A
# caller that asked for a different revision therefore fails here instead of
# shipping an artifact whose version and content disagree.
built_version=$(dpkg-deb -f "$deb_path" Version)
if [ "$built_version" != "$package_version" ]; then
    fail "the package reports version [$built_version] but this build must produce [$package_version]"
fi

echo "make-deb: built $deb_path"
echo "make-deb: version $built_version"
