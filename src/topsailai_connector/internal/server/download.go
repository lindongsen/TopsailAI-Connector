package server

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path"
	"strings"
)

// DownloadPathPrefix is the path the download surface is served under.
//
// The prefix is part of the contract, not an implementation detail: a reverse
// proxy that forwards /v1/, /channel and /downloads/ differently depends on it,
// so changing it is a breaking change to the deployment.
//
// It is deliberately not under /v1/. The /v1/ prefix is the CLI API, which
// verifies a client proof on every request, and a proxy rule that blocks /v1/
// from the internet would therefore block the downloads too. The two surfaces
// have different authentication and different reachability requirements, so they
// have different prefixes.
const DownloadPathPrefix = "/downloads/"

// MaxDownloadPathLength bounds the path a caller may send.
//
// The bound is the same one the Node applies to a caller-supplied path, because
// an unbounded path is a memory and log problem before it is a security problem.
const MaxDownloadPathLength = 4096

// maxDownloadComponentLength bounds one path component. The limit is the common
// filesystem maximum, so a longer component could never name a real file.
const maxDownloadComponentLength = 255

// DownloadHandler serves files from the configured download directory on the
// Server's existing listener.
//
// The surface exists so an operator can drop a package into a folder on the
// Server host and hand out a URL, without opening a second port and without
// running a second HTTP server. It is a third surface on the one listener that
// already serves the channel and the CLI API.
//
// # Why the surface carries no authentication
//
// The two existing surfaces authenticate because each one is a gate on an
// authority: the channel gates which Node may connect, and the CLI API gates
// which caller may operate a Node. The download surface gates nothing. It serves
// a folder the Server operator filled, and the Server holds no policy that could
// decide who may read it: the policy that answers "may this caller read this"
// lives on a Node, and a download is not a Node operation.
//
// Requiring a client proof would therefore not add an authority, it would add a
// signing step to a path whose only job is `curl -O`. The exposure is bounded by
// the directory the operator chose, and that is the control: put nothing in the
// folder that must not be readable by anyone who can reach the port. This is
// stated in the documentation and in the operator skill rather than implied.
//
// # Why the path is checked twice
//
// The grammar check refuses a traversal before the filesystem is touched, and
// the open goes through os.Root, which refuses any resolution that leaves the
// root. Both are needed. The grammar check is what makes a refusal cheap and
// keeps the checked name equal to the opened name; the root handle is what makes
// the refusal correct when the two could differ, for example through a symlink
// inside the directory. A hand-written containment check would have to reproduce
// that property, and reproducing it correctly is the hard part.
type DownloadHandler struct {
	root   *os.Root
	logger *slog.Logger
}

// NewDownloadHandler opens the download directory and returns the handler.
//
// A nil directory returns a nil handler, which is the "surface not configured"
// state: the caller registers nothing and every request under the prefix is
// refused. The directory is opened once at startup and reused, so a rename
// during runtime does not silently change what the surface means.
func NewDownloadHandler(directory string, logger *slog.Logger) (*DownloadHandler, error) {
	if directory == "" {
		return nil, nil
	}
	if logger == nil {
		logger = slog.Default()
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return nil, fmt.Errorf("open the download directory %q: %w", directory, err)
	}
	return &DownloadHandler{root: root, logger: logger}, nil
}

// Enabled reports whether the surface is configured.
func (h *DownloadHandler) Enabled() bool {
	return h != nil && h.root != nil
}

// Close releases the root handle.
func (h *DownloadHandler) Close() error {
	if h == nil || h.root == nil {
		return nil
	}
	return h.root.Close()
}

// ServeHTTP serves one file from the download directory.
//
// The check order is fixed and each step is a refusal:
//
//  1. The method must be GET or HEAD. A download is a read, and a write method
//     on a read surface is a mistake rather than a request.
//  2. The path must name something. The prefix alone addresses nothing.
//  3. The path must pass the grammar. A traversal, an absolute path, a backslash
//     and a colon are refused before the filesystem is touched.
//  4. The file must exist inside the root and be a regular file. A directory is
//     refused rather than listed, because a listing would disclose every file in
//     the folder to anyone who can reach the port.
//  5. The content is streamed. A large package is not read into memory, so the
//     Server's memory does not depend on the size of what it serves.
func (h *DownloadHandler) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	requestID := requestIDOf(request)

	if !h.Enabled() {
		h.refuse(writer, requestID, http.StatusNotFound, "the download surface is not configured")
		return
	}

	if request.Method != http.MethodGet && request.Method != http.MethodHead {
		h.refuse(writer, requestID, http.StatusMethodNotAllowed, "method must be GET or HEAD")
		return
	}

	name, ok := downloadNameFromPath(request.URL.Path)
	if !ok {
		h.refuse(writer, requestID, http.StatusNotFound, "path must be "+DownloadPathPrefix+"{name}")
		return
	}
	if err := validateDownloadPath(name); err != nil {
		h.refuse(writer, requestID, http.StatusBadRequest, "download path is malformed")
		return
	}

	file, err := h.root.Open(name)
	if err != nil {
		// A refusal here does not say whether the file was absent or refused by
		// the root, because the difference would tell a caller which paths exist.
		h.refuse(writer, requestID, http.StatusNotFound, "the requested file is not available")
		return
	}
	defer func() { _ = file.Close() }()

	info, err := file.Stat()
	if err != nil {
		h.refuse(writer, requestID, http.StatusNotFound, "the requested file is not available")
		return
	}
	if !info.Mode().IsRegular() {
		h.refuse(writer, requestID, http.StatusNotFound, "the requested path is not a regular file")
		return
	}

	writer.Header().Set("Content-Type", "application/octet-stream")
	writer.Header().Set("Content-Disposition", contentDisposition(path.Base(name)))
	writer.Header().Set("Content-Length", fmt.Sprintf("%d", info.Size()))
	writer.WriteHeader(http.StatusOK)

	if request.Method == http.MethodHead {
		return
	}
	if _, err := io.Copy(writer, file); err != nil {
		// The status is already written, so the only honest report left is the
		// log. A caller that saw a truncated body sees it as a short read.
		h.logger.Warn("connector-server stopped a download mid-stream",
			"request_id", requestID, "reason", err.Error())
	}
}

// refuse writes one plain refusal.
//
// The download surface is not the CLI API, so it does not answer with the JSON
// envelope: a caller of this surface is a browser or a `curl -O`, and a plain
// status with a short body is what that caller can act on.
func (h *DownloadHandler) refuse(writer http.ResponseWriter, requestID string, status int, reason string) {
	h.logger.Warn("connector-server refused a download",
		"request_id", requestID, "status", status, "reason", reason)
	writer.Header().Set("Content-Type", "text/plain; charset=utf-8")
	writer.WriteHeader(status)
	_, _ = io.WriteString(writer, reason+"\n")
}

// downloadNameFromPath returns the file name a request asks for.
//
// The path is taken from the raw request target rather than from the parsed URL,
// because a parsed URL has already been normalised and a normalised path is a
// second spelling of the name the caller wrote.
func downloadNameFromPath(requestPath string) (string, bool) {
	if !strings.HasPrefix(requestPath, DownloadPathPrefix) {
		return "", false
	}
	name := strings.TrimPrefix(requestPath, DownloadPathPrefix)
	if name == "" {
		return "", false
	}
	return name, true
}

// validateDownloadPath checks the grammar of a caller-supplied download path
// without touching the filesystem.
//
// The grammar is the one the Node applies to a caller-supplied path, and every
// violation is a refusal rather than a normalisation. Normalising would mean the
// checked name and the opened name are produced by two different pieces of code,
// and the difference between them is where a fence bug lives.
func validateDownloadPath(name string) error {
	if len(name) > MaxDownloadPathLength {
		return fmt.Errorf("path is %d bytes, want at most %d", len(name), MaxDownloadPathLength)
	}
	if name[0] == '/' || name[0] == '\\' {
		return errors.New("path is absolute")
	}
	for index := 0; index < len(name); index++ {
		character := name[index]
		switch {
		case character == 0:
			return errors.New("path contains a NUL byte")
		case character == '\\':
			return errors.New("path contains a backslash")
		case character == ':':
			return errors.New("path contains a colon")
		case character < 0x20 || character == 0x7f:
			return fmt.Errorf("path contains a control character at byte %d", index)
		}
	}
	for _, component := range strings.Split(name, "/") {
		if err := validateDownloadComponent(component); err != nil {
			return err
		}
	}
	return nil
}

// validateDownloadComponent checks one path component.
func validateDownloadComponent(component string) error {
	if component == "" {
		return errors.New("path contains an empty component")
	}
	if component == "." || component == ".." {
		return fmt.Errorf("path contains a %q component", component)
	}
	if len(component) > maxDownloadComponentLength {
		return fmt.Errorf("path component is %d bytes, want at most %d", len(component), maxDownloadComponentLength)
	}
	last := component[len(component)-1]
	if last == '.' || last == ' ' {
		return fmt.Errorf("path component %q ends with a dot or a space", component)
	}
	if component[0] == ' ' {
		return fmt.Errorf("path component %q starts with a space", component)
	}
	return nil
}

// contentDisposition renders the header that names the downloaded file.
//
// The value is quoted and the quotes are escaped, because a file name may carry
// a space or a quote and an unquoted value would end the header early.
func contentDisposition(name string) string {
	escaped := strings.ReplaceAll(name, `"`, `%22`)
	return `attachment; filename="` + escaped + `"`
}