package node

import (
	"encoding/json"
	"strings"
	"testing"

	"topsailai_connector/internal/protocol"
	"topsailai_connector/internal/security"
)

// nodeDetailPayload is the decoded payload of a successful `node.detail` answer.
type nodeDetailPayload struct {
	NodeID     string   `json:"node_id"`
	Operations []string `json:"operations"`
	Scopes     []string `json:"scopes"`
}

// TestDispatchNodeDetailAnswersWithTheNodesOwnData checks that a caller holding a
// valid node credential receives the operations the node can serve and the scope
// names its policy defines.
//
// The answer is the node's own authority: the operations come from the protocol and
// the scope names from the policy, so the caller learns what this node would serve
// rather than a second list that could drift from it.
func TestDispatchNodeDetailAnswersWithTheNodesOwnData(t *testing.T) {
	fixture := newDispatchFixture(t)

	response := fixture.dispatcher.Dispatch(fixture.request(protocol.OperationNodeDetail, "", ""))
	if !response.Succeeded() {
		t.Fatalf("Dispatch() code = %s, want success", response.Code.Name())
	}

	var payload nodeDetailPayload
	if err := json.Unmarshal(response.Data, &payload); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	if payload.NodeID != fixture.nodeID {
		t.Fatalf("node_id = %q, want %q", payload.NodeID, fixture.nodeID)
	}
	if len(payload.Scopes) != 2 || payload.Scopes[0] != "project" || payload.Scopes[1] != "scratch" {
		t.Fatalf("scopes = %v, want [project scratch]", payload.Scopes)
	}

	want := advertisedOperations()
	if len(payload.Operations) != len(want) {
		t.Fatalf("operations = %v, want %v", payload.Operations, want)
	}
	for index := range want {
		if payload.Operations[index] != want[index] {
			t.Fatalf("operations = %v, want %v", payload.Operations, want)
		}
	}
}

// TestDispatchNodeDetailCarriesNoScopePath checks that the answer carries scope
// names only.
//
// A detail answer must not become a way to read a filesystem layout out of the
// node: the policy's scope paths are absolute directories, and none of them may
// appear in the payload.
func TestDispatchNodeDetailCarriesNoScopePath(t *testing.T) {
	fixture := newDispatchFixture(t)

	response := fixture.dispatcher.Dispatch(fixture.request(protocol.OperationNodeDetail, "", ""))
	if !response.Succeeded() {
		t.Fatalf("Dispatch() code = %s, want success", response.Code.Name())
	}
	if strings.Contains(string(response.Data), fixture.project) {
		t.Fatalf("payload carries the project scope path: %s", response.Data)
	}
	if strings.Contains(string(response.Data), fixture.scratch) {
		t.Fatalf("payload carries the scratch scope path: %s", response.Data)
	}
}

// TestDispatchNodeDetailRefusesAMissingProof checks that the detail is not public.
//
// The node proof is the gate: a caller that did not prove it may talk to this node
// is refused with `unauthenticated`, exactly as on the operation path.
func TestDispatchNodeDetailRefusesAMissingProof(t *testing.T) {
	fixture := newDispatchFixture(t)

	request := fixture.request(protocol.OperationNodeDetail, "", "")
	request.NodeAuth = security.Proof{}

	response := fixture.dispatcher.Dispatch(request)
	if response.Code != protocol.CodeUnauthenticated {
		t.Fatalf("Dispatch() code = %s, want unauthenticated", response.Code.Name())
	}
	if len(response.Data) != 0 {
		t.Fatalf("refusal carries data: %s", response.Data)
	}
}

// TestDispatchNodeDetailRefusesAWrongCredential checks that a proof signed with a
// secret this node does not hold is refused.
func TestDispatchNodeDetailRefusesAWrongCredential(t *testing.T) {
	fixture := newDispatchFixture(t)

	impostor := security.Credential{
		KeyID:  nodeTestCredential.KeyID,
		Secret: security.Secret("not-the-right-secret-0123456789ab"),
	}
	request := signNodeRequest(t, protocol.Request{
		NodeID:    fixture.nodeID,
		Operation: protocol.OperationNodeDetail,
	}, impostor)

	response := fixture.dispatcher.Dispatch(request)
	if response.Code != protocol.CodeUnauthenticated {
		t.Fatalf("Dispatch() code = %s, want unauthenticated", response.Code.Name())
	}
	if len(response.Data) != 0 {
		t.Fatalf("refusal carries data: %s", response.Data)
	}
}

// TestDispatchNodeDetailRefusesAnUnknownKeyID checks that a proof naming a key
// identifier this node does not hold is refused with the same answer as a bad
// signature, so a caller cannot enumerate which key identifiers exist.
func TestDispatchNodeDetailRefusesAnUnknownKeyID(t *testing.T) {
	fixture := newDispatchFixture(t)

	unknown := security.Credential{
		KeyID:  "not-a-configured-key",
		Secret: nodeTestCredential.Secret,
	}
	request := signNodeRequest(t, protocol.Request{
		NodeID:    fixture.nodeID,
		Operation: protocol.OperationNodeDetail,
	}, unknown)

	response := fixture.dispatcher.Dispatch(request)
	if response.Code != protocol.CodeUnauthenticated {
		t.Fatalf("Dispatch() code = %s, want unauthenticated", response.Code.Name())
	}
}

// TestDispatchNodeDetailRefusesARequestForAnotherNode checks that a detail request
// addressed to a different node is refused even when it carries a valid proof.
func TestDispatchNodeDetailRefusesARequestForAnotherNode(t *testing.T) {
	fixture := newDispatchFixture(t)

	other, err := security.NewNodeID()
	if err != nil {
		t.Fatalf("NewNodeID() = %v, want nil", err)
	}
	request := fixture.request(protocol.OperationNodeDetail, "", "")
	request.NodeID = other

	response := fixture.dispatcher.Dispatch(request)
	if response.Code != protocol.CodeDenied {
		t.Fatalf("Dispatch() code = %s, want denied", response.Code.Name())
	}
}

// TestDispatchNodeDetailRefusesAReplayedProof checks that the same proof is refused
// the second time it arrives.
func TestDispatchNodeDetailRefusesAReplayedProof(t *testing.T) {
	fixture := newDispatchFixture(t)

	request := fixture.request(protocol.OperationNodeDetail, "", "")

	first := fixture.dispatcher.Dispatch(request)
	if !first.Succeeded() {
		t.Fatalf("first Dispatch() code = %s, want success", first.Code.Name())
	}

	second := fixture.dispatcher.Dispatch(request)
	if second.Code != protocol.CodeUnauthenticated {
		t.Fatalf("second Dispatch() code = %s, want unauthenticated", second.Code.Name())
	}
}

// TestDispatchNodeDetailRefusesDataAndArgv checks that the fields no operation
// uses are refused rather than ignored.
func TestDispatchNodeDetailRefusesDataAndArgv(t *testing.T) {
	fixture := newDispatchFixture(t)

	withData := fixture.request(protocol.OperationNodeDetail, "", "")
	withData.Data = []byte("payload")
	if response := fixture.dispatcher.Dispatch(withData); response.Code != protocol.CodeInvalidArgument {
		t.Fatalf("data: code = %s, want invalid_argument", response.Code.Name())
	}

	withArgv := fixture.request(protocol.OperationNodeDetail, "", "")
	withArgv.Argv = []string{"sh", "-c", "true"}
	if response := fixture.dispatcher.Dispatch(withArgv); response.Code != protocol.CodeInvalidArgument {
		t.Fatalf("argv: code = %s, want invalid_argument", response.Code.Name())
	}
}

// TestDispatchNodeDetailNeedsNoScopeGrant checks that the detail is answered on a
// scope whose grant would refuse every other operation.
//
// `node.detail` consumes no scope permission, so the grant check is not consulted.
// The fixture's `scratch` scope grants only `list`, and the detail still answers.
func TestDispatchNodeDetailNeedsNoScopeGrant(t *testing.T) {
	fixture := newDispatchFixture(t)

	request := fixture.request(protocol.OperationNodeDetail, "scratch", "")
	response := fixture.dispatcher.Dispatch(request)
	if !response.Succeeded() {
		t.Fatalf("Dispatch() code = %s, want success", response.Code.Name())
	}
}
