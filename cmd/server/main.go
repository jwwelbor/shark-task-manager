package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/observability"
	"github.com/jwwelbor/shark-task-manager/internal/projectroot"
	viewerserver "github.com/jwwelbor/shark-task-manager/internal/viewer/server"
)

func resolveServerRoot() string {
	root, _ := projectroot.FindProjectRoot()
	if root == "" {
		return "."
	}
	return root
}

// serverAddr returns the loopback TCP address to bind. It checks the PORT
// environment variable first, then falls back to 127.0.0.1:8080.
func serverAddr() string {
	if port := os.Getenv("PORT"); port != "" {
		return "127.0.0.1:" + port
	}
	return "127.0.0.1:8080"
}

func main() {
	root := resolveServerRoot()
	// Initialize observability (tracing, metrics, structured logging).
	// Loads config from .sharkconfig.json under project root; defaults to disabled if missing.
	cfg := loadObservabilityConfig(root)
	shutdown, err := observability.InitProviderWithRoot(cfg, root)
	if err != nil {
		slog.Warn("Failed to initialize observability provider", "error", err)
	} else {
		defer func() {
			if shutdownErr := shutdown(context.Background()); shutdownErr != nil {
				slog.Error("Observability provider shutdown error", "error", shutdownErr)
			}
		}()
	}
	logCloser := observability.InitLoggerWithRoot(cfg, root)
	if logCloser != nil {
		defer func() {
			if closeErr := logCloser.Close(); closeErr != nil {
				slog.Error("Log file close error", "error", closeErr)
			}
		}()
	}

	// Build a context that is cancelled on SIGINT/SIGTERM so StartServer can
	// initiate graceful shutdown.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := viewerserver.StartServer(ctx, viewerserver.Options{Addr: serverAddr(), ProjectRoot: root}); err != nil {
		fmt.Fprintf(os.Stderr, "server error: %v\n", err)
		slog.Error("Server stopped with error", "error", err)
		os.Exit(1)
	}
}

// loadObservabilityConfig loads the observability configuration from .sharkconfig.json
// inside projectRoot. Returns a zero-value config (disabled) if missing or unreadable.
func loadObservabilityConfig(projectRoot string) config.ObservabilityConfig {
	mgr := config.NewManager(filepath.Join(projectRoot, ".sharkconfig.json"))
	cfg, err := mgr.Load()
	if err != nil || cfg == nil {
		return config.ObservabilityConfig{}
	}
	return cfg.GetObservability()
}
