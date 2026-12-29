package security

import (
	"bytes"
	"strings"
	"testing"
)

// testPayloadSecret is a credential secret long enough to pass
// ValidateCredentialSecret. It is a fixture value, not a deployed credential.
const testPayloadSecret = Secret("payload-test-secret-0123456789abcdef")

// TestDerivePayloadKeyIsDeterministic checks that the same credential derives the
// same key on both ends. A derivation that differed per call would make every
// payload undecryptable, because the sealing end and the opening end would never
// agree on the key.
func TestDerivePayloadKeyIsDeterministic(t *testing.T) {
	first, err := DerivePayloadKey(testPayloadSecret, "node_abc", "operator")
	if err != nil {
		t.Fatalf("DerivePayloadKey() = %v, want nil", err)
	}
	second, err := DerivePayloadKey(testPayloadSecret, "node_abc", "operator")
	if err != nil {
		t.Fatalf("DerivePayloadKey() = %v, want nil", err)
	}
	if !bytes.Equal(first, second) {
		t.Fatal("the same credential derived two different keys")
	}
	if len(first) != PayloadKeyLength {
		t.Fatalf("derived key is %d bytes, want %d", len(first), PayloadKeyLength)
	}
}

// TestDerivePayloadKeyBindsTheNode checks that the node id is part of the
// derivation. Without it, a key derived for one Node would open a payload sealed
// by another, and a Node that leaked its credential would expose every other
// Node's traffic.
func TestDerivePayloadKeyBindsTheNode(t *testing.T) {
	base, err := DerivePayloadKey(testPayloadSecret, "node_abc", "operator")
	if err != nil {
		t.Fatalf("DerivePayloadKey() = %v, want nil", err)
	}
	other, err := DerivePayloadKey(testPayloadSecret, "node_xyz", "operator")
	if err != nil {
		t.Fatalf("DerivePayloadKey() = %v, want nil", err)
	}
	if bytes.Equal(base, other) {
		t.Fatal("a different node id derived the same key")
	}
}

// TestDerivePayloadKeyBindsTheKeyID checks that the key identifier is part of the
// derivation. Without it, rotating a credential would silently reuse the key of
// the credential it replaced, and a revoked credential would keep decrypting.
func TestDerivePayloadKeyBindsTheKeyID(t *testing.T) {
	base, err := DerivePayloadKey(testPayloadSecret, "node_abc", "operator")
	if err != nil {
		t.Fatalf("DerivePayloadKey() = %v, want nil", err)
	}
	rotated, err := DerivePayloadKey(testPayloadSecret, "node_abc", "operator2")
	if err != nil {
		t.Fatalf("DerivePayloadKey() = %v, want nil", err)
	}
	if bytes.Equal(base, rotated) {
		t.Fatal("a different key id derived the same key")
	}
}

// TestDerivePayloadKeyBindsTheSecret checks that the secret is part of the
// derivation. A derivation that ignored the secret would produce one key for every
// credential, which is the opposite of what a shared secret is for.
func TestDerivePayloadKeyBindsTheSecret(t *testing.T) {
	base, err := DerivePayloadKey(testPayloadSecret, "node_abc", "operator")
	if err != nil {
		t.Fatalf("DerivePayloadKey() = %v, want nil", err)
	}
	other, err := DerivePayloadKey(Secret("another-test-secret-0123456789abcdef"), "node_abc", "operator")
	if err != nil {
		t.Fatalf("DerivePayloadKey() = %v, want nil", err)
	}
	if bytes.Equal(base, other) {
		t.Fatal("a different secret derived the same key")
	}
}

// TestDerivePayloadKeyRefusesIncompleteInput checks that a derivation with a
// missing half is refused rather than completed with a zero value. A key derived
// from an empty secret would be a key anyone can compute.
func TestDerivePayloadKeyRefusesIncompleteInput(t *testing.T) {
	cases := []struct {
		name   string
		secret Secret
		nodeID string
		keyID  string
	}{
		{name: "empty secret", secret: "", nodeID: "node_abc", keyID: "operator"},
		{name: "empty node id", secret: testPayloadSecret, nodeID: "", keyID: "operator"},
		{name: "empty key id", secret: testPayloadSecret, nodeID: "node_abc", keyID: ""},
		{name: "key id with a newline", secret: testPayloadSecret, nodeID: "node_abc", keyID: "op\nerator"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if _, err := DerivePayloadKey(testCase.secret, testCase.nodeID, testCase.keyID); err == nil {
				t.Fatal("DerivePayloadKey() = nil, want an error")
			}
		})
	}
}

// TestSealOpenPayloadRoundTrips checks that a sealed payload opens back to the
// exact plaintext. This is the property the whole feature rests on: the bytes the
// CLI writes must be the bytes the Node read.
func TestSealOpenPayloadRoundTrips(t *testing.T) {
	key, err := DerivePayloadKey(testPayloadSecret, "node_abc", "operator")
	if err != nil {
		t.Fatalf("DerivePayloadKey() = %v, want nil", err)
	}
	aad := PayloadAAD("node_abc", "operator", "req_1")

	cases := []struct {
		name      string
		plaintext []byte
	}{
		{name: "empty", plaintext: nil},
		{name: "one byte", plaintext: []byte("x")},
		{name: "json document", plaintext: []byte(`{"content":"aGk=","size":2,"truncated":false}`)},
		{name: "binary", plaintext: []byte{0x00, 0x01, 0xff, 0xfe}},
		{name: "large", plaintext: bytes.Repeat([]byte("ab"), 4096)},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			sealed, err := SealPayload(key, aad, testCase.plaintext)
			if err != nil {
				t.Fatalf("SealPayload() = %v, want nil", err)
			}
			if len(sealed) != len(testCase.plaintext)+PayloadOverhead {
				t.Fatalf("sealed payload is %d bytes, want %d", len(sealed), len(testCase.plaintext)+PayloadOverhead)
			}
			opened, err := OpenPayload(key, aad, sealed)
			if err != nil {
				t.Fatalf("OpenPayload() = %v, want nil", err)
			}
			if !bytes.Equal(opened, testCase.plaintext) {
				t.Fatal("the opened payload does not match the plaintext")
			}
		})
	}
}

// TestSealPayloadUsesAFreshNonce checks that sealing the same plaintext twice
// produces two different ciphertexts. A repeated nonce under one GCM key discloses
// the XOR of the two plaintexts and breaks the authentication, so the nonce must
// never repeat.
func TestSealPayloadUsesAFreshNonce(t *testing.T) {
	key, err := DerivePayloadKey(testPayloadSecret, "node_abc", "operator")
	if err != nil {
		t.Fatalf("DerivePayloadKey() = %v, want nil", err)
	}
	aad := PayloadAAD("node_abc", "operator", "req_1")
	plaintext := []byte("the same plaintext every time")

	first, err := SealPayload(key, aad, plaintext)
	if err != nil {
		t.Fatalf("SealPayload() = %v, want nil", err)
	}
	second, err := SealPayload(key, aad, plaintext)
	if err != nil {
		t.Fatalf("SealPayload() = %v, want nil", err)
	}
	if bytes.Equal(first, second) {
		t.Fatal("two seals of one plaintext produced one ciphertext")
	}
}

// TestOpenPayloadRefusesAWrongKey checks that a payload sealed under one key does
// not open under another. This is the property that makes a leaked ciphertext
// useless to a party that does not hold the credential.
func TestOpenPayloadRefusesAWrongKey(t *testing.T) {
	key, err := DerivePayloadKey(testPayloadSecret, "node_abc", "operator")
	if err != nil {
		t.Fatalf("DerivePayloadKey() = %v, want nil", err)
	}
	other, err := DerivePayloadKey(Secret("another-test-secret-0123456789abcdef"), "node_abc", "operator")
	if err != nil {
		t.Fatalf("DerivePayloadKey() = %v, want nil", err)
	}
	aad := PayloadAAD("node_abc", "operator", "req_1")

	sealed, err := SealPayload(key, aad, []byte("secret payload"))
	if err != nil {
		t.Fatalf("SealPayload() = %v, want nil", err)
	}
	if _, err := OpenPayload(other, aad, sealed); err == nil {
		t.Fatal("OpenPayload() = nil, want a mismatch under a different key")
	}
}

// TestOpenPayloadRefusesATamperedCiphertext checks that one altered byte is
// detected. GCM authenticates the ciphertext, so a flip anywhere in it must fail
// rather than produce a slightly wrong plaintext.
func TestOpenPayloadRefusesATamperedCiphertext(t *testing.T) {
	key, err := DerivePayloadKey(testPayloadSecret, "node_abc", "operator")
	if err != nil {
		t.Fatalf("DerivePayloadKey() = %v, want nil", err)
	}
	aad := PayloadAAD("node_abc", "operator", "req_1")
	sealed, err := SealPayload(key, aad, []byte("secret payload"))
	if err != nil {
		t.Fatalf("SealPayload() = %v, want nil", err)
	}

	for index := range sealed {
		tampered := append([]byte(nil), sealed...)
		tampered[index] ^= 0x01
		if _, err := OpenPayload(key, aad, tampered); err == nil {
			t.Fatalf("OpenPayload() accepted a payload with byte %d altered", index)
		}
	}
}

// TestOpenPayloadRefusesAMovedPayload checks that a payload sealed for one request
// does not open as the answer to another. The AAD binds the request id, so a
// captured ciphertext cannot be presented for a different request.
func TestOpenPayloadRefusesAMovedPayload(t *testing.T) {
	key, err := DerivePayloadKey(testPayloadSecret, "node_abc", "operator")
	if err != nil {
		t.Fatalf("DerivePayloadKey() = %v, want nil", err)
	}
	sealed, err := SealPayload(key, PayloadAAD("node_abc", "operator", "req_1"), []byte("secret payload"))
	if err != nil {
		t.Fatalf("SealPayload() = %v, want nil", err)
	}

	cases := []struct {
		name      string
		nodeID    string
		keyID     string
		requestID string
	}{
		{name: "another request", nodeID: "node_abc", keyID: "operator", requestID: "req_2"},
		{name: "another node", nodeID: "node_xyz", keyID: "operator", requestID: "req_1"},
		{name: "another credential", nodeID: "node_abc", keyID: "operator2", requestID: "req_1"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			moved := PayloadAAD(testCase.nodeID, testCase.keyID, testCase.requestID)
			if _, err := OpenPayload(key, moved, sealed); err == nil {
				t.Fatal("OpenPayload() = nil, want a mismatch under a different AAD")
			}
		})
	}
}

// TestOpenPayloadRefusesMalformedInput checks that a value which is not a sealed
// payload is refused as malformed rather than reported as a mismatch. The two
// answers send an operator to different places: malformed means a broken peer, a
// mismatch means a wrong key.
func TestOpenPayloadRefusesMalformedInput(t *testing.T) {
	key, err := DerivePayloadKey(testPayloadSecret, "node_abc", "operator")
	if err != nil {
		t.Fatalf("DerivePayloadKey() = %v, want nil", err)
	}
	aad := PayloadAAD("node_abc", "operator", "req_1")

	cases := []struct {
		name   string
		sealed []byte
	}{
		{name: "empty", sealed: nil},
		{name: "shorter than the prefix", sealed: make([]byte, PayloadOverhead-1)},
		{name: "wrong marker", sealed: append([]byte("XXXX"), make([]byte, PayloadOverhead-4)...)},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			_, err := OpenPayload(key, aad, testCase.sealed)
			if err == nil {
				t.Fatal("OpenPayload() = nil, want a malformed error")
			}
			if !strings.Contains(err.Error(), ErrMalformedPayload.Error()) {
				t.Fatalf("OpenPayload() error = %v, want it to name the malformed payload", err)
			}
		})
	}
}

// TestNewPayloadAEADRefusesAWrongKeyLength checks that a key of the wrong length is
// refused rather than padded or truncated. A truncated key is a weaker key than the
// caller asked for, and a padded one is a key nobody derived.
func TestNewPayloadAEADRefusesAWrongKeyLength(t *testing.T) {
	for _, length := range []int{0, 16, PayloadKeyLength - 1, PayloadKeyLength + 1} {
		if _, err := newPayloadAEAD(make([]byte, length)); err == nil {
			t.Fatalf("newPayloadAEAD() accepted a %d-byte key", length)
		}
	}
}
