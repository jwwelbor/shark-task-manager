package viewer

import (
	"bytes"
	"crypto/subtle"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"strings"
)

const (
	corsAllowMethods = "GET, PATCH, POST, PUT, DELETE, OPTIONS"
	corsAllowHeaders = "Content-Type, X-Shark-Token"
)

// WithHostAllowlist rejects any request whose Host header does not match a
// loopback hostname (127.0.0.1, localhost, or [::1]) bound to boundPort.
// Mount this as the outermost middleware ahead of all routes (including GET /,
// /health, /assets/, and /api/v1/*) to mitigate DNS rebinding attacks.
func WithHostAllowlist(boundPort string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isAllowedHost(r.Host, boundPort) {
			http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// AllowedLoopbackOrigins returns the exact HTTP loopback origins allowed to
// call API endpoints when the server is bound to boundPort.
func AllowedLoopbackOrigins(boundPort string) []string {
	if boundPort == "" {
		return nil
	}
	origins := []string{
		"http://127.0.0.1:" + boundPort,
		"http://localhost:" + boundPort,
		"http://[::1]:" + boundPort,
	}
	if boundPort == "80" {
		origins = append(origins, "http://127.0.0.1", "http://localhost", "http://[::1]")
	}
	return origins
}

// WithAPISecurity guards /api/v1/* routes with Fetch Metadata blocking,
// exact-origin CORS allowlisting, per-session X-Shark-Token CSRF verification
// for browser-initiated mutations, and application/json Content-Type checks.
func WithAPISecurity(allowedOrigins []string, sessionToken string, next http.Handler) http.Handler {
	allowed := make(map[string]struct{}, len(allowedOrigins))
	for _, o := range allowedOrigins {
		allowed[o] = struct{}{}
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.EqualFold(r.Header.Get("Sec-Fetch-Site"), "cross-site") {
			http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)
			return
		}

		origin := r.Header.Get("Origin")
		if origin != "" {
			if _, ok := allowed[origin]; !ok {
				http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)
				return
			}
		}

		if r.Method == http.MethodOptions {
			if origin != "" {
				writeCORSHeaders(w, origin, true)
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}

		if origin != "" {
			writeCORSHeaders(w, origin, false)
		}

		if isMutatingMethod(r.Method) && !checkMutationSecurity(w, r, origin, sessionToken) {
			return
		}

		next.ServeHTTP(w, r)
	})
}

func checkMutationSecurity(w http.ResponseWriter, r *http.Request, origin, sessionToken string) bool {
	if origin != "" || r.Header.Get("Sec-Fetch-Mode") != "" {
		if !validCSRFToken(r.Header.Get("X-Shark-Token"), sessionToken) {
			http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)
			return false
		}
	}

	if r.Method == http.MethodDelete {
		return true
	}

	if hasNonEmptyBody(r) || r.Header.Get("Content-Type") != "" {
		if !isJSONContentType(r.Header.Get("Content-Type")) {
			http.Error(w, http.StatusText(http.StatusUnsupportedMediaType), http.StatusUnsupportedMediaType)
			return false
		}
	}
	return true
}

func validCSRFToken(provided, expected string) bool {
	if expected == "" || len(provided) != len(expected) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(provided), []byte(expected)) == 1
}

func isMutatingMethod(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	default:
		return false
	}
}

func writeCORSHeaders(w http.ResponseWriter, origin string, preflight bool) {
	h := w.Header()
	h.Set("Access-Control-Allow-Origin", origin)
	h.Set("Vary", "Origin")
	h.Set("Access-Control-Allow-Methods", corsAllowMethods)
	h.Set("Access-Control-Allow-Headers", corsAllowHeaders)
	if preflight {
		h.Set("Access-Control-Max-Age", "86400")
	}
}

func isJSONContentType(raw string) bool {
	if raw == "" {
		return false
	}
	mediaType, _, err := mime.ParseMediaType(raw)
	if err != nil {
		return false
	}
	return strings.EqualFold(mediaType, "application/json")
}

func hasNonEmptyBody(r *http.Request) bool {
	if r.Body == nil || r.Body == http.NoBody {
		return false
	}
	if r.ContentLength > 0 {
		return true
	}
	if r.ContentLength == 0 {
		return false
	}
	// ContentLength < 0 (chunked/unknown): peek 1 byte and restore the body.
	var buf [1]byte
	n, readErr := io.ReadFull(r.Body, buf[:])
	if n == 0 {
		if readErr == nil || errors.Is(readErr, io.EOF) {
			return false
		}
		r.Body = errReadCloser{err: readErr, Closer: r.Body}
		return true
	}
	r.Body = struct {
		io.Reader
		io.Closer
	}{
		Reader: io.MultiReader(bytes.NewReader(buf[:n]), r.Body),
		Closer: r.Body,
	}
	return true
}

type errReadCloser struct {
	err error
	io.Closer
}

func (e errReadCloser) Read([]byte) (int, error) {
	return 0, e.err
}

func isAllowedHost(rawHost, boundPort string) bool {
	if rawHost == "" || boundPort == "" {
		return false
	}
	if strings.ContainsAny(rawHost, " \t\r\n/@\\") {
		return false
	}
	host, port, err := net.SplitHostPort(rawHost)
	if err == nil {
		return isLoopbackHost(host) && port == boundPort
	}
	// No port in Host header: only allowed for standard HTTP(S) ports.
	if boundPort != "80" && boundPort != "443" {
		return false
	}
	if rawHost == "[::1]" {
		return true
	}
	return isLoopbackHost(rawHost)
}

func isLoopbackHost(host string) bool {
	switch strings.ToLower(host) {
	case "127.0.0.1", "localhost", "::1":
		return true
	default:
		return false
	}
}
