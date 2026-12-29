---
maintainer: AI
author: DawsonLin
---

# Test Cases: Optional Payload Encryption

The Node and the CLI share the node credential, and the Server never receives its
secret. These cases check that an opt-in request hides the payload from the relay,
that the CLI recovers the exact bytes, and that a mismatch in either direction is
a refusal rather than a fallback.

The mode is opt-in per request. A request without `encrypt` is unchanged byte for
byte, and the canonical form of every existing request stays identical because the
flag is appended to the node proof only when true.

## The sealed payload

### TC-ENC-1: An encrypted read returns the original bytes

**Precondition:** A Node connected, a policy granting `project: [read]`, a file
`notes.md` with known content.

**Action:** `connector-server cli --encrypt --scope project --path notes.md file.read`.

**Expected:** The CLI prints the exact file bytes. The envelope carries
`data.encrypted` and no `content` field.

### TC-ENC-2: The relayed body does not contain the file content

**Precondition:** The same fixture, with a transport that records the response body
the Server sent.

**Action:** Send the encrypted read.

**Expected:** The recorded body contains no file content and carries the sealed
shape `{"encrypted":"..."}`.

### TC-ENC-3: Every enabled operation can be sealed

**Precondition:** A Node with `read`, `list`, `stat` and `exec` granted.

**Action:** Send `file.list`, `file.stat`, `file.read` and `command.exec` with
`encrypt`.

**Expected:** Each answer is sealed and each payload opens to the same value the
plain request returns.

### TC-ENC-4: A plain request is unchanged

**Precondition:** A Node connected.

**Action:** Send `file.read` without `encrypt`.

**Expected:** The response carries `data.content` as before, and the request body
carries no `encrypt` field.

### TC-ENC-5: The canonical form of a plain request is unchanged

**Action:** Compute the node proof canonical form with `encrypt=false`.

**Expected:** The form is the twelve lines this build produced before the feature,
with no trailing marker.

### TC-ENC-6: The encrypt flag is bound into the node proof

**Action:** Compute the canonical form with `encrypt=true`.

**Expected:** The form ends with the marker line `encrypt=1`, so a relay that
strips the flag invalidates the proof.

## Refusals

### TC-ENC-7: A stripped encrypt flag is refused

**Precondition:** A request signed with `encrypt=true`, whose flag is removed from
the body after signing.

**Action:** Send the altered request.

**Expected:** Refused. The body digest is part of the client proof, so the Server
refuses the altered body before the Node sees it.

### TC-ENC-8: A plaintext answer to an encrypted request is refused

**Precondition:** A Node that answers in clear to a request that asked for
encryption.

**Action:** Send the encrypted read.

**Expected:** The CLI refuses with a message naming the mismatch, and prints no
payload.

### TC-ENC-9: A sealed answer to a plain request is refused

**Precondition:** A Node that seals an answer to a request that did not ask.

**Action:** Send the plain read.

**Expected:** The CLI refuses with a message naming the mismatch, and prints no
payload.

### TC-ENC-10: A wrong key fails the authentication

**Precondition:** A sealed payload produced under a different node credential.

**Action:** Open it with the caller's credential.

**Expected:** The GCM authentication fails and the CLI reports a refusal, never
data.

### TC-ENC-11: A tampered ciphertext fails the authentication

**Action:** Flip one byte of the sealed blob and open it.

**Expected:** Refused. The tag covers the ciphertext.

### TC-ENC-12: A ciphertext moved to another request fails

**Action:** Present a sealed blob under a different request id.

**Expected:** Refused. The request id is part of the associated data.

### TC-ENC-13: A malformed blob is refused

**Action:** Open a blob shorter than the magic, nonce and tag, or with a wrong
magic.

**Expected:** Refused with a malformed-payload error, never a panic.

### TC-ENC-14: A sealing failure is never answered in plaintext

**Precondition:** A Node whose key derivation fails.

**Action:** Send an encrypted read.

**Expected:** The Node answers `internal`, never the plaintext payload.

## The CLI surface

### TC-ENC-15: `--encrypt` sets the request flag

**Action:** Parse `--encrypt` with `file.read`.

**Expected:** The request body carries `"encrypt": true`.

### TC-ENC-16: The flag wins over the environment

**Precondition:** `CONNECTOR_CLI_ENCRYPT=false`.

**Action:** Parse `--encrypt`.

**Expected:** Encryption is on. A flag is the more explicit statement of intent.

### TC-ENC-17: An unreadable boolean is refused

**Precondition:** `CONNECTOR_CLI_ENCRYPT=maybe`.

**Action:** Parse the arguments.

**Expected:** A usage error naming the variable, never a silent `false`.

### TC-ENC-18: An encrypted read writes the original bytes to stdout

**Action:** Run the CLI with `--encrypt -o -`.

**Expected:** stdout holds the file bytes, not the sealed blob.

### TC-ENC-19: An encrypted answer never uses the raw byte stream

**Action:** Send an encrypted read with `Accept: application/octet-stream`.

**Expected:** The answer is the JSON envelope carrying `data.encrypted`, so the
Server's content validation is untouched.
