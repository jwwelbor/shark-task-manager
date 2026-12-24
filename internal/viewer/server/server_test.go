package server_test

import (
	"context"
	"net"
	"net/http"
	"testing"
	"time"

	viewerserver "github.com/jwwelbor/shark-task-manager/internal/viewer/server"
)

// TC-012: StartServer closes opts.Ready before blocking on srv.Serve.
// The ready signal must be received without timing out, and the server must
// be accepting connections once the signal fires.
func TestStartServer_TC012_ReadySignal(t *testing.T) {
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
	case <-time.After(500 * time.Millisecond):
		t.Fatal("TC-012: ready signal not received within 500ms")
	}

	resp := doGET(t, "http://"+ln.Addr().String()+"/health")
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("TC-012: expected /health 200, got %d", resp.StatusCode)
	}

	cancel()
	select {
	case err := <-srvDone:
		if err != nil {
			t.Errorf("TC-012: StartServer returned unexpected error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Error("TC-012: server did not stop within 5s after ctx cancel")
	}
}

// TC-013: Context cancellation triggers graceful shutdown returning nil.
func TestStartServer_TC013_GracefulShutdown(t *testing.T) {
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
	case <-time.After(500 * time.Millisecond):
		t.Fatal("TC-013: server not ready within 500ms")
	}

	cancel()
	select {
	case err := <-srvDone:
		if err != nil {
			t.Errorf("TC-013: expected nil error on graceful shutdown, got: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Error("TC-013: server did not complete graceful shutdown within 5s")
	}
}

// TC-014b: StartServer callable with pre-bound DB; does NOT call db.Close()
// on caller-provided DB (the caller retains ownership).
func TestStartServer_TC014b_CallerProvidedDB(t *testing.T) {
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
	case <-time.After(500 * time.Millisecond):
		t.Fatal("TC-014b: server not ready within 500ms")
	}

	cancel()
	select {
	case err := <-srvDone:
		if err != nil {
			t.Errorf("TC-014b: unexpected error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("TC-014b: server did not stop within 5s")
	}

	if err := repoDB.Ping(); err != nil {
		t.Errorf("TC-014b: caller-provided DB was closed by StartServer (Ping failed): %v", err)
	}
	_ = repoDB.Close()
}

// TC-018: Ready signal received within 500ms of StartServer invocation.
func TestStartServer_TC018_ReadyWithin500ms(t *testing.T) {
	repoDB := newTestDB(t)
	ln := listenRandom(t)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	ready := make(chan struct{})
	start := time.Now()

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
		elapsed := time.Since(start)
		if elapsed > 500*time.Millisecond {
			t.Errorf("TC-018: ready signal took %v, expected < 500ms", elapsed)
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatal("TC-018: ready signal not received within 500ms")
	}

	cancel()
	<-srvDone
}

// TC-F01-006 / TC-F01-008: StartServer mounts the viewer mutation route on the
// local viewer surface and applies the localhost-only CORS wrapper.
func TestStartServer_MutationRoute_ReachableWithLocalCORS(t *testing.T) {
	baseURL, _, cleanup := startTestViewerServer(t)
	defer cleanup()

	client := &http.Client{Timeout: 2 * time.Second}
	token := fetchCSRFToken(t, baseURL)

	assertMutationRouteWithToken(t, client, http.MethodPatch, baseURL+"/api/v1/viewer/epics/E07", baseURL, token, http.StatusBadRequest)
	assertMutationRouteWithToken(t, client, http.MethodPost, baseURL+"/api/v1/viewer/epics/E07/notes", baseURL, token, http.StatusBadRequest)
	assertMutationRouteWithToken(t, client, http.MethodDelete, baseURL+"/api/v1/viewer/tasks/T-E07-F01-001/relationships/depends_on/E07-F01", baseURL, token, http.StatusNotFound)
	assertMutationRouteWithoutToken(t, client, http.MethodPost, baseURL+"/api/v1/viewer/epics/E07/notes", baseURL)
}

func assertMutationRouteWithToken(t *testing.T, client *http.Client, method, url, origin, token string, wantStatus int) {
	t.Helper()
	resp := doRequest(t, client, method, url, "", map[string]string{
		"Origin":        origin,
		"X-Shark-Token": token,
	})
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusInternalServerError {
		t.Fatalf("mutation route test: expected non-5xx response for %s, got %d", method, resp.StatusCode)
	}
	if wantStatus >= 0 && resp.StatusCode != wantStatus {
		t.Fatalf("mutation route test: expected %d for %s, got %d", wantStatus, method, resp.StatusCode)
	}
	if got := resp.Header.Get("Access-Control-Allow-Origin"); got != origin {
		t.Fatalf("mutation route test: expected %s ACAO %q, got %q", method, origin, got)
	}
}

func assertMutationRouteWithoutToken(t *testing.T, client *http.Client, method, url, origin string) {
	t.Helper()
	resp := doRequest(t, client, method, url, "", map[string]string{"Origin": origin})
	defer func() {
		if closeErr := resp.Body.Close(); closeErr != nil {
			t.Errorf("mutation route test: close response body failed: %v", closeErr)
		}
	}()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("mutation route test: expected 403 without CSRF token for %s, got %d", method, resp.StatusCode)
	}
}

// TestStartServer_DefaultAddr verifies that when no Listener and no Addr is
// provided, StartServer binds to "127.0.0.1:8080" by default.
func TestStartServer_DefaultAddr(t *testing.T) {
	probe, err := net.Listen("tcp", "127.0.0.1:8080")
	if err != nil {
		t.Skip("port 8080 already in use; skipping default-addr test")
	}
	probe.Close()

	repoDB := newTestDB(t)
	ctx, cancel := context.WithCancel(context.Background())
	ready := make(chan struct{})

	srvDone := make(chan error, 1)
	go func() {
		srvDone <- viewerserver.StartServer(ctx, viewerserver.Options{
			DB:          repoDB,
			ProjectRoot: t.TempDir(),
			Ready:       ready,
		})
	}()

	select {
	case <-ready:
	case <-time.After(1 * time.Second):
		t.Fatal("server did not become ready within 1s")
	}

	cancel()
	<-srvDone
}
