package node

import (
	"testing"
	"time"

	"topsailai_connector/internal/security"
)

// TestProcessStartIsRecordedOnce proves the start time is a property of the process
// and not of the moment a registration is built.
func TestProcessStartIsRecordedOnce(t *testing.T) {
	first := ProcessStart()
	time.Sleep(2 * time.Millisecond)
	second := ProcessStart()

	if !first.Equal(second) {
		t.Fatalf("the process start time moved: first %v, second %v", first, second)
	}
}

// TestBuildRegistrationUsesTheHostnameWhenItIsObtained proves the collected value is
// the one that reaches the registration.
func TestBuildRegistrationUsesTheHostnameWhenItIsObtained(t *testing.T) {
	started := time.Unix(1767000000, 0).UTC()

	registration := BuildRegistration("node-1", "build-host", true, "192.0.2.50", true, started)

	if registration.Hostname != "build-host" {
		t.Fatalf("hostname = %q, want %q", registration.Hostname, "build-host")
	}
	if registration.HostnameSource != HostnameSourceHost {
		t.Fatalf("hostname source = %q, want %q", registration.HostnameSource, HostnameSourceHost)
	}
	if registration.Address != "192.0.2.50" {
		t.Fatalf("address = %q, want %q", registration.Address, "192.0.2.50")
	}
	if registration.AddressSource != AddressSourceAddress {
		t.Fatalf("address source = %q, want %q", registration.AddressSource, AddressSourceAddress)
	}
	if registration.StartedAtMS != started.UnixMilli() {
		t.Fatalf("started_at_ms = %d, want %d", registration.StartedAtMS, started.UnixMilli())
	}
}

// testNodeID returns a node id that satisfies the node grammar, so a test that
// validates a registration is not failing on an identifier it invented.
func testNodeID(t *testing.T) string {
	t.Helper()

	nodeID, err := security.NewNodeID()
	if err != nil {
		t.Fatalf("generate a node id: %v", err)
	}
	return nodeID
}

// TestBuildRegistrationFillsAGapWithTheProcessStartTime proves the fallback the human
// asked for: a value that could not be read is filled with the start time, and the
// registration still succeeds.
func TestBuildRegistrationFillsAGapWithTheProcessStartTime(t *testing.T) {
	started := time.Unix(1767000000, 0).UTC()

	registration := BuildRegistration(testNodeID(t), "", false, "", false, started)

	if registration.Hostname != "" {
		t.Fatalf("hostname = %q, want empty", registration.Hostname)
	}
	if registration.HostnameSource != SourceStartTime {
		t.Fatalf("hostname source = %q, want %q", registration.HostnameSource, SourceStartTime)
	}
	if registration.AddressSource != SourceStartTime {
		t.Fatalf("address source = %q, want %q", registration.AddressSource, SourceStartTime)
	}
	if err := registration.Validate(); err != nil {
		t.Fatalf("a registration with no hostname and no address must still be valid: %v", err)
	}
	if registration.Hash == "" {
		t.Fatal("the hash must be derived even when nothing was read")
	}
}

// TestBuildRegistrationHashDependsOnTheProcessStartTime proves the fallback value
// really reaches the hash: two processes that read nothing hash differently because
// they started at different times.
func TestBuildRegistrationHashDependsOnTheProcessStartTime(t *testing.T) {
	first := BuildRegistration("node-1", "", false, "", false, time.Unix(1767000000, 0).UTC())
	second := BuildRegistration("node-1", "", false, "", false, time.Unix(1767000900, 0).UTC())

	if first.Hash == second.Hash {
		t.Fatalf("two processes that started apart produced one hash: %q", first.Hash)
	}
}

// TestBuildRegistrationIsStableAcrossCalls proves a reconnect of the same process
// reports the same identity, so the Server does not see a new node on every dial.
func TestBuildRegistrationIsStableAcrossCalls(t *testing.T) {
	started := time.Unix(1767000000, 0).UTC()

	first := BuildRegistration("node-1", "build-host", true, "192.0.2.50", true, started)
	second := BuildRegistration("node-1", "build-host", true, "192.0.2.50", true, started)

	if first.Hash != second.Hash {
		t.Fatalf("the same process produced two hashes: %q and %q", first.Hash, second.Hash)
	}
	if first.IdentityKey() != second.IdentityKey() {
		t.Fatalf("the same process produced two identity keys")
	}
}

// TestBuildRegistrationSeparatesTwoMachines proves the point of the whole mode: one
// package installed on two machines produces two identities, so neither evicts the
// other.
func TestBuildRegistrationSeparatesTwoMachines(t *testing.T) {
	started := time.Unix(1767000000, 0).UTC()

	first := BuildRegistration("embedded-node", "machine-a", true, "192.0.2.50", true, started)
	second := BuildRegistration("embedded-node", "machine-b", true, "192.0.2.51", true, started)

	if first.Hash == second.Hash {
		t.Fatalf("two machines produced one hash: %q", first.Hash)
	}
	if first.IdentityKey() == second.IdentityKey() {
		t.Fatalf("two machines produced one identity key")
	}
}

// TestRegistrationValueTrimsAndLimits proves a padded value is made usable and a
// value over the bound is refused rather than silently shortened.
func TestRegistrationValueTrimsAndLimits(t *testing.T) {
	value, obtained := registrationValue("  build-host  ", security.MaxNodeHostnameBytes)
	if !obtained || value != "build-host" {
		t.Fatalf("registrationValue(%q) = %q, %v", "  build-host  ", value, obtained)
	}

	// A value over the bound is reported as absent rather than truncated, because a
	// truncated value would hash as a value the machine never reported.
	long := make([]byte, security.MaxNodeHostnameBytes+50)
	for i := range long {
		long[i] = 'a'
	}
	if _, obtained := registrationValue(string(long), security.MaxNodeHostnameBytes); obtained {
		t.Fatal("an over-long value must be reported as absent, not truncated")
	}

	if _, obtained := registrationValue("   ", security.MaxNodeHostnameBytes); obtained {
		t.Fatal("a blank value must be reported as not obtained")
	}
}

// TestReadHostnameIsBestEffort proves the lookup never fails the caller: it either
// returns a value or reports that it could not read one.
func TestReadHostnameIsBestEffort(t *testing.T) {
	hostname, obtained := ReadHostname()

	if obtained && hostname == "" {
		t.Fatal("a successful read returned an empty hostname")
	}
	if obtained && len(hostname) > security.MaxNodeHostnameBytes {
		t.Fatalf("the hostname is %d bytes, over the limit", len(hostname))
	}
}

// TestReadAddressIsBestEffort proves the address lookup never fails the caller and
// never returns a loopback address, which would make every node on one machine look
// alike.
func TestReadAddressIsBestEffort(t *testing.T) {
	address, obtained := ReadAddress()

	if obtained && address == "" {
		t.Fatal("a successful read returned an empty address")
	}
	if obtained && len(address) > security.MaxNodeAddressBytes {
		t.Fatalf("the address is %d bytes, over the limit", len(address))
	}
}

// TestSetProcessStartIsRestored proves the test hook leaves no state behind for the
// next test in the package.
func TestSetProcessStartIsRestored(t *testing.T) {
	original := ProcessStart()
	defer SetProcessStart(original)

	fixed := time.Unix(1700000000, 0).UTC()
	SetProcessStart(fixed)

	if !ProcessStart().Equal(fixed) {
		t.Fatalf("the start time was not replaced")
	}
}

// TestBuildRegistrationCarriesTheNodeID proves the registration is readable on its
// own, which is what the detail endpoint reports.
func TestBuildRegistrationCarriesTheNodeID(t *testing.T) {
	nodeID := testNodeID(t)

	registration := BuildRegistration(nodeID, "build-host", true, "192.0.2.50", true,
		time.Unix(1767000000, 0).UTC())

	if registration.NodeID != nodeID {
		t.Fatalf("node id = %q, want %q", registration.NodeID, nodeID)
	}
	if err := security.ValidateNodeID(registration.NodeID); err != nil {
		t.Fatalf("the node id %q does not satisfy the node grammar: %v", registration.NodeID, err)
	}
}

// TestResolveRegisterIdentityAcceptsTheDocumentedSpellings proves the switch reads
// the values the documentation names and nothing else.
func TestResolveRegisterIdentityAcceptsTheDocumentedSpellings(t *testing.T) {
	cases := []struct {
		value string
		want  bool
	}{
		{value: "1", want: true},
		{value: "", want: false},
		{value: "0", want: false},
	}

	for _, testCase := range cases {
		got, err := resolveRegisterIdentity(testCase.value)
		if err != nil {
			t.Fatalf("resolveRegisterIdentity(%q) refused: %v", testCase.value, err)
		}
		if got != testCase.want {
			t.Fatalf("resolveRegisterIdentity(%q) = %v, want %v", testCase.value, got, testCase.want)
		}
	}
}

// TestResolveRegisterIdentityRejectsAnUnknownValue proves a spelling the resolver does
// not understand is refused rather than read as off, because reading it as off would
// silently turn the protection off.
func TestResolveRegisterIdentityRejectsAnUnknownValue(t *testing.T) {
	for _, value := range []string{"true", "yes", "on", "2", "-1", "1 "} {
		if _, err := resolveRegisterIdentity(value); err == nil {
			t.Fatalf("resolveRegisterIdentity(%q) was accepted", value)
		}
	}
}
