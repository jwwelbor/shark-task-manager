package server_test

import (
	"io"
	"io/fs"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	viewerassets "github.com/jwwelbor/shark-task-manager/internal/viewer"
)

const expectedCSP = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self'; connect-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'"

func TestStartServer_RootSecurityHeaders(t *testing.T) {
	baseURL, _, cleanup := startTestViewerServer(t)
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
	baseURL, _, cleanup := startTestViewerServer(t)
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
			assert.Equal(t, "no-store", resp.Header.Get("Cache-Control"))
			assert.Equal(t, "text/javascript; charset=utf-8", resp.Header.Get("Content-Type"))

			body, err := io.ReadAll(resp.Body)
			require.NoError(t, err)
			assert.NotEmpty(t, body)
			assert.NotContains(t, string(body), "<!DOCTYPE html>")
		})
	}
}

func TestStartServer_ModularCSSAndJSAssetsServed(t *testing.T) {
	baseURL, _, cleanup := startTestViewerServer(t)
	defer cleanup()

	groups := []struct {
		prefix string
		subDir string
		fsys   fs.FS
		wantCT string
	}{
		{prefix: "/assets/css/", subDir: "assets/css", fsys: viewerassets.CSSFS, wantCT: "text/css; charset=utf-8"},
		{prefix: "/assets/js/", subDir: "assets/js", fsys: viewerassets.JSFS, wantCT: "text/javascript; charset=utf-8"},
	}
	for _, g := range groups {
		entries, err := fs.ReadDir(g.fsys, g.subDir)
		require.NoError(t, err)
		require.NotEmpty(t, entries)
		for _, entry := range entries {
			name := entry.Name()
			t.Run(g.prefix+name, func(t *testing.T) {
				want, readErr := fs.ReadFile(g.fsys, g.subDir+"/"+name)
				require.NoError(t, readErr)
				fetchAndVerifyAsset(t, baseURL, g.prefix+name, g.wantCT, want)
			})
		}
	}
}

func TestStartServer_VendorAssetsRejectsDisallowedPaths(t *testing.T) {
	baseURL, _, cleanup := startTestViewerServer(t)
	defer cleanup()

	cases := []struct {
		name string
		path string
	}{
		{name: "vendor directory listing", path: "/assets/vendor/"},
		{name: "metadata markdown", path: "/assets/vendor/VENDOR.md"},
		{name: "missing script", path: "/assets/vendor/nonexistent.js"},
		{name: "parent traversal encoded", path: "/assets/vendor/%2e%2e/viewer.html"},
		{name: "css directory listing", path: "/assets/css/"},
		{name: "css wrong extension", path: "/assets/css/01-base-layout.js"},
		{name: "css backslash encoded", path: "/assets/css/%5c01-base-layout.css"},
		{name: "css missing file", path: "/assets/css/missing.css"},
		{name: "js directory listing", path: "/assets/js/"},
		{name: "js wrong extension", path: "/assets/js/app.css"},
		{name: "js backslash encoded", path: "/assets/js/%5capp.js"},
		{name: "js parent traversal encoded", path: "/assets/js/%2e%2e/viewer.html"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp := doGET(t, baseURL+tc.path)
			defer resp.Body.Close()

			assert.True(t, resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusBadRequest,
				"expected 404 or 400 for %s, got %d", tc.path, resp.StatusCode)
			ct := resp.Header.Get("Content-Type")
			assert.False(t, strings.Contains(ct, "javascript") || strings.Contains(ct, "text/css"),
				"rejected path %s must not return asset content type %q", tc.path, ct)
		})
	}
}
