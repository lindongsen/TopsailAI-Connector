// Package protocol holds the wire contract shared by the Server and the Node.
//
// Everything in this package is pure data: constants, structs and validation
// helpers. It must never perform IO, open a network connection or import the
// server or node packages, because both sides compile it and a dependency in
// either direction would make the two binaries disagree about the contract.
package protocol

import (
	"fmt"

	"topsailai_connector/internal/security"
)

// Version is the wire protocol version. The Server and the Node exchange it
// during the handshake and refuse to continue when the major part differs, so a
// mismatched pair fails at connect time instead of at the first frame.
const Version = "1.0"

// FrameType names one kind of frame carried by the channel.
type FrameType string

const (
	// FrameHello is the first frame the Node sends after connecting.
	FrameHello FrameType = "hello"
	// FrameHelloConfirm is the Server's answer to FrameHello.
	FrameHelloConfirm FrameType = "hello_confirm"
	// FrameHeartbeat keeps the link observable while no request is in flight.
	FrameHeartbeat FrameType = "heartbeat"
	// FrameRequest carries one operation the Server asks the Node to perform.
	FrameRequest FrameType = "request"
	// FrameResponse carries the result of one FrameRequest.
	FrameResponse FrameType = "response"
	// FrameError reports a failure that is not tied to a single request.
	FrameError FrameType = "error"
)

// Frame is the envelope every message travels in. The payload stays opaque at
// this layer so a new operation does not change the envelope.
//
// Content is not part of the JSON representation. A content frame travels as a
// binary message built by EncodeContentFrame, and the transport fills this field
// after decoding that message. Keeping it out of JSON is what stops file bytes
// from being base64-encoded a second time.
type Frame struct {
	Type      FrameType `json:"type"`
	RequestID string    `json:"request_id,omitempty"`
	Payload   []byte    `json:"payload,omitempty"`
	Content   []byte    `json:"-"`
}

// Hello is the payload of FrameHello, sent by the Node as the first frame.
//
// The tunnel token travels in this payload and nowhere else. It is a credential
// for the channel, so it is a field of the frame being validated and never a
// field of a struct the Server keeps: the Server compares it and releases it with
// the frame.
//
// Operations and Scopes are what the Node advertises. They are informational: the
// Server does not use them to decide anything, because the Node is the only
// authority for permissions. They exist so an operator reading a log can see what
// a Node offers without asking it.
type Hello struct {
	Version     string   `json:"version"`
	NodeID      string   `json:"node_id"`
	TunnelToken []byte   `json:"tunnel_token"`
	Operations  []string `json:"operations,omitempty"`
	Scopes      []string `json:"scopes,omitempty"`
	// FileTransports lists the content transports this Node can decode. An
	// absent list means the Node speaks only the original JSON transport, so an
	// older Node keeps working without a protocol change.
	FileTransports []FileTransportVersion `json:"file_transports,omitempty"`
	// Registration is the derived half of the Node's identity, and it is absent
	// when the Node reported none.
	//
	// It is a separate field rather than a replacement for NodeID because the two
	// halves answer different questions: the node id is the address the Node
	// generated for itself, and the hash is derived from the machine it runs on.
	// The pair is the identity the Server routes by, which is what lets one
	// package carrying an embedded identity be installed on several machines at
	// once without those machines evicting each other.
	//
	// An absent value is the normal case for a Node built before the field
	// existed, and it is also the normal case for a Node whose operator turned the
	// registration mode off. A Server therefore treats it as "no derived identity"
	// rather than as a malformed hello.
	Registration *NodeRegistration `json:"registration,omitempty"`
}

// NodeRegistration is the derived identity a Node reports in hello.
//
// Every field except NodeID is optional. The hostname and the address are a try: a
// Node that could not read either still registers, and the value it could not read
// is filled with the process start time instead. A rule that required either field
// would turn a best-effort lookup into a requirement.
//
// The values are facts about a machine and never a credential, so registering them
// gives the Server nothing it could use to forge a Node proof. The Server holds no
// Node secret and no derived value of one, and this struct does not change that.
type NodeRegistration struct {
	// NodeID repeats the node id, so the registration is one value an operator can
	// read on its own. It is optional here: the hello already carries it, and a
	// registration that omits it is read as the hello's value.
	NodeID string `json:"node_id,omitempty"`
	// Hash is the derived identity, in the grammar the security package validates.
	Hash string `json:"hash,omitempty"`
	// Hostname is the machine name the Node tried to read. Empty means the read
	// failed.
	Hostname string `json:"hostname,omitempty"`
	// Address is the address the Node tried to read. Empty means the read failed.
	Address string `json:"address,omitempty"`
	// StartedAtMS is when the Node's process started, in milliseconds since the
	// epoch. The Node records it in memory when the process starts, so the value
	// describes the process rather than the moment it registered.
	StartedAtMS int64 `json:"started_at_ms,omitempty"`
	// HostnameSource and AddressSource name how each value was obtained: "host",
	// "address", "start_time" for the fallback, or empty when the value is absent.
	//
	// They are reported because a hash alone cannot tell an operator why two nodes
	// that look alike hash differently.
	HostnameSource string `json:"hostname_source,omitempty"`
	AddressSource  string `json:"address_source,omitempty"`
}

// NewNodeRegistration converts a validated registration into the wire form.
//
// The conversion is total: every field the security package produced is copied, and
// a field the Node could not obtain stays empty rather than being replaced by a
// placeholder, because the source fields already say which value was a fallback.
func NewNodeRegistration(registration security.NodeRegistration) NodeRegistration {
	return NodeRegistration{
		NodeID:         registration.NodeID,
		Hash:           registration.Hash,
		Hostname:       registration.Hostname,
		Address:        registration.Address,
		StartedAtMS:    registration.StartedAtMS,
		HostnameSource: registration.HostnameSource,
		AddressSource:  registration.AddressSource,
	}
}

// HelloConfirm is the payload of FrameHelloConfirm, sent by the Server.
//
// Generation is a monotonic counter the Server assigns to each accepted
// connection. It lets a Node tell a fresh acceptance from a replayed one, and it
// lets an operator correlate a log line on both sides without either side storing
// a credential.
//
// FileTransport names the content transport both peers will use. An empty value
// means the original JSON transport, which is what a Server that did not
// negotiate an efficient transport reports.
type HelloConfirm struct {
	Version       string               `json:"version"`
	Generation    uint64               `json:"generation"`
	FileTransport FileTransportVersion `json:"file_transport,omitempty"`
}

// Validate checks that a hello carries the fields the Server needs.
//
// It refuses an empty node id and an empty tunnel token rather than letting the
// comparison decide, because an empty configured token compared against an empty
// presented token would match, and a deployment that forgot to set the variable
// would then accept every Node.
//
// The registration is checked only when it is present. An absent one is the normal
// case for a Node built before the field existed, so refusing it would refuse a
// Node that works. A present one is checked, because a value the Server routes on
// has to be a value it can check.
func (h Hello) Validate() error {
	if h.Version == "" {
		return fmt.Errorf("hello carries no version")
	}
	if h.NodeID == "" {
		return fmt.Errorf("hello carries no node id")
	}
	if len(h.TunnelToken) == 0 {
		return fmt.Errorf("hello carries no tunnel token")
	}
	if h.Registration != nil {
		if err := h.Registration.check(h.NodeID); err != nil {
			return fmt.Errorf("hello carries an unusable registration: %w", err)
		}
	}
	return nil
}

// check validates one registration against the node id it travels with.
//
// The node id is compared rather than assumed, because a registration that names a
// different node id is a hello whose two halves disagree, and the Server would then
// route by one identity and log another.
func (r NodeRegistration) check(nodeID string) error {
	if r.NodeID != "" && r.NodeID != nodeID {
		return fmt.Errorf("the registration names %q and the hello names %q", r.NodeID, nodeID)
	}
	if r.Hash != "" {
		if err := security.ValidateNodeHash(r.Hash); err != nil {
			return err
		}
	}
	if len(r.Hostname) > security.MaxNodeHostnameBytes {
		return fmt.Errorf("the hostname is %d bytes, want at most %d", len(r.Hostname), security.MaxNodeHostnameBytes)
	}
	if len(r.Address) > security.MaxNodeAddressBytes {
		return fmt.Errorf("the address is %d bytes, want at most %d", len(r.Address), security.MaxNodeAddressBytes)
	}
	if r.StartedAtMS < 0 {
		return fmt.Errorf("started_at_ms is negative")
	}
	return nil
}
