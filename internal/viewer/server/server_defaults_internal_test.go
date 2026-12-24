package server

import (
	"encoding/hex"
	"net"
	"net/http"
	"testing"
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
