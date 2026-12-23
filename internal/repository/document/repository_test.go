package document

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/db"
	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
	"github.com/jwwelbor/shark-task-manager/internal/repository/repoerr"
)

func newTestDocumentDB(t *testing.T) (*sql.DB, *DocumentRepository) {
	t.Helper()
	sqlDB, err := db.InitImmediateDB(filepath.Join(t.TempDir(), "document-test.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	return sqlDB, NewDocumentRepository(dbconn.NewDB(sqlDB))
}

func TestDocumentRepository_CRUD(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	_, repo := newTestDocumentDB(t)

	created, err := repo.CreateOrGet(ctx, "OAuth Spec", "docs/oauth.md")
	require.NoError(t, err)
	assert.Positive(t, created.ID)
	assert.Equal(t, "OAuth Spec", created.Title)
	assert.Equal(t, "docs/oauth.md", created.FilePath)

	reused, err := repo.CreateOrGet(ctx, "OAuth Spec", "docs/oauth.md")
	require.NoError(t, err)
	assert.Equal(t, created.ID, reused.ID)

	byID, err := repo.GetByID(ctx, created.ID)
	require.NoError(t, err)
	assert.Equal(t, created.ID, byID.ID)

	byTitle, err := repo.GetByTitle(ctx, "OAuth Spec")
	require.NoError(t, err)
	assert.Equal(t, created.ID, byTitle.ID)

	require.NoError(t, repo.Delete(ctx, created.ID))

	_, err = repo.GetByID(ctx, created.ID)
	require.ErrorIs(t, err, repoerr.ErrNotFound)
}

func TestDocumentRepository_NotFound(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	_, repo := newTestDocumentDB(t)

	_, err := repo.GetByID(ctx, 999999)
	require.ErrorIs(t, err, repoerr.ErrNotFound)
	assert.False(t, errors.Is(err, repoerr.ErrDatabaseFailure))

	_, err = repo.GetByTitle(ctx, "Missing Title")
	require.ErrorIs(t, err, repoerr.ErrNotFound)
	assert.False(t, errors.Is(err, repoerr.ErrDatabaseFailure))

	_, err = repo.getByTitleAndPath(ctx, "Missing Title", "docs/missing.md")
	require.ErrorIs(t, err, repoerr.ErrNotFound)
	assert.False(t, errors.Is(err, repoerr.ErrDatabaseFailure))
}

func TestDocumentRepository_CreateOrGetUniqueViolationRace(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	sqlDB, repo := newTestDocumentDB(t)

	// Simulate a competing writer committing the same (title, file_path) between
	// CreateOrGet's initial SELECT and INSERT. RAISE(FAIL) preserves the row
	// inserted inside the trigger while returning a UNIQUE constraint error.
	_, err := sqlDB.ExecContext(ctx, `
		CREATE TRIGGER test_doc_unique_race
		BEFORE INSERT ON documents
		WHEN NEW.title = 'Race Spec'
		 AND NEW.file_path = 'docs/race.md'
		 AND NOT EXISTS (
		     SELECT 1 FROM documents
		     WHERE title = NEW.title AND file_path = NEW.file_path
		 )
		BEGIN
			INSERT INTO documents (title, file_path) VALUES (NEW.title, NEW.file_path);
			SELECT RAISE(FAIL, 'UNIQUE constraint failed: documents.title, documents.file_path');
		END
	`)
	require.NoError(t, err)

	doc, err := repo.CreateOrGet(ctx, "Race Spec", "docs/race.md")
	require.NoError(t, err)
	assert.Positive(t, doc.ID)
	assert.Equal(t, "Race Spec", doc.Title)
	assert.Equal(t, "docs/race.md", doc.FilePath)

	var count int
	err = sqlDB.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM documents WHERE title = ? AND file_path = ?`,
		"Race Spec", "docs/race.md",
	).Scan(&count)
	require.NoError(t, err)
	assert.Equal(t, 1, count)
}

func TestDocumentRepository_DatabaseFailureCanceledContext(t *testing.T) {
	t.Parallel()
	_, repo := newTestDocumentDB(t)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	cases := []struct {
		name string
		run  func() error
	}{
		{"CreateOrGet", func() error { _, err := repo.CreateOrGet(ctx, "T", "docs/t.md"); return err }},
		{"GetByID", func() error { _, err := repo.GetByID(ctx, 1); return err }},
		{"getByTitleAndPath", func() error { _, err := repo.getByTitleAndPath(ctx, "T", "docs/t.md"); return err }},
		{"GetByTitle", func() error { _, err := repo.GetByTitle(ctx, "T"); return err }},
		{"Delete", func() error { return repo.Delete(ctx, 1) }},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.run()
			require.Error(t, err)
			assert.ErrorIs(t, err, repoerr.ErrDatabaseFailure)
			assert.ErrorIs(t, err, context.Canceled)
			assert.False(t, errors.Is(err, repoerr.ErrNotFound))
		})
	}
}

func TestDocumentRepository_DatabaseFailureClosedDB(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	sqlDB, repo := newTestDocumentDB(t)
	require.NoError(t, sqlDB.Close())

	cases := []struct {
		name string
		run  func() error
	}{
		{"CreateOrGet", func() error { _, err := repo.CreateOrGet(ctx, "T", "docs/t.md"); return err }},
		{"GetByID", func() error { _, err := repo.GetByID(ctx, 1); return err }},
		{"getByTitleAndPath", func() error { _, err := repo.getByTitleAndPath(ctx, "T", "docs/t.md"); return err }},
		{"GetByTitle", func() error { _, err := repo.GetByTitle(ctx, "T"); return err }},
		{"Delete", func() error { return repo.Delete(ctx, 1) }},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.run()
			require.Error(t, err)
			assert.ErrorIs(t, err, repoerr.ErrDatabaseFailure)
			assert.True(t, strings.Contains(err.Error(), "database is closed"), "got: %v", err)
			assert.False(t, errors.Is(err, repoerr.ErrNotFound))
		})
	}
}

func TestDocument_CascadeDeleteOnEntityRemoval(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	sqlDB, repo := newTestDocumentDB(t)

	epicID := insertDocumentTestRow(t, sqlDB,
		`INSERT INTO epics (key, title, status, priority) VALUES ('E43', 'Cascade Epic', 'active', 'high')`)
	featureID := insertDocumentTestRow(t, sqlDB,
		`INSERT INTO features (epic_id, key, title, status) VALUES (?, 'E43-F04', 'Cascade Feature', 'active')`, epicID)
	taskID := insertDocumentTestRow(t, sqlDB,
		`INSERT INTO tasks (feature_id, key, title, status, priority) VALUES (?, 'T-E43-F04-003', 'Cascade Task', 'todo', 3)`, featureID)

	doc, err := repo.CreateOrGet(ctx, "Cascade Doc", "docs/cascade.md")
	require.NoError(t, err)

	_, err = sqlDB.ExecContext(ctx,
		`INSERT INTO entity_documents (entity_type, entity_id, document_id) VALUES ('task', ?, ?)`,
		taskID, doc.ID)
	require.NoError(t, err)

	_, err = sqlDB.ExecContext(ctx, `DELETE FROM tasks WHERE id = ?`, taskID)
	require.NoError(t, err)

	var linkCount, docCount int
	require.NoError(t, sqlDB.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM entity_documents WHERE entity_type = 'task' AND entity_id = ?`, taskID).Scan(&linkCount))
	require.NoError(t, sqlDB.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM documents WHERE id = ?`, doc.ID).Scan(&docCount))

	assert.Equal(t, 0, linkCount, "deleting parent task must cascade entity_documents rows")
	assert.Equal(t, 1, docCount, "documents row itself must remain after parent entity removal")
}

func insertDocumentTestRow(t *testing.T, sqlDB *sql.DB, query string, args ...any) int64 {
	t.Helper()
	res, err := sqlDB.ExecContext(context.Background(), query, args...)
	require.NoError(t, err)
	id, err := res.LastInsertId()
	require.NoError(t, err)
	return id
}
