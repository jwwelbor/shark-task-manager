package tag_test

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/db"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
	"github.com/jwwelbor/shark-task-manager/internal/repository/repoerr"
	"github.com/jwwelbor/shark-task-manager/internal/repository/tag"
)

func openTagTestDB(t *testing.T) (*sql.DB, *tag.TagRepository, *tag.EntityTagRepository) {
	t.Helper()
	sqlDB, err := db.InitImmediateDB(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("InitImmediateDB: %v", err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	conn := dbconn.NewDB(sqlDB)
	return sqlDB, tag.NewTagRepository(conn), tag.NewEntityTagRepository(conn)
}

func assertDBFailureCause(t *testing.T, name string, err error, cause error, substr string) {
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

func assertNotFoundBoth(t *testing.T, name string, err error) {
	t.Helper()
	if !errors.Is(err, tag.ErrTagNotFound) {
		t.Fatalf("%s: error %v does not match tag.ErrTagNotFound", name, err)
	}
	if !errors.Is(err, repoerr.ErrNotFound) {
		t.Fatalf("%s: error %v does not match repoerr.ErrNotFound", name, err)
	}
}

func TestTag_RepoErrContract(t *testing.T) {
	t.Run("not_found_matches_both_sentinels", func(t *testing.T) {
		_, tagRepo, _ := openTagTestDB(t)
		ctx := context.Background()

		_, err := tagRepo.GetByName(ctx, "missing-tag")
		assertNotFoundBoth(t, "GetByName", err)
		_, err = tagRepo.GetByID(ctx, 99999)
		assertNotFoundBoth(t, "GetByID", err)
		_, err = tagRepo.Rename(ctx, 99999, "new-name")
		assertNotFoundBoth(t, "Rename", err)
		err = tagRepo.Delete(ctx, 99999, false)
		assertNotFoundBoth(t, "Delete", err)
	})

	t.Run("unique_violation_contract", func(t *testing.T) {
		sqlDB, tagRepo, _ := openTagTestDB(t)
		checkTagUniqueViolation(t, sqlDB, tagRepo)
	})

	t.Run("cancelled_context_preserves_cause", func(t *testing.T) {
		_, tagRepo, entityTagRepo := openTagTestDB(t)
		checkTagCancelledContext(t, tagRepo, entityTagRepo)
	})

	t.Run("closed_db_preserves_cause", func(t *testing.T) {
		sqlDB, tagRepo, entityTagRepo := openTagTestDB(t)
		_ = sqlDB.Close()
		checkTagClosedDB(t, tagRepo, entityTagRepo)
	})
}

func checkTagUniqueViolation(t *testing.T, sqlDB *sql.DB, tagRepo *tag.TagRepository) {
	t.Helper()
	ctx := context.Background()

	first, err := tagRepo.Create(ctx, "backend")
	if err != nil {
		t.Fatalf("Create first tag: %v", err)
	}
	if _, err := tagRepo.Create(ctx, "frontend"); err != nil {
		t.Fatalf("Create second tag: %v", err)
	}

	_, err = tagRepo.Create(ctx, "BACKEND")
	if !errors.Is(err, tag.ErrTagConflict) {
		t.Fatalf("Create duplicate: error = %v, want ErrTagConflict", err)
	}

	_, err = tagRepo.Rename(ctx, first.ID, "FRONTEND")
	if !errors.Is(err, tag.ErrTagConflict) {
		t.Fatalf("Rename duplicate: error = %v, want ErrTagConflict", err)
	}

	_, rawErr := sqlDB.ExecContext(ctx, `INSERT INTO tags (name) VALUES (?)`, "BACKEND")
	if !repoerr.IsSQLiteUniqueViolation(rawErr) {
		t.Fatalf("IsSQLiteUniqueViolation(%v) = false, want true", rawErr)
	}
}

func checkTagCancelledContext(t *testing.T, tagRepo *tag.TagRepository, entityTagRepo *tag.EntityTagRepository) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := tagRepo.Create(ctx, "x")
	assertDBFailureCause(t, "TagRepository.Create", err, context.Canceled, "")
	_, err = tagRepo.GetByName(ctx, "x")
	assertDBFailureCause(t, "TagRepository.GetByName", err, context.Canceled, "")
	_, err = tagRepo.GetByID(ctx, 1)
	assertDBFailureCause(t, "TagRepository.GetByID", err, context.Canceled, "")
	_, err = tagRepo.List(ctx)
	assertDBFailureCause(t, "TagRepository.List", err, context.Canceled, "")
	_, err = tagRepo.Rename(ctx, 1, "y")
	assertDBFailureCause(t, "TagRepository.Rename", err, context.Canceled, "")
	err = tagRepo.Delete(ctx, 1, false)
	assertDBFailureCause(t, "TagRepository.Delete", err, context.Canceled, "")

	err = entityTagRepo.Attach(ctx, models.EntityTypeTask, 1, 1)
	assertDBFailureCause(t, "EntityTagRepository.Attach", err, context.Canceled, "")
	err = entityTagRepo.Detach(ctx, models.EntityTypeTask, 1, 1)
	assertDBFailureCause(t, "EntityTagRepository.Detach", err, context.Canceled, "")
	_, err = entityTagRepo.ListByEntity(ctx, models.EntityTypeTask, 1)
	assertDBFailureCause(t, "EntityTagRepository.ListByEntity", err, context.Canceled, "")
	_, err = entityTagRepo.ListByTag(ctx, 1)
	assertDBFailureCause(t, "EntityTagRepository.ListByTag", err, context.Canceled, "")
	_, err = entityTagRepo.ListByEntityType(ctx, models.EntityTypeTask, 1)
	assertDBFailureCause(t, "EntityTagRepository.ListByEntityType", err, context.Canceled, "")
	_, err = entityTagRepo.CountByTag(ctx, 1)
	assertDBFailureCause(t, "EntityTagRepository.CountByTag", err, context.Canceled, "")
	_, err = entityTagRepo.FilterEntityIDs(ctx, models.EntityTypeTask, []int64{1, 2})
	assertDBFailureCause(t, "EntityTagRepository.FilterEntityIDs", err, context.Canceled, "")
	_, err = entityTagRepo.ListTagNamesByEntities(ctx, models.EntityTypeTask, []int64{1})
	assertDBFailureCause(t, "EntityTagRepository.ListTagNamesByEntities", err, context.Canceled, "")
}

func checkTagClosedDB(t *testing.T, tagRepo *tag.TagRepository, entityTagRepo *tag.EntityTagRepository) {
	t.Helper()
	ctx := context.Background()

	_, err := tagRepo.List(ctx)
	assertDBFailureCause(t, "TagRepository.List", err, nil, "database is closed")
	_, err = tagRepo.GetByID(ctx, 1)
	assertDBFailureCause(t, "TagRepository.GetByID", err, nil, "database is closed")
	err = tagRepo.Delete(ctx, 1, true)
	assertDBFailureCause(t, "TagRepository.Delete", err, nil, "database is closed")
	_, err = entityTagRepo.CountByTag(ctx, 1)
	assertDBFailureCause(t, "EntityTagRepository.CountByTag", err, nil, "database is closed")
	_, err = entityTagRepo.FilterEntityIDs(ctx, models.EntityTypeTask, []int64{1})
	assertDBFailureCause(t, "EntityTagRepository.FilterEntityIDs", err, nil, "database is closed")
	_, err = entityTagRepo.ListTagNamesByEntities(ctx, models.EntityTypeTask, []int64{1})
	assertDBFailureCause(t, "EntityTagRepository.ListTagNamesByEntities", err, nil, "database is closed")
}
