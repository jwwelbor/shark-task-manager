package entityrel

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

func newRepoErrTestDB(t *testing.T) (*sql.DB, *dbconn.DB, *EntityRelationshipRepository) {
	t.Helper()
	sqlDB, err := db.InitImmediateDB(filepath.Join(t.TempDir(), "entityrel-repoerr-test.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	wrapped := dbconn.NewDB(sqlDB)
	return sqlDB, wrapped, NewEntityRelationshipRepository(wrapped)
}

func sampleRelationship() *models.EntityRelationship {
	return &models.EntityRelationship{
		FromEntityType:   models.EntityTypeTask,
		FromEntityID:     1,
		ToEntityType:     models.EntityTypeTask,
		ToEntityID:       2,
		RelationshipType: models.RelDependsOn,
	}
}

func TestEntityRelRepoErr_NotFound(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	_, _, repo := newRepoErrTestDB(t)

	err := repo.Delete(ctx, 999999)
	require.ErrorIs(t, err, repoerr.ErrNotFound)
	assert.False(t, errors.Is(err, repoerr.ErrDatabaseFailure))

	err = repo.DeleteByEntitiesAndType(ctx,
		models.EntityTypeTask, 999998,
		models.EntityTypeTask, 999999,
		models.RelDependsOn,
	)
	require.ErrorIs(t, err, repoerr.ErrNotFound)
	assert.False(t, errors.Is(err, repoerr.ErrDatabaseFailure))
}

func TestEntityRelRepoErr_DuplicateRelationship(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	_, _, repo := newRepoErrTestDB(t)

	require.NoError(t, repo.Create(ctx, sampleRelationship()))

	err := repo.Create(ctx, sampleRelationship())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "already exists")
	assert.True(t, repoerr.IsSQLiteUniqueViolation(err), "expected IsSQLiteUniqueViolation to match: %v", err)
	assert.False(t, errors.Is(err, repoerr.ErrDatabaseFailure))
	assert.False(t, errors.Is(err, repoerr.ErrNotFound))
}

func entityRelFailureCases(
	ctx context.Context,
	wrapped *dbconn.DB,
	repo *EntityRelationshipRepository,
) []struct {
	name string
	run  func() error
} {
	taskAdapter := NewEntityRelTaskKeyAdapter(wrapped)
	featureAdapter := NewEntityRelFeatureKeyAdapter(wrapped)
	epicAdapter := NewEntityRelEpicKeyAdapter(wrapped)
	return []struct {
		name string
		run  func() error
	}{
		{"Create", func() error { return repo.Create(ctx, sampleRelationship()) }},
		{"Delete", func() error { return repo.Delete(ctx, 1) }},
		{"DeleteByEntitiesAndType", func() error {
			return repo.DeleteByEntitiesAndType(ctx, models.EntityTypeTask, 1, models.EntityTypeTask, 2, models.RelDependsOn)
		}},
		{"GetByEntity", func() error { _, err := repo.GetByEntity(ctx, models.EntityTypeTask, 1); return err }},
		{"GetOutgoing", func() error { _, err := repo.GetOutgoing(ctx, models.EntityTypeTask, 1, nil); return err }},
		{"GetIncoming", func() error { _, err := repo.GetIncoming(ctx, models.EntityTypeTask, 1, nil); return err }},
		{"GetIncomingPage", func() error {
			_, err := repo.GetIncomingPage(ctx, models.EntityTypeTask, 1, nil, 10, 0)
			return err
		}},
		{"ListRelatedTaskKeys", func() error { _, err := taskAdapter.ListRelatedTaskKeys(ctx, 1); return err }},
		{"ListRelatedFeatureKeys", func() error { _, err := featureAdapter.ListRelatedFeatureKeys(ctx, 1); return err }},
		{"ListRelatedEpicKeys", func() error { _, err := epicAdapter.ListRelatedEpicKeys(ctx, 1); return err }},
	}
}

func TestEntityRelRepoErr_DatabaseFailureCanceledContext(t *testing.T) {
	t.Parallel()
	_, wrapped, repo := newRepoErrTestDB(t)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	for _, tc := range entityRelFailureCases(ctx, wrapped, repo) {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.run()
			require.Error(t, err)
			assert.ErrorIs(t, err, repoerr.ErrDatabaseFailure)
			assert.ErrorIs(t, err, context.Canceled)
			assert.False(t, errors.Is(err, repoerr.ErrNotFound))
		})
	}
}

func TestEntityRelRepoErr_DatabaseFailureClosedDB(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	sqlDB, wrapped, repo := newRepoErrTestDB(t)
	require.NoError(t, sqlDB.Close())

	for _, tc := range entityRelFailureCases(ctx, wrapped, repo) {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.run()
			require.Error(t, err)
			assert.ErrorIs(t, err, repoerr.ErrDatabaseFailure)
			assert.True(t, strings.Contains(err.Error(), "database is closed"), "got: %v", err)
			assert.False(t, errors.Is(err, repoerr.ErrNotFound))
		})
	}
}

func TestEntityRelRepoErr_TxMethodsDatabaseFailure(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	sqlDB, _, repo := newRepoErrTestDB(t)

	tx, err := sqlDB.BeginTx(ctx, nil)
	require.NoError(t, err)
	require.NoError(t, tx.Rollback())

	err = repo.CreateWithTx(ctx, tx, sampleRelationship())
	require.Error(t, err)
	assert.ErrorIs(t, err, repoerr.ErrDatabaseFailure)
	assert.ErrorIs(t, err, sql.ErrTxDone)

	_, err = repo.GetIncomingWithTx(ctx, tx, models.EntityTypeTask, 1, nil)
	require.Error(t, err)
	assert.ErrorIs(t, err, repoerr.ErrDatabaseFailure)
	assert.ErrorIs(t, err, sql.ErrTxDone)
}
