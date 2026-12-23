package server

import (
	"bytes"
	"context"
	"encoding/hex"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/db"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
)

var csrfMetaRe = regexp.MustCompile(`<meta name="shark-csrf-token" content="([0-9a-f]{64})">`)

func startSecurityTestServer(t *testing.T) (string, string, func()) {
	t.Helper()
	return startSecurityTestServerWithRoot(t, t.TempDir())
}

func startSecurityTestServerWithRoot(t *testing.T, root string) (string, string, func()) {
	t.Helper()
	sqlDB, err := db.InitDB(":memory:")
	require.NoError(t, err)
	repoDB := repository.NewDB(sqlDB)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	_, port, err := net.SplitHostPort(ln.Addr().String())
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(context.Background())
	ready := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- StartServer(ctx, Options{Listener: ln, DB: repoDB, ProjectRoot: root, Ready: ready})
	}()
	select {
	case <-ready:
	case <-time.After(2 * time.Second):
		cancel()
		t.Fatal("server not ready within 2s")
	}
	cleanup := func() {
		cancel()
		require.NoError(t, <-done)
		assert.NoError(t, repoDB.Close())
	}
	return "http://" + ln.Addr().String(), port, cleanup
}

func TestStartServer_HostAllowlist(t *testing.T) {
	baseURL, port, cleanup := startSecurityTestServer(t)
	defer cleanup()
	client := &http.Client{Timeout: 5 * time.Second}

	paths := []string{
		"/",
		"/health",
		"/assets/vendor/marked.min.js",
		"/api/v1/viewer/summary",
		"/api/v1/epics",
	}
	for _, path := range paths {
		t.Run(path, func(t *testing.T) {
			req, err := http.NewRequest(http.MethodGet, baseURL+path, nil)
			require.NoError(t, err)
			req.Host = "attacker.example:" + port
			resp, err := client.Do(req)
			require.NoError(t, err)
			defer resp.Body.Close()
			assert.Equal(t, http.StatusForbidden, resp.StatusCode)
		})
	}
}

func fetchCSRFToken(t *testing.T, client *http.Client, baseURL string) string {
	t.Helper()
	resp, err := client.Get(baseURL + "/") //nolint:noctx
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "no-store", resp.Header.Get("Cache-Control"))
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	match := csrfMetaRe.FindSubmatch(body)
	require.Len(t, match, 2, "GET / must inject 64-hex shark-csrf-token meta tag")
	return string(match[1])
}

func doSecurityRequest(t *testing.T, client *http.Client, method, url, body string, headers map[string]string) int {
	t.Helper()
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, url, r)
	require.NoError(t, err)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	return resp.StatusCode
}

func TestStartServer_ExactOriginCSRFAndContentType(t *testing.T) {
	root := t.TempDir()
	baseURL, _, cleanup := startSecurityTestServerWithRoot(t, root)
	defer cleanup()
	client := &http.Client{Timeout: 5 * time.Second}
	token := fetchCSRFToken(t, client, baseURL)

	for _, origin := range []string{"https://evil.example", "http://localhost:3000"} {
		for _, path := range []string{"/api/v1/viewer/summary", "/api/v1/epics"} {
			code := doSecurityRequest(t, client, http.MethodGet, baseURL+path, "", map[string]string{"Origin": origin})
			assert.Equal(t, http.StatusForbidden, code, "origin=%s path=%s", origin, path)
		}
	}

	plainCode := doSecurityRequest(t, client, http.MethodPost, baseURL+"/api/v1/epics", "title=x", map[string]string{"Content-Type": "text/plain"})
	assert.Equal(t, http.StatusUnsupportedMediaType, plainCode)

	noTokCode := doSecurityRequest(t, client, http.MethodPost, baseURL+"/api/v1/epics", `{}`, map[string]string{"Origin": baseURL, "Content-Type": "application/json"})
	assert.Equal(t, http.StatusForbidden, noTokCode)

	withTokCode := doSecurityRequest(t, client, http.MethodPost, baseURL+"/api/v1/epics", `{}`, map[string]string{"Origin": baseURL, "Content-Type": "application/json", "X-Shark-Token": token})
	assert.Equal(t, http.StatusBadRequest, withTokCode)

	editCode := doSecurityRequest(t, client, http.MethodPut, baseURL+"/api/v1/edit/file", `{"path":"a.md","content":"x"}`, map[string]string{"Origin": baseURL, "Content-Type": "application/json"})
	assert.Equal(t, http.StatusForbidden, editCode)

	target := filepath.Join(root, "docs", "note.md")
	require.NoError(t, os.MkdirAll(filepath.Dir(target), 0o755))
	require.NoError(t, os.WriteFile(target, []byte("old\n"), 0o640))
	editOK := doSecurityRequest(t, client, http.MethodPut, baseURL+"/api/v1/edit/file", `{"path":"docs/note.md","content":"new\n"}`, map[string]string{"Origin": baseURL, "Content-Type": "application/json", "X-Shark-Token": token})
	assert.Equal(t, http.StatusOK, editOK)
	updated, err := os.ReadFile(target)
	require.NoError(t, err)
	assert.Equal(t, "new\n", string(updated))
	if runtime.GOOS != "windows" {
		info, err := os.Stat(target)
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o640), info.Mode().Perm(), "atomic edit must preserve existing file mode")
	}
	assert.Equal(t, http.StatusNoContent, doSecurityRequest(t, client, http.MethodOptions, baseURL+"/api/v1/edit/file", "", map[string]string{"Origin": baseURL}))
	assert.Equal(t, http.StatusForbidden, doSecurityRequest(t, client, http.MethodOptions, baseURL+"/api/v1/edit/file", "", map[string]string{"Origin": "http://localhost:3000"}))
}

func TestStartServer_HealthRedactsDatabaseErrors(t *testing.T) {
	sqlDB, err := db.InitDB(":memory:")
	require.NoError(t, err)
	repoDB := repository.NewDB(sqlDB)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	ready := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- StartServer(ctx, Options{Listener: ln, DB: repoDB, ProjectRoot: t.TempDir(), Ready: ready})
	}()
	<-ready
	require.NoError(t, repoDB.Close())
	resp, err := (&http.Client{Timeout: 5 * time.Second}).Get("http://" + ln.Addr().String() + "/health") //nolint:noctx
	require.NoError(t, err)
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.NoError(t, resp.Body.Close())
	assert.Equal(t, http.StatusServiceUnavailable, resp.StatusCode)
	assert.Equal(t, "Database unavailable", string(body))
	cancel()
	require.NoError(t, <-done)
}

func TestStartServer_OversizedBodiesReturn413(t *testing.T) {
	baseURL, _, cleanup := startSecurityTestServer(t)
	defer cleanup()
	client := &http.Client{Timeout: 5 * time.Second}
	oversized := append(append([]byte(`{"title":"`), bytes.Repeat([]byte("a"), 2*1024*1024+1)...), []byte(`"}`)...)

	for _, path := range []string{"/api/v1/epics", "/api/v1/features", "/api/v1/tasks", "/api/v1/questions"} {
		t.Run(path, func(t *testing.T) {
			req, err := http.NewRequest(http.MethodPost, baseURL+path, bytes.NewReader(oversized))
			require.NoError(t, err)
			req.Header.Set("Content-Type", "application/json")
			resp, err := client.Do(req)
			require.NoError(t, err)
			assert.NoError(t, resp.Body.Close())
			assert.Equal(t, http.StatusRequestEntityTooLarge, resp.StatusCode)
		})
	}
}

func TestServerSecurityDefaults(t *testing.T) {
	assert.Equal(t, "127.0.0.1:8080", defaultListenAddr)

	ln, owns, err := listenOrDefault(Options{})
	if err == nil {
		defer func() { assert.NoError(t, ln.Close()) }()
		assert.True(t, owns)
		host, port, splitErr := net.SplitHostPort(ln.Addr().String())
		require.NoError(t, splitErr)
		assert.Equal(t, "127.0.0.1", host)
		assert.Equal(t, "8080", port)
	} else {
		t.Logf("default bind port 8080 unavailable in this environment: %v", err)
	}

	srv := newHTTPServer(http.NewServeMux(), "8080")
	assert.Equal(t, 10*time.Second, srv.ReadHeaderTimeout)
	assert.Equal(t, 30*time.Second, srv.ReadTimeout)
	assert.Equal(t, 60*time.Second, srv.WriteTimeout)
	assert.Equal(t, 120*time.Second, srv.IdleTimeout)

	tok1, err := generateSessionToken()
	require.NoError(t, err)
	tok2, err := generateSessionToken()
	require.NoError(t, err)
	assert.NotEqual(t, tok1, tok2)
	raw, err := hex.DecodeString(tok1)
	require.NoError(t, err)
	assert.Len(t, raw, 32)
}

type badAddrListener struct {
	net.Listener
	closed bool
}

func (b *badAddrListener) Addr() net.Addr { return badAddr{} }
func (b *badAddrListener) Close() error {
	b.closed = true
	return nil
}

type badAddr struct{}

func (badAddr) Network() string { return "tcp" }
func (badAddr) String() string  { return "no-port-here" }

func TestStartServer_DoesNotCloseCallerOwnedListenerOnError(t *testing.T) {
	sqlDB, err := db.InitDB(":memory:")
	require.NoError(t, err)
	repoDB := repository.NewDB(sqlDB)
	t.Cleanup(func() { assert.NoError(t, repoDB.Close()) })

	ln := &badAddrListener{}
	err = StartServer(context.Background(), Options{Listener: ln, DB: repoDB, ProjectRoot: t.TempDir()})
	require.Error(t, err)
	assert.False(t, ln.closed, "StartServer must not close a caller-supplied Listener on setup error")
}
