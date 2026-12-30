package node

import (
	"net"
	"os"
	"strings"
	"sync"
	"time"

	"topsailai_connector/internal/security"
)

// The names of how a registration value was obtained.
//
// They are reported to the Server, so they are part of the wire contract even though
// nothing on the Server decides anything with them. A node that could not read its
// hostname and hashed its start time instead is a different fact from a node that
// read a hostname, and the two are indistinguishable without the name.
const (
	// HostnameSourceHost names a hostname the machine reported.
	HostnameSourceHost = "host"
	// AddressSourceAddress names an address the machine reported.
	AddressSourceAddress = "address"
	// SourceStartTime names the fallback: the process start time, which is what
	// fills a value the machine could not report.
	SourceStartTime = "start_time"
)

// processStartedAt is when this process started, recorded once in memory.
//
// It is a package variable rather than a value read at registration time because the
// value has to describe the process, not the moment it happened to register. A node
// that read the clock when it registered would report a different value on every
// reconnect, and the derived identity would change on every reconnect, which is the
// opposite of an identity.
//
// It is never written after the process starts, so a restart reports a new value.
// That is correct: a restart is a new process, and an operator who restarts a node
// expects the machine to come back as a machine that started again.
var processStartedAt = time.Now()

// processStartMutex guards the recorded start time, so a test that pins it and a
// goroutine that reads it are not a data race the race detector reports.
var processStartMutex sync.RWMutex

// ProcessStart returns the time this process started.
//
// The value is captured when the package is initialised, which is when the process
// starts, and it never changes afterwards.
func ProcessStart() time.Time {
	processStartMutex.RLock()
	defer processStartMutex.RUnlock()
	return processStartedAt
}

// SetProcessStart replaces the recorded start time and returns the previous value.
//
// It exists for a test that needs a fixed value. Production never calls it, because a
// node that could move its own start time could also move the identity it derives
// from it.
func SetProcessStart(value time.Time) time.Time {
	processStartMutex.Lock()
	defer processStartMutex.Unlock()
	previous := processStartedAt
	processStartedAt = value
	return previous
}

// ReadHostname returns the machine name, or nothing when it cannot be read.
//
// The second result reports whether a value was obtained. A failure is an ordinary
// outcome rather than an error the caller must handle: the lookup is a try, and a
// node that cannot read its name still registers.
func ReadHostname() (string, bool) {
	name, err := os.Hostname()
	if err != nil {
		return "", false
	}
	return registrationValue(name, security.MaxNodeHostnameBytes)
}

// ReadAddress returns one address of this machine, or nothing when it cannot be read.
//
// The address is the first non-loopback address the machine holds, which is the
// address an operator would recognise. It is read from the interface table rather
// than by sending a packet, so the read performs no IO, cannot fail because a peer is
// unreachable and cannot depend on a resolver. A machine with no usable address
// yields nothing, and the caller fills the gap with the process start time.
//
// The loopback address is skipped because it is the same value on every machine, so
// reporting it would make every node behind a NAT look like it has the same address.
func ReadAddress() (string, bool) {
	addresses, err := net.InterfaceAddrs()
	if err != nil {
		return "", false
	}

	var fallback string
	for _, address := range addresses {
		ipNet, ok := address.(*net.IPNet)
		if !ok || ipNet.IP == nil {
			continue
		}
		if ipNet.IP.IsLoopback() {
			continue
		}
		value, obtained := registrationValue(ipNet.IP.String(), security.MaxNodeAddressBytes)
		if !obtained {
			continue
		}
		// The first usable address is returned, and the first IPv4 address is
		// preferred when both families are present, because an operator reading a
		// registration recognises an IPv4 address faster than a link-local IPv6 one.
		if value != "" && !strings.Contains(value, ":") {
			return value, true
		}
		if fallback == "" {
			fallback = value
		}
	}
	if fallback == "" {
		return "", false
	}
	return fallback, true
}

// registrationValue trims a value the machine reported and reports whether a usable
// one remains.
//
// The trim matters because a hostname read from a file can carry a trailing newline,
// and a value with a trailing newline hashes differently from the same value without
// one. A value over the bound is reported as absent rather than truncated, because a
// truncated value would hash as a value the machine never reported.
func registrationValue(value string, limit int) (string, bool) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" || len(trimmed) > limit {
		return "", false
	}
	return trimmed, true
}

// BuildRegistration assembles the identity a node reports when it registers.
//
// The hostname and the address are a try. Each one is read, and a value that cannot
// be read is filled with the process start time, which the process recorded in memory
// when it started. The fill is per value rather than all-or-nothing, because a
// machine can have a name and no usable address, or an address and no name.
//
// The hash covers the node id, the two values as they were obtained and the start
// time. It is derived here rather than on the Server, because the Server must not
// learn facts about a machine it does not need: the pair it routes by is the node id
// and the hash, and the hostname and the address are reported for an operator to
// read, not for the Server to decide anything with.
//
// The returned value is always valid: the node id is required and the start time is
// always present, so a node that could read nothing still derives an identity.
func BuildRegistration(nodeID string, hostname string, hostnameObtained bool, address string, addressObtained bool, startedAt time.Time) security.NodeRegistration {
	registration := security.NodeRegistration{
		NodeID:      nodeID,
		StartedAtMS: startedAt.UnixMilli(),
	}

	if hostnameObtained {
		registration.Hostname = hostname
		registration.HostnameSource = HostnameSourceHost
	} else {
		registration.HostnameSource = SourceStartTime
	}
	if addressObtained {
		registration.Address = address
		registration.AddressSource = AddressSourceAddress
	} else {
		registration.AddressSource = SourceStartTime
	}

	registration.Hash = security.NodeHash(registration)
	return registration
}
