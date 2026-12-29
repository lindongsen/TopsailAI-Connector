package cli

import (
	"encoding/json"
	"errors"
	"fmt"

	"topsailai_connector/internal/security"
)

// decryptEnvelopePayload opens the sealed payload of a successful envelope when the
// caller asked for encryption, and refuses a mismatch in either direction.
//
// The check is two-sided on purpose. A caller that asked for encryption and received
// a plaintext payload must not accept it, because accepting it would let a relay that
// stripped the flag hand back readable data while the caller believed the answer was
// sealed. A caller that did not ask and received a sealed payload must not accept it
// either, because the payload would be ciphertext the caller cannot read and would
// print as garbage.
//
// A refusal is returned as an error rather than a code, because the envelope already
// carries the code and the failure is the CLI's own inability to use the answer.
func decryptEnvelopePayload(options Options, envelope Envelope) (Envelope, error) {
	if !envelope.Succeeded() {
		return envelope, nil
	}
	sealed, isSealed, err := decodeSealedPayload(envelope.Data)
	if err != nil {
		return Envelope{}, err
	}
	if !options.Encrypt {
		if isSealed {
			return Envelope{}, errors.New("the node answered with an encrypted payload but encryption was not requested")
		}
		return envelope, nil
	}
	if !isSealed {
		return Envelope{}, errors.New("encryption was requested but the node answered with a plaintext payload")
	}

	key, err := security.DerivePayloadKey(options.NodeCredential.Secret, options.NodeID, options.NodeCredential.KeyID)
	if err != nil {
		return Envelope{}, err
	}
	aad := security.PayloadAAD(options.NodeID, options.NodeCredential.KeyID, envelope.RequestID)
	plaintext, err := security.OpenPayload(key, aad, sealed)
	if err != nil {
		return Envelope{}, fmt.Errorf("decrypt the response payload: %w", err)
	}
	envelope.Data = json.RawMessage(plaintext)
	return envelope, nil
}

// decodeSealedPayload reports whether a response payload is a sealed payload and
// returns the sealed bytes.
//
// The payload is inspected as a JSON object with exactly one field. A payload that is
// not an object, or that carries other fields beside `encrypted`, is not a sealed
// payload: treating it as one would let a plaintext answer that happens to contain an
// `encrypted` key be mistaken for ciphertext.
func decodeSealedPayload(data json.RawMessage) ([]byte, bool, error) {
	if len(data) == 0 {
		return nil, false, nil
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return nil, false, nil
	}
	raw, present := fields["encrypted"]
	if !present || len(fields) != 1 {
		return nil, false, nil
	}
	var sealed []byte
	if err := json.Unmarshal(raw, &sealed); err != nil {
		return nil, false, fmt.Errorf("decode the encrypted payload: %w", err)
	}
	return sealed, true, nil
}
