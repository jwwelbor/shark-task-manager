package dbinit

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"

	"github.com/jwwelbor/shark-task-manager/internal/db"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
)

// Options controls how Init resolves the project root and config file.
type Options struct {
	// ProjectRoot is the explicit project root directory.
	// If empty, Init walks up from the current working directory looking
	// for .sharkconfig.json, shark-tasks.db, or .git/ (in that order of
	// preference), mirroring cli.FindProjectRoot behaviour.
	ProjectRoot string

	// ConfigPath is an optional override for the configuration file path.
	// If empty, defaults to filepath.Join(resolvedProjectRoot, ".sharkconfig.json").
	ConfigPath string

	// DBPath overrides .sharkconfig.json database selection with local SQLite at DBPath.
	// EmbeddedReplica is still validated after this override so unsupported configs fail fast.
	DBPath string
}

// Init returns a cloud-aware *repository.DB by reading .sharkconfig.json to
// choose between a local SQLite backend and a Turso cloud backend.
//
// It honours the following settings in the database section of .sharkconfig.json:
//   - backend: "sqlite" | "local" | "" → local SQLite via db.InitImmediateDB
//   - backend: "turso"                 → Turso cloud via the driver registry
//   - skip_migrations: true            → uses db.ApplySchemaIfNeeded (fast path)
//   - auth_token_file                  → loaded via db.LoadAuthToken
//
// Returns an error for any unsupported backend value.
func Init(ctx context.Context, opts Options) (*repository.DB, error) {
	projectRoot, configPath, err := resolveRoots(opts)
	if err != nil {
		return nil, err
	}

	dbConfig, err := LoadDatabaseConfig(configPath, projectRoot, LoadConfigOptions{FallbackOnLoadError: true})
	if err != nil {
		return nil, fmt.Errorf("failed to load database config: %w", err)
	}
	if opts.DBPath != "" {
		dbConfig.Backend = "sqlite"
		dbConfig.URL = opts.DBPath
	}
	if err := dbConfig.Validate(); err != nil {
		return nil, fmt.Errorf("invalid database config: %w", err)
	}

	switch dbConfig.Backend {
	case "sqlite", "local", "":
		backupPolicy, err := loadBackupPolicy(configPath)
		if err != nil {
			return nil, fmt.Errorf("failed to load backup config: %w", err)
		}
		return initLocal(dbConfig, backupPolicy)
	case "turso":
		return initTurso(ctx, dbConfig)
	default:
		return nil, fmt.Errorf("unsupported database backend: %q", dbConfig.Backend)
	}
}

// MustInit is like Init but panics on error, suitable for CLI entry points that
// use fail-fast semantics.
func MustInit(ctx context.Context, opts Options) *repository.DB {
	repoDb, err := Init(ctx, opts)
	if err != nil {
		panic(fmt.Sprintf("dbinit: failed to initialize database: %v", err))
	}
	return repoDb
}

// resolveRoots resolves the project root and config file path from opts.
func resolveRoots(opts Options) (projectRoot, configPath string, err error) {
	if opts.ProjectRoot != "" {
		projectRoot = opts.ProjectRoot
	} else {
		projectRoot, err = findProjectRoot("")
		if err != nil {
			return "", "", fmt.Errorf("failed to find project root: %w", err)
		}
	}

	if opts.ConfigPath != "" {
		configPath = opts.ConfigPath
	} else {
		configPath = filepath.Join(projectRoot, ".sharkconfig.json")
	}

	return projectRoot, configPath, nil
}

// initLocal initialises a local SQLite database and wraps it in *repository.DB.
func initLocal(dbConfig db.DatabaseConfig, backupPolicy BackupPolicy) (*repository.DB, error) {
	dbPath := dbConfig.URL
	if err := ensureLocalBackup(dbPath, backupPolicy); err != nil {
		return nil, fmt.Errorf("failed to prepare local database backup for %q: %w", db.RedactDatabaseURL(dbPath), db.RedactAuthTokenInError(err))
	}
	sqlDB, err := db.InitImmediateDB(dbPath)
	if err != nil {
		return nil, fmt.Errorf("failed to initialize local database at %q: %w", db.RedactDatabaseURL(dbPath), db.RedactAuthTokenInError(err))
	}
	return repository.NewDB(sqlDB), nil
}

type sqlDBProvider interface {
	GetSQLDB() (*sql.DB, error)
}

// initTurso initialises a Turso cloud database, applies schema/migrations
// (honouring skip_migrations), and wraps the result in *repository.DB.
func initTurso(ctx context.Context, dbConfig db.DatabaseConfig) (*repository.DB, error) {
	urlWithToken, err := ResolveTursoURL(dbConfig)
	if err != nil {
		return nil, err
	}
	dbConfig.URL = urlWithToken

	if err := dbConfig.Validate(); err != nil {
		return nil, fmt.Errorf("invalid Turso database config: %w", err)
	}

	database, err := db.InitDatabase(ctx, dbConfig)
	if err != nil {
		return nil, fmt.Errorf("failed to initialize Turso database: %w", err)
	}
	initialized := false
	defer func() {
		if !initialized {
			_ = database.Close() // best-effort cleanup; return init error
		}
	}()

	provider, ok := database.(sqlDBProvider)
	if !ok {
		return nil, fmt.Errorf("expected TursoDriver for turso backend, got %T", database)
	}

	sqlDB, err := provider.GetSQLDB()
	if err != nil {
		return nil, fmt.Errorf("failed to get sql.DB from Turso driver: %w", err)
	}

	if err := applyTursoSchema(sqlDB, dbConfig.SkipMigrations); err != nil {
		return nil, err
	}
	initialized = true
	return repository.NewDB(sqlDB), nil
}

func applyTursoSchema(sqlDB *sql.DB, skipMigrations bool) error {
	if skipMigrations {
		if _, err := db.ApplySchemaIfNeeded(sqlDB); err != nil {
			return fmt.Errorf("failed to apply schema (fast-path): %w", err)
		}
		return nil
	}
	if err := db.ApplySchemaAndMigrations(sqlDB); err != nil {
		return fmt.Errorf("failed to apply schema and migrations: %w", err)
	}
	return nil
}
