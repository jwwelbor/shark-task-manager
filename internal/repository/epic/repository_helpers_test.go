package epic

import (
	"context"
	"database/sql"
	"fmt"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
	"github.com/jwwelbor/shark-task-manager/internal/repository/feature"
	"github.com/jwwelbor/shark-task-manager/internal/repository/task"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ptrIntEpic returns a pointer to n; helper for size round-trip tests.
func ptrIntEpic(n int) *int { return &n }

func seedEpicCascadeFixture(
	t *testing.T,
	ctx context.Context,
	database *sql.DB,
	epicRepo *EpicRepository,
	featureRepo *feature.FeatureRepository,
) *models.Epic {
	t.Helper()
	cleanupTasks := func() {
		_, _ = database.ExecContext(ctx, "DELETE FROM entity_history WHERE entity_type = 'task' AND entity_id IN (SELECT id FROM tasks WHERE key LIKE 'T-E85-F01-%')")
		_, _ = database.ExecContext(ctx, "DELETE FROM task_history WHERE task_id IN (SELECT id FROM tasks WHERE key LIKE 'T-E85-F01-%')")
		_, _ = database.ExecContext(ctx, "DELETE FROM tasks WHERE key LIKE 'T-E85-F01-%'")
	}
	cleanupTasks()
	_, _ = database.ExecContext(ctx, "DELETE FROM features WHERE key = 'E85-F01'")
	_, _ = database.ExecContext(ctx, "DELETE FROM epics WHERE key = 'E85'")

	testEpic := &models.Epic{
		BaseEntity: models.BaseEntity{Key: "E85", Title: "Epic Cascade History"},
		Status:     models.EpicStatusActive,
		Priority:   models.PriorityMedium,
	}
	require.NoError(t, epicRepo.Create(ctx, testEpic))
	t.Cleanup(func() { _, _ = database.ExecContext(ctx, "DELETE FROM epics WHERE id = ?", testEpic.ID) })

	testFeature := &models.Feature{
		BaseEntity: models.BaseEntity{Key: "E85-F01", Title: "Epic Cascade Feature"},
		EpicID:     testEpic.ID,
		Status:     models.FeatureStatusActive,
	}
	require.NoError(t, featureRepo.Create(ctx, testFeature))
	t.Cleanup(func() { _, _ = database.ExecContext(ctx, "DELETE FROM features WHERE id = ?", testFeature.ID) })

	_, err := database.ExecContext(ctx, `
		INSERT INTO tasks (feature_id, key, title, status, priority, created_at, updated_at)
		VALUES
			(?, 'T-E85-F01-001', 'Open task', 'todo', 5, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP),
			(?, 'T-E85-F01-002', 'Already done task', 'completed', 5, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)
	`, testFeature.ID, testFeature.ID)
	require.NoError(t, err)
	t.Cleanup(cleanupTasks)
	return testEpic
}

func assertEpicCascadeHistory(t *testing.T, ctx context.Context, database *sql.DB) {
	t.Helper()
	var featureStatus string
	err := database.QueryRowContext(ctx, `SELECT status FROM features WHERE key = 'E85-F01'`).Scan(&featureStatus)
	require.NoError(t, err)
	assert.Equal(t, "completed", featureStatus)

	var historyCount, legacyCount int
	var changedAt string
	err = database.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(MAX(CAST(eh.changed_at AS TEXT)), '') FROM entity_history eh JOIN tasks t ON t.id = eh.entity_id WHERE eh.entity_type = 'task' AND t.key = 'T-E85-F01-001' AND eh.from_status = 'todo' AND eh.to_status = 'completed' AND eh.changed_by = 'shark-cli' AND eh.notes = 'Force-completed via epic cascade' AND eh.forced = 1`).Scan(&historyCount, &changedAt)
	require.NoError(t, err)
	assert.Equal(t, 1, historyCount)
	_, parseErr := time.Parse(dbconn.TimeFormat, changedAt)
	assert.NoError(t, parseErr, "changed_at %q must match dbconn.TimeFormat", changedAt)
	require.NoError(t, database.QueryRowContext(ctx, `SELECT COUNT(*) FROM task_history th JOIN tasks t ON t.id = th.task_id WHERE t.key LIKE 'T-E85-F01-%'`).Scan(&legacyCount))
	assert.Zero(t, legacyCount)

	var unchangedHistoryCount int
	err = database.QueryRowContext(ctx, `SELECT COUNT(*) FROM entity_history eh JOIN tasks t ON t.id = eh.entity_id WHERE eh.entity_type = 'task' AND t.key = 'T-E85-F01-002' AND eh.to_status = 'completed'`).Scan(&unchangedHistoryCount)
	require.NoError(t, err)
	assert.Equal(t, 0, unchangedHistoryCount, "unchanged completed tasks should not receive duplicate history")

	var completedAt sql.NullTime
	err = database.QueryRowContext(ctx, `SELECT completed_at FROM tasks WHERE key = 'T-E85-F01-001'`).Scan(&completedAt)
	require.NoError(t, err)
	require.True(t, completedAt.Valid)
}

func seedFeatureRollupFixtures(
	t *testing.T,
	ctx context.Context,
	featureRepo *feature.FeatureRepository,
	epicKey string,
	epicID int64,
	statusCounts map[models.FeatureStatus]int,
) {
	t.Helper()
	i := 1
	for status, count := range statusCounts {
		for j := 0; j < count; j++ {
			feat := &models.Feature{
				BaseEntity:  models.BaseEntity{Key: fmt.Sprintf("%s-F%02d", epicKey, i), Title: fmt.Sprintf("Feature %s %d", status, i)},
				EpicID:      epicID,
				Status:      status,
				ProgressPct: 50.0,
			}
			require.NoError(t, featureRepo.Create(ctx, feat))
			i++
		}
	}
}

func seedTaskRollupFixtures(
	t *testing.T,
	ctx context.Context,
	taskRepo *task.TaskRepository,
	featureKey string,
	featureID int64,
	statusCounts map[models.TaskStatus]int,
) {
	t.Helper()
	i := 1
	for status, count := range statusCounts {
		for j := 0; j < count; j++ {
			tk := &models.Task{
				BaseEntity: models.BaseEntity{Key: fmt.Sprintf("T-%s-%03d", featureKey, i), Title: fmt.Sprintf("Task %s %d", status, i)},
				FeatureID:  featureID,
				Status:     status,
				Priority:   5,
			}
			require.NoError(t, taskRepo.Create(ctx, tk))
			i++
		}
	}
}

func seedMultiFeatureCompletedTasks(
	t *testing.T,
	ctx context.Context,
	featureRepo *feature.FeatureRepository,
	taskRepo *task.TaskRepository,
	epicKey string,
	epicID int64,
	featureCount, tasksPerFeature int,
) {
	t.Helper()
	for f := 1; f <= featureCount; f++ {
		feat := &models.Feature{
			BaseEntity:  models.BaseEntity{Key: fmt.Sprintf("%s-F%02d", epicKey, f), Title: fmt.Sprintf("Feature %d", f)},
			EpicID:      epicID,
			Status:      models.FeatureStatusActive,
			ProgressPct: 50.0,
		}
		require.NoError(t, featureRepo.Create(ctx, feat))

		for taskNum := 1; taskNum <= tasksPerFeature; taskNum++ {
			tk := &models.Task{
				BaseEntity: models.BaseEntity{Key: fmt.Sprintf("T-%s-%03d", feat.Key, taskNum), Title: fmt.Sprintf("Task %d", taskNum)},
				FeatureID:  feat.ID,
				Status:     models.TaskStatus("completed"),
				Priority:   5,
			}
			require.NoError(t, taskRepo.Create(ctx, tk))
		}
	}
}

func assertEpicStatusTxCase(
	t *testing.T,
	ctx context.Context,
	database *sql.DB,
	repo *EpicRepository,
	epicID int64,
	commit bool,
	want models.EpicStatus,
) {
	t.Helper()
	_, _ = database.ExecContext(ctx, "UPDATE epics SET status = 'draft' WHERE id = ?", epicID)

	tx, err := database.BeginTx(ctx, nil)
	require.NoError(t, err)
	require.NoError(t, repo.UpdateStatusTx(ctx, tx, epicID, "active", nil, nil))
	if commit {
		require.NoError(t, tx.Commit())
	} else {
		require.NoError(t, tx.Rollback())
	}

	got, err := repo.GetByID(ctx, epicID)
	require.NoError(t, err)
	assert.Equal(t, want, got.Status)
}

func assertEpicSize(t *testing.T, ctx context.Context, repo *EpicRepository, epicKey string, want *int, label string) *models.Epic {
	t.Helper()
	got, err := repo.GetByKey(ctx, epicKey)
	if err != nil {
		t.Fatalf("GetByKey() %s error = %v", label, err)
	}
	if want == nil {
		if got.Size != nil {
			t.Errorf("expected Size=nil %s, got %v", label, *got.Size)
		}
		return got
	}
	if got.Size == nil {
		t.Fatalf("expected Size to be non-nil %s", label)
	}
	if *got.Size != *want {
		t.Errorf("expected Size=%d %s, got %d", *want, label, *got.Size)
	}
	return got
}

// seedEpicsWithTimestamps creates n epics with created_at staggered by 1 second each
// (oldest first). Uses direct SQL INSERT to bypass key-format validation and allow
// arbitrary timestamps. Returns epic IDs for deferred cleanup.
func seedEpicsWithTimestamps(t *testing.T, _ *EpicRepository, db *dbconn.DB, n int) []int64 {
	t.Helper()
	ctx := context.Background()
	baseTime := time.Now().UTC().Add(-time.Duration(n) * time.Second)
	ids := make([]int64, 0, n)
	for i := 0; i < n; i++ {
		// Use a key that is clearly test-only and avoids collisions.
		// Direct INSERT bypasses model validation; cascade-delete from id cleans up.
		key := fmt.Sprintf("recent-bench-epic-%03d", i+1)
		ts := baseTime.Add(time.Duration(i) * time.Second)
		result, err := db.ExecContext(ctx,
			`INSERT OR IGNORE INTO epics (key, title, status, priority, created_at, updated_at)
			 VALUES (?, ?, 'draft', 'medium', ?, CURRENT_TIMESTAMP)`,
			key, fmt.Sprintf("Recent Epic %d", i+1), ts.Format("2006-01-02T15:04:05Z"),
		)
		require.NoError(t, err, "seedEpicsWithTimestamps: INSERT failed for key %s", key)
		id, err := result.LastInsertId()
		require.NoError(t, err)
		ids = append(ids, id)
	}
	return ids
}
