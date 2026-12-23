package planhierarchy

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/db"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
	"github.com/jwwelbor/shark-task-manager/internal/repository/repoerr"
)

func openPlanHierarchyTestDB(t *testing.T) (*sql.DB, *Repository) {
	t.Helper()
	sqlDB, err := db.InitImmediateDB(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("InitImmediateDB: %v", err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	return sqlDB, NewRepository(dbconn.NewDB(sqlDB))
}

func assertPHDBFailureCause(t *testing.T, name string, err error, cause error, substr string) {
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

func TestPlanHierarchy_RepoErrContract(t *testing.T) {
	t.Run("missing_leaf_returns_parent_not_found_nil_err", func(t *testing.T) {
		_, repo := openPlanHierarchyTestDB(t)
		checkPHMissingLeaf(t, repo)
	})

	t.Run("cancelled_context_preserves_cause", func(t *testing.T) {
		_, repo := openPlanHierarchyTestDB(t)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		now := time.Now().UTC()

		_, err := repo.ReadDirectChildren(ctx, string(models.EntityTypeEpic), "E01", time.Minute, now)
		assertPHDBFailureCause(t, "epic", err, context.Canceled, "")
		_, err = repo.ReadDirectChildren(ctx, string(models.EntityTypeFeature), "E01-F01", time.Minute, now)
		assertPHDBFailureCause(t, "feature", err, context.Canceled, "")
		_, err = repo.ReadDirectChildren(ctx, string(models.EntityTypeTask), "T-E01-F01-001", time.Minute, now)
		assertPHDBFailureCause(t, "leaf", err, context.Canceled, "")
	})

	t.Run("closed_db_preserves_cause", func(t *testing.T) {
		sqlDB, repo := openPlanHierarchyTestDB(t)
		_ = sqlDB.Close()
		now := time.Now().UTC()

		_, err := repo.ReadDirectChildren(context.Background(), string(models.EntityTypeEpic), "E01", time.Minute, now)
		assertPHDBFailureCause(t, "epic", err, nil, "database is closed")
		_, err = repo.ReadDirectChildren(context.Background(), string(models.EntityTypeFeature), "E01-F01", time.Minute, now)
		assertPHDBFailureCause(t, "feature", err, nil, "database is closed")
		_, err = repo.ReadDirectChildren(context.Background(), string(models.EntityTypeTask), "T-E01-F01-001", time.Minute, now)
		assertPHDBFailureCause(t, "leaf", err, nil, "database is closed")
	})

	t.Run("malformed_dependencies_json_excluded_from_db_failure", func(t *testing.T) {
		sqlDB, _ := openPlanHierarchyTestDB(t)
		checkPHMalformedDependenciesJSON(t, sqlDB)
	})
}

func checkPHMissingLeaf(t *testing.T, repo *Repository) {
	t.Helper()
	now := time.Now().UTC()

	for _, entityType := range []models.EntityType{
		models.EntityTypeTask,
		models.EntityTypeBug,
		models.EntityTypeChange,
		models.EntityTypeTechDebt,
	} {
		snap, err := repo.ReadDirectChildren(context.Background(), string(entityType), "MISSING-1", time.Minute, now)
		if err != nil {
			t.Fatalf("ReadDirectChildren(%s): unexpected err = %v", entityType, err)
		}
		if snap.ParentFound {
			t.Fatalf("ReadDirectChildren(%s): ParentFound = true, want false", entityType)
		}
		if len(snap.Children) != 0 {
			t.Fatalf("ReadDirectChildren(%s): len(Children) = %d, want 0", entityType, len(snap.Children))
		}
	}
}

func checkPHMalformedDependenciesJSON(t *testing.T, sqlDB *sql.DB) {
	t.Helper()
	rows, err := sqlDB.QueryContext(
		context.Background(),
		`SELECT 1, 'T-E01-F01-001', 'Title', 'todo', NULL, NULL, 0, '{not-json'`,
	)
	if err != nil {
		t.Fatalf("query synthetic row: %v", err)
	}
	defer rows.Close()

	_, err = scanFeatureTasks(rows, "E01-F01")
	if err == nil {
		t.Fatal("scanFeatureTasks: expected json decode error, got nil")
	}
	if errors.Is(err, repoerr.ErrDatabaseFailure) {
		t.Fatalf("scanFeatureTasks: json decode error %v must NOT wrap repoerr.ErrDatabaseFailure", err)
	}
	var syntaxErr *json.SyntaxError
	if !errors.As(err, &syntaxErr) {
		t.Fatalf("scanFeatureTasks: error %v does not wrap *json.SyntaxError", err)
	}
}
