package cli

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/jwwelbor/shark-task-manager/internal/db"
	"github.com/jwwelbor/shark-task-manager/internal/dbinit"
)

// GetDatabaseConfig reads database configuration from .sharkconfig.json
// Returns config with fallback to local SQLite if no database section exists
func GetDatabaseConfig(configPath string) (db.DatabaseConfig, error) {
	return dbinit.LoadDatabaseConfig(
		configPath,
		filepath.Dir(configPath),
		dbinit.LoadConfigOptions{FallbackOnLoadError: false},
	)
}

// InitializeDatabaseFromConfig initializes a database connection using config from .sharkconfig.json
// This is the cloud-aware replacement for db.InitDB()
func InitializeDatabaseFromConfig(ctx context.Context, configPath string) (db.Database, error) {
	// Get database config
	dbConfig, err := GetDatabaseConfig(configPath)
	if err != nil {
		return nil, fmt.Errorf("failed to get database config: %w", err)
	}

	// Validate config
	if err := dbConfig.Validate(); err != nil {
		return nil, fmt.Errorf("invalid database config: %w", err)
	}

	// Resolve Turso auth token from auth_token_file or TURSO_AUTH_TOKEN
	if dbConfig.Backend == "turso" {
		urlWithToken, err := dbinit.ResolveTursoURL(dbConfig)
		if err != nil {
			return nil, err
		}
		dbConfig.URL = urlWithToken
	}

	// Initialize database using driver registry
	database, err := db.InitDatabase(ctx, dbConfig)
	if err != nil {
		return nil, fmt.Errorf("failed to initialize database: %w", err)
	}

	return database, nil
}

// GetDatabasePathForBackup returns the database file path for backup operations.
// This function works with the new cloud-aware architecture by reading the database
// configuration and determining if the database can be backed up locally.
//
// Returns:
//   - dbPath: The absolute path to the database file (for local SQLite only)
//   - canBackup: Whether the database supports file-based backups
//   - error: Any error that occurred
//
// For Turso (cloud) databases, this returns canBackup=false since cloud databases
// don't have local file backups.
//
// Usage:
//
//	dbPath, canBackup, err := cli.GetDatabasePathForBackup()
//	if err != nil {
//	    return err
//	}
//	if !canBackup {
//	    // Skip backup for cloud database
//	    return nil
//	}
//	// Create backup using dbPath
func GetDatabasePathForBackup() (dbPath string, canBackup bool, err error) {
	// Find project root
	projectRoot, err := FindProjectRoot()
	if err != nil {
		return "", false, fmt.Errorf("failed to find project root: %w", err)
	}

	// Get config path
	configPath := filepath.Join(projectRoot, ".sharkconfig.json")

	// Get database config
	dbConfig, err := GetDatabaseConfig(configPath)
	if err != nil {
		return "", false, fmt.Errorf("failed to get database config: %w", err)
	}

	// Check if backend is local/SQLite
	if dbConfig.Backend == "turso" {
		// Turso databases don't support local file backups
		return "", false, nil
	}

	// For local/SQLite databases, return the file path
	dbPath = dbConfig.URL

	// Make absolute if relative
	if !filepath.IsAbs(dbPath) {
		dbPath = filepath.Join(projectRoot, dbPath)
	}

	return dbPath, true, nil
}
