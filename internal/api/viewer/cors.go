package viewer

import (
	"net"
	"net/http"
	"net/url"
	"strings"
)

// WithLocalCORS restricts CORS access to exact-origin loopback requests whose
// port matches the request Host header (superseding ADR-E27-007's any-port
// trust and external-origin pass-through).
//
// Behavior:
//   - Sec-Fetch-Site: cross-site → 403 Forbidden (next NOT called).
//   - Non-matching Origin (external, wrong scheme, or different port) → 403
//     Forbidden (next NOT called).
//   - Matching loopback Origin → echo Origin, set Vary: Origin, Allow-Methods,
//     and Allow-Headers (Content-Type, X-Shark-Token).
//   - OPTIONS with matching or empty Origin → 204 No Content (next NOT called).
//   - Empty Origin (non-OPTIONS) → call next normally without CORS headers.
func WithLocalCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.EqualFold(r.Header.Get("Sec-Fetch-Site"), "cross-site") {
			http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)
			return
		}

		origin := r.Header.Get("Origin")
		if origin != "" && !isExactLoopbackOrigin(origin, r.Host) {
			http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)
			return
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

		next.ServeHTTP(w, r)
	})
}

// isExactLoopbackOrigin reports whether origin is an HTTP loopback origin
// whose port matches the request's loopback Host header port.
func isExactLoopbackOrigin(origin, reqHost string) bool {
	originPort, ok := parseLoopbackOriginPort(origin)
	if !ok {
		return false
	}
	hostPort, ok := parseLoopbackHostPort(reqHost)
	if !ok {
		return false
	}
	return originPort == hostPort
}

func parseLoopbackOriginPort(origin string) (string, bool) {
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "http" || u.User != nil {
		return "", false
	}
	if u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return "", false
	}
	if !isLoopbackHost(u.Hostname()) {
		return "", false
	}
	if port := u.Port(); port != "" {
		return port, true
	}
	return "80", true
}

func parseLoopbackHostPort(reqHost string) (string, bool) {
	if host, port, err := net.SplitHostPort(reqHost); err == nil {
		return port, isLoopbackHost(host)
	}
	if reqHost == "[::1]" || isLoopbackHost(reqHost) {
		return "80", true
	}
	return "", false
}
