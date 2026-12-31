package protocol

import (
	"fmt"

	"topsailai_connector/internal/security"
)

// Operation names one capability the Node exposes. The Node decides which
// operations it offers; the Server may only call an operation the Node
// advertised, so an unadvertised call is rejected instead of attempted.
type Operation string

const (
	// OperationFileRead reads a byte range of one file inside a scope.
	OperationFileRead Operation = "file.read"
	// OperationFileWrite writes a byte range of one file inside a scope.
	OperationFileWrite Operation = "file.write"
	// OperationFileList lists one directory inside a scope.
	OperationFileList Operation = "file.list"
	// OperationFileStat reports metadata of one path inside a scope.
	OperationFileStat Operation = "file.stat"
	// OperationCommandExec runs one argv array inside a scope. There is no
	// allowlist: the gate is the scope's exec grant, and the argv is signed by the
	// node proof so the Server cannot substitute a command the caller did not ask
	// for.
	OperationCommandExec Operation = "command.exec"
	// OperationNodeDetail asks the Node for the detail data only the Node is the
	// authority for: the operations it can serve and the scope names its policy
	// defines. It consumes no scope permission, so it is answered after the node
	// proof verifies and before the grant check, and it carries no scope, path or
	// argv. The Server never stores these values, so a caller that wants them asks
	// the Node over the HMAC-authenticated path rather than reading them out of the
	// Server's registry.
	OperationNodeDetail Operation = "node.detail"
)

// Permission maps an operation to the permission it needs. The mapping lives
// here so both sides agree on which permission an operation consumes, and an
// operation added without a mapping is refused instead of running unchecked.
func (o Operation) Permission() (security.Permission, bool) {
	switch o {
	case OperationFileRead:
		return security.PermissionRead, true
	case OperationFileWrite:
		return security.PermissionWrite, true
	case OperationFileList:
		return security.PermissionList, true
	case OperationFileStat:
		return security.PermissionStat, true
	case OperationCommandExec:
		return security.PermissionExec, true
	default:
		return "", false
	}
}

// Enabled reports whether this version implements the operation.
//
// A declared operation and an implemented operation are different things. The
// wire contract declares every operation this protocol defines, and this version
// implements all of them, so the gate that decides whether a call may run is the
// scope's grant rather than the operation name.
//
// `file.write` is implemented. It is enabled here and gated by the `write`
// permission on the scope. The payload is capped at MaxWriteBytes and replaced
// atomically, and its digest is bound into the node proof so a relay cannot
// substitute the bytes.
//
// `command.exec` is implemented. It is enabled here and gated by the `exec`
// permission on the scope, which is the Node's own authority: a policy that grants
// `read` grants nothing about running a program.
//
// `node.detail` is implemented. It is enabled here but consumes no scope
// permission, so it is answered after the node proof verifies and before the grant
// check. It is not advertised in hello, because the hello list describes the
// operations a caller may invoke on a scope, and this one invokes none.
func (o Operation) Enabled() bool {
	switch o {
	case OperationFileRead, OperationFileWrite, OperationFileList, OperationFileStat, OperationCommandExec, OperationNodeDetail:
		return true
	default:
		return false
	}
}

// Validate reports whether the operation is in the vocabulary.
//
// The vocabulary is the set of operations this protocol defines, which is wider
// than the set that maps to a permission: `node.detail` consumes no scope
// permission, so it is in the vocabulary without being grantable through a
// permission mapping. A caller that names an operation must be told whether the
// name exists, not whether it happens to be grantable.
func (o Operation) Validate() error {
	switch o {
	case OperationFileRead, OperationFileWrite, OperationFileList,
		OperationFileStat, OperationCommandExec, OperationNodeDetail:
		return nil
	default:
		return fmt.Errorf("operation %q is not in the vocabulary", o)
	}
}

// Request is one operation invocation.
//
// NodeID is the address the request is for. NodeAuth is the caller's proof of
// possession of a Node credential: it is verified by the Node and only forwarded by
// the Server, so the Server never receives a reusable Node secret.
//
// Scope names the area the Node resolves locally and Path is always relative to
// it; the Node rejects anything that escapes the scope. The Node authorizes the
// call itself instead of trusting the Server's claim, because the Server's
// authentication proves only that the caller may use the Server.
type Request struct {
	NodeID    string         `json:"node_id"`
	NodeAuth  security.Proof `json:"node_auth"`
	RequestID string         `json:"request_id"`
	Operation Operation      `json:"operation"`
	Scope     security.Scope `json:"scope"`
	Path      string         `json:"path,omitempty"`
	Offset    int64          `json:"offset,omitempty"`
	Length    int64          `json:"length,omitempty"`
	Data      []byte         `json:"data,omitempty"`
	Argv      []string       `json:"argv,omitempty"`
	// Encrypt asks the Node to seal the response payload with a key derived from
	// the node credential, so the Server relays ciphertext it cannot read.
	//
	// It is a request field rather than a Node setting because the choice belongs
	// to the caller: one invocation may want the payload hidden from the relay and
	// the next may not. It is bound into the node proof, so a party that alters the
	// forwarded request cannot turn the mode on or off without breaking the
	// signature, and a Node that does not understand the field refuses the request
	// instead of answering in clear.
	//
	// The default is false, which is the behaviour every caller before this field
	// received: the payload travels as it always did.
	Encrypt bool `json:"encrypt,omitempty"`
}

// Response is the result of one Request. A non-success Code means the operation
// did not happen; Data is only meaningful when Code is CodeSuccess.
//
// The code is an enumerated value rather than a free-form string, because a
// string cannot distinguish a refusal from a missing file, and collapsing those
// two would let a caller probe for the existence of a file it may not read.
//
// Content carries the raw file bytes of a successful read when the Node used the
// binary content transport. It is excluded from the JSON representation on purpose:
// a []byte field in a JSON struct is base64-encoded by encoding/json, and that
// encoding is exactly the cost this field exists to avoid. The bytes travel between
// the Node and the Server in a binary frame and leave the Server as an octet stream,
// so no JSON encoder ever sees them.
//
// Data and Content are mutually exclusive. Data is the JSON payload a Node sends on
// the original transport, or the metadata of a read on the content transport; Content
// is the bytes that arrived beside that metadata. A response that carried both would
// have two answers to "what is the file", and the caller would have to guess which.
type Response struct {
	Code    Code   `json:"code"`
	Data    []byte `json:"data,omitempty"`
	Content []byte `json:"-"`
}

// Succeeded reports whether the operation happened.
func (r Response) Succeeded() bool {
	return r.Code.IsSuccess()
}

// Failure builds a response that carries a code and no data, so a refusal can
// never be mistaken for a partial success.
func Failure(code Code) Response {
	return Response{Code: code}
}

// Success builds a response that carries data and the success code.
func Success(data []byte) Response {
	return Response{Code: CodeSuccess, Data: data}
}
