package server

import (
	"fmt"
	"time"

	"topsailai_connector/internal/protocol"
	"topsailai_connector/internal/security"
)

// nowMS returns the current time in milliseconds since the epoch.
//
// It is one function so a test can reason about the clock the registry stamps a
// connection with, and so the unit is stated once instead of at every call site.
func nowMS() int64 {
	return time.Now().UnixMilli()
}

// convertNodeRegistration copies a wire registration into the form the registry
// stores and validates.
//
// The conversion is explicit rather than a struct assignment because the two types
// are deliberately separate: the wire type is what a peer sent and may be absent or
// malformed, while the stored type is what the Server routes on and must be checked.
// A malformed registration is refused here, before the connection is registered,
// because a connection stored under a key nobody can route to is a connection that
// answers nothing.
func convertNodeRegistration(wire protocol.NodeRegistration, reported *security.NodeRegistration) error {
	if reported == nil {
		return fmt.Errorf("destination is nil")
	}

	candidate := security.NodeRegistration{
		NodeID:         wire.NodeID,
		Hash:           wire.Hash,
		Hostname:       wire.Hostname,
		Address:        wire.Address,
		StartedAtMS:    wire.StartedAtMS,
		HostnameSource: wire.HostnameSource,
		AddressSource:  wire.AddressSource,
	}
	if err := candidate.Validate(); err != nil {
		return err
	}

	*reported = candidate
	return nil
}
