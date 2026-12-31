//go:build bdd

package bdd

import (
	"fmt"
	"os"
	"path/filepath"

	"topsailai_connector/internal/node"
	"topsailai_connector/internal/protocol"
	"topsailai_connector/internal/security"
)

// writeSteps registers the steps the file.write scenarios use.
//
// Every step here runs a real write through Scope.Write rather than asserting on the
// authorization result alone. A scenario that only checked the grant would pass with the
// writer deleted, which is the defect these scenarios exist to catch.
func writeSteps(registered *registry) {
	registered.when(`the caller writes "([^"]*)" on scope "([a-z]+)" with "([^"]*)"`, func(w *world, arguments []string) error {
		return w.runWrite(arguments[0], []byte(arguments[2]), arguments[1])
	})

	registered.when(`the caller writes a payload of ([0-9]+) bytes to "([^"]*)" on scope "([a-z]+)"`, func(w *world, arguments []string) error {
		size := 0
		if _, err := fmt.Sscanf(arguments[0], "%d", &size); err != nil {
			return fmt.Errorf("parse payload size %q: %w", arguments[0], err)
		}
		return w.runWrite(arguments[1], make([]byte, size), arguments[2])
	})

	registered.then(`the write succeeded`, func(w *world, arguments []string) error {
		if w.lastError != nil {
			return fmt.Errorf("write failed: %v", w.lastError)
		}
		return nil
	})

	registered.then(`the file "([^"]*)" inside the scope contains "([^"]*)"`, func(w *world, arguments []string) error {
		content, err := os.ReadFile(filepath.Join(w.scopeDir, arguments[0]))
		if err != nil {
			return fmt.Errorf("read %q: %w", arguments[0], err)
		}
		if string(content) != arguments[1] {
			return fmt.Errorf("file %q holds %q, want %q", arguments[0], string(content), arguments[1])
		}
		return nil
	})
}

// runWrite authorizes the operation and then writes the payload through the scope.
//
// Authorization comes first because that is the order the Node uses: a caller without
// the grant must not learn whether the target exists, so the grant check has to refuse
// before the fence is consulted.
func (w *world) runWrite(path string, payload []byte, scopeName string) error {
	scope, err := w.authority.AuthorizeOperation(protocol.OperationFileWrite, security.Scope(scopeName))
	if err != nil {
		w.lastError = err
		w.lastCode = node.CodeOf(err).Name()
		return nil
	}
	size, err := scope.Write(path, payload)
	w.lastError = err
	w.lastCode = node.CodeOf(err).Name()
	w.lastWrite = size
	return nil
}
