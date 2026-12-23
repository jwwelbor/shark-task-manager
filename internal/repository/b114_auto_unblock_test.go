package repository

import (
	"context"
	"database/sql"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/test"
	"github.com/stretchr/testify/require"
)

func TestB114A2_ConfiguredAutoUnblockPreservesManualHold(t *testing.T) {
	ctx := context.Background()
	database := test.NewIsolatedTestDB(t)
	db := NewDB(database)
	repo := NewTaskRepository(db)
	epic, err := database.ExecContext(ctx, `INSERT INTO epics (key, title, status, priority) VALUES ('E97', 'B114', 'active', 'medium')`)
	require.NoError(t, err)
	epicID, err := epic.LastInsertId()
	require.NoError(t, err)
	feature, err := database.ExecContext(ctx, `INSERT INTO features (epic_id, key, title, status) VALUES (?, 'E97-F01', 'B114', 'active')`, epicID)
	require.NoError(t, err)
	featureID, err := feature.LastInsertId()
	require.NoError(t, err)
	prerequisite := &models.Task{BaseEntity: models.BaseEntity{Key: "T-E97-F01-001", Title: "Prerequisite"}, FeatureID: featureID, Status: "queued", Priority: 5}
	dependent := &models.Task{BaseEntity: models.BaseEntity{Key: "T-E97-F01-002", Title: "Dependent"}, FeatureID: featureID, Status: "stalled", Priority: 5, DependsOn: stringPtr(`["T-E97-F01-001"]`)}
	manual := &models.Task{BaseEntity: models.BaseEntity{Key: "T-E97-F01-003", Title: "Manual hold"}, FeatureID: featureID, Status: "stalled", Priority: 5, DependsOn: stringPtr(`["T-E97-F01-001"]`)}
	for _, task := range []*models.Task{prerequisite, dependent, manual} {
		require.NoError(t, repo.Create(ctx, task))
	}
	const timestamp = "2025-01-02T03:04:05Z"
	_, err = database.ExecContext(ctx, `UPDATE tasks SET blocked_reason = ?, blocked_at = ? WHERE id = ?`, "Prerequisite task T-E97-F01-001 was reopened", timestamp, dependent.ID)
	require.NoError(t, err)
	_, err = database.ExecContext(ctx, `UPDATE tasks SET blocked_reason = ?, blocked_at = ? WHERE id = ?`, "Manual hold", timestamp, manual.ID)
	require.NoError(t, err)
	keys, err := repo.StatusUpdateRaw(ctx, models.StatusUpdateParams{
		TaskID: prerequisite.ID, TaskKey: prerequisite.Key, OldStatus: "queued", NewStatus: "shipped",
		TerminalStatuses: []string{"shipped"}, BlockedStatuses: []string{"stalled"}, UnblockedStatus: "queued",
	})
	require.NoError(t, err)
	require.Equal(t, []string{dependent.Key}, keys)
	assertB114TaskState(t, database, dependent.ID, "queued", nil, nil)
	assertB114TaskState(t, database, manual.ID, "stalled", stringPtr("Manual hold"), stringPtr(timestamp))
	var count int
	require.NoError(t, database.QueryRowContext(ctx, `SELECT COUNT(*) FROM entity_history WHERE entity_type = 'task' AND entity_id = ? AND from_status = 'stalled' AND to_status = 'queued' AND notes = 'Auto-unblocked: all dependencies satisfied'`, dependent.ID).Scan(&count))
	require.Equal(t, 1, count)
	require.NoError(t, database.QueryRowContext(ctx, `SELECT COUNT(*) FROM entity_history WHERE entity_type = 'task' AND entity_id = ?`, dependent.ID).Scan(&count))
	require.Equal(t, 1, count)
	require.NoError(t, database.QueryRowContext(ctx, `SELECT COUNT(*) FROM entity_history WHERE entity_type = 'task' AND entity_id = ? AND notes = 'Auto-unblocked: all dependencies satisfied'`, manual.ID).Scan(&count))
	require.Zero(t, count)
}

func assertB114TaskState(t *testing.T, db *sql.DB, id int64, status string, reason, timestamp *string) {
	t.Helper()
	var actualStatus string
	var actualReason, actualTimestamp sql.NullString
	require.NoError(t, db.QueryRow(`SELECT status, blocked_reason, blocked_at FROM tasks WHERE id = ?`, id).Scan(&actualStatus, &actualReason, &actualTimestamp))
	require.Equal(t, status, actualStatus)
	if reason == nil {
		require.False(t, actualReason.Valid)
	} else {
		require.Equal(t, *reason, actualReason.String)
		require.True(t, actualReason.Valid)
	}
	if timestamp == nil {
		require.False(t, actualTimestamp.Valid)
	} else {
		require.True(t, actualTimestamp.Valid)
		require.Equal(t, *timestamp, actualTimestamp.String)
	}
}
