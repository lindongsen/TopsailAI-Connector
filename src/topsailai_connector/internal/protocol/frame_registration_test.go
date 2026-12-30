package protocol

import (
	"encoding/json"
	"strings"
	"testing"

	"topsailai_connector/internal/security"
)

// TestHelloValidateAcceptsAHelloWithNoRegistration checks the compatibility case.
//
// A Node built before the registration field existed sends no registration, and a
// Node whose operator turned the mode off sends none either. Refusing either would
// refuse a Node that works.
func TestHelloValidateAcceptsAHelloWithNoRegistration(t *testing.T) {
	hello := Hello{
		Version:     Version,
		NodeID:      "node_0123456789abcdefghijklmnop",
		TunnelToken: []byte("tunnel-token-0123456789"),
	}
	if err := hello.Validate(); err != nil {
		t.Fatalf("Validate() = %v, want nil for a hello with no registration", err)
	}
}

// TestHelloValidateAcceptsARegistrationWithNoHostname checks that the best-effort
// lookup is not a requirement.
//
// A Node that could read neither its hostname nor its address still registers, and
// the value it could not read is filled with the process start time. A rule that
// required either field would turn a try into a requirement.
func TestHelloValidateAcceptsARegistrationWithNoHostname(t *testing.T) {
	const nodeID = "node_0123456789abcdefghijklmnop"
	hello := Hello{
		Version:     Version,
		NodeID:      nodeID,
		TunnelToken: []byte("tunnel-token-0123456789"),
		Registration: &NodeRegistration{
			NodeID:         nodeID,
			Hash:           security.NodeHash(security.NodeRegistration{NodeID: nodeID, StartedAtMS: 1767139200000}),
			StartedAtMS:    1767139200000,
			HostnameSource: "start_time",
		},
	}
	if err := hello.Validate(); err != nil {
		t.Fatalf("Validate() = %v, want nil for a registration with no hostname", err)
	}
}

// TestHelloValidateRefusesAnUnusableRegistration checks that a registration the
// Server would route on is a registration it can check.
func TestHelloValidateRefusesAnUnusableRegistration(t *testing.T) {
	const nodeID = "node_0123456789abcdefghijklmnop"

	cases := map[string]*NodeRegistration{
		"malformed hash": {NodeID: nodeID, Hash: "hash_short"},
		"other node id":  {NodeID: "node_zyxwvutsrqponmlkjihgfedcba", Hash: security.NodeHash(security.NodeRegistration{NodeID: nodeID, StartedAtMS: 1})},
		"long hostname":  {NodeID: nodeID, Hostname: strings.Repeat("a", security.MaxNodeHostnameBytes+1)},
		"long address":   {NodeID: nodeID, Address: strings.Repeat("a", security.MaxNodeAddressBytes+1)},
		"negative start": {NodeID: nodeID, StartedAtMS: -1},
	}

	for name, registration := range cases {
		t.Run(name, func(t *testing.T) {
			hello := Hello{
				Version:      Version,
				NodeID:       nodeID,
				TunnelToken:  []byte("tunnel-token-0123456789"),
				Registration: registration,
			}
			if err := hello.Validate(); err == nil {
				t.Fatal("Validate() = nil, want a refusal")
			}
		})
	}
}

// TestHelloRegistrationRoundTripsThroughJSON checks that the field survives the wire
// in both directions, including the absent case.
//
// The absent case is the one that matters most: a field that encoded as an empty
// object instead of being omitted would make every older Node look like a Node that
// registered nothing.
func TestHelloRegistrationRoundTripsThroughJSON(t *testing.T) {
	const nodeID = "node_0123456789abcdefghijklmnop"
	registration := &NodeRegistration{
		NodeID:         nodeID,
		Hash:           security.NodeHash(security.NodeRegistration{NodeID: nodeID, Hostname: "workstation", StartedAtMS: 1767139200000}),
		Hostname:       "workstation",
		Address:        "192.0.2.10",
		StartedAtMS:    1767139200000,
		HostnameSource: "host",
		AddressSource:  "address",
	}

	encoded, err := json.Marshal(Hello{
		Version:      Version,
		NodeID:       nodeID,
		TunnelToken:  []byte("tunnel-token-0123456789"),
		Registration: registration,
	})
	if err != nil {
		t.Fatalf("marshal hello: %v", err)
	}

	var decoded Hello
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatalf("unmarshal hello: %v", err)
	}
	if decoded.Registration == nil {
		t.Fatal("the registration did not survive the round trip")
	}
	if *decoded.Registration != *registration {
		t.Fatalf("the registration changed: %+v, want %+v", *decoded.Registration, *registration)
	}

	plain, err := json.Marshal(Hello{
		Version:     Version,
		NodeID:      nodeID,
		TunnelToken: []byte("tunnel-token-0123456789"),
	})
	if err != nil {
		t.Fatalf("marshal hello: %v", err)
	}
	if strings.Contains(string(plain), "registration") {
		t.Fatalf("a hello with no registration still carries the field: %s", plain)
	}
}
