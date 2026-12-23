package server

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/stretchr/testify/require"
)

func TestB115ConfiguredWorkflowWithoutBlockedPhaseSkipsAutomaticHolds(t *testing.T) {
	f := newProgressCoherencyFixture(t, "active", "active", 0)
	var cfg map[string]any
	require.NoError(t, json.Unmarshal([]byte(progressCoherencyWorkflow), &cfg))
	var taskWorkflow map[string]any
	require.NoError(t, json.Unmarshal([]byte(`{"special_statuses":{"_start_":["queued"],"_complete_":["shipped"]},"status_flow":{"queued":["doing"],"doing":["shipped"],"shipped":["doing"]},"status_metadata":{"queued":{"phase":"planning","progress_weight":0},"doing":{"phase":"development","progress_weight":0.2},"shipped":{"phase":"done","progress_weight":1}}}`), &taskWorkflow))
	cfg["task_workflow"] = taskWorkflow
	data, err := json.Marshal(cfg)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(f.projectRoot, ".sharkconfig.json"), data, 0600))
	config.ClearWorkflowCache()
	f.services = WireServices(f.db, f.projectRoot)
	dependent := insertProgressTask(t, f.db, f.featureID, "doing")
	_, err = f.db.Exec(`INSERT INTO tasks (feature_id,key,title,status,priority,agent_type) VALUES (?,'T-E01-F01-002','Prerequisite','shipped',5,'general')`, f.featureID)
	require.NoError(t, err)
	_, err = f.db.Exec(`UPDATE tasks SET depends_on='["T-E01-F01-002"]' WHERE id=?`, dependent)
	require.NoError(t, err)
	result, err := f.services.TaskService.TransitionStatus(context.Background(), "T-E01-F01-002", "doing", services.TransitionOptions{Force: true, Reason: "regression"})
	require.NoError(t, err)
	require.True(t, result.Transitioned)
	require.Equal(t, "shipped", result.FromStatus)
	require.Equal(t, "doing", result.ToStatus)
	var status string
	var reason, blockedAt any
	require.NoError(t, f.db.QueryRow(`SELECT status,blocked_reason,blocked_at FROM tasks WHERE id=?`, dependent).Scan(&status, &reason, &blockedAt))
	require.Equal(t, "doing", status)
	require.Nil(t, reason)
	require.Nil(t, blockedAt)
	require.Equal(t, 1, rowCount(t, f.db, "entity_history", `entity_type='task' AND entity_id=(SELECT id FROM tasks WHERE key='T-E01-F01-002') AND from_status='shipped' AND to_status='doing'`))
	require.Zero(t, rowCount(t, f.db, "entity_history", `entity_type='task' AND entity_id=?`, dependent))
	result, err = f.services.TaskService.TransitionStatus(context.Background(), "T-E01-F01-002", "shipped", services.TransitionOptions{Force: true, Reason: "completion"})
	require.NoError(t, err)
	require.True(t, result.Transitioned)
	require.Equal(t, "doing", result.FromStatus)
	require.Equal(t, "shipped", result.ToStatus)
	require.NoError(t, f.db.QueryRow(`SELECT status,blocked_reason,blocked_at FROM tasks WHERE id=?`, dependent).Scan(&status, &reason, &blockedAt))
	require.Equal(t, "doing", status)
	require.Nil(t, reason)
	require.Nil(t, blockedAt)
	require.Zero(t, rowCount(t, f.db, "entity_history", `entity_type='task' AND entity_id=?`, dependent))
}
