package node

import (
	"errors"
	"os"
	"runtime"
	"syscall"
	"testing"
)

// TestIsUnavailablePathToleratesMissingPath checks that a missing path is the
// condition that makes a scope absent rather than a startup failure. This is the
// contract every platform shares: a directory that has not been created yet is
// recorded as an absent scope that refuses every request, so one absent scope
// cannot stop a Node that serves several.
func TestIsUnavailablePathToleratesMissingPath(t *testing.T) {
	if !isUnavailablePath(os.ErrNotExist) {
		t.Fatal("isUnavailablePath(os.ErrNotExist) = false, want true")
	}
	wrapped := &os.PathError{Op: "lstat", Path: "/no/such/dir", Err: os.ErrNotExist}
	if !isUnavailablePath(wrapped) {
		t.Fatal("isUnavailablePath(wrapped ErrNotExist) = false, want true")
	}
}

// TestIsUnavailablePathRefusesRealErrors checks that a stat failure naming a
// real directory the Node cannot read is not silently ignored. A permission
// error or an I/O error is a configuration mistake the operator must see, so it
// must remain a startup refusal rather than becoming an absent scope.
func TestIsUnavailablePathRefusesRealErrors(t *testing.T) {
	cases := []struct {
		name string
		err  error
	}{
		{name: "permission", err: os.ErrPermission},
		{name: "plain", err: errors.New("something else")},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if isUnavailablePath(testCase.err) {
				t.Fatalf("isUnavailablePath(%v) = true, want false", testCase.err)
			}
		})
	}
}

// TestIsUnavailablePathWindowsNotReady checks the Windows-specific condition
// that motivated this helper: a drive letter compiled into a stateless policy
// may name a device that is present in the letter map but has no media behind
// it, which os.Lstat reports as ERROR_NOT_READY rather than as a missing path.
// That condition must be tolerated exactly as a missing path is, so one empty
// drive cannot stop a Node that serves every other scope.
//
// The test is skipped on a platform that is not Windows, because the errno
// values are Windows error codes.
func TestIsUnavailablePathWindowsNotReady(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows errno check only applies on Windows")
	}
	notReady := &os.PathError{Op: "lstat", Path: `D:\`, Err: syscall.Errno(21)}
	if !isUnavailablePath(notReady) {
		t.Fatalf("isUnavailablePath(ERROR_NOT_READY) = false, want true")
	}
	noMedia := &os.PathError{Op: "lstat", Path: `E:\`, Err: syscall.Errno(23)}
	if !isUnavailablePath(noMedia) {
		t.Fatalf("isUnavailablePath(ERROR_NO_MEDIA_IN_DRIVE) = false, want true")
	}
}