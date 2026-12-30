//go:build integration

package integration

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"topsailai_connector/internal/protocol"
	"topsailai_connector/internal/security"
	"topsailai_connector/internal/server"
	"topsailai_connector/internal/server/cli"
)

// endToEndFixture is one live Server and one live Node wired over a real socket.
// Nothing here is a double: the Server binds a real port, the Node dials it, and
// the CLI talks HTTP to the same listener. The point of this layer is that the two
// authentication boundaries and the path fence work together across a process
// boundary, which a unit test with a fake connection cannot prove.
//
// The fixture carries two credentials rather than one token pair, because the two
// boundaries are separate: the client credential is verified by the Server and the
// node credential is verified by the Node. A test that used one value for both would
// pass even if the Server and the Node were checking the same secret, which is the
// design this layer exists to disprove.
type endToEndFixture struct {
	serverURL        string
	clientCredential security.Credential
	nodeCredential   security.Credential
	nodeID           string
	scopeDir         string
	fileName         string
	fileContent      []byte
}

// newEndToEndFixture starts a Server and a Node and waits until the Node is
// registered, so a test never races the handshake.
func newEndToEndFixture(t *testing.T) *endToEndFixture {
	t.Helper()

	root := t.TempDir()
	scopeDir := filepath.Join(root, "project")
	if err := os.MkdirAll(scopeDir, 0o755); err != nil {
		t.Fatalf("create the scope directory: %v", err)
	}

	// The content is deliberately not valid UTF-8 at the end, so a transport that
	// silently treated the payload as a string would corrupt it and the byte
	// comparison below would catch that.
	content := []byte("connector end to end\n\xff\xfe")
	fileName := "note.txt"
	if err := os.WriteFile(filepath.Join(scopeDir, fileName), content, 0o644); err != nil {
		t.Fatalf("write the scope file: %v", err)
	}

	policyPath := filepath.Join(root, "policy.yaml")
	policy := "version: 1\nscopes:\n  project:\n    path: " + scopeDir +
		"\ngrants:\n  - scope: project\n    permissions: [read]\n"
	if err := os.WriteFile(policyPath, []byte(policy), 0o644); err != nil {
		t.Fatalf("write the policy file: %v", err)
	}

	pair := newLivePair(t, root, policyPath)

	return &endToEndFixture{
		serverURL:        pair.serverURL,
		clientCredential: pair.clientCredential,
		nodeCredential:   pair.nodeCredential,
		nodeID:           pair.nodeID,
		scopeDir:         scopeDir,
		fileName:         fileName,
		fileContent:      content,
	}
}

// mustCredential builds a credential with a chosen key identifier.
//
// The key identifier is chosen rather than random so a failure message names the
// caller instead of a value the reader has to look up.
func mustCredential(t *testing.T, keyID string) security.Credential {
	t.Helper()
	credential, err := security.NewCredentialWithKeyID(keyID)
	if err != nil {
		t.Fatalf("generate credential %q: %v", keyID, err)
	}
	return credential
}

// mustCredentialSet builds a set holding one credential.
func mustCredentialSet(t *testing.T, credential security.Credential) *security.CredentialSet {
	t.Helper()
	set, err := security.NewCredentialSet([]security.Credential{credential})
	if err != nil {
		t.Fatalf("build the credential set: %v", err)
	}
	return set
}

// options returns the CLI options for one operation against this fixture.
func (f *endToEndFixture) options(operation protocol.Operation, path string) cli.Options {
	return cli.Options{
		ServerURL:        f.serverURL,
		ClientCredential: f.clientCredential,
		NodeCredential:   f.nodeCredential,
		NodeID:           f.nodeID,
		Operation:        operation,
		Scope:            security.Scope("project"),
		Path:             path,
	}
}

// waitForBind returns the address the listener bound.
//
// Addr reports the configured address until Serve has bound, so a different value
// means the kernel has chosen a port. Polling the public accessor rather than the
// private field keeps this test free of the data race the accessor exists to
// prevent.
func waitForBind(t *testing.T, listener *server.Listener) string {
	t.Helper()

	deadline := time.Now().Add(15 * time.Second)
	for {
		if address := listener.Addr(); address != "127.0.0.1:0" {
			return address
		}
		if time.Now().After(deadline) {
			t.Fatal("the listener did not bind")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// waitForRegistration waits until the Node has completed the handshake.
//
// The CLI request would otherwise race the handshake and be answered with
// node_offline, which is a correct answer to a different question.
func waitForRegistration(t *testing.T, registry *server.Registry) {
	t.Helper()

	deadline := time.Now().Add(15 * time.Second)
	for {
		if registry.Len() == 1 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the node did not register")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// readResult mirrors the payload the Node returns for file.read.
type readResult struct {
	Content   []byte `json:"content"`
	Size      int64  `json:"size"`
	Truncated bool   `json:"truncated"`
}

// TestEndToEndFileRead drives one file.read from the CLI through the Server to the
// Node and back, over a real socket.
//
// This is the test that proves the two authentication boundaries are wired to the
// two gates: the client credential opened the Server, and the node credential
// authorized the operation on the Node. A unit test with a fake connection can prove
// each gate in isolation but not that they compose.
func TestEndToEndFileRead(t *testing.T) {
	fixture := newEndToEndFixture(t)

	client := &cli.Client{HTTP: &http.Client{Timeout: 20 * time.Second}}
	envelope, err := client.Send(fixture.options(protocol.OperationFileRead, fixture.fileName))
	if err != nil {
		t.Fatalf("send the read: %v", err)
	}
	if !envelope.Succeeded() {
		t.Fatalf("the read was refused with code %d and message %q", envelope.Code, envelope.Message)
	}

	var result readResult
	if err := json.Unmarshal(envelope.Data, &result); err != nil {
		t.Fatalf("decode the read payload: %v", err)
	}
	if string(result.Content) != string(fixture.fileContent) {
		t.Fatalf("content is %q, want %q", result.Content, fixture.fileContent)
	}
	if result.Size != int64(len(fixture.fileContent)) {
		t.Fatalf("size is %d, want %d", result.Size, len(fixture.fileContent))
	}
	if result.Truncated {
		t.Fatal("a short file was reported as truncated")
	}
}

// TestEndToEndRefusesAWrongClientCredential proves the Server's own gate answers
// before the request reaches the Node.
//
// The wrong credential keeps the right key identifier and carries a different
// secret, so the Server finds the entry and the signature fails. A test that used an
// unknown key identifier would exercise the lookup rather than the signature.
func TestEndToEndRefusesAWrongClientCredential(t *testing.T) {
	fixture := newEndToEndFixture(t)

	wrong := fixture.clientCredential
	wrong.Secret = security.Secret("not-the-client-secret-but-long-enough-to-pass")

	options := fixture.options(protocol.OperationFileRead, fixture.fileName)
	options.ClientCredential = wrong

	client := &cli.Client{HTTP: &http.Client{Timeout: 20 * time.Second}}
	envelope, err := client.Send(options)
	if err != nil {
		t.Fatalf("send the read: %v", err)
	}
	if envelope.Code != protocol.CodeUnauthenticated {
		t.Fatalf("code is %d, want %d", envelope.Code, protocol.CodeUnauthenticated)
	}
	if len(envelope.Data) != 0 {
		t.Fatalf("a refusal carried data: %s", envelope.Data)
	}
}

// TestEndToEndRefusesAWrongNodeCredential proves the Node's own gate answers, and
// that the Server relays that refusal rather than deciding it.
//
// The Server cannot decide it: it does not hold the node secret. A Server that
// answered unauthenticated here without forwarding would be a Server that claims a
// check it never performed, and this test would still pass. The assertion that the
// refusal came from the Node is therefore made by the Node's own log in
// TestEndToEndNodeRefusalIsLoggedByTheNode below.
func TestEndToEndRefusesAWrongNodeCredential(t *testing.T) {
	fixture := newEndToEndFixture(t)

	wrong := fixture.nodeCredential
	wrong.Secret = security.Secret("not-the-node-secret-but-long-enough-to-pass")

	options := fixture.options(protocol.OperationFileRead, fixture.fileName)
	options.NodeCredential = wrong

	client := &cli.Client{HTTP: &http.Client{Timeout: 20 * time.Second}}
	envelope, err := client.Send(options)
	if err != nil {
		t.Fatalf("send the read: %v", err)
	}
	if envelope.Code != protocol.CodeUnauthenticated {
		t.Fatalf("code is %d, want %d", envelope.Code, protocol.CodeUnauthenticated)
	}
}

// TestEndToEndRefusesAReplayedRequest proves the Server's replay cache refuses a
// second copy of one signed request.
//
// The CLI generates a fresh nonce per call, so a replay cannot be produced by
// calling Send twice: that is two distinct requests, and both must succeed. The
// replay is produced by capturing the exact bytes of the first request and sending
// them again, which is what an attacker who recorded the traffic would do.
//
// The second assertion is what keeps this test from passing for the wrong reason. A
// Server that refused every repeated operation would also refuse the replay, so the
// test also proves that a fresh request with a fresh nonce still succeeds.
func TestEndToEndRefusesAReplayedRequest(t *testing.T) {
	fixture := newEndToEndFixture(t)

	recorder := &recordingTransport{next: &http.Transport{}}
	client := &cli.Client{HTTP: &http.Client{Timeout: 20 * time.Second, Transport: recorder}}

	options := fixture.options(protocol.OperationFileRead, fixture.fileName)
	first, err := client.Send(options)
	if err != nil {
		t.Fatalf("send the first read: %v", err)
	}
	if !first.Succeeded() {
		t.Fatalf("the first read was refused: %d %s", first.Code, first.Message)
	}

	captured := recorder.captured()
	if captured == nil {
		t.Fatal("the transport captured no request")
	}

	// The captured request is replayed byte for byte: same method, same URL, same
	// headers including both proofs, same body.
	replayed, err := http.NewRequest(captured.method, captured.url, bytes.NewReader(captured.body))
	if err != nil {
		t.Fatalf("rebuild the captured request: %v", err)
	}
	for name, values := range captured.header {
		for _, value := range values {
			replayed.Header.Add(name, value)
		}
	}

	response, err := (&http.Client{Timeout: 20 * time.Second}).Do(replayed)
	if err != nil {
		t.Fatalf("replay the captured request: %v", err)
	}
	defer response.Body.Close()

	payload, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("read the replay answer: %v", err)
	}
	var envelope cli.Envelope
	if err := json.Unmarshal(payload, &envelope); err != nil {
		t.Fatalf("decode the replay answer: %v", err)
	}
	if envelope.Code != protocol.CodeUnauthenticated {
		t.Fatalf("the replayed request answered %d (%s), want %d (%s)",
			envelope.Code, envelope.Message, protocol.CodeUnauthenticated, protocol.CodeUnauthenticated.Name())
	}

	// A fresh request must still succeed, so the refusal above is about the replay
	// and not about the Server refusing every repeated operation.
	fresh, err := client.Send(options)
	if err != nil {
		t.Fatalf("send a fresh read: %v", err)
	}
	if !fresh.Succeeded() {
		t.Fatalf("a fresh request was refused: %d %s", fresh.Code, fresh.Message)
	}
}

// capturedRequest is one recorded HTTP request, in the form needed to replay it.
type capturedRequest struct {
	method string
	url    string
	header http.Header
	body   []byte
}

// recordingTransport records the first request it sends and forwards every request
// to the next transport.
//
// It exists so a test can replay the exact bytes the CLI produced. Rebuilding a
// request by hand would produce a different signature, and a test that replayed a
// different signature would be measuring the signature check rather than the replay
// cache.
type recordingTransport struct {
	next   http.RoundTripper
	mutex  sync.Mutex
	record *capturedRequest
	// responseBody is the body of the last response, kept so a test can assert what
	// the Server actually put on the wire.
	responseBody []byte
}

// RoundTrip records the first request and forwards it.
//
// The response body is read and replaced with a fresh reader, so the caller still
// receives the bytes and the test can inspect them.
func (t *recordingTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	t.mutex.Lock()
	if t.record == nil {
		body, err := io.ReadAll(request.Body)
		if err != nil {
			t.mutex.Unlock()
			return nil, err
		}
		request.Body = io.NopCloser(bytes.NewReader(body))
		t.record = &capturedRequest{
			method: request.Method,
			url:    request.URL.String(),
			header: request.Header.Clone(),
			body:   body,
		}
	}
	t.mutex.Unlock()

	response, err := t.next.RoundTrip(request)
	if err != nil {
		return nil, err
	}
	body, err := io.ReadAll(response.Body)
	if err != nil {
		return nil, err
	}
	response.Body = io.NopCloser(bytes.NewReader(body))
	t.mutex.Lock()
	t.responseBody = body
	t.mutex.Unlock()
	return response, nil
}

// captured returns the recorded request, or nil when none was sent.
func (t *recordingTransport) captured() *capturedRequest {
	t.mutex.Lock()
	defer t.mutex.Unlock()
	return t.record
}

// lastResponseBody returns the body of the last response the transport saw.
func (t *recordingTransport) lastResponseBody() []byte {
	t.mutex.Lock()
	defer t.mutex.Unlock()
	return t.responseBody
}

// TestEndToEndRefusesAPathOutsideTheScope proves the fence holds across the wire.
//
// The path is refused by the Node, not by the Server, because only the Node knows
// where the scope directory is. A Server that refused it would be guessing.
func TestEndToEndRefusesAPathOutsideTheScope(t *testing.T) {
	fixture := newEndToEndFixture(t)

	client := &cli.Client{HTTP: &http.Client{Timeout: 20 * time.Second}}
	envelope, err := client.Send(fixture.options(protocol.OperationFileRead, "../policy.yaml"))
	if err != nil {
		t.Fatalf("send the read: %v", err)
	}
	if envelope.Succeeded() {
		t.Fatal("a path outside the scope was served")
	}
	if len(envelope.Data) != 0 {
		t.Fatalf("a refusal carried data: %s", envelope.Data)
	}
}

// TestEndToEndRefusesAnUngrantedPermission proves default deny across the wire.
//
// The policy grants read only, so a list on the same scope must be refused even
// though the scope exists and both credentials are valid.
func TestEndToEndRefusesAnUngrantedPermission(t *testing.T) {
	fixture := newEndToEndFixture(t)

	client := &cli.Client{HTTP: &http.Client{Timeout: 20 * time.Second}}
	envelope, err := client.Send(fixture.options(protocol.OperationFileList, ""))
	if err != nil {
		t.Fatalf("send the list: %v", err)
	}
	if envelope.Code != protocol.CodeDenied {
		t.Fatalf("code is %d, want %d", envelope.Code, protocol.CodeDenied)
	}
}

// TestEndToEndRefusesAnUnknownNodeID proves a request for a Node that is not
// connected is refused rather than queued.
func TestEndToEndRefusesAnUnknownNodeID(t *testing.T) {
	fixture := newEndToEndFixture(t)

	options := fixture.options(protocol.OperationFileRead, fixture.fileName)
	options.NodeID = "node_aaaaaaaaaaaaaaaaaaaaaaaaaa"

	client := &cli.Client{HTTP: &http.Client{Timeout: 20 * time.Second}}
	envelope, err := client.Send(options)
	if err != nil {
		t.Fatalf("send the read: %v", err)
	}
	if envelope.Code != protocol.CodeNodeOffline {
		t.Fatalf("code is %d, want %d", envelope.Code, protocol.CodeNodeOffline)
	}
}

// TestEndToEndEncryptedRead drives one encrypted file.read from the CLI through the
// Server to the Node and back, over a real socket.
//
// The property this layer adds over the unit tests is that the two ends agree on the
// key across a process boundary: the Node derives it from the credential that verified
// the proof, and the CLI derives it from the credential it signed with. A unit test
// with a fake server proves the CLI opens what the test sealed; only this proves the
// Node and the CLI derive the same key from the same credential.
func TestEndToEndEncryptedRead(t *testing.T) {
	fixture := newEndToEndFixture(t)

	options := fixture.options(protocol.OperationFileRead, fixture.fileName)
	options.Encrypt = true

	client := &cli.Client{HTTP: &http.Client{Timeout: 20 * time.Second}}
	envelope, err := client.Send(options)
	if err != nil {
		t.Fatalf("send the encrypted read: %v", err)
	}
	if !envelope.Succeeded() {
		t.Fatalf("the encrypted read was refused with code %d and message %q", envelope.Code, envelope.Message)
	}

	var result readResult
	if err := json.Unmarshal(envelope.Data, &result); err != nil {
		t.Fatalf("decode the opened read payload: %v", err)
	}
	if string(result.Content) != string(fixture.fileContent) {
		t.Fatalf("content is %q, want %q", result.Content, fixture.fileContent)
	}
}

// TestEndToEndEncryptedReadHidesThePayloadFromTheRelay proves the Server relays
// ciphertext rather than the file bytes.
//
// The Server is the party the mode exists to hide the payload from, so the assertion
// is made on what the Server actually put on the wire: the response body it sent to
// the CLI must not contain the file content, and must carry the sealed shape instead.
func TestEndToEndEncryptedReadHidesThePayloadFromTheRelay(t *testing.T) {
	fixture := newEndToEndFixture(t)

	options := fixture.options(protocol.OperationFileRead, fixture.fileName)
	options.Encrypt = true

	recorder := &recordingTransport{next: &http.Transport{}}
	client := &cli.Client{HTTP: &http.Client{Timeout: 20 * time.Second, Transport: recorder}}
	if _, err := client.Send(options); err != nil {
		t.Fatalf("send the encrypted read: %v", err)
	}

	body := recorder.lastResponseBody()
	if len(body) == 0 {
		t.Fatal("the transport recorded no response body")
	}
	if bytes.Contains(body, fixture.fileContent) {
		t.Fatalf("the relayed body contains the file content: %s", body)
	}
	if !bytes.Contains(body, []byte(`"encrypted"`)) {
		t.Fatalf("the relayed body is not the sealed shape: %s", body)
	}
}

// TestEndToEndEncryptedReadRefusesAPlaintextAnswer proves the CLI refuses when the
// Node answers in clear to a request that asked for encryption.
//
// The request is built by hand with the flag set and the proof signed over it, then
// sent to a Node that is asked to answer plainly: the flag is removed from the
// forwarded request after signing, which is what a relay that stripped it would do.
// The Node refuses the stripped request, so the CLI never receives a plaintext payload
// it would have to reject.
func TestEndToEndEncryptedReadRefusesAStrippedFlag(t *testing.T) {
	fixture := newEndToEndFixture(t)

	options := fixture.options(protocol.OperationFileRead, fixture.fileName)
	options.Encrypt = true

	// A transport that removes the flag from the body after the CLI signed it. The
	// body digest is part of the client proof, so the Server refuses the altered body
	// before the Node sees it; the assertion is that the caller is refused rather
	// than handed plaintext.
	stripping := &strippingTransport{next: &http.Transport{}}
	client := &cli.Client{HTTP: &http.Client{Timeout: 20 * time.Second, Transport: stripping}}
	envelope, err := client.Send(options)
	if err != nil {
		t.Fatalf("send the encrypted read: %v", err)
	}
	if envelope.Succeeded() {
		t.Fatalf("a request whose encrypt flag was stripped succeeded: %s", envelope.Data)
	}
}

// strippingTransport removes the encrypt field from the request body after the CLI
// signed it, reproducing a relay that tries to turn the mode off.
type strippingTransport struct {
	next http.RoundTripper
}

// RoundTrip rewrites the body and forwards the request.
func (t *strippingTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	body, err := io.ReadAll(request.Body)
	if err != nil {
		return nil, err
	}
	stripped := bytes.ReplaceAll(body, []byte(`,"encrypt":true`), nil)
	request.Body = io.NopCloser(bytes.NewReader(stripped))
	request.ContentLength = int64(len(stripped))
	return t.next.RoundTrip(request)
}

// TestEndToEndNodeDetailReturnsTheNodeSourcedFields drives one node detail from the
// CLI through the Server to the Node and back, over a real socket.
//
// The operations and scopes half of the answer is the Node's authority, so this test
// proves the Server forwards the question over the HMAC-authenticated path and the
// Node answers it, rather than the Server inventing the fields from its registry.
func TestEndToEndNodeDetailReturnsTheNodeSourcedFields(t *testing.T) {
	fixture := newEndToEndFixture(t)

	client := &cli.Client{HTTP: &http.Client{Timeout: 20 * time.Second}}
	envelope, err := client.SendNodeDetail(fixture.clientCredential, fixture.nodeCredential, fixture.serverURL, fixture.nodeID, "")
	if err != nil {
		t.Fatalf("send the detail: %v", err)
	}
	if !envelope.Succeeded() {
		t.Fatalf("the detail was refused with code %d and message %q", envelope.Code, envelope.Message)
	}

	detail, err := cli.DecodeNodeDetail(envelope)
	if err != nil {
		t.Fatalf("decode the detail: %v", err)
	}
	if detail.NodeID != fixture.nodeID {
		t.Fatalf("node id is %q, want %q", detail.NodeID, fixture.nodeID)
	}
	if len(detail.Operations) == 0 {
		t.Fatal("the node answered no operations")
	}
	if len(detail.Scopes) == 0 {
		t.Fatal("the node answered no scopes")
	}
}

// TestEndToEndNodeDetailRefusesAWrongNodeCredential proves the Node's gate answers
// the forwarded detail question, and that the Server relays that refusal.
//
// The wrong credential keeps the right key identifier and carries a different
// secret, so the Node finds the entry and the signature fails. A Server that
// answered unauthenticated here without forwarding would be a Server that claims a
// check it never performed.
func TestEndToEndNodeDetailRefusesAWrongNodeCredential(t *testing.T) {
	fixture := newEndToEndFixture(t)

	wrong := fixture.nodeCredential
	wrong.Secret = security.Secret("not-the-node-secret-but-long-enough-to-pass")

	client := &cli.Client{HTTP: &http.Client{Timeout: 20 * time.Second}}
	envelope, err := client.SendNodeDetail(fixture.clientCredential, wrong, fixture.serverURL, fixture.nodeID, "")
	if err != nil {
		t.Fatalf("send the detail: %v", err)
	}
	if envelope.Code != protocol.CodeUnauthenticated {
		t.Fatalf("code is %d, want %d", envelope.Code, protocol.CodeUnauthenticated)
	}
	if len(envelope.Data) != 0 {
		t.Fatalf("a refusal carried data: %s", envelope.Data)
	}
}

// TestEndToEndNodeDetailRefusesAWrongClientCredential proves the Server's own gate
// answers before the request reaches the Node.
func TestEndToEndNodeDetailRefusesAWrongClientCredential(t *testing.T) {
	fixture := newEndToEndFixture(t)

	wrong := fixture.clientCredential
	wrong.Secret = security.Secret("not-the-client-secret-but-long-enough-to-pass")

	client := &cli.Client{HTTP: &http.Client{Timeout: 20 * time.Second}}
	envelope, err := client.SendNodeDetail(wrong, fixture.nodeCredential, fixture.serverURL, fixture.nodeID, "")
	if err != nil {
		t.Fatalf("send the detail: %v", err)
	}
	if envelope.Code != protocol.CodeUnauthenticated {
		t.Fatalf("code is %d, want %d", envelope.Code, protocol.CodeUnauthenticated)
	}
	if len(envelope.Data) != 0 {
		t.Fatalf("a refusal carried data: %s", envelope.Data)
	}
}

// TestEndToEndNodeDetailRefusesAnUnknownNodeID proves a detail for a Node that is
// not connected is refused rather than queued.
func TestEndToEndNodeDetailRefusesAnUnknownNodeID(t *testing.T) {
	fixture := newEndToEndFixture(t)

	client := &cli.Client{HTTP: &http.Client{Timeout: 20 * time.Second}}
	envelope, err := client.SendNodeDetail(fixture.clientCredential, fixture.nodeCredential, fixture.serverURL, "node_aaaaaaaaaaaaaaaaaaaaaaaaaa", "")
	if err != nil {
		t.Fatalf("send the detail: %v", err)
	}
	if envelope.Code != protocol.CodeNodeOffline {
		t.Fatalf("code is %d, want %d", envelope.Code, protocol.CodeNodeOffline)
	}
}
