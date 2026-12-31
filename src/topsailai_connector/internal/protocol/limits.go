package protocol

// MaxWriteBytes caps the payload of one `file.write`.
//
// The cap lives in the protocol package rather than in the Node because both sides
// need it: the Node refuses a larger payload, and the CLI refuses to build one. A
// second number in the CLI would be a second definition of the limit, and the two
// would eventually disagree about which payloads are acceptable.
//
// The value is 256 KiB, the same as the response cap. It is small enough that a
// write fits inside one frame and one request body with room for the base64
// expansion, and large enough that a text file or a small archive is one request.
// A caller that needs to replace a larger file writes it in pieces with
// `command.exec`, which is already a grant of the Node user's whole authority.
const MaxWriteBytes = 256 * 1024
