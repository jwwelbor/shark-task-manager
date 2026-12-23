package dbinit

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/db"
)

// LoadConfigOptions controls error-handling behavior for LoadDatabaseConfig.
type LoadConfigOptions struct {
	// FallbackOnLoadError returns a local SQLite default in defaultDir when
	// loading configPath fails (e.g., missing or unreadable config file).
	FallbackOnLoadError bool
}

// LoadDatabaseConfig reads db.DatabaseConfig from configPath.
// When cfg.RawData is nil or the "database" section is absent, it falls back to
// a local SQLite database inside filepath.Dir(configPath).
// When loading configPath fails, it falls back to defaultDir if
// opts.FallbackOnLoadError is true; otherwise it returns the wrapped load error.
func LoadDatabaseConfig(configPath, defaultDir string, opts LoadConfigOptions) (db.DatabaseConfig, error) {
	mgr := config.NewManager(configPath)
	cfg, err := mgr.Load()
	if err != nil {
		if opts.FallbackOnLoadError {
			return defaultLocalConfig(defaultDir), nil
		}
		return db.DatabaseConfig{}, fmt.Errorf("failed to load config: %w", err)
	}

	return ParseDatabaseConfig(cfg, configPath)
}

// ParseDatabaseConfig extracts db.DatabaseConfig from an already-loaded
// *config.Config without re-reading configPath from disk. When cfg is nil,
// cfg.RawData is nil, or the "database" key is absent, it returns a local
// SQLite default rooted at filepath.Dir(configPath).
func ParseDatabaseConfig(cfg *config.Config, configPath string) (db.DatabaseConfig, error) {
	configDir := filepath.Dir(configPath)
	if cfg == nil || cfg.RawData == nil {
		return defaultLocalConfig(configDir), nil
	}

	dbConfigRaw, ok := cfg.RawData["database"]
	if !ok {
		return defaultLocalConfig(configDir), nil
	}

	dbConfigMap, ok := dbConfigRaw.(map[string]interface{})
	if !ok {
		return db.DatabaseConfig{}, fmt.Errorf("invalid database config format in %s", configPath)
	}

	return populateDBConfigFields(dbConfigMap, configDir), nil
}

// ResolveTursoURL appends the Turso auth token from AuthTokenFile or
// TURSO_AUTH_TOKEN to dbConfig.URL without logging token contents.
func ResolveTursoURL(dbConfig db.DatabaseConfig) (string, error) {
	if dbConfig.AuthTokenFile != "" {
		authToken, err := db.LoadAuthToken(dbConfig.AuthTokenFile)
		if err != nil {
			return "", fmt.Errorf("failed to load Turso auth token: %w", err)
		}
		return db.BuildTursoConnectionString(dbConfig.URL, authToken), nil
	}
	if token := os.Getenv("TURSO_AUTH_TOKEN"); token != "" {
		return db.BuildTursoConnectionString(dbConfig.URL, token), nil
	}
	return dbConfig.URL, nil
}

func defaultLocalConfig(dir string) db.DatabaseConfig {
	return db.DatabaseConfig{
		Backend: "sqlite",
		URL:     filepath.Join(dir, "shark-tasks.db"),
	}
}

func populateDBConfigFields(dbConfigMap map[string]interface{}, configDir string) db.DatabaseConfig {
	dbConfig := db.DatabaseConfig{}
	if backend, ok := dbConfigMap["backend"].(string); ok {
		dbConfig.Backend = os.ExpandEnv(backend)
	}
	if url, ok := dbConfigMap["url"].(string); ok {
		dbConfig.URL = os.ExpandEnv(url)
	}
	if authTokenFile, ok := dbConfigMap["auth_token_file"].(string); ok {
		dbConfig.AuthTokenFile = os.ExpandEnv(authTokenFile)
	}
	if embeddedReplica, ok := dbConfigMap["embedded_replica"].(bool); ok {
		dbConfig.EmbeddedReplica = embeddedReplica
	}
	if skipMigrations, ok := dbConfigMap["skip_migrations"].(bool); ok {
		dbConfig.SkipMigrations = skipMigrations
	}
	if dbConfig.Backend == "" {
		dbConfig.Backend = "sqlite"
	}
	if dbConfig.URL == "" {
		dbConfig.URL = filepath.Join(configDir, "shark-tasks.db")
	}
	return dbConfig
}
