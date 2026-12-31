package node

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"topsailai_connector/internal/protocol"
	"topsailai_connector/internal/security"
)

// writeTempNames returns the names in a directory that look like a leftover write
// temporary file.
//
// The check is by prefix rather than by an exact name, because the name is random
// and the property under test is that no temporary survives a write, not that one
// particular name is absent.
func writeTempNames(t *testing.T, directory string) []string {
	t.Helper()
	entries, err := os.ReadDir(directory)
	if err != nil {
		t.Fatalf("read %q: %v", directory, err)
	}
	leftovers := make([]string, 0, 1)
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), writeTempPrefix) {
			leftovers = append(leftovers, entry.Name())
		}
	}
	return leftovers
}

// TestScopeWriteCreatesAFile checks that a write to a path that does not exist
// creates it with the payload and reports the byte count.
func TestScopeWriteCreatesAFile(t *testing.T) {
	root, _ := newScopeFixture(t)
	scope := openFixtureScope(t, root)

	size, err := scope.Write("created.txt", []byte("new content"))
	if err != nil {
		t.Fatalf("Write(created.txt) = %v, want nil", err)
	}
	if size != int64(len("new content")) {
		t.Fatalf("Write() size = %d, want %d", size, len("new content"))
	}

	content, err := os.ReadFile(filepath.Join(root, "created.txt"))
	if err != nil {
		t.Fatalf("read created.txt: %v", err)
	}
	if string(content) != "new content" {
		t.Fatalf("created.txt = %q, want %q", content, "new content")
	}
	if leftovers := writeTempNames(t, root); len(leftovers) != 0 {
		t.Fatalf("temporary files left behind: %v", leftovers)
	}
}

// TestScopeWriteReplacesAFile checks that a write to an existing file replaces its
// content rather than appending to it, and leaves no temporary behind.
func TestScopeWriteReplacesAFile(t *testing.T) {
	root, _ := newScopeFixture(t)
	scope := openFixtureScope(t, root)

	if _, err := scope.Write("inside.txt", []byte("replaced")); err != nil {
		t.Fatalf("Write(inside.txt) = %v, want nil", err)
	}

	content, err := os.ReadFile(filepath.Join(root, "inside.txt"))
	if err != nil {
		t.Fatalf("read inside.txt: %v", err)
	}
	if string(content) != "replaced" {
		t.Fatalf("inside.txt = %q, want %q", content, "replaced")
	}
	if leftovers := writeTempNames(t, root); len(leftovers) != 0 {
		t.Fatalf("temporary files left behind: %v", leftovers)
	}
}

// TestScopeWriteZeroBytesTruncates checks that an empty payload replaces the file
// with zero bytes, which is how a caller truncates a file.
func TestScopeWriteZeroBytesTruncates(t *testing.T) {
	root, _ := newScopeFixture(t)
	scope := openFixtureScope(t, root)

	size, err := scope.Write("inside.txt", nil)
	if err != nil {
		t.Fatalf("Write(inside.txt, nil) = %v, want nil", err)
	}
	if size != 0 {
		t.Fatalf("Write() size = %d, want 0", size)
	}

	content, err := os.ReadFile(filepath.Join(root, "inside.txt"))
	if err != nil {
		t.Fatalf("read inside.txt: %v", err)
	}
	if len(content) != 0 {
		t.Fatalf("inside.txt = %q, want zero bytes", content)
	}
}

// TestScopeWriteRefusesAPayloadOverTheCap checks that an oversized payload is
// refused as too_large before anything is created, so the target is untouched and
// no temporary file is left behind.
func TestScopeWriteRefusesAPayloadOverTheCap(t *testing.T) {
	root, _ := newScopeFixture(t)
	scope := openFixtureScope(t, root)

	oversized := bytes.Repeat([]byte("x"), protocol.MaxWriteBytes+1)
	if _, err := scope.Write("inside.txt", oversized); err == nil {
		t.Fatal("Write(oversized) = nil error, want too_large")
	} else if code := CodeOf(err); code != protocol.CodeTooLarge {
		t.Fatalf("CodeOf(Write(oversized)) = %s, want too_large", code.Name())
	}

	content, err := os.ReadFile(filepath.Join(root, "inside.txt"))
	if err != nil {
		t.Fatalf("read inside.txt: %v", err)
	}
	if string(content) != "inside content" {
		t.Fatalf("inside.txt = %q, want the original content untouched", content)
	}
	if leftovers := writeTempNames(t, root); len(leftovers) != 0 {
		t.Fatalf("temporary files left behind: %v", leftovers)
	}
}

// TestScopeWriteAcceptsAPayloadAtTheCap checks that the cap is inclusive, so a
// payload of exactly the cap is accepted rather than refused by an off-by-one.
func TestScopeWriteAcceptsAPayloadAtTheCap(t *testing.T) {
	root, _ := newScopeFixture(t)
	scope := openFixtureScope(t, root)

	atCap := bytes.Repeat([]byte("x"), protocol.MaxWriteBytes)
	size, err := scope.Write("at-cap.bin", atCap)
	if err != nil {
		t.Fatalf("Write(at cap) = %v, want nil", err)
	}
	if size != int64(protocol.MaxWriteBytes) {
		t.Fatalf("Write() size = %d, want %d", size, protocol.MaxWriteBytes)
	}
}

// TestScopeWriteRefusesASymlinkTarget checks that a symlink is refused rather than
// followed or replaced, because either outcome writes something the caller did not
// name.
func TestScopeWriteRefusesASymlinkTarget(t *testing.T) {
	root, _ := newScopeFixture(t)
	scope := openFixtureScope(t, root)
	mustSymlink(t, "inside.txt", filepath.Join(root, "link"))

	if _, err := scope.Write("link", []byte("through the link")); err == nil {
		t.Fatal("Write(link) = nil error, want denied")
	} else if code := CodeOf(err); code != protocol.CodeDenied {
		t.Fatalf("CodeOf(Write(link)) = %s, want denied", code.Name())
	}

	content, err := os.ReadFile(filepath.Join(root, "inside.txt"))
	if err != nil {
		t.Fatalf("read inside.txt: %v", err)
	}
	if string(content) != "inside content" {
		t.Fatalf("inside.txt = %q, want the target untouched", content)
	}
}

// TestScopeWriteRefusesADirectoryTarget checks that a directory cannot be replaced
// by a file.
func TestScopeWriteRefusesADirectoryTarget(t *testing.T) {
	root, _ := newScopeFixture(t)
	scope := openFixtureScope(t, root)

	if _, err := scope.Write("sub", []byte("x")); err == nil {
		t.Fatal("Write(sub) = nil error, want invalid_argument")
	} else if code := CodeOf(err); code != protocol.CodeInvalidArgument {
		t.Fatalf("CodeOf(Write(sub)) = %s, want invalid_argument", code.Name())
	}
}

// TestScopeWriteRefusesADenyListedFile checks that one of the Node's own files is
// refused by identity, so a write cannot replace the policy file or the identity
// file even when they sit inside a scope.
func TestScopeWriteRefusesADenyListedFile(t *testing.T) {
	root, _ := newScopeFixture(t)
	secretPath := filepath.Join(root, "node.secret")
	writeFile(t, secretPath, "a node credential")

	scope, err := OpenScope("project", root, []string{secretPath}, "")
	if err != nil {
		t.Fatalf("OpenScope() = %v, want nil", err)
	}
	defer scope.Close()

	if _, err := scope.Write("node.secret", []byte("overwritten")); err == nil {
		t.Fatal("Write(node.secret) = nil error, want denied")
	} else if code := CodeOf(err); code != protocol.CodeDenied {
		t.Fatalf("CodeOf(Write(node.secret)) = %s, want denied", code.Name())
	}

	content, err := os.ReadFile(secretPath)
	if err != nil {
		t.Fatalf("read node.secret: %v", err)
	}
	if string(content) != "a node credential" {
		t.Fatalf("node.secret = %q, want the original content untouched", content)
	}
}

// TestScopeWriteRefusesAnAliasToADeniedDirectory checks that a write reached
// through a symlink alias to the Node's own directory is refused, so the deny list
// survives an alias for a write as it does for a read.
func TestScopeWriteRefusesAnAliasToADeniedDirectory(t *testing.T) {
	configDir, scopeRoot := newAliasFixture(t)
	linkRelative(t, filepath.Join(scopeRoot, "alias"), configDir)

	scope, err := openScope("project", scopeRoot, denyPathsFor(configDir), "", false)
	if err != nil {
		t.Fatalf("openScope() = %v, want nil", err)
	}
	defer scope.Close()

	if _, err := scope.Write("alias/tunnel_token", []byte("overwritten")); err == nil {
		t.Fatal("Write(alias/tunnel_token) = nil error, want denied")
	} else if code := CodeOf(err); code != protocol.CodeDenied {
		t.Fatalf("CodeOf(Write(alias/tunnel_token)) = %s, want denied", code.Name())
	}

	content, err := os.ReadFile(filepath.Join(configDir, "tunnel_token"))
	if err != nil {
		t.Fatalf("read tunnel_token: %v", err)
	}
	if string(content) != "tunnel-secret-value" {
		t.Fatalf("tunnel_token = %q, want the original content untouched", content)
	}
}

// TestScopeWriteRefusesAMissingParent checks that a write whose parent directory
// does not exist answers not_found, matching what a read of a missing path answers.
func TestScopeWriteRefusesAMissingParent(t *testing.T) {
	root, _ := newScopeFixture(t)
	scope := openFixtureScope(t, root)

	if _, err := scope.Write("absent/child.txt", []byte("x")); err == nil {
		t.Fatal("Write(absent/child.txt) = nil error, want not_found")
	} else if code := CodeOf(err); code != protocol.CodeNotFound {
		t.Fatalf("CodeOf(Write(absent/child.txt)) = %s, want not_found", code.Name())
	}
}

// TestScopeWriteRefusesAnAbsentScope checks that a scope whose directory did not
// exist at startup answers not_found for a write, the same answer it gives for a
// read.
func TestScopeWriteRefusesAnAbsentScope(t *testing.T) {
	base := t.TempDir()
	absent := filepath.Join(base, "absent")
	scope, err := OpenScope("project", absent, nil, "")
	if err != nil {
		t.Fatalf("OpenScope() = %v, want nil", err)
	}
	defer scope.Close()

	if _, err := scope.Write("child.txt", []byte("x")); err == nil {
		t.Fatal("Write() = nil error, want not_found")
	} else if code := CodeOf(err); code != protocol.CodeNotFound {
		t.Fatalf("CodeOf(Write()) = %s, want not_found", code.Name())
	}
}

// TestScopeWriteRefusesTraversal checks that a granted write still cannot escape
// the scope, because the grammar is applied before anything is created.
func TestScopeWriteRefusesTraversal(t *testing.T) {
	root, _ := newScopeFixture(t)
	scope := openFixtureScope(t, root)

	if _, err := scope.Write("../escape.txt", []byte("x")); err == nil {
		t.Fatal("Write(../escape.txt) = nil error, want invalid_argument")
	} else if code := CodeOf(err); code != protocol.CodeInvalidArgument {
		t.Fatalf("CodeOf(Write(../escape.txt)) = %s, want invalid_argument", code.Name())
	}
}

// TestScopeWritePreservesTheModeOfAnExistingFile checks that a write replaces
// content and not permissions, so a file created 0600 stays 0600 after a write.
//
// The mode is asserted on unix only: Windows has no permission bits to preserve,
// and a test that compared them there would fail for a reason unrelated to the
// rule.
func TestScopeWritePreservesTheModeOfAnExistingFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no permission bits to preserve")
	}

	root, _ := newScopeFixture(t)
	scope := openFixtureScope(t, root)

	path := filepath.Join(root, "private.txt")
	if err := os.WriteFile(path, []byte("original"), 0o600); err != nil {
		t.Fatalf("seed private.txt: %v", err)
	}
	if _, err := scope.Write("private.txt", []byte("replaced")); err != nil {
		t.Fatalf("Write(private.txt) = %v, want nil", err)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat private.txt: %v", err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Fatalf("mode = %o, want 600", mode)
	}
}

// newWriteDispatchFixture builds a dispatcher over a policy that grants write on
// `project`, so a test can prove a granted write succeeds.
func newWriteDispatchFixture(t *testing.T) *dispatchFixture {
	t.Helper()

	authorityFixture := newAuthorityFixture(t)
	writeFile(t, authorityFixture.policyPath, "version: 1\n"+
		"scopes:\n"+
		"  project:\n"+
		"    path: "+authorityFixture.project+"\n"+
		"grants:\n"+
		"  - scope: project\n"+
		"    permissions: [read, write, list, stat]\n")
	authority := authorityFixture.load(t, nil)

	nodeID, err := security.NewNodeID()
	if err != nil {
		t.Fatalf("NewNodeID() = %v, want nil", err)
	}
	credentials := nodeTestCredentialSet(t)
	holder := NewIdentityHolder(nodeID, credentials)

	logs := &bytes.Buffer{}
	logger := slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))

	dispatcher, err := NewDispatcher(authority, holder, security.DefaultReplayWindow, security.DefaultReplayCapacity, logger)
	if err != nil {
		t.Fatalf("NewDispatcher() = %v, want nil", err)
	}

	return &dispatchFixture{
		t:           t,
		authority:   authority,
		nodeID:      nodeID,
		credentials: credentials,
		holder:      holder,
		dispatcher:  dispatcher,
		project:     authorityFixture.project,
		scratch:     authorityFixture.scratch,
		logs:        logs,
	}
}

// TestDispatchWriteStoresThePayload checks that a granted write stores the bytes
// and answers with the documented size payload.
func TestDispatchWriteStoresThePayload(t *testing.T) {
	fixture := newWriteDispatchFixture(t)

	request := fixture.request(protocol.OperationFileWrite, "project", "written.txt")
	request.Data = []byte("new content")
	request = signNodeRequest(t, request, nodeTestCredential)

	response := fixture.dispatcher.Dispatch(request)
	if !response.Succeeded() {
		t.Fatalf("Dispatch() code = %s, want success", response.Code.Name())
	}

	var payload struct {
		Size int64 `json:"size"`
	}
	if err := json.Unmarshal(response.Data, &payload); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	if payload.Size != int64(len("new content")) {
		t.Fatalf("size = %d, want %d", payload.Size, len("new content"))
	}

	content, err := os.ReadFile(filepath.Join(fixture.project, "written.txt"))
	if err != nil {
		t.Fatalf("read written.txt: %v", err)
	}
	if string(content) != "new content" {
		t.Fatalf("written.txt = %q, want %q", content, "new content")
	}
}

// TestDispatchWriteRefusesATamperedPayload checks that the payload digest is
// inside the node proof, so a relay that substitutes the bytes of a write produces
// a proof that no longer verifies.
//
// Without the binding the proof would cover the path and the operation but not what
// was written, and the Node would accept the substituted content.
func TestDispatchWriteRefusesATamperedPayload(t *testing.T) {
	fixture := newWriteDispatchFixture(t)

	request := fixture.request(protocol.OperationFileWrite, "project", "written.txt")
	request.Data = []byte("the payload the caller signed")
	request = signNodeRequest(t, request, nodeTestCredential)
	request.Data = []byte("a payload the caller never signed")

	response := fixture.dispatcher.Dispatch(request)
	if response.Code != protocol.CodeUnauthenticated {
		t.Fatalf("Dispatch() code = %s, want unauthenticated", response.Code.Name())
	}

	if _, err := os.Stat(filepath.Join(fixture.project, "written.txt")); err == nil {
		t.Fatal("written.txt exists, want no file created by a refused write")
	}
}

// TestDispatchWriteRefusesAnOversizedPayload checks that a payload over the cap is
// refused as too_large and leaves the target untouched.
func TestDispatchWriteRefusesAnOversizedPayload(t *testing.T) {
	fixture := newWriteDispatchFixture(t)

	request := fixture.request(protocol.OperationFileWrite, "project", "inside.txt")
	request.Data = bytes.Repeat([]byte("x"), protocol.MaxWriteBytes+1)
	request = signNodeRequest(t, request, nodeTestCredential)

	response := fixture.dispatcher.Dispatch(request)
	if response.Code != protocol.CodeTooLarge {
		t.Fatalf("Dispatch() code = %s, want too_large", response.Code.Name())
	}

	content, err := os.ReadFile(filepath.Join(fixture.project, "inside.txt"))
	if err != nil {
		t.Fatalf("read inside.txt: %v", err)
	}
	if string(content) != "inside content" {
		t.Fatalf("inside.txt = %q, want the original content untouched", content)
	}
}

// TestDispatchWriteRefusesADataFieldOnARead checks that a payload on a read is
// still refused as invalid_argument now that `data` belongs to `file.write`.
func TestDispatchWriteRefusesADataFieldOnARead(t *testing.T) {
	fixture := newWriteDispatchFixture(t)

	request := fixture.request(protocol.OperationFileRead, "project", "inside.txt")
	request.Data = []byte("payload")
	request = signNodeRequest(t, request, nodeTestCredential)

	response := fixture.dispatcher.Dispatch(request)
	if response.Code != protocol.CodeInvalidArgument {
		t.Fatalf("Dispatch() code = %s, want invalid_argument", response.Code.Name())
	}
}
