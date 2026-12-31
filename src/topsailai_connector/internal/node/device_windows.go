//go:build windows

package node

import (
	"errors"
	"os"
	"syscall"
)

// deviceOf reports that the device of a file is not available through the
// os.FileInfo abstraction on Windows. The mount-point check therefore reports
// false, which keeps the startup rule advisory instead of refusing a legitimate
// scope on a platform where the comparison cannot be made.
func deviceOf(info os.FileInfo) (uint64, bool) {
	return 0, false
}

// Windows error codes that mean a drive letter named in a policy is present in
// the letter map but has no usable volume behind it right now. They are the
// Windows counterpart of a directory that has not been created yet: the scope is
// defined, the device is simply not ready, and every request on it is refused.
//
const (
	errnoNotReady       = syscall.Errno(21)  // ERROR_NOT_READY: the device is not ready
	errnoNoMediaInDrive = syscall.Errno(23)  // ERROR_NO_MEDIA_IN_DRIVE
	errnoInvalidDrive   = syscall.Errno(15)  // ERROR_INVALID_DRIVE
	errnoBadPathname    = syscall.Errno(161) // ERROR_BAD_PATHNAME
	errnoBadDrive       = syscall.Errno(18)  // ERROR_BAD_DRIVE
)

// isUnavailablePath reports whether a stat error means the scope path is not
// usable right now, so the scope is recorded as absent and refuses every request
// instead of refusing startup.
//
// A stateless Windows build compiles every drive letter a: through z: into its
// policy. On a machine where one of those letters names a device with no media
// behind it — an empty card-reader slot, an optical drive with no disc, a
// disconnected removable volume — os.Lstat fails with ERROR_NOT_READY rather than
// with a missing-path error. Treating that as a hard startup failure would let a
// single empty drive stop a Node that serves every other scope, so it is
// tolerated here exactly as a directory that has not been created yet is.
//
// Every other stat failure (a permission error, an I/O error on a real volume)
// names a directory the Node cannot read, which is a configuration mistake the
// operator must see rather than a scope that is silently ignored.
func isUnavailablePath(err error) bool {
	if errors.Is(err, os.ErrNotExist) {
		return true
	}
	var errno syscall.Errno
	if errors.As(err, &errno) {
		switch errno {
		case errnoNotReady, errnoNoMediaInDrive, errnoInvalidDrive, errnoBadPathname, errnoBadDrive:
			return true
		}
	}
	return false
}