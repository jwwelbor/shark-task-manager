package cli

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"

	"github.com/jwwelbor/shark-task-manager/internal/repository"
)

// errDBContainerClosed marks a retiring dbContainer whose ownership was taken
// by CloseDB/ResetDB before initialization began, signaling concurrent GetDB
// callers to retry against the newly swapped container.
var errDBContainerClosed = errors.New("database closed before initialization completed")

// dbContainer holds the database connection and its initialization state.
// Using a container struct makes ResetDB() safe: we swap the entire
// container atomically instead of reassigning individual sync.Once values
// (which would be a data race if any goroutine is mid-initialization).
type dbContainer struct {
	db       *repository.DB
	initOnce sync.Once
	initErr  error
}

// globalDBContainer is accessed only through loadDBContainer / storeDBContainer.
// Using atomic pointer operations ensures that a call to ResetDB()
// is immediately visible to any goroutine that subsequently calls
// GetDB(), without requiring a separate mutex.
//
//nolint:gochecknoglobals // Intentional package-level singleton for CLI entry points.
var globalDBContainer atomic.Pointer[dbContainer]

func init() {
	storeDBContainer(new(dbContainer))
}

func loadDBContainer() *dbContainer {
	if c := globalDBContainer.Load(); c != nil {
		return c
	}
	c := new(dbContainer)
	if globalDBContainer.CompareAndSwap(nil, c) {
		return c
	}
	return globalDBContainer.Load()
}

func storeDBContainer(c *dbContainer) {
	globalDBContainer.Store(c)
}

// GetDB returns the global database connection, initializing it if needed.
// This is the ONLY function commands should call to get database access.
//
// The database is initialized lazily on first call using the existing
// initDatabase() function which is cloud-aware and reads .sharkconfig.json.
//
// Usage:
//
//	repoDb, err := GetDB(cmd.Context())
//	if err != nil {
//	    return fmt.Errorf("failed to get database: %w", err)
//	}
func GetDB(ctx context.Context) (*repository.DB, error) {
	// Handle nil context (Cobra commands don't set context by default)
	if ctx == nil {
		ctx = context.Background()
	}

	for {
		c := loadDBContainer()
		c.initOnce.Do(func() {
			c.db, c.initErr = initDatabase(ctx)
		})
		if errors.Is(c.initErr, errDBContainerClosed) {
			continue
		}
		if c.initErr != nil {
			return nil, c.initErr
		}
		return c.db, nil
	}
}

// CloseDB closes the global database connection.
// Called automatically by root command's PersistentPostRunE hook.
// It's safe to call multiple times (subsequent calls are no-ops).
func CloseDB() error {
	c := globalDBContainer.Swap(new(dbContainer))
	if c == nil {
		return nil
	}
	c.initOnce.Do(func() {
		c.initErr = errDBContainerClosed
	})
	if c.db != nil {
		return c.db.Close()
	}
	return nil
}

// ResetDB clears the global database state.
// This is intended for testing only - DO NOT use in production code.
// It allows tests to reset state between test cases.
func ResetDB() {
	_ = CloseDB()
}
