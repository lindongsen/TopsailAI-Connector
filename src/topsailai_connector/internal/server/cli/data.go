package cli

import (
	"fmt"

	"topsailai_connector/internal/protocol"
)

// dataFlag collects the payload of one `file.write`.
//
// It is a flag.Value rather than a plain string because the flag package cannot tell
// "not written" from "written as the empty string", and the two mean different
// things here: a write with no --data is a caller who forgot the payload, while
// `--data ""` is a caller who asked to replace a file with zero bytes. A plain string
// would make the first look like the second and silently truncate a file.
//
// The value is taken literally, byte for byte. There is no escape grammar and no
// file indirection, because a second grammar would be a second definition of what a
// payload is, and the Node signs the bytes it receives rather than a spelling of
// them.
type dataFlag struct {
	value []byte
	set   bool
}

// String renders the payload for the flag package's error messages.
//
// The payload is not printed. A flag error that echoed it would write the content of
// a file into a log or a terminal scrollback, which is the same reason a credential
// is never printed.
func (d *dataFlag) String() string {
	if d == nil || !d.set {
		return ""
	}
	return fmt.Sprintf("<%d bytes>", len(d.value))
}

// Set records one payload.
//
// A second --data is refused rather than appended: a payload is one value, and two
// occurrences would leave the caller unsure which one was sent.
func (d *dataFlag) Set(value string) error {
	if d.set {
		return fmt.Errorf("--data was given more than once; a write carries one payload")
	}
	d.value = []byte(value)
	d.set = true
	return nil
}

// validateDataForOperation enforces the one rule that ties the payload to the
// operation.
//
// `file.write` needs a payload and every other operation must not carry one. Both
// halves are refusals rather than repairs: a write with no payload would truncate a
// file the caller meant to fill, and a read that carries a payload is a caller who
// believes a field is in effect when the Node would refuse it. The Node refuses the
// same two cases, so the CLI reports the mistake before a request is signed and sent.
func validateDataForOperation(operation protocol.Operation, data []byte, set bool) error {
	if operation == protocol.OperationFileWrite {
		if !set {
			return fmt.Errorf("%w: file.write needs --data; pass --data \"\" to write zero bytes", ErrUsage)
		}
		if len(data) > protocol.MaxWriteBytes {
			return fmt.Errorf("%w: --data is %d bytes, want at most %d", ErrUsage, len(data), protocol.MaxWriteBytes)
		}
		return nil
	}
	if set {
		return fmt.Errorf("%w: --data is only valid for file.write, not %s", ErrUsage, operation)
	}
	return nil
}
