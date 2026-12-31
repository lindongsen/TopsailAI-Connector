// This file implements the `node detail` subcommand, which asks the Server what it
// knows about one Node.
//
// The registration half of the answer is what the Server holds from the Node's
// hello. The operations and scopes half is the Node's authority, so the Server
// forwards that question to the Node over the HMAC-authenticated path and the
// caller must supply a node credential for the proof the Server relays.
//
// The subcommand is dispatched before the operation arguments are parsed, because
// the operation parser requires a scope and a path, and a detail query has none of
// those. Parsing first would make `node detail` fail on a missing scope, which is
// the one case where the caller has not yet learned what to supply.
package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"topsailai_connector/internal/security"
)

// nodeDetailCommand is the subcommand name.
const nodeDetailCommand = "node"

// nodeDetailSubcommand is the subcommand's only action.
const nodeDetailSubcommand = "detail"

// nodeDetailOptions is everything one `node detail` invocation needs.
//
// It is a separate type from Options because the two share almost nothing: a detail
// query needs a server, a client credential, a node credential and a node id, and it
// needs none of the operation fields. A shared type would make every field optional
// for one caller and required for the other, which is how a required field stops
// being checked.
type nodeDetailOptions struct {
	ServerURL        string
	ClientCredential security.Credential
	NodeCredential   security.Credential
	NodeID           string
	RequestID        string
	JSON             bool
}

// parseNodeDetailArguments reads the `node detail` command line.
//
// The flag set is a second declaration rather than a reuse of newCLIFlags, because
// the operation flag set registers flags this subcommand must not accept: a scope, a
// path, an offset, a destination and an encryption switch all describe an operation
// and would be silently ignored here. A caller who typed `--scope` on a detail query
// is told it does not apply, rather than left to wonder whether it took effect.
//
// The environment is read through the same lookup the operation path uses, so
// CONNECTOR_CLI_SERVER_URL, CONNECTOR_CLI_CLIENT_CREDENTIAL,
// CONNECTOR_CLI_NODE_CREDENTIAL, CONNECTOR_CLI_NODE_ID and CONNECTOR_CLI_REQUEST_ID
// work here exactly as they do there.
func parseNodeDetailArguments(arguments []string, lookup func(string) string) (nodeDetailOptions, bool, error) {
	set := flag.NewFlagSet(nodeDetailCommand+" "+nodeDetailSubcommand, flag.ContinueOnError)
	set.SetOutput(io.Discard)

	server := set.String("server", "", "Server base URL")
	clientCredential := set.String("client-credential", "", "client credential in key_id.secret form")
	nodeCredential := set.String("node-credential", "", "node credential in key_id.secret form")
	nodeID := set.String("node-id", "", "node id to describe")
	requestID := set.String("request-id", "", "correlation id signed by the client proof")
	jsonOutput := set.Bool("json", false, "print the whole response envelope as JSON")
	// -h, --help, -v and --version are registered rather than left to the parser's
	// built-in behaviour, for the same reason they are registered in newCLIFlags:
	// without a registered "h", flag.Parse returns ErrHelp and prints its own usage,
	// which would bypass the help text this program documents.
	set.Bool("h", false, "print this help and exit 0")
	set.Bool("help", false, "print this help and exit 0")
	set.Bool("v", false, "print the build version and exit 0")
	set.Bool("version", false, "print the build version and exit 0")

	if err := set.Parse(arguments); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nodeDetailOptions{}, false, nil
		}
		return nodeDetailOptions{}, false, fmt.Errorf("%w: %v", ErrUsage, err)
	}

	// An operation-only flag on a detail query is refused rather than ignored. A
	// caller who typed `--scope` here is asking about something this subcommand does
	// not do, and a silent ignore would let a script believe the flag took effect.
	if rest := set.Args(); len(rest) > 0 {
		return nodeDetailOptions{}, false, fmt.Errorf("%w: %s %s takes no argument; got %q", ErrUsage, nodeDetailCommand, nodeDetailSubcommand, strings.Join(rest, " "))
	}

	serverValue := firstNonEmpty(*server, lookup(EnvServerURL))
	credentialValue := firstNonEmpty(*clientCredential, lookup(EnvClientCredential))
	nodeCredentialValue := firstNonEmpty(*nodeCredential, lookup(EnvNodeCredential))
	nodeIDValue := firstNonEmpty(*nodeID, lookup(EnvNodeID))
	requestIDValue := firstNonEmpty(*requestID, lookup(EnvRequestID))

	// The `given` signal is derived from the flag set rather than passed as true, so
	// CONNECTOR_CLI_JSON works here exactly as it does on the operation path. Passing
	// true unconditionally would read the flag as always written and ignore the
	// environment, which is the one rule this program states and must not break in a
	// second command.
	jsonGiven := false
	set.Visit(func(visited *flag.Flag) {
		if visited.Name == "json" {
			jsonGiven = true
		}
	})
	jsonValue, err := firstBool(*jsonOutput, jsonGiven, lookup(EnvJSON), EnvJSON)
	if err != nil {
		return nodeDetailOptions{}, false, err
	}

	if serverValue == "" {
		return nodeDetailOptions{}, false, fmt.Errorf("%w: --server or %s is required", ErrUsage, EnvServerURL)
	}
	if credentialValue == "" {
		return nodeDetailOptions{}, false, fmt.Errorf("%w: --client-credential or %s is required", ErrUsage, EnvClientCredential)
	}
	if nodeCredentialValue == "" {
		return nodeDetailOptions{}, false, fmt.Errorf("%w: --node-credential or %s is required", ErrUsage, EnvNodeCredential)
	}
	if nodeIDValue == "" {
		return nodeDetailOptions{}, false, fmt.Errorf("%w: --node-id or %s is required", ErrUsage, EnvNodeID)
	}

	parsed, err := security.ParseCredential(credentialValue)
	if err != nil {
		return nodeDetailOptions{}, false, fmt.Errorf("%w: --client-credential %v", ErrUsage, err)
	}
	nodeParsed, err := security.ParseCredential(nodeCredentialValue)
	if err != nil {
		return nodeDetailOptions{}, false, fmt.Errorf("%w: --node-credential %v", ErrUsage, err)
	}

	return nodeDetailOptions{
		ServerURL:        serverValue,
		ClientCredential: parsed,
		NodeCredential:   nodeParsed,
		NodeID:           nodeIDValue,
		RequestID:        requestIDValue,
		JSON:             jsonValue,
	}, true, nil
}

// isNodeDetailCommand reports whether the command line is a `node detail` request.
//
// Only the first positional word is examined, and it is examined before any flag is
// parsed, because the flag set of this subcommand refuses the operation flags and
// would otherwise turn `node detail --scope x` into a usage error about an unknown
// flag rather than about a flag that does not apply.
func isNodeDetailCommand(arguments []string) bool {
	for _, argument := range arguments {
		if strings.HasPrefix(argument, "-") {
			// A flag before the subcommand is not this subcommand. The operation
			// form puts flags after the operation name, so a leading flag means the
			// caller is not using the subcommand form.
			return false
		}
		break
	}
	if len(arguments) < 2 {
		return false
	}
	return arguments[0] == nodeDetailCommand && arguments[1] == nodeDetailSubcommand
}

// runNodeDetail performs one `node detail` query and prints the answer.
//
// The exit status follows the same rule as the operation path: 2 for a request the
// CLI refused to build, 1 for a request that ran and failed, 0 for success. A
// refusal that arrived as an envelope is reported with its code and message on
// stderr, so a script can tell "the node is offline" from "the credential was
// rejected" without parsing a status code.
func runNodeDetail(program string, arguments []string, lookup func(string) string, stdout, stderr io.Writer) int {
	options, handled, err := parseNodeDetailArguments(arguments[2:], lookup)
	if err != nil {
		fmt.Fprintf(stderr, "%s: %v\n", program, err)
		return 2
	}
	if !handled {
		// The command line asked for help. The subcommand help is printed rather than
		// the operation help, because the two describe different requests.
		fmt.Fprint(stdout, nodeDetailHelpText(program))
		return 0
	}

	client := &Client{}
	envelope, err := client.SendNodeDetail(options.ClientCredential, options.NodeCredential, options.ServerURL, options.NodeID, options.RequestID)
	if err != nil {
		fmt.Fprintf(stderr, "%s: %v\n", program, err)
		if errors.Is(err, ErrUsage) {
			return 2
		}
		return 1
	}

	if !envelope.Succeeded() {
		fmt.Fprintf(stderr, "%s: %s: %s\n", program, envelope.Code.Name(), envelope.Message)
		return 1
	}

	if options.JSON {
		// --json keeps the envelope, because that flag asks for the envelope. The
		// payload is re-emitted inside it rather than replaced, so the caller still
		// receives the code, the request id and the timestamp.
		fmt.Fprintln(stdout, string(envelope.Data))
		return 0
	}

	detail, err := DecodeNodeDetail(envelope)
	if err != nil {
		fmt.Fprintf(stderr, "%s: %v\n", program, err)
		return 1
	}
	fmt.Fprint(stdout, formatNodeDetail(detail))
	return 0
}

// formatNodeDetail renders one detail as the human-readable block.
//
// The rendering is key and value on separate lines rather than a table, because the
// values include a hostname and an address whose length is not bounded by anything
// this program controls, and a fixed-column table would wrap them unpredictably.
//
// A field the Node did not report is printed as `-` rather than omitted, so the
// output has the same shape every time and a script can read a fixed set of lines.
func formatNodeDetail(detail NodeDetail) string {
	var builder strings.Builder
	writeDetailField(&builder, "node_id", detail.NodeID)
	writeDetailField(&builder, "hash", detail.Hash)
	writeDetailField(&builder, "hostname", detail.Hostname)
	writeDetailField(&builder, "hostname_source", detail.HostnameSource)
	writeDetailField(&builder, "address", detail.Address)
	writeDetailField(&builder, "address_source", detail.AddressSource)
	writeDetailField(&builder, "started_at_ms", fmt.Sprintf("%d", detail.StartedAtMS))
	writeDetailField(&builder, "connected_since_ms", fmt.Sprintf("%d", detail.ConnectedSince))
	writeDetailField(&builder, "generation", fmt.Sprintf("%d", detail.Generation))
	writeDetailField(&builder, "node_state", detail.NodeState)
	writeDetailField(&builder, "operations", strings.Join(detail.Operations, " "))
	writeDetailField(&builder, "scopes", strings.Join(detail.Scopes, " "))
	return builder.String()
}

// writeDetailField writes one key and value, substituting `-` for an empty value.
func writeDetailField(builder *strings.Builder, key, value string) {
	if value == "" {
		value = "-"
	}
	fmt.Fprintf(builder, "%-20s %s\n", key, value)
}

// nodeDetailHelpText is the help for the `node detail` subcommand.
func nodeDetailHelpText(program string) string {
	return fmt.Sprintf(`usage: %s %s %s [FLAGS]

Ask the Server what it knows about one Node. The registration half of the answer
is what the Server holds from the Node's hello. The operations and scopes half is
the Node's authority, so the Server forwards that question to the Node over the
HMAC-authenticated path and the Node must be reachable and must accept the node
credential.

FLAGS
  --server URL              Server base URL, or %s
  --client-credential CRED  client credential in key_id.secret form, or %s
  --node-credential CRED    node credential in key_id.secret form, or %s
  --node-id ID              node id to describe, or %s
  --request-id ID           correlation id signed by the client proof, or %s
  --json                    print the whole response envelope as JSON
  -h, --help                print this help and exit 0
  -v, --version             print the build version and exit 0

Both credentials are needed. The client proof authenticates the caller to the
Server; the node proof authenticates the Server's forwarded question to the Node,
because the operations and scopes half is the Node's authority. --scope, --path,
--offset, --length, --arg, -o, --force and --encrypt do not apply here and are
refused rather than ignored.

EXIT STATUS
  0  the detail was printed
  1  the request ran and the Server or the Node refused it, or the answer could
     not be read
  2  the command line was refused before anything was sent

`, program, nodeDetailCommand, nodeDetailSubcommand, EnvServerURL, EnvClientCredential, EnvNodeCredential, EnvNodeID, EnvRequestID)
}
