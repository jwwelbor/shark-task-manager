package viewer

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWithHostAllowlist(t *testing.T) {
	cases := []struct {
		name      string
		boundPort string
		host      string
		wantCode  int
	}{
		{name: "127.0.0.1 matching port", boundPort: "8080", host: "127.0.0.1:8080", wantCode: http.StatusOK},
		{name: "localhost matching port", boundPort: "8080", host: "localhost:8080", wantCode: http.StatusOK},
		{name: "localhost uppercase matching port", boundPort: "8080", host: "LOCALHOST:8080", wantCode: http.StatusOK},
		{name: "ipv6 loopback matching port", boundPort: "8080", host: "[::1]:8080", wantCode: http.StatusOK},
		{name: "ephemeral port matching", boundPort: "49152", host: "127.0.0.1:49152", wantCode: http.StatusOK},
		{name: "spoofed domain same port", boundPort: "8080", host: "attacker.example:8080", wantCode: http.StatusForbidden},
		{name: "localhost wrong port", boundPort: "8080", host: "localhost:3000", wantCode: http.StatusForbidden},
		{name: "127.0.0.1 wrong port", boundPort: "8080", host: "127.0.0.1:9090", wantCode: http.StatusForbidden},
		{name: "ipv6 wrong port", boundPort: "8080", host: "[::1]:9090", wantCode: http.StatusForbidden},
		{name: "missing port on non-standard port", boundPort: "8080", host: "127.0.0.1", wantCode: http.StatusForbidden},
		{name: "unported localhost allowed on port 80", boundPort: "80", host: "localhost", wantCode: http.StatusOK},
		{name: "unported ipv6 allowed on port 80", boundPort: "80", host: "[::1]", wantCode: http.StatusOK},
		{name: "unported 127.0.0.1 rejected on port 443", boundPort: "443", host: "127.0.0.1", wantCode: http.StatusForbidden},
		{name: "empty host rejected", boundPort: "8080", host: "", wantCode: http.StatusForbidden},
		{name: "empty bound port rejected", boundPort: "", host: "127.0.0.1:8080", wantCode: http.StatusForbidden},
		{name: "userinfo prefix rejected", boundPort: "8080", host: "user@127.0.0.1:8080", wantCode: http.StatusForbidden},
		{name: "suffix spoof rejected", boundPort: "8080", host: "127.0.0.1.evil.example:8080", wantCode: http.StatusForbidden},
		{name: "trailing dot rejected", boundPort: "8080", host: "localhost.:8080", wantCode: http.StatusForbidden},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			called := false
			handler := WithHostAllowlist(tc.boundPort, innerHandler(&called))
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.Host = tc.host
			rec := httptest.NewRecorder()

			handler.ServeHTTP(rec, req)

			if rec.Code != tc.wantCode {
				t.Fatalf("status = %d, want %d", rec.Code, tc.wantCode)
			}
			wantCalled := tc.wantCode == http.StatusOK
			if called != wantCalled {
				t.Fatalf("inner called = %t, want %t", called, wantCalled)
			}
		})
	}
}

type apiSecurityCase struct {
	name         string
	method       string
	origin       string
	fetchSite    string
	wantCode     int
	wantCalled   bool
	wantACAO     string
	wantAllowHdr string
}

func runAPISecurityCase(t *testing.T, allowed []string, token string, tc apiSecurityCase) {
	t.Helper()
	called := false
	handler := WithAPISecurity(allowed, token, innerHandler(&called))
	req := httptest.NewRequest(tc.method, "/api/v1/viewer/summary", nil)
	if tc.origin != "" {
		req.Header.Set("Origin", tc.origin)
	}
	if tc.fetchSite != "" {
		req.Header.Set("Sec-Fetch-Site", tc.fetchSite)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != tc.wantCode {
		t.Fatalf("status = %d, want %d", rec.Code, tc.wantCode)
	}
	if called != tc.wantCalled {
		t.Fatalf("inner called = %t, want %t", called, tc.wantCalled)
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != tc.wantACAO {
		t.Fatalf("ACAO = %q, want %q", got, tc.wantACAO)
	}
	if tc.wantAllowHdr != "" && !strings.Contains(rec.Header().Get("Access-Control-Allow-Headers"), tc.wantAllowHdr) {
		t.Fatalf("Allow-Headers = %q, want substring %q", rec.Header().Get("Access-Control-Allow-Headers"), tc.wantAllowHdr)
	}
}

func TestWithAPISecurity_OriginAndFetchSite(t *testing.T) {
	allowed := AllowedLoopbackOrigins("8080")
	cases := []apiSecurityCase{
		{name: "evil origin GET blocked", method: http.MethodGet, origin: "https://evil.example", wantCode: http.StatusForbidden},
		{name: "different port localhost GET blocked", method: http.MethodGet, origin: "http://localhost:3000", wantCode: http.StatusForbidden},
		{name: "different port OPTIONS blocked", method: http.MethodOptions, origin: "http://localhost:3000", wantCode: http.StatusForbidden},
		{name: "cross-site fetch metadata blocked", method: http.MethodGet, fetchSite: "cross-site", wantCode: http.StatusForbidden},
		{name: "exact 127.0.0.1 GET allowed", method: http.MethodGet, origin: "http://127.0.0.1:8080", wantCode: http.StatusOK, wantCalled: true, wantACAO: "http://127.0.0.1:8080", wantAllowHdr: "X-Shark-Token"},
		{name: "exact localhost GET allowed", method: http.MethodGet, origin: "http://localhost:8080", wantCode: http.StatusOK, wantCalled: true, wantACAO: "http://localhost:8080", wantAllowHdr: "X-Shark-Token"},
		{name: "exact ipv6 GET allowed", method: http.MethodGet, origin: "http://[::1]:8080", wantCode: http.StatusOK, wantCalled: true, wantACAO: "http://[::1]:8080", wantAllowHdr: "X-Shark-Token"},
		{name: "exact origin OPTIONS 204", method: http.MethodOptions, origin: "http://127.0.0.1:8080", wantCode: http.StatusNoContent, wantACAO: "http://127.0.0.1:8080", wantAllowHdr: "X-Shark-Token"},
		{name: "empty origin OPTIONS 204", method: http.MethodOptions, wantCode: http.StatusNoContent},
		{name: "https scheme mismatch rejected", method: http.MethodGet, origin: "https://127.0.0.1:8080", wantCode: http.StatusForbidden},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			runAPISecurityCase(t, allowed, "secret-session-token", tc)
		})
	}
}

type csrfCase struct {
	name        string
	method      string
	body        string
	chunked     bool
	origin      string
	fetchMode   string
	contentType string
	csrfToken   string
	wantCode    int
	wantCalled  bool
}

func runCSRFCase(t *testing.T, allowed []string, token string, tc csrfCase) {
	t.Helper()
	called := false
	var readBody string
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		data, _ := io.ReadAll(r.Body)
		readBody = string(data)
		w.WriteHeader(http.StatusOK)
	})
	req := newCSRFTestRequest(tc)
	rec := httptest.NewRecorder()
	WithAPISecurity(allowed, token, inner).ServeHTTP(rec, req)
	if rec.Code != tc.wantCode {
		t.Fatalf("status = %d, want %d", rec.Code, tc.wantCode)
	}
	if called != tc.wantCalled {
		t.Fatalf("inner called = %t, want %t", called, tc.wantCalled)
	}
	if tc.chunked && tc.wantCalled && readBody != tc.body {
		t.Fatalf("body = %q, want %q", readBody, tc.body)
	}
}

func newCSRFTestRequest(tc csrfCase) *http.Request {
	var bodyReader io.Reader
	if tc.body != "" {
		bodyReader = strings.NewReader(tc.body)
	}
	req := httptest.NewRequest(tc.method, "/api/v1/epics", bodyReader)
	if tc.chunked {
		req.ContentLength = -1
	}
	for k, v := range map[string]string{
		"Origin":         tc.origin,
		"Sec-Fetch-Mode": tc.fetchMode,
		"Content-Type":   tc.contentType,
		"X-Shark-Token":  tc.csrfToken,
	} {
		if v != "" {
			req.Header.Set(k, v)
		}
	}
	return req
}

func TestWithAPISecurity_CSRFAndContentType(t *testing.T) {
	allowed := AllowedLoopbackOrigins("8080")
	const token = "secret-session-token"
	cases := []csrfCase{
		{name: "headless JSON POST allowed", method: http.MethodPost, body: `{"title":"x"}`, contentType: "application/json", wantCode: http.StatusOK, wantCalled: true},
		{name: "headless JSON charset allowed", method: http.MethodPost, body: `{"title":"x"}`, contentType: "application/json; charset=utf-8", wantCode: http.StatusOK, wantCalled: true},
		{name: "POST text/plain rejected 415", method: http.MethodPost, body: `plain`, contentType: "text/plain", wantCode: http.StatusUnsupportedMediaType},
		{name: "POST empty text/plain rejected 415", method: http.MethodPost, contentType: "text/plain", wantCode: http.StatusUnsupportedMediaType},
		{name: "POST body missing content-type rejected 415", method: http.MethodPost, body: `{"a":1}`, wantCode: http.StatusUnsupportedMediaType},
		{name: "chunked text/plain rejected 415", method: http.MethodPost, body: `plain`, chunked: true, contentType: "text/plain", wantCode: http.StatusUnsupportedMediaType},
		{name: "chunked JSON preserves body", method: http.MethodPost, body: `{"a":1}`, chunked: true, contentType: "application/json", wantCode: http.StatusOK, wantCalled: true},
		{name: "browser POST missing token rejected 403", method: http.MethodPost, body: `{"a":1}`, origin: "http://127.0.0.1:8080", contentType: "application/json", wantCode: http.StatusForbidden},
		{name: "browser POST wrong token rejected 403", method: http.MethodPost, body: `{"a":1}`, origin: "http://127.0.0.1:8080", contentType: "application/json", csrfToken: "wrong", wantCode: http.StatusForbidden},
		{name: "Sec-Fetch-Mode POST missing token rejected 403", method: http.MethodPost, body: `{"a":1}`, fetchMode: "cors", contentType: "application/json", wantCode: http.StatusForbidden},
		{name: "browser POST valid token allowed", method: http.MethodPost, body: `{"a":1}`, origin: "http://127.0.0.1:8080", contentType: "application/json", csrfToken: token, wantCode: http.StatusOK, wantCalled: true},
		{name: "browser PUT valid token allowed", method: http.MethodPut, body: `{"a":1}`, origin: "http://127.0.0.1:8080", contentType: "application/json", csrfToken: token, wantCode: http.StatusOK, wantCalled: true},
		{name: "browser PATCH valid token allowed", method: http.MethodPatch, body: `{"a":1}`, origin: "http://127.0.0.1:8080", contentType: "application/json", csrfToken: token, wantCode: http.StatusOK, wantCalled: true},
		{name: "browser DELETE missing token rejected 403", method: http.MethodDelete, origin: "http://127.0.0.1:8080", wantCode: http.StatusForbidden},
		{name: "browser PUT missing token rejected 403", method: http.MethodPut, body: `{"a":1}`, origin: "http://127.0.0.1:8080", contentType: "application/json", wantCode: http.StatusForbidden},
		{name: "browser PATCH wrong token rejected 403", method: http.MethodPatch, body: `{"a":1}`, origin: "http://127.0.0.1:8080", contentType: "application/json", csrfToken: "wrong", wantCode: http.StatusForbidden},
		{name: "origin null rejected 403", method: http.MethodPost, body: `{"a":1}`, origin: "null", contentType: "application/json", csrfToken: token, wantCode: http.StatusForbidden},
		{name: "browser POST cors mode valid token allowed", method: http.MethodPost, body: `{"a":1}`, origin: "http://127.0.0.1:8080", fetchMode: "cors", contentType: "application/json", csrfToken: token, wantCode: http.StatusOK, wantCalled: true},
		{name: "browser DELETE valid token no CT allowed", method: http.MethodDelete, origin: "http://127.0.0.1:8080", csrfToken: token, wantCode: http.StatusOK, wantCalled: true},
		{name: "headless DELETE no body no CT allowed", method: http.MethodDelete, wantCode: http.StatusOK, wantCalled: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			runCSRFCase(t, allowed, token, tc)
		})
	}
}

func TestWithAPISecurity_EmptyTokenAndCrossSiteWithOrigin(t *testing.T) {
	allowed := AllowedLoopbackOrigins("8080")
	t.Run("empty session token fails closed for browser mutation", func(t *testing.T) {
		runCSRFCase(t, allowed, "", csrfCase{
			name:        "empty session token",
			method:      http.MethodPost,
			body:        `{"a":1}`,
			origin:      "http://127.0.0.1:8080",
			contentType: "application/json",
			wantCode:    http.StatusForbidden,
		})
	})

	t.Run("cross-site fetch metadata blocks even with allowed origin", func(t *testing.T) {
		runAPISecurityCase(t, allowed, "secret-session-token", apiSecurityCase{
			name:      "cross-site with allowed origin",
			method:    http.MethodPost,
			origin:    "http://127.0.0.1:8080",
			fetchSite: "cross-site",
			wantCode:  http.StatusForbidden,
		})
	})
}

type failingReadCloser struct {
	err error
}

func (f failingReadCloser) Read([]byte) (int, error) { return 0, f.err }
func (f failingReadCloser) Close() error             { return nil }

func TestHasNonEmptyBody_ChunkedEOFAndReadError(t *testing.T) {
	t.Run("chunked empty body returns false on EOF", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/epics", io.NopCloser(strings.NewReader("")))
		req.ContentLength = -1
		if hasNonEmptyBody(req) {
			t.Fatal("hasNonEmptyBody = true for empty chunked EOF body, want false")
		}
	})

	t.Run("chunked non-EOF error preserved on body", func(t *testing.T) {
		wantErr := errors.New("stream reset")
		req := httptest.NewRequest(http.MethodPost, "/api/v1/epics", failingReadCloser{err: wantErr})
		req.ContentLength = -1
		if !hasNonEmptyBody(req) {
			t.Fatal("hasNonEmptyBody = false on non-EOF error, want true")
		}
		_, gotErr := io.ReadAll(req.Body)
		if !errors.Is(gotErr, wantErr) {
			t.Fatalf("read error = %v, want %v", gotErr, wantErr)
		}
	})
}
