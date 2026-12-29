package security

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// PayloadKeyInfo is the domain-separation string of the payload key derivation.
//
// It is a fixed string rather than a value the caller chooses, because two
// derivations that share a secret but differ in purpose must not produce the same
// key. The string names the construction, so a future change to the cipher or the
// encoding produces a different string and therefore a different key instead of
// silently reusing one.
const PayloadKeyInfo = "topsailai-connector-payload-v1"

// PayloadKeyLength is the length of the derived payload key in bytes.
//
// It is 32 bytes because the construction is AES-256-GCM. The credential secret
// is at least 32 characters of a 64-character alphabet, so it carries enough
// entropy to seed the derivation, and HKDF expands it to exactly the length the
// cipher needs rather than using the secret directly.
const PayloadKeyLength = 32

// PayloadNonceLength is the length of the per-message nonce in bytes.
//
// Twelve bytes is the nonce length AES-GCM is designed around. A shorter nonce
// would raise the collision probability, and a longer one is not supported by the
// standard GCM implementation.
const PayloadNonceLength = 12

// PayloadMagicLength is the length of the marker that prefixes a sealed payload.
const PayloadMagicLength = 4

// PayloadTagLength is the length of the GCM authentication tag in bytes.
const PayloadTagLength = 16

// PayloadOverhead is the number of bytes a sealed payload adds to its plaintext.
//
// It is the marker, the nonce and the tag together. A caller that bounds a
// ciphertext must add this to the plaintext bound, because a cap computed from the
// plaintext alone would refuse a payload the construction can produce.
const PayloadOverhead = PayloadMagicLength + PayloadNonceLength + PayloadTagLength

// payloadMagic marks a sealed payload.
//
// The marker lets a receiver refuse a value that is not a sealed payload before
// it spends a derivation and a decryption on it. It is not a secret and carries no
// information about the content.
var payloadMagic = [PayloadMagicLength]byte{'C', 'N', 'E', '1'}

// ErrMalformedPayload reports a sealed payload that does not match the accepted
// shape. Every malformed form produces this one error, because a caller that can
// tell which field was wrong learns the shape of a valid payload.
var ErrMalformedPayload = errors.New("malformed encrypted payload")

// ErrPayloadMismatch reports a payload whose authentication tag did not verify.
//
// It is the one answer a wrong key, a tampered ciphertext and a ciphertext moved
// to another request all produce. The three are indistinguishable to the receiver
// by design: telling them apart would tell an attacker which guess was close.
var ErrPayloadMismatch = errors.New("encrypted payload does not verify")

// DerivePayloadKey derives the payload key from a node credential.
//
// The secret is the shared half of the credential, the node id is the salt and the
// info binds the construction and the key identifier. Binding the node id is what
// stops a key derived for one Node from opening a payload sealed by another, and
// binding the key identifier is what stops a rotation from silently reusing the
// key of the credential it replaced.
//
// The derivation is HKDF-SHA256 rather than a bare hash of the secret, because the
// secret is an HMAC key and an HMAC key is not a cipher key. HKDF extracts entropy
// and then expands it to exactly the length the cipher needs, which is the
// construction RFC 5869 defines for turning one secret into one purpose-bound key.
func DerivePayloadKey(secret Secret, nodeID string, keyID string) ([]byte, error) {
	if secret == "" {
		return nil, errors.New("payload key derivation needs a credential secret")
	}
	if nodeID == "" {
		return nil, errors.New("payload key derivation needs a node id")
	}
	if err := ValidateKeyID(keyID); err != nil {
		return nil, fmt.Errorf("payload key derivation: %w", err)
	}
	info := PayloadKeyInfo + "|" + keyID
	key, err := hkdf.Key(sha256.New, []byte(secret), []byte(nodeID), info, PayloadKeyLength)
	if err != nil {
		return nil, fmt.Errorf("derive the payload key: %w", err)
	}
	return key, nil
}

// PayloadAAD builds the additional authenticated data of one sealed payload.
//
// The AAD is authenticated but not encrypted, and it binds the payload to the
// request it answers. Binding the node id and the key identifier is what stops a
// payload sealed for one credential from being presented under another, and
// binding the request id is what stops a captured ciphertext from being replayed
// as the answer to a different request.
//
// The fields occupy one line each, in a fixed order, so the two ends cannot
// disagree about the shape. A request id is validated by its own checker before it
// reaches here, so a value containing a separator cannot shift the fields.
func PayloadAAD(nodeID string, keyID string, requestID string) []byte {
	return []byte(strings.Join([]string{
		nodeID,
		keyID,
		requestID,
		strconv.Itoa(PayloadKeyLength),
	}, "\n"))
}

// SealPayload seals plaintext under a derived key.
//
// The output is the marker, the nonce and the authenticated ciphertext, in that
// order. A fresh nonce is drawn from the system random source for every call, so
// sealing the same plaintext twice produces two different ciphertexts and a
// receiver never sees a repeated nonce under one key.
//
// A failure to read the random source is reported rather than retried with a
// predictable value, because a repeated nonce under one GCM key discloses the
// XOR of the two plaintexts and breaks the authentication entirely.
func SealPayload(key []byte, aad []byte, plaintext []byte) ([]byte, error) {
	aead, err := newPayloadAEAD(key)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, PayloadNonceLength)
	if _, err := rand.Read(nonce); err != nil {
		return nil, fmt.Errorf("generate the payload nonce: %w", err)
	}

	sealed := make([]byte, 0, PayloadOverhead+len(plaintext))
	sealed = append(sealed, payloadMagic[:]...)
	sealed = append(sealed, nonce...)
	return aead.Seal(sealed, nonce, plaintext, aad), nil
}

// OpenPayload opens a sealed payload under a derived key.
//
// Every malformed shape is refused rather than repaired: a short value and a wrong
// marker are both ErrMalformedPayload. A value that is well formed but was not
// sealed under this key, or was altered in transit, or was moved to another
// request, is ErrPayloadMismatch, because the authentication tag is the only thing
// that can tell those three apart and it tells them all the same way.
func OpenPayload(key []byte, aad []byte, sealed []byte) ([]byte, error) {
	if len(sealed) < PayloadOverhead {
		return nil, fmt.Errorf("%w: %d bytes is shorter than the %d-byte prefix", ErrMalformedPayload, len(sealed), PayloadOverhead)
	}
	if string(sealed[0:PayloadMagicLength]) != string(payloadMagic[:]) {
		return nil, fmt.Errorf("%w: the marker is not the payload marker", ErrMalformedPayload)
	}

	aead, err := newPayloadAEAD(key)
	if err != nil {
		return nil, err
	}
	nonce := sealed[PayloadMagicLength : PayloadMagicLength+PayloadNonceLength]
	ciphertext := sealed[PayloadMagicLength+PayloadNonceLength:]

	plaintext, err := aead.Open(nil, nonce, ciphertext, aad)
	if err != nil {
		// The error is replaced rather than wrapped. A cipher.AEAD reports the
		// failure as an opaque value, and wrapping it would hand a caller a message
		// that varies with the implementation rather than with the condition.
		return nil, ErrPayloadMismatch
	}
	return plaintext, nil
}

// newPayloadAEAD builds the cipher for one derived key.
//
// The key length is checked here rather than at derivation, because a caller may
// hand in a key it built elsewhere. A wrong length is refused rather than padded or
// truncated, because a truncated key is a weaker key than the caller asked for.
func newPayloadAEAD(key []byte) (cipher.AEAD, error) {
	if len(key) != PayloadKeyLength {
		return nil, fmt.Errorf("payload key is %d bytes, want %d", len(key), PayloadKeyLength)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("build the payload cipher: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("build the payload AEAD: %w", err)
	}
	return aead, nil
}
