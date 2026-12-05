package server

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/stretchr/testify/require"
)

func TestB115ServerFactoryWiresFeatureDependencyRecovery(t *testing.T) {
	fixture := newProgressCoherencyFixture(t, "active", "active", 0)
	body := strings.Replace(progressCoherencyWorkflow, `"todo": {"phase": "planning", "progress_weight": 0.0},`, `"blocked": {"phase": "blocked", "progress_weight": 0.0}, "todo": {"phase": "planning", "progress_weight": 0.0},`, 1)
	require.NotEqual(t, progressCoherencyWorkflow, body)
	require.NoError(t, os.WriteFile(filepath.Join(fixture.projectRoot, ".sharkconfig.json"), []byte(body), 0o644))
	config.ClearWorkflowCache()
	fixture.services = WireServices(fixture.db, fixture.projectRoot)
	root := insertProgressTask(t, fixture.db, fixture.featureID, "ready_for_review")
	feature, err := fixture.db.Exec(`INSERT INTO features (epic_id,key,title,status,progress_pct) VALUES (?,'E01-F02','Other','active',0)`, fixture.epicID)
	require.NoError(t, err)
	featureID, err := feature.LastInsertId()
	require.NoError(t, err)
	child, err := fixture.db.Exec(`INSERT INTO tasks (feature_id,key,title,status,priority,agent_type,depends_on,blocked_reason) VALUES (?,'T-E01-F02-001','Child','blocked',5,'general',?,?)`, featureID, `["T-E01-F01-001"]`, "Auto-blocked: waiting")
	require.NoError(t, err)
	childID, err := child.LastInsertId()
	require.NoError(t, err)
	ctx := context.Background()
	index := repository.NewSearchRepository(fixture.db)
	require.NoError(t, index.RebuildIndex(ctx))
	require.Equal(t, "blocked", b115IndexedTaskStatus(t, fixture, "T-E01-F02-001"))
	result, err := fixture.services.FeatureService.CompleteFeature(ctx, "E01-F01", false)
	require.NoError(t, err)
	require.Equal(t, []string{"T-E01-F01-001"}, result.AffectedTasks)
	require.Equal(t, "completed", entityStatus(t, fixture.db, "tasks", root))
	require.Equal(t, "todo", entityStatus(t, fixture.db, "tasks", childID))
	require.Equal(t, "completed", b115IndexedTaskStatus(t, fixture, "T-E01-F01-001"))
	require.Equal(t, "todo", b115IndexedTaskStatus(t, fixture, "T-E01-F02-001"))
}

func TestB115ServerFactoryWiresTaskRegressionPolicy(t *testing.T) {
	fixture := newProgressCoherencyFixture(t, "active", "active", 0)
	body := strings.Replace(progressCoherencyWorkflow, `"todo": {"phase": "planning", "progress_weight": 0.0},`, `"blocked": {"phase": "blocked", "progress_weight": 0.0}, "todo": {"phase": "planning", "progress_weight": 0.0},`, 1)
	require.NoError(t, os.WriteFile(filepath.Join(fixture.projectRoot, ".sharkconfig.json"), []byte(body), 0o644))
	config.ClearWorkflowCache()
	fixture.services = WireServices(fixture.db, fixture.projectRoot)
	insertProgressTask(t, fixture.db, fixture.featureID, "completed")
	child, err := fixture.db.Exec(`INSERT INTO tasks (feature_id,key,title,status,priority,agent_type,depends_on) VALUES (?,'T-E01-F01-002','Child','todo',5,'general',?)`, fixture.featureID, `["T-E01-F01-001"]`)
	require.NoError(t, err)
	childID, err := child.LastInsertId()
	require.NoError(t, err)
	result, err := fixture.services.TaskService.TransitionStatus(context.Background(), "T-E01-F01-001", "todo", services.TransitionOptions{Force: true, Reason: "regression"})
	require.NoError(t, err)
	require.True(t, result.Transitioned)
	require.Equal(t, "blocked", entityStatus(t, fixture.db, "tasks", childID))
	require.Equal(t, "blocked", b115IndexedTaskStatus(t, fixture, "T-E01-F01-002"))
}
