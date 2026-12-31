//go:build integration

package integration

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"topsailai_connector/internal/protocol"
	"topsailai_connector/internal/security"
	"topsailai_connector/internal/server/cli"
)

// writeLiveFixture is one live Server and one live Node whose policy grants `write`
// on a second scope.
//
// The scope is separate from the `project` scope the other tests use, because
// widening `project` would change the assumption `TestEndToEndRefusesAnUngrantedPermission`
// relies on: that scope grants `read` only.
type writeLiveFixture struct {
	serverURL        string
	clientCredential security.Credential
	nodeCredential   security.Credential
	nodeID           string
	writeDir         string
}

// newWriteLiveFixture starts a Server and a Node whose policy grants write on `out`.
func newWriteLiveFixture(t *testing.T) *writeLiveFixture {
	t.Helper()

	root := t.TempDir()
	scopeDir := filepath.Join(root, "project")
	writeDir := filepath.Join(root, "out")
	for _, directory := range []string{scopeDir, writeDir} {
		if err := os.MkdirAll(directory, 0o755); err != nil {
			t.Fatalf("create %s: %v", directory, err)
		}
	}

	policyPath := filepath.Join(root, "policy.yaml")
	policy := "version: 1\nscopes:\n  project:\n    path: " + scopeDir +
		"\n  out:\n    path: " + writeDir +
		"\ngrants:\n  - scope: project\n    permissions: [read]\n" +
		"  - scope: out\n    permissions: [write]\n"
	if err := os.WriteFile(policyPath, []byte(policy), 0o644); err != nil {
		t.Fatalf("write the policy file: %v", err)
	}

	fixture := newLivePair(t, root, policyPath)
	return &writeLiveFixture{
		serverURL:        fixture.serverURL,
		clientCredential: fixture.clientCredential,
		nodeCredential:   fixture.nodeCredential,
		nodeID:           fixture.nodeID,
		writeDir:         writeDir,
	}
}

// options returns the CLI options for one write request against this fixture.
func (f *writeLiveFixture) options(path string, data []byte) cli.Options {
	return cli.Options{
		ServerURL:        f.serverURL,
		ClientCredential: f.clientCredential,
		NodeCredential:   f.nodeCredential,
		NodeID:           f.nodeID,
		Operation:        protocol.OperationFileWrite,
		Scope:            security.Scope("out"),
		Path:             path,
		Data:             data,
	}
}

// writeResult mirrors the payload the Node returns for file.write.
type writeResult struct {
	Size int64 `json:"size"`
}

// TestLiveFileWriteReplacesOneFile drives one file.write from the CLI through the
// Server to the Node and back over a real socket.
func TestLiveFileWriteReplacesOneFile(t *testing.T) {
	fixture := newWriteLiveFixture(t)

	client := &cli.Client{HTTP: &http.Client{Timeout: 20 * time.Second}}
	envelope, err := client.Send(fixture.options("note.txt", []byte("hello")))
	if err != nil {
		t.Fatalf("send the write: %v", err)
	}
	if !envelope.Succeeded() {
		t.Fatalf("the write was refused with code %d and message %q", envelope.Code, envelope.Message)
	}

	var result writeResult
	if err := json.Unmarshal(envelope.Data, &result); err != nil {
		t.Fatalf("decode the write payload: %v", err)
	}
	if result.Size != 5 {
		t.Fatalf("size is %d, want 5", result.Size)
	}

	got, err := os.ReadFile(filepath.Join(fixture.writeDir, "note.txt"))
	if err != nil {
		t.Fatalf("read the written file: %v", err)
	}
	if string(got) != "hello" {
		t.Fatalf("the file holds %q, want %q", got, "hello")
	}
}

// TestLiveFileWriteRefusesAScopeWithoutTheGrant proves the write gate is the scope's
// grant rather than a property of the Node.
func TestLiveFileWriteRefusesAScopeWithoutTheGrant(t *testing.T) {
	fixture := newWriteLiveFixture(t)

	options := fixture.options("note.txt", []byte("hello"))
	options.Scope = security.Scope("project")

	client := &cli.Client{HTTP: &http.Client{Timeout: 20 * time.Second}}
	envelope, err := client.Send(options)
	if err != nil {
		t.Fatalf("send the write: %v", err)
	}
	if envelope.Code != protocol.CodeDenied {
		t.Fatalf("code is %d, want %d", envelope.Code, protocol.CodeDenied)
	}
}

// TestLiveFileWriteRefusesAPayloadOverTheCap proves the cap is enforced before the
// request is signed, and that the target is left untouched.
//
// The CLI refuses the payload locally, so the Node's own cap is unreachable through
// this path. That is defence in depth rather than a gap: the Node still refuses an
// oversized payload, which `TestScopeWriteRefusesAPayloadOverTheCap` proves at the
// unit layer.
func TestLiveFileWriteRefusesAPayloadOverTheCap(t *testing.T) {
	fixture := newWriteLiveFixture(t)

	target := filepath.Join(fixture.writeDir, "big.bin")
	if err := os.WriteFile(target, []byte("original"), 0o644); err != nil {
		t.Fatalf("seed the target: %v", err)
	}

	client := &cli.Client{HTTP: &http.Client{Timeout: 20 * time.Second}}
	_, err := client.Send(fixture.options("big.bin", make([]byte, protocol.MaxWriteBytes+1)))
	if err == nil {
		t.Fatal("an oversized payload was accepted, want a refusal")
	}
	if !errors.Is(err, cli.ErrUsage) {
		t.Fatalf("error is %v, want it to wrap cli.ErrUsage", err)
	}

	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("read the target: %v", err)
	}
	if string(got) != "original" {
		t.Fatalf("the target holds %q, want it unchanged", got)
	}
}
