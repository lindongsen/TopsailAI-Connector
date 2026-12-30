package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"topsailai_connector/internal/protocol"
	"topsailai_connector/internal/security"
)

// detailChannel is a Channel that reports a registration, so a test can register a
// connection that carries a derived identity.
type detailChannel struct {
	fakeChannel
	reported security.NodeRegistration
}

// Detail returns the registration this fake was built with.
func (d *detailChannel) Detail() security.NodeRegistration {
	reported := d.reported
	reported.NodeID = d.nodeID
	return reported
}

// TestRegistryDetailReportsWhatTheNodeSent checks that a registered connection's
// registration is reported back.
//
// The detail is the answer to "what is this node", so it must carry every field the
// node reported and nothing the Server invented.
func TestRegistryDetailReportsWhatTheNodeSent(t *testing.T) {
	registry := NewRegistry()
	hash := security.NodeHash(security.NodeRegistration{
		NodeID:      testNodeID,
		Hostname:    "build-host",
		Address:     "192.0.2.50",
		StartedAtMS: 1767139200000,
	})
	channel := &detailChannel{
		fakeChannel: fakeChannel{nodeID: testNodeID},
		reported: security.NodeRegistration{
			NodeID:         testNodeID,
			Hash:           hash,
			Hostname:       "build-host",
			Address:        "192.0.2.50",
			StartedAtMS:    1767139200000,
			HostnameSource: "host",
			AddressSource:  "address",
		},
	}

	if _, _, err := registry.Register(channel); err != nil {
		t.Fatalf("Register() = %v, want nil", err)
	}

	detail, ok := registry.Detail(testNodeID)
	if !ok {
		t.Fatalf("Detail() ok = false, want true")
	}
	if detail.NodeID != testNodeID {
		t.Fatalf("node id = %q, want %q", detail.NodeID, testNodeID)
	}
	if detail.Hash != hash {
		t.Fatalf("hash = %q, want %q", detail.Hash, hash)
	}
	if detail.Hostname != "build-host" {
		t.Fatalf("hostname = %q, want %q", detail.Hostname, "build-host")
	}
	if detail.Address != "192.0.2.50" {
		t.Fatalf("address = %q, want %q", detail.Address, "192.0.2.50")
	}
	if detail.StartedAtMS != 1767139200000 {
		t.Fatalf("started_at_ms = %d, want 1767139200000", detail.StartedAtMS)
	}
	if detail.HostnameSource != "host" || detail.AddressSource != "address" {
		t.Fatalf("sources = %q/%q, want host/address", detail.HostnameSource, detail.AddressSource)
	}
	if detail.ConnectedSinceMS <= 0 {
		t.Fatalf("connected_since_ms = %d, want a positive value", detail.ConnectedSinceMS)
	}
	if detail.Generation == 0 {
		t.Fatalf("generation = %d, want a positive value", detail.Generation)
	}
}

// TestRegistryDetailForAChannelWithoutARegistration checks that a connection that
// reported nothing is still described.
//
// A node built before the registration field existed is a working node, so the
// detail must answer with the node id and no hash rather than refusing.
func TestRegistryDetailForAChannelWithoutARegistration(t *testing.T) {
	registry := NewRegistry()
	channel := &fakeChannel{nodeID: testNodeID}

	if _, _, err := registry.Register(channel); err != nil {
		t.Fatalf("Register() = %v, want nil", err)
	}

	detail, ok := registry.Detail(testNodeID)
	if !ok {
		t.Fatalf("Detail() ok = false, want true")
	}
	if detail.NodeID != testNodeID {
		t.Fatalf("node id = %q, want %q", detail.NodeID, testNodeID)
	}
	if detail.Hash != "" {
		t.Fatalf("hash = %q, want empty", detail.Hash)
	}
	if detail.StartedAtMS != 0 {
		t.Fatalf("started_at_ms = %d, want 0", detail.StartedAtMS)
	}
}

// TestRegistryDetailForAnUnknownNode checks that an unregistered node id reports
// nothing.
//
// The second result is false rather than an empty detail, because an empty detail
// would read as a node with nothing to report.
func TestRegistryDetailForAnUnknownNode(t *testing.T) {
	registry := NewRegistry()

	if _, ok := registry.Detail(testNodeID); ok {
		t.Fatalf("Detail() ok = true, want false")
	}
}

// TestRegistryKeysByTheCompositeIdentity checks that two machines carrying one
// package do not evict each other.
//
// This is the whole point of the derived identity: one package installs the same node
// id on every machine it is copied to, and a registry keyed by the node id alone
// would treat those machines as one node.
func TestRegistryKeysByTheCompositeIdentity(t *testing.T) {
	registry := NewRegistry()

	first := &detailChannel{
		fakeChannel: fakeChannel{nodeID: testNodeID},
		reported: security.NodeRegistration{
			NodeID:      testNodeID,
			Hash:        security.NodeHash(security.NodeRegistration{NodeID: testNodeID, Hostname: "machine-a", StartedAtMS: 1}),
			Hostname:    "machine-a",
			StartedAtMS: 1,
		},
	}
	second := &detailChannel{
		fakeChannel: fakeChannel{nodeID: testNodeID},
		reported: security.NodeRegistration{
			NodeID:      testNodeID,
			Hash:        security.NodeHash(security.NodeRegistration{NodeID: testNodeID, Hostname: "machine-b", StartedAtMS: 2}),
			Hostname:    "machine-b",
			StartedAtMS: 2,
		},
	}

	firstRegistration, replaced, err := registry.Register(first)
	if err != nil {
		t.Fatalf("Register() = %v, want nil", err)
	}
	if replaced != nil {
		t.Fatalf("replaced = %v, want nil", replaced)
	}

	_, replaced, err = registry.Register(second)
	if err != nil {
		t.Fatalf("Register() = %v, want nil", err)
	}
	if replaced != nil {
		t.Fatalf("replaced = %v, want nil: two machines carrying one package must not evict each other", replaced)
	}
	if registry.Len() != 2 {
		t.Fatalf("Len() = %d, want 2", registry.Len())
	}
	if first.closes() != 0 {
		t.Fatalf("first connection closed %d times, want 0", first.closes())
	}

	// Unregistering one registration must remove exactly that entry.
	if !registry.Unregister(firstRegistration) {
		t.Fatalf("Unregister() = false, want true")
	}
	if registry.Len() != 1 {
		t.Fatalf("Len() = %d, want 1", registry.Len())
	}
}

// TestRegistryLookupIsAmbiguousForTwoMachines checks that a node id reported by two
// machines at once does not resolve to one of them.
//
// Forwarding an operation to the wrong machine of a pair is worse than reporting
// that the id does not name one connection.
func TestRegistryLookupIsAmbiguousForTwoMachines(t *testing.T) {
	registry := NewRegistry()

	for _, hostname := range []string{"machine-a", "machine-b"} {
		channel := &detailChannel{
			fakeChannel: fakeChannel{nodeID: testNodeID},
			reported: security.NodeRegistration{
				NodeID:      testNodeID,
				Hash:        security.NodeHash(security.NodeRegistration{NodeID: testNodeID, Hostname: hostname, StartedAtMS: 1}),
				Hostname:    hostname,
				StartedAtMS: 1,
			},
		}
		if _, _, err := registry.Register(channel); err != nil {
			t.Fatalf("Register() = %v, want nil", err)
		}
	}

	if _, ok := registry.Lookup(testNodeID); ok {
		t.Fatalf("Lookup() ok = true, want false for an ambiguous node id")
	}
	if _, ok := registry.Detail(testNodeID); ok {
		t.Fatalf("Detail() ok = true, want false for an ambiguous node id")
	}
}

// TestRegistryLookupPrefersAPlainNodeID checks that a node id stored alone wins over
// a hashed entry that shares it.
func TestRegistryLookupPrefersAPlainNodeID(t *testing.T) {
	registry := NewRegistry()

	hashed := &detailChannel{
		fakeChannel: fakeChannel{nodeID: testNodeID},
		reported: security.NodeRegistration{
			NodeID: testNodeID,
			Hash:   security.NodeHash(security.NodeRegistration{NodeID: testNodeID, Hostname: "machine-a", StartedAtMS: 1}),
		},
	}
	if _, _, err := registry.Register(hashed); err != nil {
		t.Fatalf("Register() = %v, want nil", err)
	}

	plain := &fakeChannel{nodeID: testNodeID}
	if _, _, err := registry.Register(plain); err != nil {
		t.Fatalf("Register() = %v, want nil", err)
	}

	found, ok := registry.Lookup(testNodeID)
	if !ok {
		t.Fatalf("Lookup() ok = false, want true")
	}
	if found != plain {
		t.Fatalf("Lookup() = the hashed connection, want the plain one")
	}
}

// TestRegistryRegisterRefusesAMalformedHash checks that a registration carrying a
// malformed derived identity is refused.
//
// A connection stored under a key nobody can route to is a connection that answers
// nothing, so the refusal belongs at registration.
func TestRegistryRegisterRefusesAMalformedHash(t *testing.T) {
	registry := NewRegistry()
	channel := &detailChannel{
		fakeChannel: fakeChannel{nodeID: testNodeID},
		reported:    security.NodeRegistration{NodeID: testNodeID, Hash: "hash_NOT_A_DIGEST"},
	}

	if _, _, err := registry.Register(channel); err == nil {
		t.Fatalf("Register() = nil, want an error")
	}
	if registry.Len() != 0 {
		t.Fatalf("Len() = %d, want 0", registry.Len())
	}
}

// signedDetailRequest builds a signed GET for the detail path.
//
// The detail carries no body and no node proof, because no node is asked anything, so
// the canonical input binds an absent body digest and an empty node proof header.
func signedDetailRequest(t *testing.T, nodeID string) *http.Request {
	t.Helper()
	requestID, err := security.NewRequestID()
	if err != nil {
		t.Fatalf("NewRequestID() = %v", err)
	}

	request := httptest.NewRequest(http.MethodGet, OperationPathPrefix+nodeID+DetailPathSuffix, nil)
	request.Header.Set(security.RequestIDHeader, requestID)

	nonce, err := security.NewNonce()
	if err != nil {
		t.Fatalf("NewNonce() = %v", err)
	}
	timestamp := time.Now().UnixMilli()
	canonical := security.CanonicalClientRequest(
		request.Method,
		request.URL.RequestURI(),
		security.BodyDigest(nil, false),
		security.BytesDigest(nil),
		requestID,
		timestamp,
		nonce,
	)
	request.Header.Set(security.ClientAuthHeader, security.FormatProof(security.Proof{
		Scheme:      security.SchemeClient,
		Version:     security.ProofVersion,
		KeyID:       testClientCredential.KeyID,
		TimestampMS: timestamp,
		Nonce:       nonce,
		Signature:   security.Sign(testClientCredential.Secret, canonical),
	}))
	return request
}

// TestHandlerDetailAnswersWithTheRegistration checks that a signed detail request
// returns what the node reported.
func TestHandlerDetailAnswersWithTheRegistration(t *testing.T) {
	fixture := newFixture(t, false)
	hash := security.NodeHash(security.NodeRegistration{
		NodeID:      testNodeID,
		Hostname:    "build-host",
		Address:     "192.0.2.50",
		StartedAtMS: 1767139200000,
	})
	channel := &detailChannel{
		fakeChannel: fakeChannel{nodeID: testNodeID},
		reported: security.NodeRegistration{
			NodeID:         testNodeID,
			Hash:           hash,
			Hostname:       "build-host",
			Address:        "192.0.2.50",
			StartedAtMS:    1767139200000,
			HostnameSource: "host",
			AddressSource:  "address",
		},
	}
	if _, _, err := fixture.registry.Register(channel); err != nil {
		t.Fatalf("Register() = %v, want nil", err)
	}

	recorder := serve(fixture.handler, signedDetailRequest(t, testNodeID))
	body := decodeEnvelope(t, recorder)

	if body.Code != protocol.CodeSuccess {
		t.Fatalf("code = %v, want success", body.Code)
	}
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", recorder.Code)
	}

	var detail NodeDetail
	if err := json.Unmarshal(body.Data, &detail); err != nil {
		t.Fatalf("decode data %q: %v", string(body.Data), err)
	}
	if detail.NodeID != testNodeID {
		t.Fatalf("node id = %q, want %q", detail.NodeID, testNodeID)
	}
	if detail.Hash != hash {
		t.Fatalf("hash = %q, want %q", detail.Hash, hash)
	}
	if detail.Hostname != "build-host" {
		t.Fatalf("hostname = %q, want %q", detail.Hostname, "build-host")
	}
	if detail.Address != "192.0.2.50" {
		t.Fatalf("address = %q, want %q", detail.Address, "192.0.2.50")
	}
	if fixture.forwarder.count() != 0 {
		t.Fatalf("forwarded %d requests, want 0: the detail is answered by the server", fixture.forwarder.count())
	}
}

// TestHandlerDetailRefusesAnUnsignedRequest checks that the detail is not public.
func TestHandlerDetailRefusesAnUnsignedRequest(t *testing.T) {
	fixture := newFixture(t, true)
	request := signedDetailRequest(t, testNodeID)
	request.Header.Del(security.ClientAuthHeader)

	recorder := serve(fixture.handler, request)
	body := decodeEnvelope(t, recorder)

	if body.Code != protocol.CodeUnauthenticated {
		t.Fatalf("code = %v, want unauthenticated", body.Code)
	}
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", recorder.Code)
	}
}

// TestHandlerDetailRefusesAPost checks that the detail is a read.
func TestHandlerDetailRefusesAPost(t *testing.T) {
	fixture := newFixture(t, true)
	request := httptest.NewRequest(http.MethodPost, OperationPathPrefix+testNodeID+DetailPathSuffix, strings.NewReader(""))

	recorder := serve(fixture.handler, request)
	body := decodeEnvelope(t, recorder)

	if body.Code != protocol.CodeInvalidArgument {
		t.Fatalf("code = %v, want invalid_argument", body.Code)
	}
}

// TestHandlerDetailRefusesAnOfflineNode checks that an unregistered node id is
// reported as offline rather than as an empty detail.
func TestHandlerDetailRefusesAnOfflineNode(t *testing.T) {
	fixture := newFixture(t, false)

	recorder := serve(fixture.handler, signedDetailRequest(t, testNodeID))
	body := decodeEnvelope(t, recorder)

	if body.Code != protocol.CodeNodeOffline {
		t.Fatalf("code = %v, want node_offline", body.Code)
	}
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", recorder.Code)
	}
}

// TestHandlerDetailRefusesAMalformedNodeID checks that a typo is refused before any
// proof is verified.
func TestHandlerDetailRefusesAMalformedNodeID(t *testing.T) {
	fixture := newFixture(t, true)
	request := signedDetailRequest(t, "not-a-node-id")

	recorder := serve(fixture.handler, request)
	body := decodeEnvelope(t, recorder)

	if body.Code != protocol.CodeInvalidArgument {
		t.Fatalf("code = %v, want invalid_argument", body.Code)
	}
}

// TestNodeIDFromDetailPath checks the path matcher.
func TestNodeIDFromDetailPath(t *testing.T) {
	cases := []struct {
		path   string
		nodeID string
		ok     bool
	}{
		{path: OperationPathPrefix + testNodeID + DetailPathSuffix, nodeID: testNodeID, ok: true},
		{path: OperationPathPrefix + testNodeID + OperationPathSuffix, ok: false},
		{path: OperationPathPrefix + testNodeID + DetailPathSuffix + "/extra", ok: false},
		{path: OperationPathPrefix + DetailPathSuffix, ok: false},
		{path: "/v1/other/" + testNodeID + DetailPathSuffix, ok: false},
	}

	for _, testCase := range cases {
		nodeID, ok := nodeIDFromDetailPath(testCase.path)
		if ok != testCase.ok {
			t.Fatalf("%q: ok = %v, want %v", testCase.path, ok, testCase.ok)
		}
		if ok && nodeID != testCase.nodeID {
			t.Fatalf("%q: node id = %q, want %q", testCase.path, nodeID, testCase.nodeID)
		}
	}
}
