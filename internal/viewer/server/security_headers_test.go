package server_test

import (
	"context"
	"io"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	viewerassets "github.com/jwwelbor/shark-task-manager/internal/viewer"
	viewerserver "github.com/jwwelbor/shark-task-manager/internal/viewer/server"
)

var csrfMetaTagPattern = regexp.MustCompile(`<meta name="shark-csrf-token" content="[0-9a-f]{64}">` + "\n")

const expectedCSP = "default-src 'self'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; connect-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'"

func startTestViewerServer(t *testing.T) (string, func()) {
	t.Helper()

	repoDB := newTestDB(t)
	ln := listenRandom(t)
	ctx, cancel := context.WithCancel(context.Background())
	ready := make(chan struct{})
	srvDone := make(chan error, 1)

	go func() {
		srvDone <- viewerserver.StartServer(ctx, viewerserver.Options{
			Listener:    ln,
			DB:          repoDB,
			ProjectRoot: t.TempDir(),
			Ready:       ready,
		})
	}()

	select {
	case <-ready:
	case <-time.After(2 * time.Second):
		cancel()
		t.Fatal("server not ready within 2s")
	}

	cleanup := func() {
		cancel()
		select {
		case err := <-srvDone:
			require.NoError(t, err, "server shutdown")
		case <-time.After(5 * time.Second):
			t.Error("server did not stop within 5s")
		}
		_ = repoDB.Close()
	}
	return "http://" + ln.Addr().String(), cleanup
}

func doGET(t *testing.T, url string) *http.Response {
	t.Helper()
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get(url) //nolint:noctx
	require.NoError(t, err, "GET %s", url)
	return resp
}

func TestStartServer_RootSecurityHeaders(t *testing.T) {
	baseURL, cleanup := startTestViewerServer(t)
	defer cleanup()

	resp := doGET(t, baseURL+"/")
	defer resp.Body.Close()

	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "text/html; charset=utf-8", resp.Header.Get("Content-Type"))
	assert.Equal(t, expectedCSP, resp.Header.Get("Content-Security-Policy"))
	assert.Equal(t, "nosniff", resp.Header.Get("X-Content-Type-Options"))
	assert.Equal(t, "no-referrer", resp.Header.Get("Referrer-Policy"))
	assert.Equal(t, "no-store", resp.Header.Get("Cache-Control"))

	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.True(t, csrfMetaTagPattern.Match(body), "expected injected 64-hex shark-csrf-token meta tag")
	stripped := csrfMetaTagPattern.ReplaceAll(body, nil)
	assert.Equal(t, viewerassets.ViewerHTML, stripped)
}

func TestStartServer_VendorAssetsServed(t *testing.T) {
	baseURL, cleanup := startTestViewerServer(t)
	defer cleanup()

	assets := []string{
		"marked.min.js",
		"purify.min.js",
		"mermaid.min.js",
		"svg-pan-zoom.min.js",
	}

	for _, name := range assets {
		t.Run(name, func(t *testing.T) {
			resp := doGET(t, baseURL+"/assets/vendor/"+name)
			defer resp.Body.Close()

			require.Equal(t, http.StatusOK, resp.StatusCode)
			assert.Equal(t, "nosniff", resp.Header.Get("X-Content-Type-Options"))
			ct := resp.Header.Get("Content-Type")
			assert.True(t, strings.Contains(ct, "javascript"), "expected JS content type, got %q", ct)

			body, err := io.ReadAll(resp.Body)
			require.NoError(t, err)
			assert.NotEmpty(t, body)
			assert.NotContains(t, string(body), "<!DOCTYPE html>")
		})
	}
}

func TestStartServer_VendorAssetsRejectsDisallowedPaths(t *testing.T) {
	baseURL, cleanup := startTestViewerServer(t)
	defer cleanup()

	cases := []struct {
		name string
		path string
	}{
		{name: "directory listing", path: "/assets/vendor/"},
		{name: "metadata markdown", path: "/assets/vendor/VENDOR.md"},
		{name: "missing script", path: "/assets/vendor/nonexistent.js"},
		{name: "parent traversal encoded", path: "/assets/vendor/%2e%2e/viewer.html"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp := doGET(t, baseURL+tc.path)
			defer resp.Body.Close()

			assert.True(t, resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusBadRequest,
				"expected 404 or 400 for %s, got %d", tc.path, resp.StatusCode)
		})
	}
}
