//go:build !unix && !windows

package node

import (
	"errors"
	"os"
)

// deviceOf reports that the device of a file is not available on this platform.
// The mount-point check therefore reports false, which keeps the startup rule
// advisory instead of refusing a legitimate scope on a platform where the
// comparison cannot be made.
func deviceOf(info os.FileInfo) (uint64, bool) {
	return 0, false
}

// isUnavailablePath reports whether a stat error means the scope path is not
// usable right now. On a platform that is neither POSIX nor Windows the only
// condition recognised is a missing path; every other stat failure is a real
// error the operator must see.
func isUnavailablePath(err error) bool {
	return errors.Is(err, os.ErrNotExist)
}
