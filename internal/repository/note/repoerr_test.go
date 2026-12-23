package note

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
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
	"github.com/jwwelbor/shark-task-manager/internal/repository/repoerr"
)

func newRepoErrNoteDB(t *testing.T) (*sql.DB, *EntityNoteRepository) {
	t.Helper()
	sqlDB, err := db.InitImmediateDB(filepath.Join(t.TempDir(), "note-repoerr-test.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	return sqlDB, NewEntityNoteRepository(dbconn.NewDB(sqlDB))
}

func sampleNote() *models.EntityNote {
	return &models.EntityNote{
		EntityType: models.EntityTypeTask,
		EntityID:   1,
		NoteType:   models.NoteTypeComment,
		Content:    "sample note",
	}
}

func noteFailureCases(ctx context.Context, repo *EntityNoteRepository) []struct {
	name string
	run  func() error
} {
	return []struct {
		name string
		run  func() error
	}{
		{"Create", func() error { return repo.Create(ctx, sampleNote()) }},
		{"GetByID", func() error { _, err := repo.GetByID(ctx, 1); return err }},
		{"GetByEntity", func() error { _, err := repo.GetByEntity(ctx, models.EntityTypeTask, 1); return err }},
		{"GetByEntityAndType", func() error {
			_, err := repo.GetByEntityAndType(ctx, models.EntityTypeTask, 1, []string{"comment"})
			return err
		}},
		{"Delete", func() error { return repo.Delete(ctx, 1) }},
		{"CreateRejectionNote", func() error {
			_, err := repo.CreateRejectionNote(ctx, models.EntityTypeTask, 1, 1, "in_review", "todo", "bad", "rev", nil)
			return err
		}},
		{"GetRejectionHistory", func() error {
			_, err := repo.GetRejectionHistory(ctx, models.EntityTypeTask, 1)
			return err
		}},
		{"Search", func() error {
			_, err := repo.Search(ctx, "sample", nil, nil, "", "")
			return err
		}},
		{"SearchWithTimePeriod", func() error {
			_, err := repo.SearchWithTimePeriod(ctx, "sample", nil, "", "", "", "")
			return err
		}},
	}
}

func TestNoteRepoErr_NotFound(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	_, repo := newRepoErrNoteDB(t)

	_, err := repo.GetByID(ctx, 999999)
	require.ErrorIs(t, err, repoerr.ErrNotFound)
	assert.False(t, errors.Is(err, repoerr.ErrDatabaseFailure))

	err = repo.Delete(ctx, 999999)
	require.ErrorIs(t, err, repoerr.ErrNotFound)
	assert.False(t, errors.Is(err, repoerr.ErrDatabaseFailure))
}

func TestNoteRepoErr_DatabaseFailureCanceledContext(t *testing.T) {
	t.Parallel()
	_, repo := newRepoErrNoteDB(t)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	for _, tc := range noteFailureCases(ctx, repo) {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.run()
			require.Error(t, err)
			assert.ErrorIs(t, err, repoerr.ErrDatabaseFailure)
			assert.ErrorIs(t, err, context.Canceled)
			assert.False(t, errors.Is(err, repoerr.ErrNotFound))
		})
	}
}

func TestNoteRepoErr_DatabaseFailureClosedDB(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	sqlDB, repo := newRepoErrNoteDB(t)
	require.NoError(t, sqlDB.Close())

	for _, tc := range noteFailureCases(ctx, repo) {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.run()
			require.Error(t, err)
			assert.ErrorIs(t, err, repoerr.ErrDatabaseFailure)
			assert.True(t, strings.Contains(err.Error(), "database is closed"), "got: %v", err)
			assert.False(t, errors.Is(err, repoerr.ErrNotFound))
		})
	}
}

func TestNoteRepoErr_TxMethodsDatabaseFailure(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	sqlDB, repo := newRepoErrNoteDB(t)

	tx, err := sqlDB.BeginTx(ctx, nil)
	require.NoError(t, err)
	require.NoError(t, tx.Rollback())

	cases := []struct {
		name string
		run  func() error
	}{
		{"LatestNoteIDTx", func() error { _, e := repo.LatestNoteIDTx(ctx, tx, models.EntityTypeTask, 1); return e }},
		{"CreateTx", func() error { return repo.CreateTx(ctx, tx, sampleNote()) }},
		{"CreateWithTx", func() error { return repo.CreateWithTx(ctx, tx, sampleNote()) }},
		{"GetByEntityWithTx", func() error { _, e := repo.GetByEntityWithTx(ctx, tx, models.EntityTypeTask, 1); return e }},
		{"GetByEntityAndTypeWithTx", func() error {
			_, e := repo.GetByEntityAndTypeWithTx(ctx, tx, models.EntityTypeTask, 1, []string{"comment"})
			return e
		}},
		{"CreateRejectionNoteWithTx", func() error {
			_, e := repo.CreateRejectionNoteWithTx(ctx, tx, models.EntityTypeTask, 1, 1, "in_review", "todo", "bad", "rev", nil)
			return e
		}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.run()
			require.Error(t, err)
			assert.ErrorIs(t, err, repoerr.ErrDatabaseFailure)
			assert.ErrorIs(t, err, sql.ErrTxDone)
		})
	}
}
