package contracts

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/db"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
	ehrepo "github.com/jwwelbor/shark-task-manager/internal/repository/entityhistory"
	taskrepo "github.com/jwwelbor/shark-task-manager/internal/repository/task"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

func seedR10ResumeSameSecond(t *testing.T, sqlDB *sql.DB, taskID int64) {
	t.Helper()
	_, err := sqlDB.Exec(`UPDATE tasks SET status = 'on_hold' WHERE id = ?`, taskID)
	require.NoError(t, err)
	// Exact creator.go sub-second task_history-only creation row followed by
	// whole-second CURRENT_TIMESTAMP status transition in the same second.
	stmts := []string{
		`INSERT INTO task_history (task_id, old_status, new_status, agent, notes, timestamp) VALUES (?, NULL, 'draft', 'creator', 'Task created', '2026-12-22 21:09:22.163456789+00:00')`,
		`INSERT INTO task_history (task_id, old_status, new_status, agent, notes, timestamp) VALUES (?, 'draft', 'on_hold', 'dev', 'park', '2026-12-22 21:09:22')`,
		`INSERT INTO entity_history (entity_type, entity_id, from_status, to_status, changed_by, notes, forced, changed_at) VALUES ('task', ?, 'draft', 'on_hold', 'dev', 'park', 0, '2026-12-22 21:09:22.180+00:00')`,
	}
	for _, q := range stmts {
		_, err = sqlDB.Exec(q, taskID)
		require.NoError(t, err)
	}
}

func TestE43F01_R10_SameSecondCreateAndParkResumesCleanly(t *testing.T) {
	ctx := context.Background()
	sqlDB, err := sql.Open("sqlite", db.SQLiteImmediateDSN(filepath.Join(t.TempDir(), "r10-resume.db")))
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })

	require.NoError(t, db.ApplySchemaAndMigrations(sqlDB))
	_, _, taskID := e43SeedBaseHierarchy(t, sqlDB)
	seedR10ResumeSameSecond(t, sqlDB, taskID)

	inserted, err := db.BackfillTaskHistoryToEntityHistory(sqlDB)
	require.NoError(t, err)
	assert.Equal(t, int64(1), inserted)

	wrap := dbconn.NewDB(sqlDB)
	histRepo := ehrepo.NewEntityHistoryRepository(wrap)
	tx, err := sqlDB.BeginTx(ctx, nil)
	require.NoError(t, err)
	latest, err := histRepo.LatestStatusTx(ctx, tx, models.EntityTypeTask, taskID)
	require.NoError(t, err)
	require.NoError(t, tx.Rollback())
	assert.Equal(t, "on_hold", latest)

	wfSvc := workflow.NewService(t.TempDir())
	reg := services.NewEntityRegistry()
	reg.Register(models.EntityTypeTask, services.NewTaskRepositoryAdapter(taskrepo.NewTaskRepository(wrap)))
	resumeSvc := services.NewParkingResumeService(wfSvc, reg, histRepo)

	target, err := resumeSvc.DefaultAdvanceTarget(ctx, &services.NextStatusInfo{
		EntityType:    models.EntityTypeTask,
		EntityKey:     "T-E01-F01-001",
		CurrentStatus: "on_hold",
	})
	require.NoError(t, err)
	assert.Equal(t, "draft", target)
}
