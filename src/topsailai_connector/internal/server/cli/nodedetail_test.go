package cli

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"topsailai_connector/internal/security"
)

// detailEnvelope is a well-formed success answer for a node detail query.
const detailEnvelope = `{"code":0,"message":"success","data":{"node_id":"` + "node_ysj64hfylk2ke3aui65fygln2e" + `","hash":"hash_0123456789abcdef","hostname":"build-01","hostname_source":"host","address":"192.0.2.10","address_source":"address","started_at_ms":1700000000000,"connected_since_ms":1700000001000,"generation":1,"node_state":"answered","operations":["file.list"],"scopes":["project"]},"request_id":"req_1","timestamp":1700000002000}`

// unavailableDetailEnvelope is the answer for a Node that does not implement
// node.detail: the registration half is filled and the node-sourced half is absent.
const unavailableDetailEnvelope = `{"code":0,"message":"success","data":{"node_id":"` + "node_ysj64hfylk2ke3aui65fygln2e" + `","hostname":"build-01","hostname_source":"host","address":"192.0.2.10","address_source":"address","started_at_ms":1700000000000,"connected_since_ms":1700000001000,"generation":1,"node_state":"unavailable"},"request_id":"req_1","timestamp":1700000002000}`

// TestIsNodeDetailCommandRecognisesTheSubcommand checks the dispatch predicate.
//
// The predicate is consulted before any flag is parsed, so a false negative would
// send a detail query down the operation path, where it would fail on a missing
// scope. A false positive would send an operation down the detail path, where it
// would lose its scope and its node credential.
func TestIsNodeDetailCommandRecognisesTheSubcommand(t *testing.T) {
	for _, want := range []struct {
		name      string
		arguments []string
		expected  bool
	}{
		{name: "the subcommand alone", arguments: []string{"node", "detail"}, expected: true},
		{name: "the subcommand with flags", arguments: []string{"node", "detail", "--server", "http://192.0.2.10:8743"}, expected: true},
		{name: "a leading flag is not the subcommand", arguments: []string{"--server", "http://192.0.2.10:8743", "node", "detail"}, expected: false},
		{name: "an operation is not the subcommand", arguments: []string{"file.list"}, expected: false},
		{name: "the subcommand without an action", arguments: []string{"node"}, expected: false},
		{name: "an unknown action", arguments: []string{"node", "list"}, expected: false},
		{name: "no arguments", arguments: nil, expected: false},
	} {
		t.Run(want.name, func(t *testing.T) {
			if got := isNodeDetailCommand(want.arguments); got != want.expected {
				t.Errorf("isNodeDetailCommand(%q) = %v, want %v", want.arguments, got, want.expected)
			}
		})
	}
}

// TestParseNodeDetailArgumentsReadsTheFlags checks the flag and environment merge.
//
// The environment is read through the same lookup the operation path uses, so a
// caller who configured CONNECTOR_CLI_SERVER_URL once does not have to repeat it on
// every subcommand.
func TestParseNodeDetailArgumentsReadsTheFlags(t *testing.T) {
	lookup := func(name string) string {
		if name == EnvServerURL {
			return "http://192.0.2.10:8743"
		}
		return ""
	}

	options, handled, err := parseNodeDetailArguments(
		[]string{
			"--client-credential", "operator.client-secret-0123456789abcdefghij",
			"--node-credential", "node_ysj64hfylk2ke3aui65fygln2e.node-secret-0123456789abcdefghij",
			"--node-id", "node_ysj64hfylk2ke3aui65fygln2e",
		},
		lookup,
	)
	if err != nil {
		t.Fatalf("parseNodeDetailArguments: %v", err)
	}
	if !handled {
		t.Fatal("parseNodeDetailArguments reported the command line as a help request")
	}
	if options.ServerURL != "http://192.0.2.10:8743" {
		t.Errorf("ServerURL = %q, want the environment value", options.ServerURL)
	}
	if options.ClientCredential.KeyID != "operator" {
		t.Errorf("ClientCredential.KeyID = %q, want operator", options.ClientCredential.KeyID)
	}
	if options.NodeCredential.KeyID != "node_ysj64hfylk2ke3aui65fygln2e" {
		t.Errorf("NodeCredential.KeyID = %q, want the node id", options.NodeCredential.KeyID)
	}
	if options.NodeID != "node_ysj64hfylk2ke3aui65fygln2e" {
		t.Errorf("NodeID = %q", options.NodeID)
	}
}

// TestParseNodeDetailArgumentsRefusesAMissingNodeID checks the required fields.
//
// A detail query with no node id would ask the Server about nothing, and the
// refusal must name the flag so the caller knows what to supply.
func TestParseNodeDetailArgumentsRefusesAMissingNodeID(t *testing.T) {
	_, _, err := parseNodeDetailArguments(
		[]string{
			"--server", "http://192.0.2.10:8743",
			"--client-credential", "operator.client-secret-0123456789abcdefghij",
			"--node-credential", "node_ysj64hfylk2ke3aui65fygln2e.node-secret-0123456789abcdefghij",
		},
		func(string) string { return "" },
	)
	if err == nil {
		t.Fatal("parseNodeDetailArguments accepted a command line with no node id")
	}
	if !strings.Contains(err.Error(), "--node-id") {
		t.Errorf("error does not name --node-id: %v", err)
	}
}

// TestParseNodeDetailArgumentsRefusesAMissingNodeCredential checks that the node
// credential is required.
//
// The operations and scopes half of the answer is the Node's authority, so the
// Server forwards the question to the Node over the HMAC-authenticated path. A
// detail query with no node credential could not carry the node proof that path
// requires, so the command line is refused before anything is sent.
func TestParseNodeDetailArgumentsRefusesAMissingNodeCredential(t *testing.T) {
	_, _, err := parseNodeDetailArguments(
		[]string{
			"--server", "http://192.0.2.10:8743",
			"--client-credential", "operator.client-secret-0123456789abcdefghij",
			"--node-id", "node_ysj64hfylk2ke3aui65fygln2e",
		},
		func(string) string { return "" },
	)
	if err == nil {
		t.Fatal("parseNodeDetailArguments accepted a command line with no node credential")
	}
	if !strings.Contains(err.Error(), "--node-credential") {
		t.Errorf("error does not name --node-credential: %v", err)
	}
}

// TestParseNodeDetailArgumentsRefusesAnOperationFlag checks that an operation-only
// flag is refused rather than ignored.
//
// A caller who typed --scope on a detail query is asking about something this
// subcommand does not do. A silent ignore would let a script believe the flag took
// effect, and the flag set does not register it, so the parser reports it as an
// unknown flag rather than as a flag that does not apply.
func TestParseNodeDetailArgumentsRefusesAnOperationFlag(t *testing.T) {
	_, _, err := parseNodeDetailArguments(
		[]string{
			"--server", "http://192.0.2.10:8743",
			"--client-credential", "operator.client-secret-0123456789abcdefghij",
			"--node-credential", "node_ysj64hfylk2ke3aui65fygln2e.node-secret-0123456789abcdefghij",
			"--node-id", "node_ysj64hfylk2ke3aui65fygln2e",
			"--scope", "project",
		},
		func(string) string { return "" },
	)
	if err == nil {
		t.Fatal("parseNodeDetailArguments accepted --scope on a detail query")
	}
	if !strings.Contains(err.Error(), "scope") {
		t.Errorf("error does not name the flag: %v", err)
	}
}

// TestParseNodeDetailArgumentsRefusesAPositionalArgument checks that a stray word is
// refused rather than read as part of the query.
func TestParseNodeDetailArgumentsRefusesAPositionalArgument(t *testing.T) {
	_, _, err := parseNodeDetailArguments(
		[]string{
			"--server", "http://192.0.2.10:8743",
			"--client-credential", "operator.client-secret-0123456789abcdefghij",
			"--node-credential", "node_ysj64hfylk2ke3aui65fygln2e.node-secret-0123456789abcdefghij",
			"--node-id", "node_ysj64hfylk2ke3aui65fygln2e",
			"extra",
		},
		func(string) string { return "" },
	)
	if err == nil {
		t.Fatal("parseNodeDetailArguments accepted a positional argument")
	}
}

// TestSendNodeDetailSignsAGetWithBothProofs checks the request shape.
//
// The operations and scopes half of the answer is the Node's authority, so the
// request carries a node proof for the `node.detail` operation in addition to the
// client proof. The client proof binds the node proof header, so a request that
// carried only one of them would be refused.
func TestSendNodeDetailSignsAGetWithBothProofs(t *testing.T) {
	server, recorded := newRecordingServer(t, http.StatusOK, detailEnvelope)

	client := &Client{}
	envelope, err := client.SendNodeDetail(testClientCredential(), testNodeCredential(), server.URL, "node_ysj64hfylk2ke3aui65fygln2e", "req_1")
	if err != nil {
		t.Fatalf("SendNodeDetail: %v", err)
	}
	if !envelope.Succeeded() {
		t.Fatalf("envelope code = %s, want success", envelope.Code.Name())
	}

	if len(*recorded) != 1 {
		t.Fatalf("server received %d requests, want 1", len(*recorded))
	}
	received := (*recorded)[0]
	if received.method != http.MethodGet {
		t.Errorf("method = %s, want GET", received.method)
	}
	if want := "/v1/nodes/node_ysj64hfylk2ke3aui65fygln2e/detail"; received.path != want {
		t.Errorf("path = %q, want %q", received.path, want)
	}
	if len(received.body) != 0 {
		t.Errorf("body = %q, want empty", received.body)
	}
	if received.header.Get(security.NodeAuthHeader) == "" {
		t.Error("node proof header is empty")
	}
	if received.header.Get(security.ClientAuthHeader) == "" {
		t.Error("client proof header is empty")
	}
	if received.header.Get(security.RequestIDHeader) != "req_1" {
		t.Errorf("request id header = %q, want req_1", received.header.Get(security.RequestIDHeader))
	}
}

// TestSendNodeDetailRefusesAMalformedCredential checks the local refusal.
//
// A copy-paste error must surface locally instead of as a confusing authentication
// failure reported by the Server, and nothing must be sent.
func TestSendNodeDetailRefusesAMalformedCredential(t *testing.T) {
	server, recorded := newRecordingServer(t, http.StatusOK, detailEnvelope)

	client := &Client{}
	_, err := client.SendNodeDetail(security.Credential{KeyID: "operator", Secret: "short"}, testNodeCredential(), server.URL, "node_ysj64hfylk2ke3aui65fygln2e", "req_1")
	if err == nil {
		t.Fatal("SendNodeDetail accepted a malformed credential")
	}
	if len(*recorded) != 0 {
		t.Errorf("server received %d requests, want 0", len(*recorded))
	}
}

// TestSendNodeDetailRefusesAMalformedNodeCredential checks that a malformed node
// credential is refused locally too.
func TestSendNodeDetailRefusesAMalformedNodeCredential(t *testing.T) {
	server, recorded := newRecordingServer(t, http.StatusOK, detailEnvelope)

	client := &Client{}
	_, err := client.SendNodeDetail(testClientCredential(), security.Credential{KeyID: "node_ysj64hfylk2ke3aui65fygln2e", Secret: "short"}, server.URL, "node_ysj64hfylk2ke3aui65fygln2e", "req_1")
	if err == nil {
		t.Fatal("SendNodeDetail accepted a malformed node credential")
	}
	if len(*recorded) != 0 {
		t.Errorf("server received %d requests, want 0", len(*recorded))
	}
}

// TestSendNodeDetailRefusesAMalformedNodeID checks that a node id which could address
// a different endpoint is refused before anything is sent.
func TestSendNodeDetailRefusesAMalformedNodeID(t *testing.T) {
	server, recorded := newRecordingServer(t, http.StatusOK, detailEnvelope)

	client := &Client{}
	_, err := client.SendNodeDetail(testClientCredential(), testNodeCredential(), server.URL, "../other", "req_1")
	if err == nil {
		t.Fatal("SendNodeDetail accepted a malformed node id")
	}
	if len(*recorded) != 0 {
		t.Errorf("server received %d requests, want 0", len(*recorded))
	}
}

// TestDecodeNodeDetailReadsThePayload checks the payload decoding.
func TestDecodeNodeDetailReadsThePayload(t *testing.T) {
	server, _ := newRecordingServer(t, http.StatusOK, detailEnvelope)

	client := &Client{}
	envelope, err := client.SendNodeDetail(testClientCredential(), testNodeCredential(), server.URL, "node_ysj64hfylk2ke3aui65fygln2e", "req_1")
	if err != nil {
		t.Fatalf("SendNodeDetail: %v", err)
	}
	detail, err := DecodeNodeDetail(envelope)
	if err != nil {
		t.Fatalf("DecodeNodeDetail: %v", err)
	}
	if detail.NodeID != "node_ysj64hfylk2ke3aui65fygln2e" {
		t.Errorf("NodeID = %q", detail.NodeID)
	}
	if detail.Hash != "hash_0123456789abcdef" {
		t.Errorf("Hash = %q", detail.Hash)
	}
	if detail.Hostname != "build-01" {
		t.Errorf("Hostname = %q", detail.Hostname)
	}
	if detail.StartedAtMS != 1700000000000 {
		t.Errorf("StartedAtMS = %d", detail.StartedAtMS)
	}
	if len(detail.Scopes) != 1 || detail.Scopes[0] != "project" {
		t.Errorf("Scopes = %v", detail.Scopes)
	}
}

// TestDecodeNodeDetailRefusesAnEmptyPayload checks that a success envelope with no
// payload is reported rather than read as an empty detail.
func TestDecodeNodeDetailRefusesAnEmptyPayload(t *testing.T) {
	_, err := DecodeNodeDetail(Envelope{Data: json.RawMessage(nil)})
	if err == nil {
		t.Fatal("DecodeNodeDetail accepted an envelope with no payload")
	}
}

// TestRunNodeDetailPrintsTheDetail checks the end-to-end command path.
func TestRunNodeDetailPrintsTheDetail(t *testing.T) {
	server, _ := newRecordingServer(t, http.StatusOK, detailEnvelope)

	var stdout, stderr bytes.Buffer
	status := RunAs("connector-cli", []string{
		"node", "detail",
		"--server", server.URL,
		"--client-credential", "operator.client-secret-0123456789abcdefghij",
		"--node-credential", "node_ysj64hfylk2ke3aui65fygln2e.node-secret-0123456789abcdefghij",
		"--node-id", "node_ysj64hfylk2ke3aui65fygln2e",
	}, func(string) string { return "" }, &stdout, &stderr)

	if status != 0 {
		t.Fatalf("status = %d, want 0; stderr = %s", status, stderr.String())
	}
	for _, want := range []string{"node_ysj64hfylk2ke3aui65fygln2e", "hash_0123456789abcdef", "build-01", "192.0.2.10"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("stdout does not contain %q: %s", want, stdout.String())
		}
	}
}

// TestRunNodeDetailPrintsAnUnavailableNodeHalf checks the answer for a Node that
// does not implement node.detail.
//
// The registration half is printed and the node-sourced half is reported as
// unavailable, so an operator can tell an old Node from a Node with nothing to
// report. The command still exits 0, because the Server answered the detail.
func TestRunNodeDetailPrintsAnUnavailableNodeHalf(t *testing.T) {
	server, _ := newRecordingServer(t, http.StatusOK, unavailableDetailEnvelope)

	var stdout, stderr bytes.Buffer
	status := RunAs("connector-cli", []string{
		"node", "detail",
		"--server", server.URL,
		"--client-credential", "operator.client-secret-0123456789abcdefghij",
		"--node-credential", "node_ysj64hfylk2ke3aui65fygln2e.node-secret-0123456789abcdefghij",
		"--node-id", "node_ysj64hfylk2ke3aui65fygln2e",
	}, func(string) string { return "" }, &stdout, &stderr)

	if status != 0 {
		t.Fatalf("status = %d, want 0; stderr = %s", status, stderr.String())
	}
	if !strings.Contains(stdout.String(), "unavailable") {
		t.Errorf("stdout does not report the node-sourced half as unavailable: %s", stdout.String())
	}
	if !strings.Contains(stdout.String(), "build-01") {
		t.Errorf("stdout does not print the registration half: %s", stdout.String())
	}
}

// TestRunNodeDetailReportsARefusal checks that a refusal exits 1 and names the code.
func TestRunNodeDetailReportsARefusal(t *testing.T) {
	refusal := `{"code":1004,"message":"no live connection for that node id","data":null,"request_id":"req_1","timestamp":1700000002000}`
	server, _ := newRecordingServer(t, http.StatusOK, refusal)

	var stdout, stderr bytes.Buffer
	status := RunAs("connector-cli", []string{
		"node", "detail",
		"--server", server.URL,
		"--client-credential", "operator.client-secret-0123456789abcdefghij",
		"--node-credential", "node_ysj64hfylk2ke3aui65fygln2e.node-secret-0123456789abcdefghij",
		"--node-id", "node_ysj64hfylk2ke3aui65fygln2e",
	}, func(string) string { return "" }, &stdout, &stderr)

	if status != 1 {
		t.Fatalf("status = %d, want 1", status)
	}
	if !strings.Contains(stderr.String(), "node_timeout") {
		t.Errorf("stderr does not name the code: %s", stderr.String())
	}
	if stdout.Len() != 0 {
		t.Errorf("stdout is not empty: %s", stdout.String())
	}
}

// TestRunNodeDetailRefusesAMissingNodeID checks the usage exit status.
func TestRunNodeDetailRefusesAMissingNodeID(t *testing.T) {
	var stdout, stderr bytes.Buffer
	status := RunAs("connector-cli", []string{
		"node", "detail",
		"--server", "http://192.0.2.10:8743",
		"--client-credential", "operator.client-secret-0123456789abcdefghij",
		"--node-credential", "node_ysj64hfylk2ke3aui65fygln2e.node-secret-0123456789abcdefghij",
	}, func(string) string { return "" }, &stdout, &stderr)

	if status != 2 {
		t.Fatalf("status = %d, want 2", status)
	}
}

// TestRunNodeDetailRefusesAMissingNodeCredential checks the usage exit status when
// the node credential is absent.
func TestRunNodeDetailRefusesAMissingNodeCredential(t *testing.T) {
	var stdout, stderr bytes.Buffer
	status := RunAs("connector-cli", []string{
		"node", "detail",
		"--server", "http://192.0.2.10:8743",
		"--client-credential", "operator.client-secret-0123456789abcdefghij",
		"--node-id", "node_ysj64hfylk2ke3aui65fygln2e",
	}, func(string) string { return "" }, &stdout, &stderr)

	if status != 2 {
		t.Fatalf("status = %d, want 2", status)
	}
	if !strings.Contains(stderr.String(), "--node-credential") {
		t.Errorf("stderr does not name --node-credential: %s", stderr.String())
	}
}

// TestRunNodeDetailPrintsSubcommandHelp checks that the subcommand help is reachable.
func TestRunNodeDetailPrintsSubcommandHelp(t *testing.T) {
	var stdout, stderr bytes.Buffer
	status := RunAs("connector-cli", []string{"node", "detail", "--help"}, func(string) string { return "" }, &stdout, &stderr)

	if status != 0 {
		t.Fatalf("status = %d, want 0; stderr = %s", status, stderr.String())
	}
	if !strings.Contains(stdout.String(), "node detail") {
		t.Errorf("help does not name the subcommand: %s", stdout.String())
	}
}

// TestFormatNodeDetailSubstitutesADashForAnEmptyValue checks the rendering rule.
//
// A field the Node did not report is printed as `-` rather than omitted, so the
// output has the same shape every time and a script can read a fixed set of lines.
func TestFormatNodeDetailSubstitutesADashForAnEmptyValue(t *testing.T) {
	rendered := formatNodeDetail(NodeDetail{NodeID: "node_ysj64hfylk2ke3aui65fygln2e"})

	if !strings.Contains(rendered, "hash") || !strings.Contains(rendered, "-") {
		t.Errorf("rendered output does not substitute a dash: %s", rendered)
	}
	for _, line := range strings.Split(strings.TrimSpace(rendered), "\n") {
		if !strings.Contains(line, " ") {
			t.Errorf("line %q has no value column", line)
		}
	}
}

// TestNodeDetailHelpNamesTheEnvironmentVariables checks that the subcommand help
// names every environment variable it reads.
//
// The help is the only place a caller learns that CONNECTOR_CLI_SERVER_URL works
// here, so a help text that omitted one would leave a configured caller unable to
// discover why the variable was ignored.
func TestNodeDetailHelpNamesTheEnvironmentVariables(t *testing.T) {
	help := nodeDetailHelpText("connector-cli")
	for _, want := range []string{EnvServerURL, EnvClientCredential, EnvNodeCredential, EnvNodeID, EnvRequestID} {
		if !strings.Contains(help, want) {
			t.Errorf("help does not name %q", want)
		}
	}
}

// TestMainHelpNamesTheSubcommand checks that the main help documents the subcommand.
//
// A subcommand that the main help does not name is a subcommand an operator cannot
// discover, and the main help is the only document they read first.
func TestMainHelpNamesTheSubcommand(t *testing.T) {
	help := helpText("connector-cli")
	if !strings.Contains(help, "node detail") {
		t.Error("main help does not name the node detail subcommand")
	}
}
