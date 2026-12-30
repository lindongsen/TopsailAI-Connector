package security

import (
	"errors"
	"strings"
	"testing"
)

// TestNodeHashIsStableAndPrefixed checks the two properties a derived identity has
// to have: the same facts always produce the same value, and the value is
// recognisable as a derived identity rather than as a node id.
func TestNodeHashIsStableAndPrefixed(t *testing.T) {
	registration := NodeRegistration{
		NodeID:      "node_0123456789abcdefghijklmnop",
		Hostname:    "workstation",
		Address:     "192.0.2.10",
		StartedAtMS: 1767139200000,
	}

	first := NodeHash(registration)
	second := NodeHash(registration)
	if first != second {
		t.Fatalf("NodeHash() = %q then %q, want the same value", first, second)
	}
	if err := ValidateNodeHash(first); err != nil {
		t.Fatalf("ValidateNodeHash(%q) = %v, want nil", first, err)
	}
	if !strings.HasPrefix(first, NodeHashPrefix) {
		t.Fatalf("NodeHash() = %q, want the %q prefix", first, NodeHashPrefix)
	}
	if len(first) != len(NodeHashPrefix)+NodeHashHexLength {
		t.Fatalf("NodeHash() = %q, want %d characters", first, len(NodeHashPrefix)+NodeHashHexLength)
	}
}

// TestNodeHashSeparatesEveryField checks that no field can be dropped without
// changing the value.
//
// The property matters because the hash is the half of the identity that separates
// two nodes sharing a node id. A field that did not reach the digest would let two
// machines that differ only in that field hash alike, which is exactly the collision
// the pair exists to prevent.
func TestNodeHashSeparatesEveryField(t *testing.T) {
	base := NodeRegistration{
		NodeID:      "node_0123456789abcdefghijklmnop",
		Hostname:    "workstation",
		Address:     "192.0.2.10",
		StartedAtMS: 1767139200000,
	}
	baseline := NodeHash(base)

	cases := []struct {
		name   string
		change func(*NodeRegistration)
	}{
		{"node id", func(r *NodeRegistration) { r.NodeID = "node_zyxwvutsrqponmlkjihgfedcba" }},
		{"hostname", func(r *NodeRegistration) { r.Hostname = "laptop" }},
		{"address", func(r *NodeRegistration) { r.Address = "192.0.2.11" }},
		{"start time", func(r *NodeRegistration) { r.StartedAtMS = base.StartedAtMS + 1 }},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			changed := base
			testCase.change(&changed)
			if NodeHash(changed) == baseline {
				t.Fatalf("changing the %s left the hash at %q", testCase.name, baseline)
			}
		})
	}
}

// TestNodeHashCannotBeShiftedBetweenFields checks that a value cannot be moved from
// one field to another and still produce the same digest.
//
// A canonical form that joined fields without a separator would let
// hostname "ab" with address "c" and hostname "a" with address "bc" hash alike. The
// case is written as a pair rather than as a property, because the collision is the
// whole point of the check.
func TestNodeHashCannotBeShiftedBetweenFields(t *testing.T) {
	left := NodeRegistration{NodeID: "node_0123456789abcdefghijklmnop", Hostname: "ab", Address: "c", StartedAtMS: 1}
	right := NodeRegistration{NodeID: "node_0123456789abcdefghijklmnop", Hostname: "a", Address: "bc", StartedAtMS: 1}

	if NodeHash(left) == NodeHash(right) {
		t.Fatalf("two different registrations produced the hash %q", NodeHash(left))
	}
}

// TestNodeHashOfAnEmptyRegistrationIsStillValid checks the fallback case: a node
// that could read nothing still derives an identity, because the process start time
// is always present.
func TestNodeHashOfAnEmptyRegistrationIsStillValid(t *testing.T) {
	hash := NodeHash(NodeRegistration{NodeID: "node_0123456789abcdefghijklmnop", StartedAtMS: 1767139200000})
	if err := ValidateNodeHash(hash); err != nil {
		t.Fatalf("ValidateNodeHash(%q) = %v, want nil", hash, err)
	}

	empty := NodeHash(NodeRegistration{})
	if empty == hash {
		t.Fatal("a registration with no node id produced the same hash as one with a node id")
	}
}

// TestValidateNodeHashRefusesEveryMalformedSpelling checks that the grammar is one
// grammar. Two spellings of one identity would be two identities, and the identity is
// the value the Server routes by.
func TestValidateNodeHashRefusesEveryMalformedSpelling(t *testing.T) {
	valid := NodeHash(NodeRegistration{NodeID: "node_0123456789abcdefghijklmnop", StartedAtMS: 1})

	cases := map[string]string{
		"empty":          "",
		"no prefix":      strings.TrimPrefix(valid, NodeHashPrefix),
		"uppercase":      strings.ToUpper(valid),
		"short body":     valid[:len(valid)-1],
		"long body":      valid + "0",
		"trailing space": valid + " ",
		"leading space":  " " + valid,
		"non hex":        NodeHashPrefix + strings.Repeat("z", NodeHashHexLength),
	}

	for name, value := range cases {
		t.Run(name, func(t *testing.T) {
			if err := ValidateNodeHash(value); err == nil {
				t.Fatalf("ValidateNodeHash(%q) = nil, want a refusal", value)
			}
		})
	}
}

// TestValidateNodeHashReportsAnAbsentHashDistinctly checks that "no hash" is not
// reported as "a bad hash".
//
// The two ask for different answers: an absent hash means the node is older than the
// field and is served by its node id alone, while a malformed one cannot be routed on
// at all.
func TestValidateNodeHashReportsAnAbsentHashDistinctly(t *testing.T) {
	err := ValidateNodeHash("")
	if !errors.Is(err, ErrNodeHashAbsent) {
		t.Fatalf("ValidateNodeHash(\"\") = %v, want ErrNodeHashAbsent", err)
	}
}

// TestNodeRegistrationValidateAcceptsTheBestEffortFields checks that a registration
// with no hostname and no address is valid.
//
// The lookup is a try, so a rule that required either value would turn a best-effort
// lookup into a requirement and would refuse a node that works.
func TestNodeRegistrationValidateAcceptsTheBestEffortFields(t *testing.T) {
	registration := NodeRegistration{
		NodeID:      "node_0123456789abcdefghijklmnop",
		Hash:        NodeHash(NodeRegistration{NodeID: "node_0123456789abcdefghijklmnop", StartedAtMS: 1}),
		StartedAtMS: 1767139200000,
	}
	if err := registration.Validate(); err != nil {
		t.Fatalf("Validate() = %v, want nil for a registration with no hostname and no address", err)
	}
	if !registration.Composite() {
		t.Fatal("Composite() = false, want true for a registration that carries both halves")
	}
}

// TestNodeRegistrationValidateRefusesAnUnusableRegistration checks the two fields
// that are not optional: the address and, when present, the hash.
func TestNodeRegistrationValidateRefusesAnUnusableRegistration(t *testing.T) {
	cases := map[string]NodeRegistration{
		"no node id":     {StartedAtMS: 1},
		"bad node id":    {NodeID: "not-a-node-id", StartedAtMS: 1},
		"bad hash":       {NodeID: "node_0123456789abcdefghijklmnop", Hash: "hash_short", StartedAtMS: 1},
		"negative start": {NodeID: "node_0123456789abcdefghijklmnop", StartedAtMS: -1},
		"long hostname":  {NodeID: "node_0123456789abcdefghijklmnop", Hostname: strings.Repeat("a", MaxNodeHostnameBytes+1), StartedAtMS: 1},
		"long address":   {NodeID: "node_0123456789abcdefghijklmnop", Address: strings.Repeat("a", MaxNodeAddressBytes+1), StartedAtMS: 1},
	}

	for name, registration := range cases {
		t.Run(name, func(t *testing.T) {
			if err := registration.Validate(); err == nil {
				t.Fatalf("Validate() = nil, want a refusal")
			}
		})
	}
}

// TestIdentityKeySeparatesTwoNodesThatShareANodeID checks the property the pair
// exists for: one package installed on two machines produces two identities, so the
// two are not served as one node.
func TestIdentityKeySeparatesTwoNodesThatShareANodeID(t *testing.T) {
	nodeID := "node_0123456789abcdefghijklmnop"

	first := NodeRegistration{NodeID: nodeID, Hostname: "workstation", StartedAtMS: 1767139200000}
	first.Hash = NodeHash(first)
	second := NodeRegistration{NodeID: nodeID, Hostname: "laptop", StartedAtMS: 1767139200001}
	second.Hash = NodeHash(second)

	if first.IdentityKey() == second.IdentityKey() {
		t.Fatalf("two nodes sharing a node id produced the key %q", first.IdentityKey())
	}
	if !strings.HasPrefix(first.IdentityKey(), nodeID+"|") {
		t.Fatalf("IdentityKey() = %q, want the node id and the hash joined", first.IdentityKey())
	}
}

// TestIdentityKeyOfANodeWithNoHashIsTheNodeID checks the compatibility case: a node
// that reported no hash keys by its node id alone, which is the behaviour every node
// had before the field existed.
func TestIdentityKeyOfANodeWithNoHashIsTheNodeID(t *testing.T) {
	registration := NodeRegistration{NodeID: "node_0123456789abcdefghijklmnop"}
	if got := registration.IdentityKey(); got != registration.NodeID {
		t.Fatalf("IdentityKey() = %q, want %q", got, registration.NodeID)
	}
	if registration.Composite() {
		t.Fatal("Composite() = true, want false for a registration with no hash")
	}
}

// TestSplitIdentityKeyRoundTrips checks that a key can be read back into the halves
// it was built from, for both the composite and the single-half form.
func TestSplitIdentityKeyRoundTrips(t *testing.T) {
	registration := NodeRegistration{NodeID: "node_0123456789abcdefghijklmnop", Hash: NodeHash(NodeRegistration{NodeID: "node_0123456789abcdefghijklmnop", StartedAtMS: 1})}

	nodeID, hash := SplitIdentityKey(registration.IdentityKey())
	if nodeID != registration.NodeID || hash != registration.Hash {
		t.Fatalf("SplitIdentityKey(%q) = %q, %q, want %q, %q", registration.IdentityKey(), nodeID, hash, registration.NodeID, registration.Hash)
	}

	nodeID, hash = SplitIdentityKey("node_0123456789abcdefghijklmnop")
	if nodeID != "node_0123456789abcdefghijklmnop" || hash != "" {
		t.Fatalf("SplitIdentityKey of a single half = %q, %q, want the node id and no hash", nodeID, hash)
	}
}
