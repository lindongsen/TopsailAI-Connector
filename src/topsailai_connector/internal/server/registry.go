package server

import (
	"fmt"
	"sync"

	"topsailai_connector/internal/security"
)

// Channel is one live Node connection as the registry sees it.
//
// The registry needs two things from a connection: the identity the Node reported
// and a way to close it. Everything else about the transport stays outside this
// interface, so the routing logic can be tested without a socket and a later
// transport change does not touch it.
type Channel interface {
	// NodeID is the identity the Node reported in hello. It is the value the
	// Server validated the tunnel token for, never a value a request may set.
	NodeID() string
	// Close releases the connection. It must be safe to call more than once,
	// because a replaced connection is closed by the registry and again by the
	// goroutine that owns it.
	Close() error
}

// DetailChannel is a Channel that can also report what the Node told the Server
// about itself when it registered.
//
// The detail is a separate interface rather than a method on Channel because the
// registry must keep working for a connection that reports nothing: a Node built
// before the registration field existed is a working Node, and making the detail
// mandatory would refuse it. A caller that holds a Channel without the detail
// simply reports the node id and no hash.
type DetailChannel interface {
	Channel
	// Detail returns the identity the Node reported in hello. The returned value
	// is a copy, so a caller cannot mutate the state a live connection keeps.
	Detail() security.NodeRegistration
}

// Registration is the handle a connection keeps so it can later remove exactly
// its own entry.
//
// The handle carries a generation number instead of the connection itself, so
// removal never compares two interface values. Comparing interfaces panics when
// the dynamic type is not comparable, and a panic on a shutdown path is a crash
// caused by a cleanup routine.
type Registration struct {
	nodeID     string
	generation uint64
}

// NodeID returns the identity this registration was issued for.
func (r Registration) NodeID() string {
	return r.nodeID
}

// NodeDetail is what the Server knows about one live Node.
//
// It is the answer to "what is this node", assembled from the hello frame the Node
// sent and the generation the registry assigned. It carries no scope path, no
// credential and no token, because the Server holds none of those and a detail
// answer must not become a way to read a secret out of the Server.
//
// It carries no operations and no scopes. Those are the Node's own authority, and
// the Server does not store them: the hello frame's advertised values are logged
// and released with the frame. A caller that wants them asks the Node over the
// HMAC-authenticated `node.detail` operation, which is the only party that can
// answer for them.
type NodeDetail struct {
	// NodeID is the address the Node generated for itself.
	NodeID string `json:"node_id"`
	// Hash is the derived identity, empty when the Node reported none.
	Hash string `json:"hash,omitempty"`
	// Hostname is the machine name the Node tried to read, empty when the read
	// failed.
	Hostname string `json:"hostname,omitempty"`
	// Address is the address the Node tried to read, empty when the read failed.
	Address string `json:"address,omitempty"`
	// StartedAtMS is when the Node's process started.
	StartedAtMS int64 `json:"started_at_ms"`
	// HostnameSource and AddressSource say how each value was obtained, so an
	// operator can tell a value that was read from one that was substituted.
	HostnameSource string `json:"hostname_source,omitempty"`
	AddressSource  string `json:"address_source,omitempty"`
	// Generation is the registry generation that installed this connection.
	Generation uint64 `json:"generation"`
	// ConnectedSinceMS is when the Server accepted this connection.
	ConnectedSinceMS int64 `json:"connected_since_ms"`
}

// Registry maps a node identity to its live connection.
//
// It is memory only. Persisting it would create a record of which Nodes exist and
// when they were last seen, which is a privacy decision this design does not
// make, and a stored record of a Node is the first step toward a stored record of
// its token.
//
// The registry holds no scope table and no permission table. It answers one
// question, "is there a live connection for this node id", and it cannot answer
// any other, so a compromised Server cannot use it to widen a caller's authority.
//
// The key is the composite identity: a node id, or a node id joined to the derived
// hash when the Node reported one. Keying by the node id alone would make two
// machines that carry one package evict each other, because one package installs
// the same node id on every machine it is copied to.
type Registry struct {
	mutex       sync.Mutex
	entries     map[string]registryEntry
	generations uint64
}

// registryEntry is one live connection plus the generation that installed it.
type registryEntry struct {
	channel    Channel
	generation uint64
	// connectedSinceMS is when the Server accepted this connection.
	connectedSinceMS int64
}

// NewRegistry returns an empty registry.
func NewRegistry() *Registry {
	return &Registry{entries: make(map[string]registryEntry)}
}

// Register installs a connection and returns its registration plus the connection
// it replaced.
//
// The replaced connection is returned rather than closed here, and the caller
// closes it after Register returns. Closing it while the lock is held would
// deadlock the moment a transport's Close calls back into Unregister, which is
// exactly what a well behaved connection does on shutdown.
//
// A Node that reconnects replaces its entry: one connection serves one Node, so
// two live connections for one identity would be two answers to one request.
// "One identity" is the composite key, so two machines that report the same node id
// and different hashes are two entries and neither replaces the other.
func (r *Registry) Register(channel Channel) (Registration, Channel, error) {
	if channel == nil {
		return Registration{}, nil, fmt.Errorf("channel is nil")
	}
	key, err := identityKeyOf(channel)
	if err != nil {
		return Registration{}, nil, err
	}

	r.mutex.Lock()
	defer r.mutex.Unlock()

	if r.entries == nil {
		r.entries = make(map[string]registryEntry)
	}
	r.generations++
	registration := Registration{nodeID: channel.NodeID(), generation: r.generations}

	previous := r.entries[key]
	r.entries[key] = registryEntry{
		channel:          channel,
		generation:       registration.generation,
		connectedSinceMS: nowMS(),
	}

	return registration, previous.channel, nil
}

// Unregister removes the entry a registration installed, and reports whether it
// removed anything.
//
// The generation is compared, so a replaced connection that finishes shutting
// down later cannot evict the connection that replaced it. Without that check the
// cleanup of an old connection would silently take the live one out of service,
// and the symptom would be a Node that looks connected and answers node_offline.
func (r *Registry) Unregister(registration Registration) bool {
	r.mutex.Lock()
	defer r.mutex.Unlock()

	for key, entry := range r.entries {
		if entry.generation != registration.generation {
			continue
		}
		delete(r.entries, key)
		return true
	}
	return false
}

// Lookup returns the live connection for a node id.
//
// The second result is false when no connection is registered, so a caller cannot
// mistake a nil channel for a live one.
//
// A node id resolves to the connection whose key starts with that id and carries no
// hash, and otherwise to the single connection that reported it. A node id reported
// by two machines at once is ambiguous, and an ambiguous lookup refuses rather than
// picking one: forwarding an operation to the wrong machine of a pair is worse than
// reporting that the caller must name the hash.
func (r *Registry) Lookup(nodeID string) (Channel, bool) {
	entry, ok := r.lookup(nodeID)
	if !ok {
		return nil, false
	}
	return entry.channel, true
}

// Detail returns what the Server knows about one live Node.
//
// The second result is false when no connection is registered for the node id, so a
// caller answers "not found" rather than an empty detail that would read as a Node
// with nothing to report.
func (r *Registry) Detail(nodeID string) (NodeDetail, bool) {
	entry, ok := r.lookup(nodeID)
	if !ok {
		return NodeDetail{}, false
	}

	reported := security.NodeRegistration{NodeID: nodeID}
	if detail, ok := entry.channel.(DetailChannel); ok {
		reported = detail.Detail()
	}

	return NodeDetail{
		NodeID:           reported.NodeID,
		Hash:             reported.Hash,
		Hostname:         reported.Hostname,
		Address:          reported.Address,
		StartedAtMS:      reported.StartedAtMS,
		HostnameSource:   reported.HostnameSource,
		AddressSource:    reported.AddressSource,
		Generation:       entry.generation,
		ConnectedSinceMS: entry.connectedSinceMS,
	}, true
}

// lookup finds the entry a node id names.
//
// A node id resolves to the connection stored under that id alone, and otherwise to
// the single connection whose key carries that id plus a hash. A node id reported by
// two machines at once is ambiguous, and an ambiguous lookup reports nothing rather
// than picking one: forwarding an operation to the wrong machine of a pair is worse
// than telling the caller that the id does not name one connection.
func (r *Registry) lookup(nodeID string) (registryEntry, bool) {
	r.mutex.Lock()
	defer r.mutex.Unlock()

	if entry, present := r.entries[nodeID]; present {
		return entry, true
	}

	var found registryEntry
	matches := 0
	for key, entry := range r.entries {
		storedNodeID, storedHash := security.SplitIdentityKey(key)
		if storedNodeID != nodeID {
			continue
		}
		if storedHash == "" {
			// A node id alone is the exact answer, so it wins over any hashed
			// entry that happens to share the id.
			return entry, true
		}
		found = entry
		matches++
	}
	if matches == 1 {
		// Exactly one machine reports this node id, so the id names it. Two
		// machines reporting one id is ambiguous and resolves to nothing.
		return found, true
	}
	return registryEntry{}, false
}

// Len reports how many Nodes are connected. It exists for a startup report and a
// test, not for routing.
func (r *Registry) Len() int {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	return len(r.entries)
}

// CloseAll closes every connection and empties the registry.
//
// Every connection is closed even when an earlier one fails, because a shutdown
// that stops at the first error leaves the remaining Nodes connected to a Server
// that is going away. The first error is returned so the failure is not silent.
func (r *Registry) CloseAll() error {
	r.mutex.Lock()
	entries := r.entries
	r.entries = make(map[string]registryEntry)
	r.mutex.Unlock()

	var first error
	for _, entry := range entries {
		if err := entry.channel.Close(); err != nil && first == nil {
			first = err
		}
	}
	return first
}

// identityKeyOf returns the registry key a connection is stored under.
//
// The node id is validated first, so a malformed id is refused before it becomes a
// key. A connection that reports a detail contributes its hash, which is what makes
// the key composite.
func identityKeyOf(channel Channel) (string, error) {
	nodeID := channel.NodeID()
	if err := security.ValidateNodeID(nodeID); err != nil {
		return "", err
	}

	reported := security.NodeRegistration{NodeID: nodeID}
	if detail, ok := channel.(DetailChannel); ok {
		reported = detail.Detail()
		reported.NodeID = nodeID
	}
	if err := reported.Validate(); err != nil {
		return "", err
	}
	return reported.IdentityKey(), nil
}
