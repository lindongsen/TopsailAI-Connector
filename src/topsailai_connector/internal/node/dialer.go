package node

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"topsailai_connector/internal/protocol"
	"topsailai_connector/internal/security"
)

// dialTimeout bounds the connection attempt.
//
// A dial that hangs is a Node that appears to be starting and is not. The timeout is
// short because a Server that cannot accept a connection in this window is a Server
// the operator needs to hear about now, not after a long wait.
const dialTimeout = 15 * time.Second

// handshakeTimeout bounds the hello exchange on the Node side.
//
// It matches the Server's bound, so a Node and a Server that disagree about how long
// a handshake may take do not both wait for the other.
const handshakeTimeout = 10 * time.Second

// The liveness bounds of one established channel.
//
// They exist because a channel that carries no request carries no traffic at all.
// A NAT, a container network and a cloud load balancer all drop an idle TCP
// connection after a few minutes, and neither side learns about it until the next
// write or read. The measured case was a channel that stayed established for
// twelve minutes and then ended with `websocket: close 1006 (abnormal closure):
// unexpected EOF`, which is what a dropped connection looks like from either end.
//
// The two bounds answer different questions and both are needed. The ping keeps an
// idle channel from being dropped, and the pong deadline detects a peer that is
// gone without saying so. A ping alone keeps the connection alive but cannot tell
// the Node that the Server is unreachable; a deadline alone detects the loss but
// only after the middlebox has already dropped the connection.
const (
	// heartbeatInterval is how often the Node sends a heartbeat frame.
	//
	// It is well below the shortest idle timeout a deployment is likely to carry,
	// so an idle channel is never the oldest traffic on the path.
	heartbeatInterval = 30 * time.Second
	// pongWait bounds how long the Node waits for the peer to answer a ping.
	//
	// It is longer than the heartbeat interval, so a heartbeat that is answered
	// late is not reported as a dead peer.
	pongWait = 90 * time.Second
	// pingWriteTimeout bounds one ping write.
	//
	// A ping is a control frame written from its own goroutine, so it needs its
	// own bound: a write to a peer that stopped reading blocks, and a blocked
	// writer would stop the liveness check that exists to notice that peer.
	pingWriteTimeout = 10 * time.Second
)

// reconnectDelay is how long the Node waits before dialing again.
//
// The delay exists so a Server that is down does not turn into a tight loop of
// connection attempts. It is a fixed delay rather than a backoff because a Node is a
// long-lived process that must reconnect promptly once the Server returns, and a
// backoff that has grown to minutes would leave it idle long after the Server is
// healthy.
const reconnectDelay = 5 * time.Second

// ErrHandshakeRefused reports that the Server refused the hello.
var ErrHandshakeRefused = errors.New("the server refused the handshake")

// Dialer connects a Node to a Server and keeps the channel open.
//
// It owns the connection lifecycle and nothing about permissions. Every request that
// arrives is handed to the session, which hands it to the dispatcher, which consults
// the Node's authority. The dialer never decides whether an operation is allowed,
// because that decision belongs to the authority and nowhere else.
type Dialer struct {
	config          Config
	holder          *IdentityHolder
	identityPath    string
	credentialsPath string
	dispatcher      *Dispatcher
	logger          *slog.Logger

	// identityChanged records that the watcher adopted a new node id during the last
	// poll. It is written and read only by the watcher goroutine, so it needs no
	// synchronisation; the value it describes is published through the holder.
	identityChanged bool

	// identityChanges carries one signal per reason to drop the live channel. The
	// value is the reason, not an empty struct, because two different events drop a
	// channel and the log must name the one that happened: a regenerated identity and
	// a repointed Server address both end the channel, and reporting either as the
	// other sends an operator looking for a change that never occurred.
	//
	// It is created by Run and is nil for a dialer that is never run, which is what a
	// test that drives a single connection wants: a nil channel never delivers, so no
	// change can drop the connection under test.
	identityChanges <-chan string

	// identityChangeRequests is the sending end of the same channel, published so a
	// console can ask for a channel drop after it replaces the node id in memory. It
	// is guarded by identityChangeMutex because Run publishes it from the goroutine
	// that starts the dialer while the console reads it from the goroutine that reads
	// commands, and an unsynchronised write there is a data race the race detector
	// reports.
	//
	// It is nil until Run starts, and a nil value makes RequestIdentityChange a no-op:
	// a dialer that is not running has no channel to drop.
	identityChangeRequests chan<- string
	identityChangeMutex    sync.Mutex

	// serverURL is the address the next dial uses. It is a field rather than a read
	// of config.ServerURL because the console can repoint a running Node, and a
	// repoint must reach the dial loop without a restart.
	//
	// It is guarded by serverURLMutex because the console writes it from the
	// goroutine that reads commands while the dial loop reads it from the goroutine
	// that serves the channel. An unsynchronised write there is a data race the race
	// detector reports, which is the same defect identityChangeRequests already
	// needed a mutex for.
	serverURL      string
	serverURLMutex sync.RWMutex
	// liveness holds the connection the liveness goroutine writes pings to. It is
	// nil while no channel is live, and it is replaced by the next handshake, so
	// the goroutine never pings a connection this dialer has abandoned.
	//
	// It is guarded by livenessMutex because the handshake goroutine writes it and
	// the liveness goroutine reads it. An unsynchronised write there is a data
	// race the race detector reports, which is the same class of defect
	// serverURLMutex already guards.
	liveness      *websocket.Conn
	livenessMutex sync.Mutex

	// heartbeatWait and livenessWait override the ping interval and the read bound
	// armed on an established channel. Zero means the package constant. They are
	// fields rather than constants read so a test can exercise the heartbeat
	// without waiting thirty seconds; production never sets them.
	heartbeatWait time.Duration
	livenessWait  time.Duration
}

// NewDialer builds a dialer serving one fixed identity.
//
// A nil logger falls back to the default logger. A nil dispatcher is not substituted,
// because a dialer that cannot dispatch would accept requests and then have no
// answer, and the only safe invented answer is a refusal that the caller cannot
// distinguish from a policy decision.
//
// The identity is wrapped in a holder that nothing replaces, so this constructor
// describes a Node whose identifier cannot change while it runs. The process uses
// NewDialerWithHolder instead, because a Node that can be regenerated must adopt the
// new identifier rather than keep serving the old one.
func NewDialer(config Config, nodeID string, credentials *security.CredentialSet, dispatcher *Dispatcher, logger *slog.Logger) (*Dialer, error) {
	return NewDialerWithHolder(config, NewIdentityHolder(nodeID, credentials), dispatcher, logger)
}

// NewDialerWithHolder builds a dialer that serves whatever identity the holder
// currently carries.
//
// The holder is shared with the dispatcher, so the identifier the dialer announces in
// `hello` and the identifier the dispatcher compares a request against are the same
// value. Two separate holders would let a regeneration be adopted by one and not the
// other, which would leave the Node announcing one identity and checking another.
//
// The two file paths are where the watcher looks for a regenerated identifier and a
// changed credential set. An empty path disables watching that file, which is what a
// test that drives the dialer directly wants.
func NewDialerWithHolder(config Config, holder *IdentityHolder, dispatcher *Dispatcher, logger *slog.Logger) (*Dialer, error) {
	if dispatcher == nil {
		return nil, fmt.Errorf("dispatcher is nil")
	}
	if holder == nil {
		return nil, fmt.Errorf("identity holder is nil")
	}
	if err := security.ValidateNodeID(holder.NodeID()); err != nil {
		return nil, fmt.Errorf("node identity is unusable: %w", err)
	}
	if logger == nil {
		logger = slog.Default()
	}
	// An empty config directory means the caller has no file to watch. IdentityPath("")
	// would return the relative name "identity", which would make the watcher poll
	// whatever directory the process happens to run from, so the paths are left empty
	// instead.
	identityPath := ""
	credentialsPath := ""
	if config.ConfigDir != "" {
		identityPath = IdentityPath(config.ConfigDir)
		credentialsPath = CredentialsPath(config.ConfigDir)
	}
	return &Dialer{
		config:          config,
		serverURL:       config.ServerURL,
		holder:          holder,
		identityPath:    identityPath,
		credentialsPath: credentialsPath,
		dispatcher:      dispatcher,
		logger:          logger,
	}, nil
}

// Run connects and serves until the context is cancelled.
//
// A dropped connection is retried rather than treated as fatal, because a Node is a
// long-lived process on a personal computer: a laptop that sleeps, a network that
// changes and a Server that restarts are ordinary events, and a Node that exited on
// the first one would need a supervisor to do what this loop does.
//
// The context is the only way out. A cancellation during a dial, during the handshake
// or during a session all return promptly, so a shutdown does not wait for a
// reconnect delay to expire.
func (d *Dialer) Run(ctx context.Context) error {
	// The watcher is started here rather than in the constructor, because a dialer
	// that is built and never run must not leave a goroutine polling a file. It stops
	// with the context, so a shutdown leaves nothing behind.
	changes := make(chan string, 1)
	go d.watchIdentity(ctx, changes)
	// The liveness goroutine is started here rather than in the constructor, for the
	// same reason as the watcher: a dialer that is built and never run must not
	// leave a goroutine writing pings. It stops with the context, so a shutdown
	// leaves nothing behind.
	go d.keepChannelAlive(ctx)

	// The sending end is published so a console can ask for a channel drop after it
	// replaces the node id in memory. A stateless Node has no identity file, so the
	// watcher has nothing to poll and this is the only way a regenerated address can
	// reach the dialer.
	d.identityChangeMutex.Lock()
	d.identityChangeRequests = changes
	d.identityChangeMutex.Unlock()
	defer func() {
		d.identityChangeMutex.Lock()
		d.identityChangeRequests = nil
		d.identityChangeMutex.Unlock()
	}()
	// The channel is stored on the dialer so connectOnce keeps its single argument. A
	// test that drives one connection directly leaves the field nil, and a nil channel
	// blocks forever, which is the behaviour such a test wants: no identity change can
	// arrive because no watcher is running.
	d.identityChanges = changes

	for {
		if err := ctx.Err(); err != nil {
			return nil
		}

		// A change that arrived while no channel was live must not drop the channel
		// that is about to be established with the new identity: the reconnect below
		// already dials with the identifier the watcher adopted.
		discardPendingIdentityChange(changes)

		err := d.connectOnce(ctx)
		if err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
			d.logger.Warn("channel ended", "error", err, "retry_in", reconnectDelay)
		}

		select {
		case <-ctx.Done():
			return nil
		case <-time.After(reconnectDelay):
		}
	}
}

// ServerURL returns the address the next dial will use.
//
// It is the value in force, not the value the process started with, so a console that
// repoints the Node and then reports the address reports what the dial loop will
// actually dial. Reading config.ServerURL instead would report the startup value and
// make a successful repoint look like it did nothing.
func (d *Dialer) ServerURL() string {
	d.serverURLMutex.RLock()
	defer d.serverURLMutex.RUnlock()
	return d.serverURL
}

// SetServerURL replaces the address the next dial uses.
//
// The caller validates the value first. This method deliberately does not validate,
// because a second validator here would be a second definition of an acceptable
// address, and the two would eventually disagree about which values are allowed.
//
// It does not drop the live channel. Dropping is a separate act with a separate
// consequence, and a setter that also dropped would make "change the address" and
// "reconnect now" impossible to do independently. The console calls both.
func (d *Dialer) SetServerURL(value string) {
	d.serverURLMutex.Lock()
	d.serverURL = value
	d.serverURLMutex.Unlock()
}

// RequestIdentityChange asks the dialer to drop the live channel.
//
// It exists for the console. A file-backed Node learns about a regenerated address from
// the watcher, which polls the identity file; a stateless Node has no file, so the
// console is the only thing that can tell the dialer its identity changed. Without this
// the Node would keep a channel authenticated under an address it no longer serves.
//
// The request is a no-op when the dialer is not running, because a dialer that is not
// running has no channel to drop. It never blocks: the channel is buffered and a pending
// signal is drained before the next dial, so a request that arrives while the Node is
// disconnected does not drop the channel that is about to be established with the new
// identity.
func (d *Dialer) RequestIdentityChange() {
	d.requestChannelDrop(identityChangeReason)
}

// RequestReconnect asks the dialer to drop the live channel because the Server
// address changed.
//
// It is a separate method from RequestIdentityChange for one reason: the log line. A
// repoint and a regeneration both end the channel, and a single message for both would
// report one as the other. The measured case was a repoint that logged "identity
// changed", which sends an operator looking for a regeneration that never happened.
func (d *Dialer) RequestReconnect() {
	d.requestChannelDrop(serverChangeReason)
}

// requestChannelDrop publishes one reason to the dial loop.
//
// A nil sending end makes it a no-op, because a dialer that is not running has no
// channel to drop. The send is non-blocking: a pending signal is drained before the
// next dial, so a request that arrives while the Node is disconnected does not drop the
// channel that is about to be established.
func (d *Dialer) requestChannelDrop(reason string) {
	d.identityChangeMutex.Lock()
	requests := d.identityChangeRequests
	d.identityChangeMutex.Unlock()

	if requests == nil {
		return
	}
	select {
	case requests <- reason:
	default:
	}
}

// connectOnce dials, performs the handshake and serves one connection.
//
// The handshake is a fixed exchange: the Node sends hello, the Server answers with
// hello_confirm or an error frame. A refusal is returned as ErrHandshakeRefused rather
// than retried immediately, because a wrong tunnel token does not become right by
// trying again, and a tight retry loop against a refusing Server is a denial of
// service the Node inflicts on itself.
func (d *Dialer) connectOnce(ctx context.Context) error {
	conn, err := d.dial(ctx)
	if err != nil {
		return err
	}
	defer func() {
		if err := conn.Close(); err != nil {
			d.logger.Debug("closing the channel reported an error", "error", err)
		}
	}()

	// A cancellation cannot interrupt a blocked websocket read, so the connection is
	// closed when the context ends. Without this the session would observe the
	// cancellation only after the next frame arrived, and a Node with an idle channel
	// would ignore a shutdown indefinitely.
	stopWatcher := context.AfterFunc(ctx, func() {
		if err := conn.Close(); err != nil {
			d.logger.Debug("closing the channel during shutdown reported an error", "error", err)
		}
	})
	defer stopWatcher()

	// A regenerated identifier drops this channel, because the channel was
	// authenticated with a name that no longer exists. The connection is closed rather
	// than the session being told to stop, because a blocked read only ends when the
	// socket does.
	changeCtx, changeReason, stopChangeWatcher := identityChangeContext(ctx, d.identityChanges)
	defer stopChangeWatcher()

	// The identifier is captured before the handshake so the log names the identity
	// this channel was authenticated with. Reading the holder inside the callback would
	// report the newly adopted value instead, which is the one the channel does not
	// have.
	authenticatedID := d.holder.NodeID()
	stopIdentityWatcher := context.AfterFunc(changeCtx, func() {
		// changeCtx is derived from ctx, so it is cancelled both when the identity
		// signal fires and when the session context ends. Only the first is an identity
		// change; a shutdown must not be reported as one, because an operator reading
		// the log would look for a regeneration that never happened.
		//
		// The shutdown branch closes nothing, because the watcher registered on ctx
		// above already closes the connection when the context ends. Closing it here as
		// well would be a second close of the same socket.
		if ctx.Err() != nil {
			return
		}
		// The reason is read here rather than assumed, because two events reach this
		// callback and the log is the only place an operator learns which one happened.
		d.logger.Info("closing the channel",
			"node_id", authenticatedID,
			"reason", changeReason(),
		)
		if err := conn.Close(); err != nil {
			d.logger.Debug("closing the channel after an identity change reported an error", "error", err)
		}
	})
	defer stopIdentityWatcher()

	transport, err := d.handshake(conn)
	if err != nil {
		return err
	}

	d.logger.Info("channel established", "node_id", authenticatedID, "server", d.ServerURL())

	frames, err := NewSocketFrameConn(conn)
	if err != nil {
		return err
	}

	session := NewSession(d.dispatcher, frames, d.logger).WithTransport(transport)
	err = session.Serve(ctx)
	if ctx.Err() != nil {
		// The read failed because this side closed the connection to honour the
		// cancellation, so the error describes the shutdown rather than a fault.
		return nil
	}
	if changeCtx.Err() != nil {
		// The read failed because the identity changed and this side closed the
		// channel. The reconnect dials with the identifier the watcher adopted, so this
		// is a normal transition rather than a fault worth warning about.
		return nil
	}
	return err
}

// dial opens the websocket connection.
//
// The dial is bounded by a timeout derived from the context, so a cancellation during
// the dial returns immediately instead of waiting for the dial timeout.
func (d *Dialer) dial(ctx context.Context) (*websocket.Conn, error) {
	dialCtx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()

	dialer := websocket.Dialer{
		HandshakeTimeout: dialTimeout,
		// The proxy is taken from the environment, because a Node behind a corporate
		// proxy has no other way to reach the Server and the operator has already
		// expressed the proxy in the environment they use for everything else.
		Proxy: http.ProxyFromEnvironment,
	}

	// The address is read once per attempt, so a repoint that lands while the Node is
	// disconnected is used by the next dial rather than the one already in flight.
	serverURL := d.ServerURL()
	conn, response, err := dialer.DialContext(dialCtx, serverURL, nil)
	if err != nil {
		if response != nil {
			return nil, fmt.Errorf("dial %s: %w (status %s)", serverURL, err, response.Status)
		}
		return nil, fmt.Errorf("dial %s: %w", serverURL, err)
	}
	return conn, nil
}

// registrationForHello builds the registration block carried by the hello frame,
// or returns nil when the mode is off.
//
// The block is best-effort by construction: a hostname or an address that cannot be
// read is replaced by the process start time rather than refused, so a container
// without a resolvable hostname still registers. A failure here therefore never
// breaks registration; it only changes what the Server is told about this process.
func (d *Dialer) registrationForHello() *protocol.NodeRegistration {
	if !d.config.RegisterIdentity {
		return nil
	}

	hostname, hostnameObtained := ReadHostname()
	address, addressObtained := ReadAddress()
	registration := BuildRegistration(
		d.holder.NodeID(),
		hostname, hostnameObtained,
		address, addressObtained,
		ProcessStart(),
	)

	wire := protocol.NewNodeRegistration(registration)
	d.logger.Info("registration identity collected",
		"node_id", registration.NodeID,
		"hash", registration.Hash,
		"hostname_source", registration.HostnameSource,
		"address_source", registration.AddressSource,
	)
	return &wire
}

// handshake sends hello and waits for the confirmation, and returns the content
// transport the Server selected.
//
// The tunnel token is written into the hello frame and released with it. It is never
// copied into a field of the dialer, so a reconnect re-reads it from the configuration
// instead of replaying a stored copy.
//
// The returned transport is the Server's answer, not the Node's preference. A Server
// that answers with no transport leaves the Node on the original JSON transport, so an
// older Server keeps working without a protocol change.
func (d *Dialer) handshake(conn *websocket.Conn) (protocol.FileTransportVersion, error) {
	hello := protocol.Hello{
		Version:        protocol.Version,
		NodeID:         d.holder.NodeID(),
		TunnelToken:    []byte(d.config.TunnelToken),
		Operations:     advertisedOperations(),
		Scopes:         d.advertisedScopes(),
		FileTransports: []protocol.FileTransportVersion{protocol.FileTransportBinaryV1},
		Registration:   d.registrationForHello(),
	}

	payload, err := json.Marshal(hello)
	if err != nil {
		return "", fmt.Errorf("encode hello: %w", err)
	}
	frame := protocol.Frame{Type: protocol.FrameHello, Payload: payload}
	encoded, err := json.Marshal(frame)
	if err != nil {
		return "", fmt.Errorf("encode hello frame: %w", err)
	}

	if err := conn.SetWriteDeadline(time.Now().Add(handshakeTimeout)); err != nil {
		return "", fmt.Errorf("set the handshake write deadline: %w", err)
	}
	if err := conn.WriteMessage(websocket.TextMessage, encoded); err != nil {
		return "", fmt.Errorf("write hello: %w", err)
	}

	if err := conn.SetReadDeadline(time.Now().Add(handshakeTimeout)); err != nil {
		return "", fmt.Errorf("set the handshake read deadline: %w", err)
	}
	_, data, err := conn.ReadMessage()
	if err != nil {
		return "", fmt.Errorf("read hello_confirm: %w", err)
	}

	var answer protocol.Frame
	if err := json.Unmarshal(data, &answer); err != nil {
		return "", fmt.Errorf("decode hello_confirm frame: %w", err)
	}

	var selected protocol.FileTransportVersion
	switch answer.Type {
	case protocol.FrameHelloConfirm:
		var confirm protocol.HelloConfirm
		if err := json.Unmarshal(answer.Payload, &confirm); err != nil {
			return "", fmt.Errorf("decode hello_confirm payload: %w", err)
		}
		if confirm.Version != protocol.Version {
			return "", fmt.Errorf("server speaks protocol %q, this node speaks %q", confirm.Version, protocol.Version)
		}
		if err := validateSelectedTransport(confirm.FileTransport); err != nil {
			return "", err
		}
		selected = confirm.FileTransport
		d.logger.Info("handshake accepted",
			"node_id", d.holder.NodeID(),
			"generation", confirm.Generation,
			"file_transport", transportName(selected),
		)
	case protocol.FrameError:
		var refusal protocol.Response
		if err := json.Unmarshal(answer.Payload, &refusal); err != nil {
			return "", fmt.Errorf("%w: unreadable refusal", ErrHandshakeRefused)
		}
		return "", fmt.Errorf("%w: %s", ErrHandshakeRefused, refusal.Code.Name())
	default:
		return "", fmt.Errorf("server answered the handshake with %q", string(answer.Type))
	}

	// The handshake deadlines are cleared so a long-lived channel is not closed by a
	// deadline set for the exchange that has already finished.
	if err := conn.SetReadDeadline(time.Time{}); err != nil {
		return "", fmt.Errorf("clear the handshake read deadline: %w", err)
	}
	if err := conn.SetWriteDeadline(time.Time{}); err != nil {
		return "", fmt.Errorf("clear the handshake write deadline: %w", err)
	}

	// The liveness bound is armed here rather than in the dial loop, because the
	// handshake is the only moment the connection is known to be alive and the
	// session is about to start a read that has no deadline of its own.
	d.armLiveness(conn)
	return selected, nil
}

// validateSelectedTransport refuses a transport this Node did not offer.
//
// The Server selects from the list the Node sent, so a value outside that list is a
// Server that answered a different question. Accepting it would mean encoding content
// in a representation this Node never claimed to support, and the failure would appear
// as unreadable bytes rather than as a refused handshake.
func validateSelectedTransport(selected protocol.FileTransportVersion) error {
	switch selected {
	case "":
		// No transport selected: the original JSON transport, which every version
		// supports.
		return nil
	case protocol.FileTransportBinaryV1:
		return nil
	default:
		return fmt.Errorf("server selected file transport %q, which this node did not offer", string(selected))
	}
}

// transportName renders a transport for a log line, naming the JSON fallback rather
// than printing an empty value a reader would have to interpret.
func transportName(transport protocol.FileTransportVersion) string {
	if transport == "" {
		return "json"
	}
	return string(transport)
}

// advertisedOperations returns the operations this Node can serve.
//
// The list is derived from the protocol rather than from the policy, because it
// describes what the binary implements. What a caller may actually do is decided per
// request by the authority, so advertising an operation here grants nothing.
//
// It is a package-level function rather than a Dialer method because the node's
// detail answer reports the same list, and the two must not drift apart: the hello
// frame and the detail answer describe the same capability set.
func advertisedOperations() []string {
	candidates := []protocol.Operation{
		protocol.OperationFileRead,
		protocol.OperationFileWrite,
		protocol.OperationFileList,
		protocol.OperationFileStat,
		protocol.OperationCommandExec,
	}
	operations := make([]string, 0, len(candidates))
	for _, operation := range candidates {
		if operation.Enabled() {
			operations = append(operations, string(operation))
		}
	}
	return operations
}

// advertisedScopes returns the scope names the policy defines.
//
// The names are informational: the Server does not use them to decide anything,
// because the Node is the only authority for permissions. They exist so an operator
// reading a log can see what a Node offers without asking it.
//
// A dispatcher with no authority advertises nothing rather than panicking. A nil
// authority is a legal dispatcher, because the only safe invented answer is a refusal
// and a nil authority already produces one; a crash during the handshake would instead
// turn a wiring mistake into a Node that cannot connect at all.
func (d *Dialer) advertisedScopes() []string {
	if d.dispatcher == nil || d.dispatcher.authority == nil {
		return nil
	}

	names := d.dispatcher.authority.ScopeNames()
	scopes := make([]string, 0, len(names))
	for _, name := range names {
		scopes = append(scopes, string(name))
	}
	return scopes
}

// armLiveness arms the liveness bound on one established connection.
//
// It is called from the handshake, which is the only moment the connection is known
// to be alive and the session is about to start a read that has no deadline of its
// own. The bound is a read deadline extended by every pong: a peer that stops
// answering pings stops extending it, and the read that is already blocked fails
// with a timeout the dial loop reports and retries.
//
// The connection is published to the liveness goroutine here, so the goroutine never
// pings a connection this dialer has abandoned. A connection that fails to arm is
// reported and left without a bound, because a channel that cannot be proven alive
// is still a channel that works until the middlebox drops it.
func (d *Dialer) armLiveness(conn *websocket.Conn) {
	if conn == nil {
		return
	}

	wait := d.livenessWait
	if wait <= 0 {
		wait = pongWait
	}
	if err := conn.SetReadDeadline(time.Now().Add(wait)); err != nil {
		d.logger.Warn("arming the channel liveness bound failed", "error", err)
		return
	}
	conn.SetPongHandler(func(string) error {
		return conn.SetReadDeadline(time.Now().Add(wait))
	})

	d.livenessMutex.Lock()
	d.liveness = conn
	d.livenessMutex.Unlock()
}

// keepChannelAlive writes a ping to the live channel on a fixed interval.
//
// The ping is a websocket control frame, not a protocol frame: it needs no
// correlation id and the peer answers it with a pong at the transport layer, so the
// session never sees it. The interval is well below the shortest idle timeout a
// deployment is likely to carry, so an idle channel is never the oldest traffic on
// the path and a middlebox does not drop it.
//
// The goroutine stops with the context, so a shutdown leaves nothing behind. A ping
// that fails is reported at debug level and the next tick tries again: the failure
// is the session's to notice, because the read deadline armed with the connection
// ends the channel when the peer is truly gone.
func (d *Dialer) keepChannelAlive(ctx context.Context) {
	interval := d.heartbeatWait
	if interval <= 0 {
		interval = heartbeatInterval
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			d.livenessMutex.Lock()
			conn := d.liveness
			d.livenessMutex.Unlock()

			if conn == nil {
				continue
			}
			if err := conn.SetWriteDeadline(time.Now().Add(pingWriteTimeout)); err != nil {
				d.logger.Debug("setting the ping write deadline failed", "error", err)
				continue
			}
			if err := conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(pingWriteTimeout)); err != nil {
				d.logger.Debug("writing the channel ping failed", "error", err)
			}
		}
	}
}
