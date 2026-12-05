package server

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"github.com/stretchr/testify/require"
)

func TestB115GateReworkPreservesHoldSelectionErrorAndRollback(t *testing.T) {
	f := newProgressCoherencyFixture(t, "active", "active", 0)
	routes := strings.Replace(b117TaskRoutes, "  on_hold:\n", "  second_blocked:\n    phase: blocked\n    action: pause\n    parking: true\n  on_hold:\n", 1)
	require.NotEqual(t, b117TaskRoutes, routes)
	b117WireTaskRoutes(t, f, routes)
	root := insertProgressTask(t, f.db, f.featureID, "completed")
	child, err := f.db.Exec(`INSERT INTO tasks (feature_id,key,title,status,priority,agent_type,depends_on) VALUES (?,'T-E01-F01-002','dependent','development',5,'general',?)`, f.featureID, `["T-E01-F01-001"]`)
	require.NoError(t, err)
	childID, err := child.LastInsertId()
	require.NoError(t, err)
	authority := &b117RouteAuthority{t: t, taskID: root}
	wf := workflow.NewService(f.projectRoot)
	adapter := gatepersist.NewEntityServiceTransitioner(services.NewEntityService(wf), services.NewEntityRegistry(), wf)
	adapter.SetReviewReworkDependencies(f.services.TaskService, f.services.FeatureService, authority, authority)
	attempts := 0
	f.services.TaskService.SetSearchIndexer(b117TaskIndexer(func(models.EntityType, int64) error { attempts++; return nil }))
	parent := services.ParentLeaseAuthority{EntityType: models.EntityTypeFeature, EntityKey: "E01-F01", SessionID: "B117-parent-session"}
	from, transitioned, err := adapter.TransitionReviewRework(context.Background(), models.EntityTypeTask, b117ChildKey, "fail", "development", "rework", "reviewer", parent)
	var hold *models.DependencyHoldSelectionError
	require.ErrorAs(t, err, &hold)
	require.Contains(t, err.Error(), "second_blocked")
	require.Empty(t, from)
	require.False(t, transitioned)
	require.Equal(t, "completed", entityStatus(t, f.db, "tasks", root))
	require.Equal(t, "development", entityStatus(t, f.db, "tasks", childID))
	require.Zero(t, rowCount(t, f.db, "task_history", "1=1"))
	require.Zero(t, rowCount(t, f.db, "entity_history", "1=1"))
	require.Zero(t, rowCount(t, f.db, "advance_guard_consumptions", "1=1"))
	require.Zero(t, attempts)
}

func TestB115GateReworkReportsCommittedTransition(t *testing.T) {
	f := newProgressCoherencyFixture(t, "active", "active", 0)
	b117WireTaskRoutes(t, f, b117TaskRoutes)
	root := insertProgressTask(t, f.db, f.featureID, "completed")
	child, err := f.db.Exec(`INSERT INTO tasks (feature_id,key,title,status,priority,agent_type,depends_on) VALUES (?,'T-E01-F01-002','dependent','development',5,'general',?)`, f.featureID, `["T-E01-F01-001"]`)
	require.NoError(t, err)
	childID, err := child.LastInsertId()
	require.NoError(t, err)
	authority := &b117RouteAuthority{t: t, taskID: root}
	wf := workflow.NewService(f.projectRoot)
	adapter := gatepersist.NewEntityServiceTransitioner(services.NewEntityService(wf), services.NewEntityRegistry(), wf)
	adapter.SetReviewReworkDependencies(f.services.TaskService, f.services.FeatureService, authority, authority)
	indexCalls := 0
	f.services.TaskService.SetSearchIndexer(b117TaskIndexer(func(models.EntityType, int64) error {
		indexCalls++
		return errors.New("injected index failure")
	}))
	parent := services.ParentLeaseAuthority{EntityType: models.EntityTypeFeature, EntityKey: "E01-F01", SessionID: "B117-parent-session"}
	from, transitioned, err := adapter.TransitionReviewRework(context.Background(), models.EntityTypeTask, b117ChildKey, "fail", "development", "rework", "reviewer", parent)
	require.NoError(t, err)
	require.Equal(t, "completed", from)
	require.True(t, transitioned)
	require.Positive(t, indexCalls)
	require.Equal(t, "development", entityStatus(t, f.db, "tasks", root))
	require.Equal(t, "blocked", entityStatus(t, f.db, "tasks", childID))
	require.Equal(t, 1, rowCount(t, f.db, "advance_guard_consumptions", "entity_type='task' AND entity_id=?", root))
}
