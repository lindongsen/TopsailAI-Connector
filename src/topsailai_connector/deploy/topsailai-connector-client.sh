# Add the Connector client command directory for login and interactive shells.
# This file is owned by the topsailai-connector-client package, so the client
# CLI keeps its PATH entry independently of every other package.
#
# The directory is the product's own executable directory, not a source tree.
# It must match the install prefix the client package writes into, because a
# PATH entry that names a different directory than the package installs into
# makes the command invisible while the package still reports success.
case ":${PATH}:" in
    *:/topsailai/bin:*) ;;
    *) PATH="/topsailai/bin:${PATH}" ;;
esac
export PATH
