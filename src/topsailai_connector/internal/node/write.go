package node

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"topsailai_connector/internal/protocol"
)

// writeTempPrefix is the leading part of the temporary name a write creates in the
// target's own directory.
//
// The name is random and the file is created exclusively, so two concurrent writes
// to one path cannot share a temporary file and one of them cannot truncate the
// other's bytes. The prefix exists only so an operator who finds a leftover file
// after a crash can tell what produced it.
const writeTempPrefix = ".connector-write-"

// writeTempSuffix is the trailing part of the temporary name.
const writeTempSuffix = ".tmp"

// newWriteTempName returns a random temporary name for one write.
//
// The name is hexadecimal only, so it satisfies the path grammar the fence applies
// and cannot contain a separator, a colon or a control character on any platform.
func newWriteTempName() (string, error) {
	buffer := make([]byte, 8)
	if _, err := rand.Read(buffer); err != nil {
		return "", err
	}
	return writeTempPrefix + hex.EncodeToString(buffer) + writeTempSuffix, nil
}

// Write replaces one file inside the scope with the given bytes.
//
// The write is an atomic replace: the bytes go to a temporary file in the target's
// own directory, that file is flushed and closed, and only then is it renamed over
// the target. A failure at any step leaves the target exactly as it was, because the
// rename is the single moment the new content becomes visible. A half-written file
// is the one outcome a write must never produce: a reader that opened the path would
// otherwise see a prefix of the new content and no way to tell it from a whole file.
//
// The temporary file is in the same directory because a rename across filesystems is
// a copy, and a copy is not atomic. The directory is the target's own, so the rename
// stays inside the scope handle and the kernel refuses a name that leaves the root.
//
// The size cap is applied before anything is created, so an oversized payload leaves
// no temporary file behind and no directory entry to clean up.
//
// A symlink target is refused rather than followed. Following it would write to a
// file the caller did not name, and replacing it would destroy the link while the
// caller believed it was writing the file the link points at. Both are surprises, so
// the answer is a refusal.
//
// The mode of an existing file is preserved, because a write replaces content and not
// ownership or permissions. A new file is created 0644, subject to the process umask.
func (s *Scope) Write(path string, data []byte) (int64, error) {
	if err := ValidateRelativePath(path, false); err != nil {
		return 0, newError(protocol.CodeInvalidArgument, "%v", err)
	}
	if s.absent {
		return 0, newError(protocol.CodeNotFound, "scope %q has no directory; path %q does not exist", s.name, path)
	}
	if len(data) > protocol.MaxWriteBytes {
		return 0, newError(protocol.CodeTooLarge, "payload is %d bytes, want at most %d", len(data), protocol.MaxWriteBytes)
	}
	if s.isDeniedPath(path) {
		return 0, newError(protocol.CodeDenied, "path %q is inside one of the Node's own directories", path)
	}
	if s.isDeniedAncestor(path) {
		return 0, newError(protocol.CodeDenied, "path %q reaches one of the Node's own directories through an alias", path)
	}

	perm, err := s.writeTargetMode(path)
	if err != nil {
		return 0, err
	}

	directory := filepath.ToSlash(filepath.Dir(path))
	if directory == "." {
		directory = ""
	}
	if err := s.checkWriteDirectory(directory); err != nil {
		return 0, err
	}

	temporary, err := newWriteTempName()
	if err != nil {
		return 0, newError(protocol.CodeInternal, "generate a temporary name: %v", err)
	}
	temporaryPath := temporary
	if directory != "" {
		temporaryPath = directory + "/" + temporary
	}

	if err := s.writeTemporary(temporaryPath, data, perm); err != nil {
		return 0, err
	}
	if err := s.root.Rename(temporaryPath, path); err != nil {
		s.removeTemporary(temporaryPath)
		return 0, classifyWriteError(err)
	}
	return int64(len(data)), nil
}

// writeTargetMode reports the mode a write to path should use, and refuses a target
// that cannot be replaced.
//
// A path that does not exist yet is not an error: creating a file is the ordinary
// case. Every other answer is a refusal, and each one is a different reason: a
// directory cannot be replaced by a file, a fifo or a device is not a file at all, a
// symlink would be destroyed rather than written through, and one of the Node's own
// files is refused by identity so a hard link or a different spelling cannot reach it.
func (s *Scope) writeTargetMode(path string) (os.FileMode, error) {
	info, err := s.root.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return 0o644, nil
		}
		return 0, classifyWriteError(err)
	}
	if s.isDenied(info) {
		return 0, newError(protocol.CodeDenied, "path %q is one of the Node's own files", path)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return 0, newError(protocol.CodeDenied, "path %q is a symlink; a write replaces the link rather than the file it names", path)
	}
	if info.IsDir() {
		return 0, newError(protocol.CodeInvalidArgument, "path %q is a directory", path)
	}
	if !info.Mode().IsRegular() {
		return 0, newError(protocol.CodeInvalidArgument, "path %q is not a regular file", path)
	}
	return info.Mode().Perm(), nil
}

// checkWriteDirectory refuses a write whose parent directory is missing or is not a
// directory.
//
// The check exists so the answer is a code rather than a rename failure: a caller
// that named a directory that does not exist is told not_found, which is the same
// answer a read of a missing path gives. The parent is also compared against the deny
// list by identity, because a temporary file created inside a denied directory would
// be a write into the Node's own directory even though the target name is not listed.
func (s *Scope) checkWriteDirectory(directory string) error {
	name := directory
	if name == "" {
		name = rootSelf
	}
	info, err := s.root.Stat(name)
	if err != nil {
		return classifyWriteError(err)
	}
	if s.isDeniedDir(info) {
		return newError(protocol.CodeDenied, "directory %q is one of the Node's own directories", directory)
	}
	if !info.IsDir() {
		return newError(protocol.CodeInvalidArgument, "parent %q is not a directory", directory)
	}
	return nil
}

// writeTemporary creates the temporary file, writes the payload, flushes it and
// closes it.
//
// The file is created exclusively, so a name that already exists is refused rather
// than truncated. The flush is what makes the rename meaningful: without it the
// rename could publish a name whose content is still in the page cache, and a crash
// would leave a file that exists and is empty.
//
// A failure at any step removes the temporary file, so a refused write leaves no
// entry behind for a later listing to report.
func (s *Scope) writeTemporary(path string, data []byte, perm os.FileMode) error {
	file, err := s.root.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return classifyWriteError(err)
	}
	if _, err := file.Write(data); err != nil {
		file.Close()
		s.removeTemporary(path)
		return newError(protocol.CodeInternal, "write %q: %v", path, err)
	}
	if err := file.Sync(); err != nil {
		file.Close()
		s.removeTemporary(path)
		return newError(protocol.CodeInternal, "flush %q: %v", path, err)
	}
	if err := file.Close(); err != nil {
		s.removeTemporary(path)
		return newError(protocol.CodeInternal, "close %q: %v", path, err)
	}
	return nil
}

// removeTemporary deletes a temporary file after a failed write.
//
// A failure to remove is ignored on purpose: the caller is already being told the
// write failed, and a second error would replace the reason with a cleanup detail.
// The name is random, so a leftover file is never mistaken for a target.
func (s *Scope) removeTemporary(path string) {
	_ = s.root.Remove(path)
}

// classifyWriteError maps a write failure to a code.
//
// Only a missing path becomes not_found, matching what a read of a missing path
// answers. Every other failure becomes denied, including an escape, a symlink loop
// and a permission error, because the distinction between "the fence refused" and
// "the kernel refused" is not something a caller may probe for. The mapping is
// fail-closed and matches classifyOpenError: an error nobody classified is a
// refusal, never a success.
func classifyWriteError(err error) *Error {
	if errors.Is(err, os.ErrNotExist) {
		return newError(protocol.CodeNotFound, "write: %v", err)
	}
	return newError(protocol.CodeDenied, "write refused: %v", err)
}

// writePayload writes one file and encodes the documented write shape.
//
// The payload carries the byte count and nothing else. It deliberately does not
// report whether the file existed before, because a write-only grant would then be an
// existence oracle: a caller with `write` and no `read` could learn which paths exist
// by watching the answer change.
func writePayload(scope *Scope, request protocol.Request) ([]byte, error) {
	size, err := scope.Write(request.Path, request.Data)
	if err != nil {
		return nil, err
	}
	return json.Marshal(writeResult{Size: size})
}

// writeResult is the payload of a successful `file.write`.
type writeResult struct {
	Size int64 `json:"size"`
}
