//go:build unix

package node

import (
	"path/filepath"
	"syscall"
	"testing"

	"topsailai_connector/internal/protocol"
)

// TestScopeWriteRefusesANonRegularTarget checks that a fifo is refused rather than
// replaced, because it is not a file at all.
//
// The test is unix-only because a fifo is created with mkfifo, which Windows does
// not have. A test that skipped on Windows inside a shared file would still compile
// the syscall there, so the build tag is what keeps the file portable.
func TestScopeWriteRefusesANonRegularTarget(t *testing.T) {
	root, _ := newScopeFixture(t)
	scope := openFixtureScope(t, root)

	if err := syscall.Mkfifo(filepath.Join(root, "pipe"), 0o644); err != nil {
		t.Skipf("mkfifo unsupported here: %v", err)
	}

	if _, err := scope.Write("pipe", []byte("x")); err == nil {
		t.Fatal("Write(pipe) = nil error, want invalid_argument")
	} else if code := CodeOf(err); code != protocol.CodeInvalidArgument {
		t.Fatalf("CodeOf(Write(pipe)) = %s, want invalid_argument", code.Name())
	}
}
