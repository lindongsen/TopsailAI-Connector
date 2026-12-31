//go:build unix

package node

import (
	"errors"
	"os"
	"syscall"
)

// deviceOf reports the device a file lives on, so a mount point can be
// recognised by comparing a path with its parent.
func deviceOf(info os.FileInfo) (uint64, bool) {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return uint64(stat.Dev), true
}

// isUnavailablePath reports whether a stat error means the scope path is not
// usable right now, so the scope is recorded as absent and refuses every request
// instead of refusing startup.
//
// On a POSIX platform the only such condition is that the path does not exist:
// every other stat failure (a permission error, an I/O error) names a real
// directory the Node cannot read, which is a configuration mistake the operator
// must see rather than a scope that is silently ignored.
func isUnavailablePath(err error) bool {
	return errors.Is(err, os.ErrNotExist)
}
