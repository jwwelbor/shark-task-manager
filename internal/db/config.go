package db

import (
	"fmt"
	"strings"
)

// DatabaseConfig holds configuration for database backend selection
type DatabaseConfig struct {
	// Backend specifies the database type: "local" (SQLite) or "turso" (cloud)
	Backend string `json:"backend,omitempty"`

	// URL is the database connection string or file path
	// For local: "./shark-tasks.db" or absolute path
	// For turso: "libsql://your-db.turso.io" or "https://your-db.turso.io"
	URL string `json:"url,omitempty"`

	// AuthTokenFile is the path to a file containing the Turso auth token
	// Should be outside project directory with permissions 600
	AuthTokenFile string `json:"auth_token_file,omitempty"`

	// EmbeddedReplica enables offline mode with local replica that syncs to cloud
	// Only valid for turso backend
	EmbeddedReplica bool `json:"embedded_replica,omitempty"`

	// SkipMigrations skips the structural drift check when a Turso database is
	// already on the current schema version, which leaves one single-row query
	// at startup. A database behind that version is still upgraded.
	SkipMigrations bool `json:"skip_migrations,omitempty"`
}

func validateBackendURL(backend, rawURL string) error {
	isTursoScheme := strings.HasPrefix(rawURL, "libsql://") || strings.HasPrefix(rawURL, "https://")
	if backend == "turso" {
		if !isTursoScheme {
			return fmt.Errorf("turso backend requires URL starting with 'libsql://' or 'https://', got: %s", RedactDatabaseURL(rawURL))
		}
		return nil
	}
	if isTursoScheme {
		return fmt.Errorf("local/sqlite backend requires file path, not URL: %s", RedactDatabaseURL(rawURL))
	}
	return nil
}

// Validate checks if the DatabaseConfig is valid
func (dc *DatabaseConfig) Validate() error {
	if dc == nil {
		return nil // nil config is valid (uses defaults)
	}

	// Embedded replica mode is not yet implemented; reject before URL/backend checks
	if dc.EmbeddedReplica {
		return fmt.Errorf("embedded_replica mode is not supported")
	}

	// Validate URL is provided
	if dc.URL == "" {
		return fmt.Errorf("database URL cannot be empty")
	}

	// If backend is empty, auto-detection will be used (valid)
	if dc.Backend == "" {
		return nil
	}

	// Validate backend if provided
	validBackends := map[string]bool{
		"local":  true,
		"sqlite": true, // alias for local
		"turso":  true,
	}

	if !validBackends[dc.Backend] {
		return fmt.Errorf("invalid database backend %q; must be 'local', 'sqlite', or 'turso'", dc.Backend)
	}

	return validateBackendURL(dc.Backend, dc.URL)
}

// DetectBackendFromURL automatically detects the backend type from a database URL.
// Delegates directly to DetectBackend ("turso" for libsql:// or https:// URLs, "sqlite" otherwise).
func DetectBackendFromURL(url string) string {
	return DetectBackend(url)
}
