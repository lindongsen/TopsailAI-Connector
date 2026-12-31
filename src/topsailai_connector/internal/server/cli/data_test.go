package cli

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"topsailai_connector/internal/protocol"
	"topsailai_connector/internal/security"
)

// TestValidateDataForOperationRefusesAWriteWithoutAPayload proves the first half of
// the rule: a write with no payload is refused before a request is signed, because
// the Node would otherwise truncate a file the caller meant to fill.
func TestValidateDataForOperationRefusesAWriteWithoutAPayload(t *testing.T) {
	err := validateDataForOperation(protocol.OperationFileWrite, nil, false)
	if err == nil {
		t.Fatal("validateDataForOperation(file.write, nil, false) = nil, want a refusal")
	}
	if !errors.Is(err, ErrUsage) {
		t.Fatalf("error does not wrap ErrUsage: %v", err)
	}
	if !strings.Contains(err.Error(), "--data") {
		t.Fatalf("message does not name the flag the caller must add: %q", err.Error())
	}
}

// TestValidateDataForOperationAcceptsAWriteWithAPayload proves the accepted case, so
// the refusal above is not a function that refuses everything.
func TestValidateDataForOperationAcceptsAWriteWithAPayload(t *testing.T) {
	if err := validateDataForOperation(protocol.OperationFileWrite, []byte("hello"), true); err != nil {
		t.Fatalf("validateDataForOperation(file.write, hello, true) = %v, want nil", err)
	}
}

// TestValidateDataForOperationAcceptsAZeroByteWrite proves that an empty payload is
// a real payload: `--data ""` asks to replace the file with zero bytes, which is how
// a caller truncates a file.
func TestValidateDataForOperationAcceptsAZeroByteWrite(t *testing.T) {
	if err := validateDataForOperation(protocol.OperationFileWrite, []byte{}, true); err != nil {
		t.Fatalf("validateDataForOperation(file.write, empty, true) = %v, want nil", err)
	}
}

// TestValidateDataForOperationRefusesAPayloadOverTheCap proves the cap is enforced
// locally, so an oversized payload is refused before a request is signed and sent.
func TestValidateDataForOperationRefusesAPayloadOverTheCap(t *testing.T) {
	oversized := make([]byte, protocol.MaxWriteBytes+1)
	err := validateDataForOperation(protocol.OperationFileWrite, oversized, true)
	if err == nil {
		t.Fatal("validateDataForOperation(oversized) = nil, want a refusal")
	}
	if !errors.Is(err, ErrUsage) {
		t.Fatalf("error does not wrap ErrUsage: %v", err)
	}
	if !strings.Contains(err.Error(), "at most") {
		t.Fatalf("message does not state the cap: %q", err.Error())
	}
}

// TestValidateDataForOperationRefusesDataOnAnotherOperation proves the second half:
// a payload on any other operation is a caller who believes a field is in effect
// when the Node would refuse it.
func TestValidateDataForOperationRefusesDataOnAnotherOperation(t *testing.T) {
	for _, operation := range []protocol.Operation{
		protocol.OperationFileRead,
		protocol.OperationFileList,
		protocol.OperationFileStat,
		protocol.OperationCommandExec,
	} {
		t.Run(string(operation), func(t *testing.T) {
			err := validateDataForOperation(operation, []byte("payload"), true)
			if err == nil {
				t.Fatalf("validateDataForOperation(%s, payload, true) = nil, want a refusal", operation)
			}
			if !errors.Is(err, ErrUsage) {
				t.Fatalf("error does not wrap ErrUsage: %v", err)
			}
			if !strings.Contains(err.Error(), string(operation)) {
				t.Fatalf("message does not name the operation: %q", err.Error())
			}
		})
	}
}

// TestValidateDataForOperationAcceptsAReadWithoutData proves the read path is
// unchanged, so the refusal above is not a function that refuses every read.
func TestValidateDataForOperationAcceptsAReadWithoutData(t *testing.T) {
	if err := validateDataForOperation(protocol.OperationFileRead, nil, false); err != nil {
		t.Fatalf("validateDataForOperation(file.read, nil, false) = %v, want nil", err)
	}
}

// TestDataFlagDistinguishesAbsentFromEmpty proves the flag records the difference
// between "not written" and "written as the empty string", which is the whole reason
// it is a flag.Value rather than a plain string.
func TestDataFlagDistinguishesAbsentFromEmpty(t *testing.T) {
	var absent dataFlag
	if absent.set {
		t.Fatal("set = true on a flag that was never written, want false")
	}

	var empty dataFlag
	if err := empty.Set(""); err != nil {
		t.Fatalf("Set(\"\") = %v, want nil", err)
	}
	if !empty.set {
		t.Fatal("set = false after Set(\"\"), want true")
	}
	if len(empty.value) != 0 {
		t.Fatalf("value = %q, want zero bytes", empty.value)
	}
}

// TestDataFlagRefusesASecondPayload proves a second --data is refused rather than
// appended, because a payload is one value and two occurrences would leave the
// caller unsure which one was sent.
func TestDataFlagRefusesASecondPayload(t *testing.T) {
	var flag dataFlag
	if err := flag.Set("first"); err != nil {
		t.Fatalf("first Set() = %v, want nil", err)
	}
	if err := flag.Set("second"); err == nil {
		t.Fatal("second Set() = nil, want a refusal")
	}
	if string(flag.value) != "first" {
		t.Fatalf("value = %q, want the first payload kept", flag.value)
	}
}

// TestDataFlagStringNeverPrintsThePayload proves the display form reports the length
// and never the content, because a flag error that echoed the payload would write the
// content of a file into a terminal scrollback or a log.
func TestDataFlagStringNeverPrintsThePayload(t *testing.T) {
	var flag dataFlag
	if err := flag.Set("a secret payload"); err != nil {
		t.Fatalf("Set() = %v, want nil", err)
	}
	got := flag.String()
	if strings.Contains(got, "secret") {
		t.Fatalf("String() = %q, want no payload content", got)
	}
	if !strings.Contains(got, "bytes") {
		t.Fatalf("String() = %q, want the byte count", got)
	}
}

// TestDataFlagStringOnANilReceiver proves the display form does not panic, because
// the flag package calls String on a zero value while building its error messages.
func TestDataFlagStringOnANilReceiver(t *testing.T) {
	var flag *dataFlag
	if got := flag.String(); got != "" {
		t.Fatalf("String() on a nil receiver = %q, want empty", got)
	}
}

// writeArguments returns a write invocation that passes every local check.
//
// The operation name is last because Go's flag package stops parsing at the first
// positional argument, so a flag written after it becomes a positional argument.
func writeArguments(t *testing.T, extra ...string) []string {
	t.Helper()
	arguments := []string{
		"--client-credential", testClientCredential().String(),
		"--node-credential", testNodeCredential().String(),
		"--node-id", testNodeID(t),
		"--scope", "project",
		"--path", "notes.md",
	}
	arguments = append(arguments, extra...)
	return append(arguments, "file.write")
}

// writeEnvironment supplies the Server URL the parse tests need, so the flag surface
// stays exactly what an operator types.
func writeEnvironment() func(string) string {
	return environment(map[string]string{EnvServerURL: "https://example.com"})
}

// writeEnvelope is a success answer for file.write.
const writeEnvelope = `{"code":0,"message":"success","data":{"size":5},"request_id":"req_7","timestamp":1700000000000}`

// TestParseArgumentsCarriesThePayload proves --data reaches Options as the exact
// bytes the caller typed.
func TestParseArgumentsCarriesThePayload(t *testing.T) {
	options, _, err := parseArguments(writeArguments(t, "--data", "hello"), writeEnvironment())
	if err != nil {
		t.Fatalf("parseArguments: %v", err)
	}
	if options.Operation != protocol.OperationFileWrite {
		t.Fatalf("operation = %q, want file.write", options.Operation)
	}
	if string(options.Data) != "hello" {
		t.Fatalf("data = %q, want %q", options.Data, "hello")
	}
}

// TestParseArgumentsCarriesAZeroBytePayload proves `--data ""` yields a non-nil empty
// slice, which is the distinction the Node's rule depends on.
func TestParseArgumentsCarriesAZeroBytePayload(t *testing.T) {
	options, _, err := parseArguments(writeArguments(t, "--data", ""), writeEnvironment())
	if err != nil {
		t.Fatalf("parseArguments: %v", err)
	}
	if options.Data == nil {
		t.Fatal("data = nil, want a non-nil empty slice for --data \"\"")
	}
	if len(options.Data) != 0 {
		t.Fatalf("data = %q, want zero bytes", options.Data)
	}
}

// TestParseArgumentsRefusesAWriteWithoutData proves the refusal happens at parse
// time, so the caller learns about the mistake before a request is signed.
func TestParseArgumentsRefusesAWriteWithoutData(t *testing.T) {
	_, _, err := parseArguments(writeArguments(t), writeEnvironment())
	if err == nil {
		t.Fatal("parseArguments(write without --data) = nil, want a refusal")
	}
	if !errors.Is(err, ErrUsage) {
		t.Fatalf("error does not wrap ErrUsage: %v", err)
	}
}

// TestParseArgumentsRefusesDataOnARead proves --data on a read is refused at parse
// time rather than at the Node.
func TestParseArgumentsRefusesDataOnARead(t *testing.T) {
	_, _, err := parseArguments([]string{
		"--client-credential", testClientCredential().String(),
		"--node-credential", testNodeCredential().String(),
		"--node-id", testNodeID(t),
		"--scope", "project",
		"--path", "notes.md",
		"--data", "hello",
		"file.read",
	}, writeEnvironment())
	if err == nil {
		t.Fatal("parseArguments(read with --data) = nil, want a refusal")
	}
	if !errors.Is(err, ErrUsage) {
		t.Fatalf("error does not wrap ErrUsage: %v", err)
	}
}

// TestSendCarriesThePayloadInTheBody proves the payload reaches the wire as base64
// in the documented `data` field.
func TestSendCarriesThePayloadInTheBody(t *testing.T) {
	server, recorded := newRecordingServer(t, http.StatusOK, writeEnvelope)

	options := validOptions(t, server.URL)
	options.Operation = protocol.OperationFileWrite
	options.Data = []byte("hello")

	client := &Client{HTTP: server.Client()}
	if _, err := client.Send(options); err != nil {
		t.Fatalf("Send: %v", err)
	}
	if len(*recorded) != 1 {
		t.Fatalf("server received %d requests, want 1", len(*recorded))
	}

	var body struct {
		Operation string `json:"operation"`
		Data      []byte `json:"data"`
	}
	if err := json.Unmarshal((*recorded)[0].body, &body); err != nil {
		t.Fatalf("decode request body: %v", err)
	}
	if body.Operation != "file.write" {
		t.Fatalf("operation = %q, want file.write", body.Operation)
	}
	if string(body.Data) != "hello" {
		t.Fatalf("data = %q, want %q", body.Data, "hello")
	}
}

// TestSendBindsThePayloadDigestIntoTheNodeProof proves the proof covers the payload,
// so a relay that substitutes the bytes produces a proof that no longer verifies.
//
// The proof is rebuilt from the recorded request with the digest of a different
// payload and compared with the signature that was sent: the two must differ, which
// is what "the digest is inside the signature" means.
func TestSendBindsThePayloadDigestIntoTheNodeProof(t *testing.T) {
	server, recorded := newRecordingServer(t, http.StatusOK, writeEnvelope)

	options := validOptions(t, server.URL)
	options.Operation = protocol.OperationFileWrite
	options.Data = []byte("hello")

	client := &Client{HTTP: server.Client()}
	if _, err := client.Send(options); err != nil {
		t.Fatalf("Send: %v", err)
	}

	request := (*recorded)[0]
	proof, err := security.ParseProof(request.header.Get(security.NodeAuthHeader), security.SchemeNode)
	if err != nil {
		t.Fatalf("node proof: %v", err)
	}

	// The canonical form the CLI signed is rebuilt here from the recorded request
	// fields, with the digest of the payload that was sent.
	var body struct {
		Operation string `json:"operation"`
		Scope     string `json:"scope"`
		Path      string `json:"path"`
		Data      []byte `json:"data"`
	}
	if err := json.Unmarshal(request.body, &body); err != nil {
		t.Fatalf("decode request body: %v", err)
	}
	requestID := request.header.Get(security.RequestIDHeader)
	canonical := security.CanonicalNodeOperation(
		options.NodeID,
		proof.KeyID,
		body.Operation,
		body.Scope,
		body.Path,
		0,
		0,
		requestID,
		proof.TimestampMS,
		proof.Nonce,
		false,
		security.BytesDigest(body.Data),
	)
	if err := security.VerifySignature(options.NodeCredential.Secret, canonical, proof.Signature); err != nil {
		t.Fatalf("the recorded proof does not verify over the payload that was sent: %v", err)
	}

	substituted := security.CanonicalNodeOperation(
		options.NodeID,
		proof.KeyID,
		body.Operation,
		body.Scope,
		body.Path,
		0,
		0,
		requestID,
		proof.TimestampMS,
		proof.Nonce,
		false,
		security.BytesDigest([]byte("a payload the caller never signed")),
	)
	if err := security.VerifySignature(options.NodeCredential.Secret, substituted, proof.Signature); err == nil {
		t.Fatal("the recorded proof verifies over a substituted payload, want a mismatch")
	}
}

// TestRunPrintsTheWriteSize proves the CLI reports the byte count a write stored.
func TestRunPrintsTheWriteSize(t *testing.T) {
	result := runCLI(t, http.StatusOK, writeEnvelope, writeArguments(t, "--data", "hello"), nil)
	if result.status != 0 {
		t.Fatalf("status = %d, want 0; stderr = %q", result.status, result.stderr)
	}
	if !strings.Contains(result.stdout, "size\t5") {
		t.Fatalf("stdout = %q, want the size line", result.stdout)
	}
}

// TestRunRefusesAWriteWithoutData proves the CLI exits 2 with a usage message when a
// write carries no payload, so a script can tell a rejected command line from a
// failed request.
func TestRunRefusesAWriteWithoutData(t *testing.T) {
	result := runCLI(t, http.StatusOK, writeEnvelope, writeArguments(t), nil)
	if result.status != 2 {
		t.Fatalf("status = %d, want 2; stderr = %q", result.status, result.stderr)
	}
	if !strings.HasPrefix(result.stderr, "connector-server cli: usage:") {
		t.Fatalf("stderr = %q, want a usage: prefix", result.stderr)
	}
}

// TestDescribeReportsThePayloadByLength proves a verbose dump reports the payload by
// length and never by content, for the same reason a credential is redacted.
func TestDescribeReportsThePayloadByLength(t *testing.T) {
	options := Options{
		ServerURL:        "https://example.com",
		NodeID:           "node_abc",
		Operation:        protocol.OperationFileWrite,
		Scope:            "project",
		Path:             "notes.md",
		ClientCredential: testClientCredential(),
		NodeCredential:   testNodeCredential(),
		Data:             []byte("a secret payload"),
	}

	described := Describe(options)
	if strings.Contains(described, "secret payload") {
		t.Fatalf("Describe() = %q, want no payload content", described)
	}
	if !strings.Contains(described, "data=<16 bytes>") {
		t.Fatalf("Describe() = %q, want the payload length", described)
	}
}
