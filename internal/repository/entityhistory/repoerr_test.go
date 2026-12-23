package entityhistory_test

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/db"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
	"github.com/jwwelbor/shark-task-manager/internal/repository/entityhistory"
	"github.com/jwwelbor/shark-task-manager/internal/repository/repoerr"
)

func openEntityHistoryTestDB(t *testing.T) (*sql.DB, *entityhistory.EntityHistoryRepository) {
	t.Helper()
	sqlDB, err := db.InitImmediateDB(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("InitImmediateDB: %v", err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	return sqlDB, entityhistory.NewEntityHistoryRepository(dbconn.NewDB(sqlDB))
}

func assertEHDBFailureCause(t *testing.T, name string, err error, cause error, substr string) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s: expected error, got nil", name)
	}
	if !errors.Is(err, repoerr.ErrDatabaseFailure) {
		t.Fatalf("%s: error %v does not match repoerr.ErrDatabaseFailure", name, err)
	}
	if cause != nil && !errors.Is(err, cause) {
		t.Fatalf("%s: error %v does not preserve cause %v", name, err, cause)
	}
	if substr != "" && !strings.Contains(err.Error(), substr) {
		t.Fatalf("%s: error %q does not contain %q", name, err.Error(), substr)
	}
}

func TestEntityHistory_I04_ErrorAndNoRowContracts(t *testing.T) {
	t.Run("latest_status_tx_maps_no_rows_to_err_not_found", func(t *testing.T) {
		sqlDB, repo := openEntityHistoryTestDB(t)
		ctx := context.Background()

		tx, err := sqlDB.BeginTx(ctx, nil)
		if err != nil {
			t.Fatalf("BeginTx: %v", err)
		}
		defer func() { _ = tx.Rollback() }()

		_, err = repo.LatestStatusTx(ctx, tx, models.EntityTypeTask, 42)
		if !errors.Is(err, repoerr.ErrNotFound) {
			t.Fatalf("LatestStatusTx empty history: error = %v, want repoerr.ErrNotFound", err)
		}
	})

	t.Run("get_last_non_terminal_status_preserves_empty_contract", func(t *testing.T) {
		_, repo := openEntityHistoryTestDB(t)
		checkEHLastNonTerminalEmpty(t, repo)
	})

	t.Run("cancelled_context_preserves_cause", func(t *testing.T) {
		sqlDB, repo := openEntityHistoryTestDB(t)
		checkEHCancelledContext(t, sqlDB, repo)
	})

	t.Run("closed_db_preserves_cause", func(t *testing.T) {
		sqlDB, repo := openEntityHistoryTestDB(t)
		_ = sqlDB.Close()
		checkEHClosedDB(t, repo)
	})
}

func checkEHLastNonTerminalEmpty(t *testing.T, repo *entityhistory.EntityHistoryRepository) {
	t.Helper()
	ctx := context.Background()

	status, found, err := repo.GetLastNonTerminalStatus(ctx, models.EntityTypeTask, 42, []string{"completed"})
	if err != nil {
		t.Fatalf("GetLastNonTerminalStatus empty: unexpected err = %v", err)
	}
	if found || status != "" {
		t.Fatalf("GetLastNonTerminalStatus empty: got (%q, %v), want (\"\", false)", status, found)
	}

	entry := &models.EntityHistory{
		EntityType: models.EntityTypeTask,
		EntityID:   42,
		ToStatus:   "completed",
		ChangedAt:  time.Now().UTC(),
	}
	if err := repo.Create(ctx, entry); err != nil {
		t.Fatalf("Create terminal entry: %v", err)
	}

	status, found, err = repo.GetLastNonTerminalStatus(ctx, models.EntityTypeTask, 42, []string{"completed"})
	if err != nil {
		t.Fatalf("GetLastNonTerminalStatus only terminal: unexpected err = %v", err)
	}
	if found || status != "" {
		t.Fatalf("GetLastNonTerminalStatus only terminal: got (%q, %v), want (\"\", false)", status, found)
	}
}

func checkEHCancelledContext(t *testing.T, sqlDB *sql.DB, repo *entityhistory.EntityHistoryRepository) {
	t.Helper()
	tx, err := sqlDB.BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatalf("BeginTx: %v", err)
	}
	defer func() { _ = tx.Rollback() }()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	entry := &models.EntityHistory{
		EntityType: models.EntityTypeTask,
		EntityID:   1,
		ToStatus:   "in_progress",
		ChangedAt:  time.Now().UTC(),
	}

	assertEHDBFailureCause(t, "Create", repo.Create(ctx, entry), context.Canceled, "")
	assertEHDBFailureCause(t, "CreateTx", repo.CreateTx(ctx, tx, entry), context.Canceled, "")
	_, err = repo.ListByEntity(ctx, models.EntityTypeTask, 1)
	assertEHDBFailureCause(t, "ListByEntity", err, context.Canceled, "")
	_, _, err = repo.GetLastNonTerminalStatus(ctx, models.EntityTypeTask, 1, []string{"completed"})
	assertEHDBFailureCause(t, "GetLastNonTerminalStatus", err, context.Canceled, "")
	_, err = repo.LatestStatusTx(ctx, tx, models.EntityTypeTask, 1)
	assertEHDBFailureCause(t, "LatestStatusTx", err, context.Canceled, "")
	_, err = repo.ListRecentAcrossEntities(ctx, entityhistory.ListRecentAcrossEntitiesOptions{Limit: 5})
	assertEHDBFailureCause(t, "ListRecentAcrossEntities", err, context.Canceled, "")
}

func checkEHClosedDB(t *testing.T, repo *entityhistory.EntityHistoryRepository) {
	t.Helper()
	ctx := context.Background()

	entry := &models.EntityHistory{
		EntityType: models.EntityTypeTask,
		EntityID:   1,
		ToStatus:   "in_progress",
		ChangedAt:  time.Now().UTC(),
	}

	assertEHDBFailureCause(t, "Create", repo.Create(ctx, entry), nil, "database is closed")
	_, err := repo.ListByEntity(ctx, models.EntityTypeTask, 1)
	assertEHDBFailureCause(t, "ListByEntity", err, nil, "database is closed")
	_, _, err = repo.GetLastNonTerminalStatus(ctx, models.EntityTypeTask, 1, nil)
	assertEHDBFailureCause(t, "GetLastNonTerminalStatus", err, nil, "database is closed")
	_, err = repo.ListRecentAcrossEntities(ctx, entityhistory.ListRecentAcrossEntitiesOptions{Limit: 5})
	assertEHDBFailureCause(t, "ListRecentAcrossEntities", err, nil, "database is closed")
}
