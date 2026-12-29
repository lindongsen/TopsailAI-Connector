package cli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"topsailai_connector/internal/security"
)

// sealedEnvelope builds a success envelope whose payload is sealed under the fixture
// node credential, the way the Node answers an encrypted request.
//
// The request id is the one the caller sent, because the AAD binds it: a fake server
// that used a different id would produce a payload the CLI refuses, and the test would
// fail for a reason unrelated to what it checks.
func sealedEnvelope(t *testing.T, requestID string, nodeID string, credential security.Credential, payload []byte) string {
	t.Helper()

	key, err := security.DerivePayloadKey(credential.Secret, nodeID, credential.KeyID)
	if err != nil {
		t.Fatalf("DerivePayloadKey() = %v, want nil", err)
	}
	aad := security.PayloadAAD(nodeID, credential.KeyID, requestID)
	sealed, err := security.SealPayload(key, aad, payload)
	if err != nil {
		t.Fatalf("SealPayload() = %v, want nil", err)
	}
	data, err := json.Marshal(map[string]any{"encrypted": sealed})
	if err != nil {
		t.Fatalf("encode the sealed payload: %v", err)
	}
	envelope, err := json.Marshal(map[string]any{
		"code":       0,
		"message":    "success",
		"data":       json.RawMessage(data),
		"request_id": requestID,
		"timestamp":  1700000000000,
	})
	if err != nil {
		t.Fatalf("encode the envelope: %v", err)
	}
	return string(envelope)
}

// encryptedServer answers every request with the envelope the callback builds from the
// caller's request id.
func encryptedServer(t *testing.T, build func(requestID string) string) *httptest.Server {
	t.Helper()

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		writer.WriteHeader(http.StatusOK)
		if _, err := writer.Write([]byte(build(request.Header.Get(security.RequestIDHeader)))); err != nil {
			t.Errorf("write response: %v", err)
		}
	}))
	t.Cleanup(server.Close)
	return server
}

// TestSendOpensAnEncryptedPayload checks that a caller that asked for encryption
// recovers the exact plaintext the Node sealed.
func TestSendOpensAnEncryptedPayload(t *testing.T) {
	plaintext := []byte(`{"content":"aGVsbG8=","size":5,"truncated":false}`)
	nodeID := testNodeID(t)
	server := encryptedServer(t, func(requestID string) string {
		return sealedEnvelope(t, requestID, nodeID, testNodeCredential(), plaintext)
	})

	options := validOptions(t, server.URL)
	options.NodeID = nodeID
	options.Encrypt = true

	client := &Client{HTTP: server.Client()}
	envelope, err := client.Send(options)
	if err != nil {
		t.Fatalf("Send() = %v, want nil", err)
	}
	if string(envelope.Data) != string(plaintext) {
		t.Fatalf("data = %s, want %s", envelope.Data, plaintext)
	}
}

// TestSendRefusesPlaintextWhenEncryptionWasRequested checks that a caller that asked
// for encryption does not accept a plaintext answer.
//
// Accepting it would let a relay that stripped the flag hand back readable data while
// the caller believed the answer was sealed.
func TestSendRefusesPlaintextWhenEncryptionWasRequested(t *testing.T) {
	server, _ := newRecordingServer(t, http.StatusOK, successEnvelope)

	options := validOptions(t, server.URL)
	options.Encrypt = true

	client := &Client{HTTP: server.Client()}
	if _, err := client.Send(options); err == nil {
		t.Fatal("Send accepted a plaintext answer to an encrypted request")
	}
}

// TestSendRefusesASealedPayloadWhenEncryptionWasNotRequested checks the other
// direction: a caller that did not ask for encryption must not be handed ciphertext it
// would print as garbage.
func TestSendRefusesASealedPayloadWhenEncryptionWasNotRequested(t *testing.T) {
	nodeID := testNodeID(t)
	server := encryptedServer(t, func(requestID string) string {
		return sealedEnvelope(t, requestID, nodeID, testNodeCredential(), []byte(`{"content":"aGk=","size":2,"truncated":false}`))
	})

	options := validOptions(t, server.URL)
	options.NodeID = nodeID

	client := &Client{HTTP: server.Client()}
	if _, err := client.Send(options); err == nil {
		t.Fatal("Send accepted a sealed payload without being asked for encryption")
	}
}

// TestSendRefusesAnEncryptedPayloadUnderAWrongKey checks that a payload sealed under a
// credential the caller does not hold fails the authentication rather than producing
// data.
func TestSendRefusesAnEncryptedPayloadUnderAWrongKey(t *testing.T) {
	nodeID := testNodeID(t)
	other := security.Credential{
		KeyID:  testNodeCredential().KeyID,
		Secret: security.Secret("another-node-secret-0123456789abcdef"),
	}
	server := encryptedServer(t, func(requestID string) string {
		return sealedEnvelope(t, requestID, nodeID, other, []byte(`{"content":"aGk=","size":2,"truncated":false}`))
	})

	options := validOptions(t, server.URL)
	options.NodeID = nodeID
	options.Encrypt = true

	client := &Client{HTTP: server.Client()}
	if _, err := client.Send(options); err == nil {
		t.Fatal("Send accepted a payload sealed under a different credential")
	}
}

// TestSendRawOpensAnEncryptedRead checks that a read that asked for bytes still opens
// an encrypted answer.
//
// A sealed payload is one JSON value and has no content frame to send, so the Server
// relays the envelope even though the caller asked for bytes. The CLI must open it
// before decoding it as a read chunk.
func TestSendRawOpensAnEncryptedRead(t *testing.T) {
	plaintext := []byte(`{"content":"aGVsbG8=","size":5,"truncated":false}`)
	nodeID := testNodeID(t)
	server := encryptedServer(t, func(requestID string) string {
		return sealedEnvelope(t, requestID, nodeID, testNodeCredential(), plaintext)
	})

	options := validOptions(t, server.URL)
	options.NodeID = nodeID
	options.Encrypt = true

	client := &Client{HTTP: server.Client()}
	response, err := client.SendRaw(options)
	if err != nil {
		t.Fatalf("SendRaw() = %v, want nil", err)
	}
	if string(response.Content) != "hello" {
		t.Fatalf("content = %q, want %q", response.Content, "hello")
	}
}

// TestSendRawRefusesPlaintextWhenEncryptionWasRequested checks that the raw path
// applies the same two-sided check as the envelope path.
func TestSendRawRefusesPlaintextWhenEncryptionWasRequested(t *testing.T) {
	server, _ := newRecordingServer(t, http.StatusOK, successEnvelope)

	options := validOptions(t, server.URL)
	options.Encrypt = true

	client := &Client{HTTP: server.Client()}
	if _, err := client.SendRaw(options); err == nil {
		t.Fatal("SendRaw accepted a plaintext answer to an encrypted request")
	}
}

// TestParseArgumentsEncryptFlag checks that --encrypt turns the mode on and that the
// environment variable is honoured when the flag is absent.
func TestParseArgumentsEncryptFlag(t *testing.T) {
	arguments := validArguments(t)
	arguments = append([]string{"--encrypt"}, arguments...)

	options, _, err := parseWithEnvironment(t, arguments, nil)
	if err != nil {
		t.Fatalf("parseArguments: %v", err)
	}
	if !options.Encrypt {
		t.Fatal("Encrypt = false, want true with --encrypt")
	}

	options, _, err = parseWithEnvironment(t, validArguments(t), map[string]string{EnvEncrypt: "1"})
	if err != nil {
		t.Fatalf("parseArguments: %v", err)
	}
	if !options.Encrypt {
		t.Fatal("Encrypt = false, want true with CONNECTOR_CLI_ENCRYPT=1")
	}

	options, _, err = parseWithEnvironment(t, validArguments(t), nil)
	if err != nil {
		t.Fatalf("parseArguments: %v", err)
	}
	if options.Encrypt {
		t.Fatal("Encrypt = true, want false by default")
	}
}

// TestParseArgumentsEncryptFlagOverridesTheEnvironment checks that a written
// --encrypt=false wins over CONNECTOR_CLI_ENCRYPT=1, because the flag is the more
// explicit instruction.
func TestParseArgumentsEncryptFlagOverridesTheEnvironment(t *testing.T) {
	arguments := append([]string{"--encrypt=false"}, validArguments(t)...)

	options, _, err := parseWithEnvironment(t, arguments, map[string]string{EnvEncrypt: "1"})
	if err != nil {
		t.Fatalf("parseArguments: %v", err)
	}
	if options.Encrypt {
		t.Fatal("Encrypt = true, want false because --encrypt=false was written")
	}
}

// TestParseArgumentsRefusesAnUnreadableEncryptEnvironment checks that a value the
// parser does not understand is refused rather than read as false. A security-relevant
// switch that silently accepts a spelling it does not know is a switch whose state
// nobody can state.
func TestParseArgumentsRefusesAnUnreadableEncryptEnvironment(t *testing.T) {
	_, _, err := parseWithEnvironment(t, validArguments(t), map[string]string{EnvEncrypt: "maybe"})
	if err == nil {
		t.Fatal("parseArguments accepted CONNECTOR_CLI_ENCRYPT=maybe")
	}
	if !strings.Contains(err.Error(), EnvEncrypt) {
		t.Fatalf("error = %v, want it to name %s", err, EnvEncrypt)
	}
}

// TestRunWritesAnEncryptedReadToStdout checks that the end-to-end command path opens
// the payload and writes the file bytes, so the flag is not merely parsed.
func TestRunWritesAnEncryptedReadToStdout(t *testing.T) {
	plaintext := []byte(`{"content":"aGVsbG8=","size":5,"truncated":false}`)
	nodeID := testNodeID(t)
	server := encryptedServer(t, func(requestID string) string {
		return sealedEnvelope(t, requestID, nodeID, testNodeCredential(), plaintext)
	})

	arguments := []string{
		"--client-credential", testClientCredential().String(),
		"--node-credential", testNodeCredential().String(),
		"--node-id", nodeID,
		"--scope", "project",
		"--path", "a.txt",
		"--encrypt",
		"file.read",
	}

	result := runCLI(t, http.StatusOK, "", arguments, map[string]string{EnvServerURL: server.URL})
	if result.status != 0 {
		t.Fatalf("status = %d, stderr = %q", result.status, result.stderr)
	}
	if result.stdout != "hello" {
		t.Fatalf("stdout = %q, want %q", result.stdout, "hello")
	}
}

// TestRunRefusesAPlaintextAnswerToAnEncryptedRequest checks that the command path
// reports the mismatch as a failure rather than printing the payload.
func TestRunRefusesAPlaintextAnswerToAnEncryptedRequest(t *testing.T) {
	arguments := []string{
		"--client-credential", testClientCredential().String(),
		"--node-credential", testNodeCredential().String(),
		"--node-id", testNodeID(t),
		"--scope", "project",
		"--path", "a.txt",
		"--encrypt",
		"file.read",
	}

	result := runCLI(t, http.StatusOK, readEnvelope, arguments, nil)
	if result.status == 0 {
		t.Fatalf("status = 0, want a failure; stdout = %q", result.stdout)
	}
	if result.stdout != "" {
		t.Fatalf("stdout = %q, want empty", result.stdout)
	}
}
