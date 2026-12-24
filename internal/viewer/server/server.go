// Package server provides the importable StartServer entry point for the
// shark web dashboard. It is used by both cmd/server/main.go (thin wrapper)
// and internal/cli/commands/web.go (shark web command).
//
// The package lives in internal/viewer/server (NOT cmd/server) so that it can
// be imported by the CLI without creating a circular dependency.
package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/api"
	"github.com/jwwelbor/shark-task-manager/internal/api/viewer"
	"github.com/jwwelbor/shark-task-manager/internal/dbinit"
	"github.com/jwwelbor/shark-task-manager/internal/projectroot"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	viewerassets "github.com/jwwelbor/shark-task-manager/internal/viewer"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
)

// defaultListenAddr restricts StartServer to loopback by default.
const defaultListenAddr = "127.0.0.1:8080"

// shutdownTimeout is the maximum time the server waits for in-flight requests
// to complete before forcibly closing connections on shutdown.
const shutdownTimeout = 30 * time.Second

// HTTP server timeouts protecting against slowloris and unbounded connections.
const (
	serverReadHeaderTimeout = 10 * time.Second
	serverReadTimeout       = 30 * time.Second
	serverWriteTimeout      = 60 * time.Second
	serverIdleTimeout       = 120 * time.Second
)

// viewerCSP is a defense-in-depth Content-Security-Policy for viewer.html.
// script-src 'self' blocks all inline scripts and event handlers; style-src
// retains 'unsafe-inline' solely for vendored mermaid@10.9.8 (which creates
// un-nonced <style> elements and SVG style= attributes) and runtime data styles.
const viewerCSP = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self'; connect-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'"

// Options configures StartServer behaviour.
type Options struct {
	// Listener is a pre-bound net.Listener. If non-nil, the server will use it
	// instead of binding opts.Addr. Useful for tests and for the CLI (shark web)
	// which binds a port before forking the server goroutine.
	Listener net.Listener

	// Addr is the TCP address to bind when Listener is nil.
	// Defaults to "127.0.0.1:8080" when both Listener and Addr are unset.
	Addr string

	// ProjectRoot overrides the auto-detected project root used for loading
	// .sharkconfig.json and for wiring services.
	ProjectRoot string

	// DB is an optional pre-initialized *repository.DB. When non-nil,
	// StartServer skips dbinit.Init and does NOT call db.Close() on exit —
	// the caller retains ownership of the connection.
	DB *repository.DB

	// Ready is an optional channel. StartServer closes it after the listener
	// is bound and ready to accept connections, but BEFORE blocking on Serve.
	// Callers can use this to detect readiness without polling.
	Ready chan<- struct{}
}

// StartServer wires the full HTTP server (all routes, CORS, otelhttp) and
// serves until ctx is cancelled, then performs a graceful 30-second shutdown.
//
// Behaviour summary:
//
//  1. If opts.DB is nil:  call dbinit.Init to obtain *repository.DB.
//  2. Bind listener (opts.Listener if provided, else opts.Addr / "127.0.0.1:8080").
//  3. Generate a 32-byte per-session CSRF token and derive allowed origins from the bound port.
//  4. Call WireServicesWithConfig(db, projectRoot) to build the service graph.
//  5. Build http.ServeMux: SPA at GET / (with CSRF meta + security headers), vendored JS, health,
//     and /api/v1/* wrapped in WithAPISecurity.
//  6. Wrap otelhttp.NewHandler(mux) in outermost WithHostAllowlist(boundPort).
//  7. Close opts.Ready (if non-nil) after binding, before blocking on Serve.
//  8. On ctx.Done(): call srv.Shutdown with 30-second timeout.
//  9. Translate http.ErrServerClosed → nil.
//  10. When opts.DB was non-nil (caller-provided): do NOT call db.Close().
func StartServer(ctx context.Context, opts Options) error {
	repoDB, closeDB, err := resolveDB(ctx, opts)
	if err != nil {
		return err
	}
	if closeDB {
		defer repoDB.Close()
	}

	ln, ownsListener, err := listenOrDefault(opts)
	if err != nil {
		return err
	}
	srv, err := buildStartHTTPServer(repoDB, ln, resolveStartProjectRoot(opts.ProjectRoot))
	if err != nil {
		if ownsListener {
			_ = ln.Close()
		}
		return err
	}
	if opts.Ready != nil {
		close(opts.Ready)
	}
	return serveUntilDone(ctx, srv, ln)
}

func resolveStartProjectRoot(configured string) string {
	if configured != "" {
		return configured
	}
	if root, _ := projectroot.FindProjectRoot(); root != "" {
		return root
	}
	return "."
}

func buildStartHTTPServer(repoDB *repository.DB, ln net.Listener, projectRoot string) (*http.Server, error) {
	boundPort, err := listenerPort(ln)
	if err != nil {
		return nil, err
	}
	sessionToken, err := generateSessionToken()
	if err != nil {
		return nil, err
	}
	servicesContainer, err := WireServicesWithConfig(repoDB, projectRoot)
	if err != nil {
		return nil, err
	}
	mux, err := buildMux(repoDB, servicesContainer, boundPort, sessionToken)
	if err != nil {
		return nil, err
	}
	return newHTTPServer(mux, boundPort), nil
}

func newHTTPServer(mux http.Handler, boundPort string) *http.Server {
	return &http.Server{
		Handler:           viewer.WithHostAllowlist(boundPort, otelhttp.NewHandler(mux, "shark-api")),
		ReadHeaderTimeout: serverReadHeaderTimeout,
		ReadTimeout:       serverReadTimeout,
		WriteTimeout:      serverWriteTimeout,
		IdleTimeout:       serverIdleTimeout,
	}
}

func listenerPort(ln net.Listener) (string, error) {
	_, port, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		return "", fmt.Errorf("extract bound port from %q: %w", ln.Addr().String(), err)
	}
	return port, nil
}

func generateSessionToken() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate session CSRF token: %w", err)
	}
	return hex.EncodeToString(buf), nil
}

func injectCSRFToken(html []byte, token string) []byte {
	meta := []byte(`<meta name="shark-csrf-token" content="` + token + `">` + "\n")
	if idx := bytes.Index(html, []byte("</head>")); idx >= 0 {
		out := make([]byte, 0, len(html)+len(meta))
		out = append(out, html[:idx]...)
		out = append(out, meta...)
		out = append(out, html[idx:]...)
		return out
	}
	return html
}

func resolveDB(ctx context.Context, opts Options) (*repository.DB, bool, error) {
	if opts.DB != nil {
		return opts.DB, false, nil
	}
	repoDB, err := dbinit.Init(ctx, dbinit.Options{ProjectRoot: opts.ProjectRoot})
	if err != nil {
		return nil, false, fmt.Errorf("failed to initialize database: %w", err)
	}
	return repoDB, true, nil
}

func buildMux(repoDB *repository.DB, svcs *ServiceContainer, boundPort, sessionToken string) (*http.ServeMux, error) {
	mux := http.NewServeMux()
	if err := registerStaticRoutes(mux, sessionToken); err != nil {
		return nil, err
	}
	registerHealthRoute(mux, repoDB)
	registerAPIRoutes(mux, svcs, boundPort, sessionToken)
	slog.Info("API routes registered", "prefix", "/api/v1")
	return mux, nil
}

func registerStaticRoutes(mux *http.ServeMux, sessionToken string) error {
	cssSub, err := fs.Sub(viewerassets.CSSFS, "assets/css")
	if err != nil {
		return fmt.Errorf("mount css assets: %w", err)
	}
	jsSub, err := fs.Sub(viewerassets.JSFS, "assets/js")
	if err != nil {
		return fmt.Errorf("mount js assets: %w", err)
	}
	vendorSub, err := fs.Sub(viewerassets.VendorFS, "assets/vendor")
	if err != nil {
		return fmt.Errorf("mount vendor assets: %w", err)
	}

	viewerHTML := injectCSRFToken(viewerassets.ViewerHTML, sessionToken)

	// SPA: serve the embedded viewer.html at GET / with defense-in-depth headers.
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Type", "text/html; charset=utf-8")
		h.Set("Content-Security-Policy", viewerCSP)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "no-store")
		// Headers and status are committed; client disconnects cannot be recovered here.
		_, _ = w.Write(viewerHTML)
	})

	// Flat embedded assets: allowlist top-level matching extensions only (no directory listings).
	mux.HandleFunc("GET /assets/css/{file}", func(w http.ResponseWriter, r *http.Request) {
		serveFlatAsset(w, r, cssSub, r.PathValue("file"), ".css", "text/css; charset=utf-8")
	})
	mux.HandleFunc("GET /assets/js/{file}", func(w http.ResponseWriter, r *http.Request) {
		serveFlatAsset(w, r, jsSub, r.PathValue("file"), ".js", "text/javascript; charset=utf-8")
	})
	mux.HandleFunc("GET /assets/vendor/{file}", func(w http.ResponseWriter, r *http.Request) {
		serveFlatAsset(w, r, vendorSub, r.PathValue("file"), ".js", "text/javascript; charset=utf-8")
	})
	return nil
}

func serveFlatAsset(w http.ResponseWriter, r *http.Request, subFS fs.FS, name, ext, contentType string) {
	if name == "" || !strings.HasSuffix(name, ext) || strings.ContainsAny(name, `/\`) {
		http.NotFound(w, r)
		return
	}
	info, err := fs.Stat(subFS, name)
	if err != nil || info.IsDir() {
		http.NotFound(w, r)
		return
	}
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Type", contentType)
	http.ServeFileFS(w, r, subFS, name)
}

func registerHealthRoute(mux *http.ServeMux, repoDB *repository.DB) {
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		if err := repoDB.Ping(); err != nil {
			slog.Warn("health check database ping failed", "error", err)
			w.WriteHeader(http.StatusServiceUnavailable)
			// Headers/status are committed; do not expose internal DB errors to HTTP callers.
			_, _ = fmt.Fprint(w, "Database unavailable")
			return
		}
		w.WriteHeader(http.StatusOK)
		// Best-effort write after status 200 is committed.
		_, _ = fmt.Fprint(w, "OK")
	})
}

func registerAPIRoutes(mux *http.ServeMux, svcs *ServiceContainer, boundPort, sessionToken string) {
	apiMux := http.NewServeMux()
	api.NewTaskHandler(svcs.TaskService).RegisterRoutes(apiMux)
	api.NewFeatureHandler(svcs.FeatureService).RegisterRoutes(apiMux)
	api.NewEpicHandler(svcs.EpicService).RegisterRoutes(apiMux)
	api.NewQuestionHandler(svcs.QuestionService).RegisterRoutes(apiMux)

	viewer.NewViewerHandler(svcs.ViewerService).RegisterRoutes(apiMux, "/api/v1/viewer")
	viewer.NewMutationHandler(svcs.MutationService).RegisterRoutes(apiMux, "/api/v1/viewer")

	editHandler := viewer.NewEditHandler(svcs.EditSvc)
	// WithAPISecurity below is the single CORS/preflight/CSRF boundary for /api/v1/*.
	apiMux.HandleFunc("PUT /api/v1/edit/file", editHandler.PutFile)

	allowedOrigins := viewer.AllowedLoopbackOrigins(boundPort)
	mux.Handle("/api/v1/", viewer.WithAPISecurity(allowedOrigins, sessionToken, apiMux))
}

func listenOrDefault(opts Options) (net.Listener, bool, error) {
	if opts.Listener != nil {
		return opts.Listener, false, nil
	}
	addr := opts.Addr
	if addr == "" {
		addr = defaultListenAddr
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, false, fmt.Errorf("failed to listen on %s: %w", addr, err)
	}
	return ln, true, nil
}

func serveUntilDone(ctx context.Context, srv *http.Server, ln net.Listener) error {
	srvErr := make(chan error, 1)
	go func() {
		slog.Info("Starting server", "addr", ln.Addr().String())
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			srvErr <- err
		} else {
			srvErr <- nil
		}
	}()

	select {
	case err := <-srvErr:
		return err
	case <-ctx.Done():
		slog.Info("Shutdown signal received; stopping server")
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()

	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("server shutdown error: %w", err)
	}
	if err := <-srvErr; err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("server error during shutdown: %w", err)
	}

	slog.Info("Server stopped gracefully")
	return nil
}
