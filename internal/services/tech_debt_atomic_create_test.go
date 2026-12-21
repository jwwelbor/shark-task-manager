package services

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTechDebtService_Create_RollsBackDBRowOnPostInsertWriteFailure(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "docs", "plan", "tech-debt", "TD-001.md")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var deletedID int64
	var rollbackCtxErr error
	svc := newTechDebtService(&mockTechDebtRepo{
		createFn: func(_ context.Context, td *models.TechDebt) error {
			td.ID = 41
			// Inject a parent-dir file collision AFTER pre-insert inspection passes
			// and cancel the caller context to prove rollback uses WithoutCancel.
			blocker := filepath.Join(root, "docs", "plan", "tech-debt")
			require.NoError(t, os.MkdirAll(filepath.Dir(blocker), 0o755))
			require.NoError(t, os.WriteFile(blocker, []byte("blocker"), 0o644))
			cancel()
			return nil
		},
		deleteFn: func(delCtx context.Context, id int64) error {
			rollbackCtxErr = delCtx.Err()
			deletedID = id
			return nil
		},
	})
	svc.projectRoot = root

	created, linked, err := svc.CreateTechDebt(ctx, CreateTechDebtInput{
		Title: "Retry debt", Category: models.TechDebtCategoryArchitecture, Severity: models.TechDebtSeverityHigh,
	})
	require.Error(t, err)
	assert.Nil(t, created)
	assert.False(t, linked)
	assert.Equal(t, int64(41), deletedID)
	assert.NoError(t, rollbackCtxErr, "rollback must use context.WithoutCancel")
	assert.Contains(t, err.Error(), "tech-debt row rollback succeeded")
	_, statErr := os.Stat(path)
	assert.Error(t, statErr)
}

func TestTechDebtService_Create_JoinsRollbackErrorOnWriteFailure(t *testing.T) {
	root := t.TempDir()
	rollbackErr := errors.New("db delete failed")
	svc := newTechDebtService(&mockTechDebtRepo{
		createFn: func(_ context.Context, td *models.TechDebt) error {
			td.ID = 52
			blocker := filepath.Join(root, "docs", "plan", "tech-debt")
			require.NoError(t, os.MkdirAll(filepath.Dir(blocker), 0o755))
			return os.WriteFile(blocker, []byte("blocker"), 0o644)
		},
		deleteFn: func(context.Context, int64) error { return rollbackErr },
	})
	svc.projectRoot = root

	_, _, err := svc.CreateTechDebt(context.Background(), CreateTechDebtInput{
		Title: "Retry debt", Category: models.TechDebtCategoryArchitecture, Severity: models.TechDebtSeverityHigh,
	})
	require.ErrorIs(t, err, rollbackErr)
	assert.Contains(t, err.Error(), "failed to write tech-debt file")
	assert.Contains(t, err.Error(), "tech-debt row rollback failed")
}

func TestTechDebtService_Create_PostInsertRaceCollisionHandling(t *testing.T) {
	for _, tc := range []struct {
		name         string
		force        bool
		racedContent string
		wantLinked   bool
		wantErr      bool
		wantDeleted  int64
	}{
		{"no force rolls back", false, b112Placeholder, false, true, 77},
		{"force exact match links", true, b112Placeholder, true, false, 0},
		{"force mismatch rolls back", true, "# Different\n", false, true, 77},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			path := filepath.Join(root, "docs", "plan", "tech-debt", "TD-001.md")
			var deletedID int64
			svc := newTechDebtService(&mockTechDebtRepo{
				createFn: func(_ context.Context, td *models.TechDebt) error {
					td.ID = 77
					writeTechDebtFixture(t, path, tc.racedContent)
					return nil
				},
				deleteFn: func(_ context.Context, id int64) error { deletedID = id; return nil },
			})
			svc.projectRoot = root

			created, linked, err := svc.CreateTechDebt(context.Background(), CreateTechDebtInput{
				Title: "Retry debt", Category: models.TechDebtCategoryArchitecture,
				Severity: models.TechDebtSeverityHigh, Force: tc.force,
			})
			if tc.wantErr {
				require.Error(t, err)
				assert.Nil(t, created)
			} else {
				require.NoError(t, err)
				require.NotNil(t, created)
			}
			assert.Equal(t, tc.wantLinked, linked)
			assert.Equal(t, tc.wantDeleted, deletedID)
			assertTechDebtDocument(t, path, tc.racedContent)
		})
	}
}
