package server_test

import (
	"context"
	"io"
	"net"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/db"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	viewerserver "github.com/jwwelbor/shark-task-manager/internal/viewer/server"
)

// csrfMetaTagPattern matches the exact per-session CSRF meta tag injected before </head>.
var csrfMetaTagPattern = regexp.MustCompile(`<meta name="shark-csrf-token" content="([0-9a-f]{64})">` + "\n")

// newTestDB creates an in-memory SQLite database suitable for server tests.
func newTestDB(t *testing.T) *repository.DB {
	t.Helper()
	sqlDB, err := db.InitDB(":memory:")
	require.NoError(t, err, "failed to create in-memory test DB")
	return repository.NewDB(sqlDB)
}

// listenRandom binds a random loopback port and returns the listener.
func listenRandom(t *testing.T) net.Listener {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err, "failed to listen")
	return ln
}

func startTestViewerServer(t *testing.T) (string, string, func()) {
	t.Helper()
	baseURL, port, _, cleanup := startTestViewerServerWithDB(t, t.TempDir())
	return baseURL, port, cleanup
}

func startTestViewerServerWithRoot(t *testing.T, root string) (string, string, func()) {
	t.Helper()
	baseURL, port, _, cleanup := startTestViewerServerWithDB(t, root)
	return baseURL, port, cleanup
}

func startTestViewerServerWithDB(t *testing.T, root string) (string, string, *repository.DB, func()) {
	t.Helper()
	repoDB := newTestDB(t)
	ln := listenRandom(t)
	_, port, err := net.SplitHostPort(ln.Addr().String())
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(context.Background())
	ready := make(chan struct{})
	srvDone := make(chan error, 1)

	go func() {
		srvDone <- viewerserver.StartServer(ctx, viewerserver.Options{
			Listener:    ln,
			DB:          repoDB,
			ProjectRoot: root,
			Ready:       ready,
		})
	}()

	select {
	case <-ready:
	case srvErr := <-srvDone:
		// Best-effort DB cleanup before failing the test on startup error.
		_ = repoDB.Close()
		t.Fatalf("server failed before ready: %v", srvErr)
	case <-time.After(2 * time.Second):
		cancel()
		// Best-effort DB cleanup before failing the test on startup timeout.
		_ = repoDB.Close()
		t.Fatal("server not ready within 2s")
	}

	cleanup := func() {
		cancel()
		select {
		case srvErr := <-srvDone:
			require.NoError(t, srvErr, "server shutdown")
		case <-time.After(5 * time.Second):
			t.Error("server did not stop within 5s")
		}
		assert.NoError(t, repoDB.Close(), "close test DB")
	}
	return "http://" + ln.Addr().String(), port, repoDB, cleanup
}

func doGET(t *testing.T, url string) *http.Response {
	t.Helper()
	return doRequest(t, &http.Client{Timeout: 5 * time.Second}, http.MethodGet, url, "", nil)
}

func doRequest(t *testing.T, client *http.Client, method, url, body string, headers map[string]string) *http.Response {
	t.Helper()
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req, err := http.NewRequestWithContext(t.Context(), method, url, r)
	require.NoError(t, err, "%s %s", method, url)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	require.NoError(t, err, "%s %s", method, url)
	return resp
}

func fetchCSRFToken(t *testing.T, baseURL string) string {
	t.Helper()
	resp := doGET(t, baseURL+"/")
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "no-store", resp.Header.Get("Cache-Control"))
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	match := csrfMetaTagPattern.FindSubmatch(body)
	require.Len(t, match, 2, "GET / must inject 64-hex shark-csrf-token meta tag")
	return string(match[1])
}
