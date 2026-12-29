package node

import (
	"encoding/json"
	"fmt"

	"topsailai_connector/internal/protocol"
	"topsailai_connector/internal/security"
)

// sealedPayload is the response payload shape of an encrypted answer.
//
// The sealed bytes travel as one base64 field inside the documented JSON envelope,
// so the Server relays a value it cannot read and the CLI still parses one shape.
// A dedicated field rather than a bare string is what lets the CLI tell a sealed
// answer from a plaintext one that happens to contain a key of the same name.
type sealedPayload struct {
	Encrypted []byte `json:"encrypted"`
}

// sealResponsePayload seals one response payload under a key derived from the node
// credential that verified the request.
//
// The key is derived from the secret the proof was verified with, not from a
// configured value, so the key that seals an answer is the key the caller already
// holds: the credential it signed the request with. The node id and the key
// identifier are bound into both the derivation and the AAD, so a payload sealed
// for one node or one credential cannot be opened under another, and the request id
// is bound into the AAD so a captured ciphertext cannot be replayed as the answer
// to a different request.
func sealResponsePayload(secret security.Secret, request protocol.Request, payload []byte) ([]byte, error) {
	key, err := security.DerivePayloadKey(secret, request.NodeID, request.NodeAuth.KeyID)
	if err != nil {
		return nil, err
	}
	aad := security.PayloadAAD(request.NodeID, request.NodeAuth.KeyID, request.RequestID)
	sealed, err := security.SealPayload(key, aad, payload)
	if err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(sealedPayload{Encrypted: sealed})
	if err != nil {
		return nil, fmt.Errorf("encode the sealed payload: %w", err)
	}
	return encoded, nil
}
