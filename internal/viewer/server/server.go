// Package server provides the importable StartServer entry point for the
// shark web dashboard. It is used by both cmd/server/main.go (thin wrapper)
// and internal/cli/commands/web.go (shark web command).
//
// The package lives in internal/viewer/server (NOT cmd/server) so that it can
// be imported by the CLI without creating a circular dependency.
package server

import (
	"context"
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
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	viewerassets "github.com/jwwelbor/shark-task-manager/internal/viewer"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
)

// shutdownTimeout is the maximum time the server waits for in-flight requests
// to complete before forcibly closing connections on shutdown.
const shutdownTimeout = 30 * time.Second

// viewerCSP is a defense-in-depth Content-Security-Policy for viewer.html.
// 'unsafe-inline' remains until E45 modularizes the single-file SPA;
// DOMPurify is the primary XSS mitigation for rendered Markdown.
const viewerCSP = "default-src 'self'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; connect-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'"

// Options configures StartServer behaviour.
type Options struct {
	// Listener is a pre-bound net.Listener. If non-nil, the server will use it
	// instead of binding opts.Addr. Useful for tests and for the CLI (shark web)
	// which binds a port before forking the server goroutine.
	Listener net.Listener

	// Addr is the TCP address to bind when Listener is nil.
	// Defaults to ":8080" when both Listener and Addr are unset.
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
//  2. Call WireServices(db, projectRoot) to build the service graph.
//  3. Build http.ServeMux: SPA at GET /, vendored JS, health, CRUD, and viewer routes.
//  4. Wrap mux in otelhttp.NewHandler.
//  5. Bind listener (opts.Listener if provided, else opts.Addr / ":8080").
//  6. Close opts.Ready (if non-nil) after binding, before blocking on Serve.
//  7. On ctx.Done(): call srv.Shutdown with 30-second timeout.
//  8. Translate http.ErrServerClosed → nil.
//  9. When opts.DB was non-nil (caller-provided): do NOT call db.Close().
func StartServer(ctx context.Context, opts Options) error {
	repoDB, closeDB, err := resolveDB(ctx, opts)
	if err != nil {
		return err
	}
	if closeDB {
		defer repoDB.Close()
	}

	projectRoot := opts.ProjectRoot
	if projectRoot == "" {
		projectRoot = "."
	}

	mux, err := buildMux(repoDB, WireServices(repoDB, projectRoot))
	if err != nil {
		return err
	}

	ln, err := listenOrDefault(opts)
	if err != nil {
		return err
	}

	srv := &http.Server{Handler: otelhttp.NewHandler(mux, "shark-api")}
	if opts.Ready != nil {
		close(opts.Ready)
	}

	return serveUntilDone(ctx, srv, ln)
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

func buildMux(repoDB *repository.DB, svcs *ServiceContainer) (*http.ServeMux, error) {
	mux := http.NewServeMux()
	if err := registerStaticRoutes(mux); err != nil {
		return nil, err
	}
	registerHealthRoute(mux, repoDB)
	registerAPIRoutes(mux, svcs)
	slog.Info("API routes registered", "prefix", "/api/v1")
	return mux, nil
}

func registerStaticRoutes(mux *http.ServeMux) error {
	vendorSub, err := fs.Sub(viewerassets.VendorFS, "assets/vendor")
	if err != nil {
		return fmt.Errorf("mount vendor assets: %w", err)
	}

	// SPA: serve the embedded viewer.html at GET / with defense-in-depth headers.
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Type", "text/html; charset=utf-8")
		h.Set("Content-Security-Policy", viewerCSP)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		_, _ = w.Write(viewerassets.ViewerHTML)
	})

	// Vendored JS assets: allowlist top-level .js files only (no directory listings).
	mux.HandleFunc("GET /assets/vendor/{file}", func(w http.ResponseWriter, r *http.Request) {
		serveVendorJS(w, r, vendorSub, r.PathValue("file"))
	})
	return nil
}

func serveVendorJS(w http.ResponseWriter, r *http.Request, vendorSub fs.FS, name string) {
	if name == "" || !strings.HasSuffix(name, ".js") || strings.Contains(name, "/") {
		http.NotFound(w, r)
		return
	}
	info, err := fs.Stat(vendorSub, name)
	if err != nil || info.IsDir() {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	http.ServeFileFS(w, r, vendorSub, name)
}

func registerHealthRoute(mux *http.ServeMux, repoDB *repository.DB) {
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		if err := repoDB.Ping(); err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = fmt.Fprintf(w, "Database unavailable: %v", err)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprint(w, "OK")
	})
}

func registerAPIRoutes(mux *http.ServeMux, svcs *ServiceContainer) {
	api.NewTaskHandler(svcs.TaskService).RegisterRoutes(mux)
	api.NewFeatureHandler(svcs.FeatureService).RegisterRoutes(mux)
	api.NewEpicHandler(svcs.EpicService).RegisterRoutes(mux)
	api.NewQuestionHandler(svcs.QuestionService).RegisterRoutes(mux)

	viewer.NewViewerHandler(svcs.ViewerService).RegisterRoutes(mux, "/api/v1/viewer")
	viewer.NewMutationHandler(svcs.MutationService).RegisterRoutes(mux, "/api/v1/viewer")

	editHandler := viewer.NewEditHandler(svcs.EditSvc)
	mux.Handle("PUT /api/v1/edit/file", viewer.WithLocalCORS(http.HandlerFunc(editHandler.PutFile)))
	mux.Handle("OPTIONS /api/v1/edit/file", viewer.WithLocalCORS(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})))
}

func listenOrDefault(opts Options) (net.Listener, error) {
	if opts.Listener != nil {
		return opts.Listener, nil
	}
	addr := opts.Addr
	if addr == "" {
		addr = ":8080"
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("failed to listen on %s: %w", addr, err)
	}
	return ln, nil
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
