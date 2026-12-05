package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	workflowconfig "github.com/jwwelbor/shark-task-manager/internal/config/workflow"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/stretchr/testify/require"
)

func TestB115FeatureAggregationAmbiguityRollsBackWithoutTaskHoldError(t *testing.T) {
	fixture := newProgressCoherencyFixture(t, "active", "completed", 100)
	var cfg map[string]json.RawMessage
	require.NoError(t, json.Unmarshal([]byte(progressCoherencyWorkflow), &cfg))
	cfg["feature_workflow"] = json.RawMessage(`{"start":"draft","steps":{"draft":{"phase":"planning","outcomes":{"pass":"reopen"}},"aaa_wrong_reopen":{"phase":"development","aggregates_from":"tasks","outcomes":{"pass":"completed"}},"reopen":{"phase":"development","aggregates_from":"tasks","outcomes":{"pass":"completed"}},"completed":{"phase":"done","terminal":true}}}`)
	data, err := json.Marshal(cfg)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(fixture.projectRoot, ".sharkconfig.json"), data, 0o644))
	config.ClearWorkflowCache()
	fixture.services = WireServices(fixture.db, fixture.projectRoot)
	taskID := insertProgressTask(t, fixture.db, fixture.featureID, "completed")
	indexCalls := 0
	fixture.services.TaskService.SetSearchIndexer(b117TaskIndexer(func(models.EntityType, int64) error { indexCalls++; return nil }))
	_, err = fixture.services.TaskService.TransitionStatus(context.Background(), "T-E01-F01-001", "todo", services.TransitionOptions{Force: true, Reason: "regression"})
	var ambiguity *workflowconfig.AmbiguousSelectionError
	var hold *models.DependencyHoldSelectionError
	require.ErrorAs(t, err, &ambiguity)
	require.False(t, errors.As(err, &hold))
	require.Contains(t, err.Error(), "aaa_wrong_reopen")
	require.Contains(t, err.Error(), "primary: true")
	require.Equal(t, "completed", entityStatus(t, fixture.db, "tasks", taskID))
	require.Equal(t, "completed", entityStatus(t, fixture.db, "features", fixture.featureID))
	require.Equal(t, "active", entityStatus(t, fixture.db, "epics", fixture.epicID))
	require.Equal(t, 100.0, featureProgress(t, fixture.db, fixture.featureID))
	require.Zero(t, rowCount(t, fixture.db, "task_history", "1=1"))
	require.Zero(t, rowCount(t, fixture.db, "entity_history", "1=1"))
	require.Zero(t, indexCalls)
}

func TestB115TaskHoldAmbiguityRollsBackAtWiredService(t *testing.T) {
	for _, primary := range []bool{false, true} {
		t.Run(fmt.Sprintf("multiple=%v", primary), func(t *testing.T) { checkB115TaskHoldAmbiguity(t, primary) })
	}
}

func checkB115TaskHoldAmbiguity(t *testing.T, primary bool) {
	t.Helper()
	fixture := newProgressCoherencyFixture(t, "active", "active", 0)
	var cfg map[string]json.RawMessage
	require.NoError(t, json.Unmarshal([]byte(progressCoherencyWorkflow), &cfg))
	marker := ""
	if primary {
		marker = `"primary":true,`
	}
	cfg["task_workflow"] = json.RawMessage(fmt.Sprintf(`{"start":"todo","steps":{"todo":{"phase":"planning","outcomes":{"pass":"completed"}},"completed":{"phase":"done","terminal":true},"hold_a":{"phase":"blocked",%s"parking":true},"hold_b":{"phase":"blocked",%s"parking":true}}}`, marker, marker))
	data, err := json.Marshal(cfg)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(fixture.projectRoot, ".sharkconfig.json"), data, 0o644))
	config.ClearWorkflowCache()
	fixture.services = WireServices(fixture.db, fixture.projectRoot)
	root := insertProgressTask(t, fixture.db, fixture.featureID, "completed")
	child, err := fixture.db.Exec(`INSERT INTO tasks (feature_id,key,title,status,priority,agent_type,depends_on) VALUES (?,'T-E01-F01-002','child','todo',5,'general',?)`, fixture.featureID, `["T-E01-F01-001"]`)
	require.NoError(t, err)
	childID, err := child.LastInsertId()
	require.NoError(t, err)
	attempts := 0
	fixture.services.TaskService.SetSearchIndexer(b117TaskIndexer(func(models.EntityType, int64) error { attempts++; return nil }))
	_, err = fixture.services.TaskService.TransitionStatus(context.Background(), "T-E01-F01-001", "todo", services.TransitionOptions{Force: true, Reason: "regression"})
	var hold *models.DependencyHoldSelectionError
	var selector *workflowconfig.AmbiguousSelectionError
	require.ErrorAs(t, err, &hold)
	require.ErrorAs(t, err, &selector)
	require.Contains(t, err.Error(), "hold_a")
	require.Contains(t, err.Error(), "hold_b")
	require.Equal(t, "completed", entityStatus(t, fixture.db, "tasks", root))
	require.Equal(t, "todo", entityStatus(t, fixture.db, "tasks", childID))
	require.Zero(t, rowCount(t, fixture.db, "task_history", "1=1"))
	require.Zero(t, rowCount(t, fixture.db, "entity_history", "1=1"))
	require.Zero(t, attempts)
}
