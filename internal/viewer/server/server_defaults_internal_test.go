package server

import (
	"encoding/hex"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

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

func TestServeFlatAsset_RejectsWrongExtAndBackslash(t *testing.T) {
	mapFS := fstest.MapFS{
		"ok.js":     {Data: []byte("export {};\n")},
		"wrong.css": {Data: []byte("body{}\n")},
		`sub\a.js`:  {Data: []byte("export {};\n")},
		"dir.js":    {Mode: fs.ModeDir | 0o755},
	}

	cases := []struct {
		name string
		file string
		want int
	}{
		{name: "valid js", file: "ok.js", want: http.StatusOK},
		{name: "wrong extension present in fs", file: "wrong.css", want: http.StatusNotFound},
		{name: "backslash name present in fs", file: `sub\a.js`, want: http.StatusNotFound},
		{name: "directory with matching extension", file: "dir.js", want: http.StatusNotFound},
		{name: "empty name", file: "", want: http.StatusNotFound},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/assets/js/test", nil)
			rec := httptest.NewRecorder()
			serveFlatAsset(rec, req, mapFS, tc.file, ".js", "text/javascript; charset=utf-8")
			assert.Equal(t, tc.want, rec.Code)
			if tc.want == http.StatusOK {
				assert.Equal(t, "nosniff", rec.Header().Get("X-Content-Type-Options"))
				assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
			}
		})
	}
}
