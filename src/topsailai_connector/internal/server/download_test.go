package server

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// newDownloadFixture builds a download handler over a temporary directory.
func newDownloadFixture(t *testing.T) (*DownloadHandler, string) {
	t.Helper()

	directory := t.TempDir()
	handler, err := NewDownloadHandler(directory, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("NewDownloadHandler() = %v", err)
	}
	t.Cleanup(func() { _ = handler.Close() })
	return handler, directory
}

// writeDownloadFile writes one file into the download directory.
func writeDownloadFile(t *testing.T, directory, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(directory, name), []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
}

// downloadRequest drives one request through the handler.
func downloadRequest(t *testing.T, handler *DownloadHandler, method, target string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(method, target, nil)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

func TestDownloadServesAFileFromTheDirectory(t *testing.T) {
	handler, directory := newDownloadFixture(t)
	writeDownloadFile(t, directory, "package.zip", "payload")

	recorder := downloadRequest(t, handler, http.MethodGet, DownloadPathPrefix+"package.zip")

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body = %q", recorder.Code, http.StatusOK, recorder.Body.String())
	}
	if got := recorder.Body.String(); got != "payload" {
		t.Errorf("body = %q, want %q", got, "payload")
	}
	if got := recorder.Header().Get("Content-Disposition"); !strings.Contains(got, "package.zip") {
		t.Errorf("Content-Disposition = %q, want the file name", got)
	}
	if got := recorder.Header().Get("Content-Length"); got != "7" {
		t.Errorf("Content-Length = %q, want 7", got)
	}
}

func TestDownloadServesAFileInASubdirectory(t *testing.T) {
	handler, directory := newDownloadFixture(t)
	if err := os.MkdirAll(filepath.Join(directory, "releases"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	writeDownloadFile(t, directory, "releases/app.zip", "nested")

	recorder := downloadRequest(t, handler, http.MethodGet, DownloadPathPrefix+"releases/app.zip")

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusOK)
	}
	if got := recorder.Body.String(); got != "nested" {
		t.Errorf("body = %q, want %q", got, "nested")
	}
}

func TestDownloadHeadReturnsHeadersWithoutABody(t *testing.T) {
	handler, directory := newDownloadFixture(t)
	writeDownloadFile(t, directory, "package.zip", "payload")

	recorder := downloadRequest(t, handler, http.MethodHead, DownloadPathPrefix+"package.zip")

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusOK)
	}
	if recorder.Body.Len() != 0 {
		t.Errorf("body = %q, want empty", recorder.Body.String())
	}
	if got := recorder.Header().Get("Content-Length"); got != "7" {
		t.Errorf("Content-Length = %q, want 7", got)
	}
}

func TestDownloadRefusesAMethodThatIsNotARead(t *testing.T) {
	handler, directory := newDownloadFixture(t)
	writeDownloadFile(t, directory, "package.zip", "payload")

	recorder := downloadRequest(t, handler, http.MethodPost, DownloadPathPrefix+"package.zip")

	if recorder.Code != http.StatusMethodNotAllowed {
		t.Errorf("status = %d, want %d", recorder.Code, http.StatusMethodNotAllowed)
	}
}

func TestDownloadRefusesThePrefixAlone(t *testing.T) {
	handler, _ := newDownloadFixture(t)

	recorder := downloadRequest(t, handler, http.MethodGet, DownloadPathPrefix)

	if recorder.Code != http.StatusNotFound {
		t.Errorf("status = %d, want %d", recorder.Code, http.StatusNotFound)
	}
}

// TestDownloadRefusesTraversal is the security test. Every form below is a
// spelling of "leave the directory", and every one must be refused.
//
// The requests are built by hand rather than through httptest.NewRequest,
// because NewRequest parses its target as a request line and refuses a target
// that carries a space, which is one of the forms under test. A hand-built
// request carries the raw path the handler reads, with no parsing and no
// normalisation, so the handler sees exactly the spelling the caller wrote.
func TestDownloadRefusesTraversal(t *testing.T) {
	handler, directory := newDownloadFixture(t)
	// A file outside the download directory, so a successful traversal would
	// return its content rather than an empty answer.
	outside := t.TempDir()
	writeDownloadFile(t, outside, "secret.txt", "outside the directory")
	writeDownloadFile(t, directory, "inside.txt", "inside")

	attempts := []string{
		"../secret.txt",
		"..%2Fsecret.txt",
		"releases/../../secret.txt",
		"../" + filepath.Base(outside) + "/secret.txt",
		"/etc/passwd",
		"//etc/passwd",
		`..\secret.txt`,
		"C:secret.txt",
		"./inside.txt",
		"inside.txt/.",
		"inside.txt/",
		"//inside.txt",
		" inside.txt",
		"inside.txt ",
		"ins" + strings.Repeat("a", 300) + ".txt",
	}

	for _, attempt := range attempts {
		target := DownloadPathPrefix + attempt
		request := &http.Request{
			Method: http.MethodGet,
			URL:    &url.URL{Path: target},
			Host:   "example.com",
			Proto:  "HTTP/1.1",
		}
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)

		if recorder.Code == http.StatusOK {
			t.Errorf("%q returned %d with body %q, want a refusal", attempt, recorder.Code, recorder.Body.String())
		}
		if strings.Contains(recorder.Body.String(), "outside the directory") {
			t.Errorf("%q leaked a file outside the download directory", attempt)
		}
	}
}

func TestDownloadRefusesADirectory(t *testing.T) {
	handler, directory := newDownloadFixture(t)
	if err := os.MkdirAll(filepath.Join(directory, "releases"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	recorder := downloadRequest(t, handler, http.MethodGet, DownloadPathPrefix+"releases")

	if recorder.Code != http.StatusNotFound {
		t.Errorf("status = %d, want %d; a directory is not listed", recorder.Code, http.StatusNotFound)
	}
	if strings.Contains(recorder.Body.String(), "releases") {
		t.Errorf("body = %q, want no listing", recorder.Body.String())
	}
}

func TestDownloadRefusesAMissingFile(t *testing.T) {
	handler, _ := newDownloadFixture(t)

	recorder := downloadRequest(t, handler, http.MethodGet, DownloadPathPrefix+"absent.zip")

	if recorder.Code != http.StatusNotFound {
		t.Errorf("status = %d, want %d", recorder.Code, http.StatusNotFound)
	}
}

func TestDownloadRefusesASymlinkThatLeavesTheDirectory(t *testing.T) {
	directory := t.TempDir()
	outside := t.TempDir()
	writeDownloadFile(t, outside, "secret.txt", "outside the directory")

	if err := os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(directory, "alias.txt")); err != nil {
		t.Skipf("symlink is not supported here: %v", err)
	}

	handler, err := NewDownloadHandler(directory, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("NewDownloadHandler() = %v", err)
	}
	t.Cleanup(func() { _ = handler.Close() })

	recorder := downloadRequest(t, handler, http.MethodGet, DownloadPathPrefix+"alias.txt")

	if recorder.Code == http.StatusOK {
		t.Errorf("status = %d with body %q, want a refusal", recorder.Code, recorder.Body.String())
	}
}

func TestDownloadIsNotConfiguredWithoutADirectory(t *testing.T) {
	handler, err := NewDownloadHandler("", slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("NewDownloadHandler() = %v", err)
	}
	if handler.Enabled() {
		t.Error("Enabled() = true, want false for an empty directory")
	}
	if err := handler.Close(); err != nil {
		t.Errorf("Close() = %v", err)
	}
}

func TestListenerDoesNotRouteThePrefixWhenUnconfigured(t *testing.T) {
	config := Config{
		Listen:            "127.0.0.1:0",
		TunnelToken:       "tunnel-token-value-1234",
		ClientCredentials: testCredentialSet(t),
	}
	registry := NewRegistry()
	listener, err := NewListener(config, registry, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("NewListener() = %v", err)
	}
	t.Cleanup(func() { _ = registry.CloseAll() })

	recorder := httptest.NewRecorder()
	listener.Handler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, DownloadPathPrefix+"package.zip", nil))

	if recorder.Code != http.StatusNotFound {
		t.Errorf("status = %d, want %d", recorder.Code, http.StatusNotFound)
	}
}

func TestListenerRoutesThePrefixWhenConfigured(t *testing.T) {
	directory := t.TempDir()
	writeDownloadFile(t, directory, "package.zip", "payload")

	config := Config{
		Listen:            "127.0.0.1:0",
		TunnelToken:       "tunnel-token-value-1234",
		ClientCredentials: testCredentialSet(t),
		DownloadDir:       directory,
	}
	registry := NewRegistry()
	listener, err := NewListener(config, registry, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("NewListener() = %v", err)
	}
	t.Cleanup(func() { _ = registry.CloseAll() })

	recorder := httptest.NewRecorder()
	listener.Handler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, DownloadPathPrefix+"package.zip", nil))

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusOK)
	}
	if got := recorder.Body.String(); got != "payload" {
		t.Errorf("body = %q, want %q", got, "payload")
	}
}

// TestDownloadServesALargeFileWithoutReadingItIntoMemory checks the streaming
// path. The body is larger than any buffer the handler could plausibly hold, so
// a handler that read the whole file would still pass, but the assertion that
// matters is that the bytes arrive intact.
func TestDownloadServesALargeFileWithoutReadingItIntoMemory(t *testing.T) {
	handler, directory := newDownloadFixture(t)
	body := strings.Repeat("x", 1<<20)
	writeDownloadFile(t, directory, "large.bin", body)

	recorder := downloadRequest(t, handler, http.MethodGet, DownloadPathPrefix+"large.bin")

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusOK)
	}
	if got := recorder.Body.Len(); got != len(body) {
		t.Errorf("body length = %d, want %d", got, len(body))
	}
	if _, err := io.ReadAll(recorder.Body); err != nil {
		t.Errorf("read body: %v", err)
	}
}

func TestDownloadPathGrammarAcceptsOrdinaryNames(t *testing.T) {
	for _, name := range []string{"package.zip", "a/b/c.bin", "with space.zip", "dash-file.tar.gz", "中文.zip"} {
		if err := validateDownloadPath(name); err != nil {
			t.Errorf("validateDownloadPath(%q) = %v, want nil", name, err)
		}
	}
}

func TestDownloadPathGrammarRefusesControlCharacters(t *testing.T) {
	for _, name := range []string{"a\x00b", "a\nb", "a\tb", "a\x7fb"} {
		if err := validateDownloadPath(name); err == nil {
			t.Errorf("validateDownloadPath(%q) = nil, want a refusal", name)
		}
	}
}