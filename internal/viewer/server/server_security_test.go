package server_test

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/db"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	viewerserver "github.com/jwwelbor/shark-task-manager/internal/viewer/server"
)

func TestStartServer_HostAllowlist(t *testing.T) {
	baseURL, port, cleanup := startTestViewerServer(t)
	defer cleanup()
	client := &http.Client{Timeout: 5 * time.Second}

	paths := []string{
		"/",
		"/health",
		"/assets/css/01-base-layout.css",
		"/assets/js/app.js",
		"/assets/vendor/marked.min.js",
		"/api/v1/viewer/summary",
		"/api/v1/epics",
	}
	for _, path := range paths {
		t.Run(path, func(t *testing.T) {
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, baseURL+path, nil)
			require.NoError(t, err)
			req.Host = "attacker.example:" + port
			resp, err := client.Do(req)
			require.NoError(t, err)
			defer resp.Body.Close()
			assert.Equal(t, http.StatusForbidden, resp.StatusCode)
		})
	}
}

func doSecurityStatus(t *testing.T, client *http.Client, method, url, body string, headers map[string]string) int {
	t.Helper()
	resp := doRequest(t, client, method, url, body, headers)
	defer resp.Body.Close()
	return resp.StatusCode
}

func TestStartServer_ExactOriginCSRFAndContentType(t *testing.T) {
	root := t.TempDir()
	baseURL, _, cleanup := startTestViewerServerWithRoot(t, root)
	defer cleanup()
	client := &http.Client{Timeout: 5 * time.Second}
	token := fetchCSRFToken(t, baseURL)

	for _, origin := range []string{"https://evil.example", "http://localhost:3000"} {
		for _, path := range []string{"/api/v1/viewer/summary", "/api/v1/epics"} {
			code := doSecurityStatus(t, client, http.MethodGet, baseURL+path, "", map[string]string{"Origin": origin})
			assert.Equal(t, http.StatusForbidden, code, "origin=%s path=%s", origin, path)
		}
	}

	plainCode := doSecurityStatus(t, client, http.MethodPost, baseURL+"/api/v1/epics", "title=x", map[string]string{"Content-Type": "text/plain"})
	assert.Equal(t, http.StatusUnsupportedMediaType, plainCode)

	noTokCode := doSecurityStatus(t, client, http.MethodPost, baseURL+"/api/v1/epics", `{}`, map[string]string{"Origin": baseURL, "Content-Type": "application/json"})
	assert.Equal(t, http.StatusForbidden, noTokCode)

	withTokCode := doSecurityStatus(t, client, http.MethodPost, baseURL+"/api/v1/epics", `{}`, map[string]string{"Origin": baseURL, "Content-Type": "application/json", "X-Shark-Token": token})
	assert.Equal(t, http.StatusBadRequest, withTokCode)

	editCode := doSecurityStatus(t, client, http.MethodPut, baseURL+"/api/v1/edit/file", `{"path":"a.md","content":"x"}`, map[string]string{"Origin": baseURL, "Content-Type": "application/json"})
	assert.Equal(t, http.StatusForbidden, editCode)

	target := filepath.Join(root, "docs", "note.md")
	require.NoError(t, os.MkdirAll(filepath.Dir(target), 0o755))
	require.NoError(t, os.WriteFile(target, []byte("old\n"), 0o640))
	editOK := doSecurityStatus(t, client, http.MethodPut, baseURL+"/api/v1/edit/file", `{"path":"docs/note.md","content":"new\n"}`, map[string]string{"Origin": baseURL, "Content-Type": "application/json", "X-Shark-Token": token})
	assert.Equal(t, http.StatusOK, editOK)
	updated, err := os.ReadFile(target)
	require.NoError(t, err)
	assert.Equal(t, "new\n", string(updated))
	if runtime.GOOS != "windows" {
		info, err := os.Stat(target)
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o640), info.Mode().Perm(), "atomic edit must preserve existing file mode")
	}
	assert.Equal(t, http.StatusNoContent, doSecurityStatus(t, client, http.MethodOptions, baseURL+"/api/v1/edit/file", "", map[string]string{"Origin": baseURL}))
	assert.Equal(t, http.StatusForbidden, doSecurityStatus(t, client, http.MethodOptions, baseURL+"/api/v1/edit/file", "", map[string]string{"Origin": "http://localhost:3000"}))
}

func TestStartServer_HealthRedactsDatabaseErrors(t *testing.T) {
	baseURL, _, repoDB, cleanup := startTestViewerServerWithDB(t, t.TempDir())
	defer cleanup()

	require.NoError(t, repoDB.Close())
	resp := doGET(t, baseURL+"/health")
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.NoError(t, resp.Body.Close())
	assert.Equal(t, http.StatusServiceUnavailable, resp.StatusCode)
	assert.Equal(t, "Database unavailable", string(body))
}

func TestStartServer_OversizedBodiesReturn413(t *testing.T) {
	baseURL, _, cleanup := startTestViewerServer(t)
	defer cleanup()
	client := &http.Client{Timeout: 5 * time.Second}
	oversized := append(append([]byte(`{"title":"`), bytes.Repeat([]byte("a"), 2*1024*1024+1)...), []byte(`"}`)...)

	for _, path := range []string{"/api/v1/epics", "/api/v1/features", "/api/v1/tasks", "/api/v1/questions"} {
		t.Run(path, func(t *testing.T) {
			req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, baseURL+path, bytes.NewReader(oversized))
			require.NoError(t, err)
			req.Header.Set("Content-Type", "application/json")
			resp, err := client.Do(req)
			require.NoError(t, err)
			assert.NoError(t, resp.Body.Close())
			assert.Equal(t, http.StatusRequestEntityTooLarge, resp.StatusCode)
		})
	}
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
	err = viewerserver.StartServer(context.Background(), viewerserver.Options{Listener: ln, DB: repoDB, ProjectRoot: t.TempDir()})
	require.Error(t, err)
	assert.False(t, ln.closed, "StartServer must not close a caller-supplied Listener on setup error")
}
