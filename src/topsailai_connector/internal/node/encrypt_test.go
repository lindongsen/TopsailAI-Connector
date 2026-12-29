package node

import (
	"encoding/json"
	"testing"

	"topsailai_connector/internal/protocol"
	"topsailai_connector/internal/security"
)

// openSealedResponse opens the payload of an encrypted answer with the key derived
// from the fixture node credential.
//
// The helper reproduces what the CLI does, so a test asserts the property the caller
// relies on: the bytes the Node sealed are the bytes the caller recovers, and the
// Server that relayed them could not have opened them.
func openSealedResponse(t *testing.T, request protocol.Request, response protocol.Response) []byte {
	t.Helper()

	if !response.Succeeded() {
		t.Fatalf("response code = %s, want success", response.Code.Name())
	}
	var sealed sealedPayload
	if err := json.Unmarshal(response.Data, &sealed); err != nil {
		t.Fatalf("decode the sealed payload: %v", err)
	}
	key, err := security.DerivePayloadKey(nodeTestCredential.Secret, request.NodeID, nodeTestCredential.KeyID)
	if err != nil {
		t.Fatalf("DerivePayloadKey() = %v, want nil", err)
	}
	aad := security.PayloadAAD(request.NodeID, nodeTestCredential.KeyID, request.RequestID)
	plaintext, err := security.OpenPayload(key, aad, sealed.Encrypted)
	if err != nil {
		t.Fatalf("OpenPayload() = %v, want nil", err)
	}
	return plaintext
}

// TestDispatchSealsThePayloadWhenAsked checks that an encrypted read answers with
// ciphertext that opens back to the documented read payload.
//
// The plaintext is compared against the payload of the same request without the flag,
// so the test proves the sealed answer carries the same bytes rather than merely
// something that decrypts.
func TestDispatchSealsThePayloadWhenAsked(t *testing.T) {
	fixture := newDispatchFixture(t)

	plainRequest := fixture.request(protocol.OperationFileRead, "project", "inside.txt")
	plainResponse := fixture.dispatcher.Dispatch(plainRequest)
	if !plainResponse.Succeeded() {
		t.Fatalf("plain Dispatch() code = %s, want success", plainResponse.Code.Name())
	}

	encryptedRequest := fixture.request(protocol.OperationFileRead, "project", "inside.txt")
	encryptedRequest.Encrypt = true
	encryptedRequest = signNodeRequest(t, encryptedRequest, nodeTestCredential)
	encryptedResponse := fixture.dispatcher.Dispatch(encryptedRequest)

	if string(encryptedResponse.Data) == string(plainResponse.Data) {
		t.Fatal("the encrypted answer is the plaintext answer")
	}
	opened := openSealedResponse(t, encryptedRequest, encryptedResponse)
	if string(opened) != string(plainResponse.Data) {
		t.Fatalf("opened payload = %s, want %s", opened, plainResponse.Data)
	}
}

// TestDispatchSealsEveryEnabledOperation checks that the flag is honoured for each
// operation rather than only for a read. A caller that asks for encryption must not
// receive plaintext from `file.list`, `file.stat` or `command.exec`.
func TestDispatchSealsEveryEnabledOperation(t *testing.T) {
	fixture := newDispatchFixture(t)

	cases := []struct {
		name      string
		operation protocol.Operation
		path      string
	}{
		{name: "file.list", operation: protocol.OperationFileList, path: ""},
		{name: "file.stat", operation: protocol.OperationFileStat, path: "inside.txt"},
		{name: "file.read", operation: protocol.OperationFileRead, path: "inside.txt"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			request := fixture.request(testCase.operation, "project", testCase.path)
			request.Encrypt = true
			request = signNodeRequest(t, request, nodeTestCredential)

			response := fixture.dispatcher.Dispatch(request)
			opened := openSealedResponse(t, request, response)

			var payload map[string]any
			if err := json.Unmarshal(opened, &payload); err != nil {
				t.Fatalf("the opened payload is not the documented JSON shape: %v", err)
			}
		})
	}
}

// TestDispatchWithContentSealsAndSendsNoContent checks that an encrypted read on the
// content transport answers with one sealed JSON payload and no content frame.
//
// A sealed payload has no separate bytes to stream, so a content frame would either
// carry plaintext beside the ciphertext or carry the ciphertext twice. The caller
// reads the sealed payload from the envelope instead.
func TestDispatchWithContentSealsAndSendsNoContent(t *testing.T) {
	fixture := newDispatchFixture(t)

	request := fixture.request(protocol.OperationFileRead, "project", "inside.txt")
	request.Encrypt = true
	request = signNodeRequest(t, request, nodeTestCredential)

	response, content, _, err := fixture.dispatcher.DispatchWithContent(request)
	if err != nil {
		t.Fatalf("DispatchWithContent() error = %v, want nil", err)
	}
	if len(content) != 0 {
		t.Fatalf("content = %q, want no content frame for an encrypted answer", content)
	}
	opened := openSealedResponse(t, request, response)
	if string(opened) == "inside content" {
		t.Fatal("the opened payload is the raw file bytes, want the documented read payload")
	}
}

// TestDispatchRefusesAStrippedEncryptFlag checks that a request whose proof was
// signed without the flag is refused once the flag is set.
//
// This is the property that stops a relay from turning the mode off: the Node
// rebuilds the canonical form from the request it received, so a flag that was not
// signed produces a different canonical form and the signature fails.
func TestDispatchRefusesAStrippedEncryptFlag(t *testing.T) {
	fixture := newDispatchFixture(t)

	request := fixture.request(protocol.OperationFileRead, "project", "inside.txt")
	request.Encrypt = true

	response := fixture.dispatcher.Dispatch(request)
	if response.Code != protocol.CodeUnauthenticated {
		t.Fatalf("Dispatch() code = %s, want unauthenticated", response.Code.Name())
	}
}

// TestDispatchLeavesAPlainRequestUnchanged checks that a request without the flag
// still answers with the documented plaintext payload.
//
// The default is the behaviour every caller before the field received, so a change
// here would break every existing client.
func TestDispatchLeavesAPlainRequestUnchanged(t *testing.T) {
	fixture := newDispatchFixture(t)

	request := fixture.request(protocol.OperationFileRead, "project", "inside.txt")
	response := fixture.dispatcher.Dispatch(request)
	if !response.Succeeded() {
		t.Fatalf("Dispatch() code = %s, want success", response.Code.Name())
	}

	var payload map[string]any
	if err := json.Unmarshal(response.Data, &payload); err != nil {
		t.Fatalf("the plaintext payload is not the documented JSON shape: %v", err)
	}
	if _, present := payload["encrypted"]; present {
		t.Fatalf("payload = %s, want no encrypted field", response.Data)
	}
	if payload["content"] == nil {
		t.Fatalf("payload = %s, want a content field", response.Data)
	}
}
