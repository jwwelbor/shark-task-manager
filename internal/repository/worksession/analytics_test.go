package worksession

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/db"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type seededTask struct {
	epicID    int64
	featureID int64
	taskID    int64
	taskKey   string
}

func openTestDB(t *testing.T) (*sql.DB, *WorkSessionRepository) {
	t.Helper()
	sqlDB, err := db.InitImmediateDB(filepath.Join(t.TempDir(), "test.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	return sqlDB, NewWorkSessionRepository(dbconn.NewDB(sqlDB))
}

func seedHierarchy(t *testing.T, ctx context.Context, sqlDB *sql.DB, taskKey string) seededTask {
	t.Helper()
	res, err := sqlDB.ExecContext(ctx, `INSERT INTO epics (key, title, status, priority) VALUES ('E01', 'Epic 1', 'active', 'medium')`)
	require.NoError(t, err)
	epicID, err := res.LastInsertId()
	require.NoError(t, err)

	res, err = sqlDB.ExecContext(ctx, `INSERT INTO features (epic_id, key, title, status) VALUES (?, 'E01-F01', 'Feature 1', 'active')`, epicID)
	require.NoError(t, err)
	featureID, err := res.LastInsertId()
	require.NoError(t, err)

	res, err = sqlDB.ExecContext(ctx, `INSERT INTO tasks (feature_id, key, title, status, agent_type) VALUES (?, ?, 'Task 1', 'in_progress', 'developer')`, featureID, taskKey)
	require.NoError(t, err)
	taskID, err := res.LastInsertId()
	require.NoError(t, err)

	return seededTask{epicID: epicID, featureID: featureID, taskID: taskID, taskKey: taskKey}
}

func seedCompletedSessions(t *testing.T, ctx context.Context, repo *WorkSessionRepository, taskID int64, durations []time.Duration) {
	t.Helper()
	base := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	outcome := models.SessionOutcomeCompleted
	for i, d := range durations {
		started := base.Add(time.Duration(i) * time.Hour)
		s := &models.WorkSession{
			TaskID:    taskID,
			StartedAt: started,
			EndedAt:   sql.NullTime{Time: started.Add(d), Valid: true},
			Outcome:   &outcome,
		}
		require.NoError(t, repo.Create(ctx, s))
	}
}

// TC-F04-001: Verify computeMedianDuration handles empty, single, odd, and even slices without mutation.
func TestComputeMedianDuration_NoMutationAndCases(t *testing.T) {
	input := []time.Duration{300 * time.Second, 10 * time.Second, 20 * time.Second}
	got := computeMedianDuration(input)
	assert.Equal(t, 20*time.Second, got)
	assert.Equal(t, []time.Duration{300 * time.Second, 10 * time.Second, 20 * time.Second}, input)

	assert.Equal(t, time.Duration(0), computeMedianDuration(nil))
	assert.Equal(t, time.Duration(0), computeMedianDuration([]time.Duration{}))
	assert.Equal(t, 45*time.Second, computeMedianDuration([]time.Duration{45 * time.Second}))
	assert.Equal(t, 25*time.Second, computeMedianDuration([]time.Duration{300 * time.Second, 20 * time.Second, 10 * time.Second, 30 * time.Second}))
}

// TC-F04-001 & TC-F04-002: Verify true statistical median across task, epic, and feature analytics.
func TestWorkSession_MedianCalculation(t *testing.T) {
	cases := []struct {
		name       string
		durations  []time.Duration
		wantMedian time.Duration
		wantAvg    time.Duration
	}{
		{name: "skewed_odd", durations: []time.Duration{300 * time.Second, 10 * time.Second, 20 * time.Second}, wantMedian: 20 * time.Second, wantAvg: 110 * time.Second},
		{name: "skewed_even", durations: []time.Duration{300 * time.Second, 10 * time.Second, 30 * time.Second, 20 * time.Second}, wantMedian: 25 * time.Second, wantAvg: 90 * time.Second},
		{name: "single", durations: []time.Duration{45 * time.Second}, wantMedian: 45 * time.Second, wantAvg: 45 * time.Second},
		{name: "empty", durations: nil, wantMedian: 0, wantAvg: 0},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			sqlDB, repo := openTestDB(t)
			ids := seedHierarchy(t, ctx, sqlDB, "T-E01-F01-001")
			seedCompletedSessions(t, ctx, repo, ids.taskID, tc.durations)

			taskStats, err := repo.GetSessionStatsByTaskID(ctx, ids.taskID)
			require.NoError(t, err)
			assert.Equal(t, len(tc.durations), taskStats.TotalSessions)
			assert.Equal(t, tc.wantMedian, taskStats.MedianDuration)
			assert.Equal(t, tc.wantAvg, taskStats.AverageDuration)

			epicAnalytics, err := repo.GetSessionAnalyticsByEpic(ctx, ids.epicID, nil)
			require.NoError(t, err)
			assert.Equal(t, len(tc.durations), epicAnalytics.TotalSessions)
			assert.Equal(t, tc.wantMedian, epicAnalytics.MedianDuration)
			assert.Equal(t, tc.wantAvg, epicAnalytics.AverageDuration)

			featureAnalytics, err := repo.GetSessionAnalyticsByFeature(ctx, ids.featureID, nil)
			require.NoError(t, err)
			assert.Equal(t, len(tc.durations), featureAnalytics.TotalSessions)
			assert.Equal(t, tc.wantMedian, featureAnalytics.MedianDuration)
			assert.Equal(t, tc.wantAvg, featureAnalytics.AverageDuration)
		})
	}
}

// TC-F04-003: GetActiveSessionByTaskID must preserve raw sql.ErrNoRows equality.
func TestGetActiveSessionByTaskID_ReturnsRawErrNoRows(t *testing.T) {
	ctx := context.Background()
	sqlDB, repo := openTestDB(t)
	ids := seedHierarchy(t, ctx, sqlDB, "T-E01-F01-002")

	session, err := repo.GetActiveSessionByTaskID(ctx, ids.taskID)
	assert.Nil(t, session)
	assert.True(t, err == sql.ErrNoRows, "expected strict err == sql.ErrNoRows, got %v", err)

	seedCompletedSessions(t, ctx, repo, ids.taskID, []time.Duration{15 * time.Second})
	session, err = repo.GetActiveSessionByTaskID(ctx, ids.taskID)
	assert.Nil(t, session)
	assert.True(t, err == sql.ErrNoRows, "expected strict err == sql.ErrNoRows after completed session, got %v", err)
}

// TC-F04-004 (I-03): Deleting a task removes both task_id-FK rows and entity_key-only rows via polymorphic cascade trigger.
func TestWorkSession_CascadeDeleteOnTaskRemoval(t *testing.T) {
	ctx := context.Background()
	sqlDB, repo := openTestDB(t)
	ids := seedHierarchy(t, ctx, sqlDB, "T-E01-F01-003")

	// Seed a Create row (linked via task_id FK).
	createSession := &models.WorkSession{
		TaskID:    ids.taskID,
		StartedAt: time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC),
	}
	require.NoError(t, repo.Create(ctx, createSession))

	// Seed an entity_key-only row (task_id = NULL) to prove the polymorphic cascade trigger fires.
	_, err := sqlDB.ExecContext(ctx, `
		INSERT INTO work_sessions (entity_type, entity_key, task_id, started_at)
		VALUES ('task', ?, NULL, ?)
	`, ids.taskKey, dbconn.FormatTime(time.Date(2026, 6, 1, 11, 0, 0, 0, time.UTC)))
	require.NoError(t, err)

	var beforeCount int
	require.NoError(t, sqlDB.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM work_sessions WHERE task_id = ? OR (entity_type = 'task' AND entity_key = ?)`,
		ids.taskID, ids.taskKey,
	).Scan(&beforeCount))
	require.Equal(t, 2, beforeCount)

	_, err = sqlDB.ExecContext(ctx, `DELETE FROM tasks WHERE id = ?`, ids.taskID)
	require.NoError(t, err)

	var afterCount int
	require.NoError(t, sqlDB.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM work_sessions WHERE task_id = ? OR (entity_type = 'task' AND entity_key = ?)`,
		ids.taskID, ids.taskKey,
	).Scan(&afterCount))
	assert.Equal(t, 0, afterCount)
}
