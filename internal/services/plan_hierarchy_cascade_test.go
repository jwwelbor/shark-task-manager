package services_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	planhierarchyrepo "github.com/jwwelbor/shark-task-manager/internal/repository/planhierarchy"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// b029CustomWorkflowConfig is a multi-level workflow whose task / feature /
// epic terminal status is renamed to "shipped". Shared by
// plan_hierarchy_service_test.go and plan_hierarchy_cascade_test.go.
const b029CustomWorkflowConfig = `{
  "task_workflow": {
    "statuses": ["todo", "in_progress", "shipped"],
    "status_flow": {
      "todo": ["in_progress"],
      "in_progress": ["shipped"],
      "shipped": []
    },
    "special_statuses": {
      "_start_": ["todo"],
      "_complete_": ["shipped"]
    },
    "status_metadata": {
      "todo": {"color": "gray", "phase": "planning"},
      "in_progress": {"color": "blue", "phase": "development"},
      "shipped": {"color": "green", "phase": "done"}
    }
  },
  "feature_workflow": {
    "statuses": ["draft", "active", "shipped"],
    "status_flow": {
      "draft": ["active"],
      "active": ["shipped"],
      "shipped": []
    },
    "special_statuses": {
      "_start_": ["draft"],
      "_complete_": ["shipped"]
    },
    "status_metadata": {
      "draft": {"color": "gray", "phase": "planning"},
      "active": {"color": "blue", "phase": "development"},
      "shipped": {"color": "green", "phase": "done"}
    }
  },
  "epic_workflow": {
    "statuses": ["draft", "active", "shipped"],
    "status_flow": {
      "draft": ["active"],
      "active": ["shipped"],
      "shipped": []
    },
    "special_statuses": {
      "_start_": ["draft"],
      "_complete_": ["shipped"]
    },
    "status_metadata": {
      "draft": {"color": "gray", "phase": "planning"},
      "active": {"color": "blue", "phase": "development"},
      "shipped": {"color": "green", "phase": "done"}
    }
  }
}`

func newWorkflowService(t *testing.T, configBody string) *workflow.Service {
	t.Helper()
	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, ".sharkconfig.json"), []byte(configBody), 0o644); err != nil {
		t.Fatalf("failed to write workflow config: %v", err)
	}
	return workflow.NewService(tmp)
}

type cascadeSnapshotReaderStub struct {
	calls    int
	snapshot planhierarchyrepo.Snapshot
	err      error
}

func (s *cascadeSnapshotReaderStub) ReadDirectChildren(context.Context, string, string, time.Duration, time.Time) (planhierarchyrepo.Snapshot, error) {
	s.calls++
	return s.snapshot, s.err
}

func TestPlanHierarchyService_DescribeDispatchableChildren(t *testing.T) {
	wf := newWorkflowService(t, b029CustomWorkflowConfig)
	t.Run("leaf_entities_short_circuit_before_snapshot_read", func(t *testing.T) { assertLeafShortCircuit(t, wf) })
	t.Run("feature_keeps_claimed_skips_terminal_and_unmet_deps", func(t *testing.T) { assertFeatureDispatchableChildren(t, wf) })
	t.Run("epic_filters_terminal_and_preserves_order", func(t *testing.T) { assertEpicDispatchableChildren(t, wf) })
	t.Run("missing_parent_returns_error", func(t *testing.T) {
		reader := &cascadeSnapshotReaderStub{snapshot: planhierarchyrepo.Snapshot{ParentFound: false}}
		_, err := services.NewPlanHierarchyService(reader, wf, nil, services.PlanHierarchyEdgeReaders{}).DescribeDispatchableChildren(context.Background(), "epic", "E99")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "epic E99 not found")
	})
	t.Run("reader_error_is_wrapped", func(t *testing.T) {
		sentinel := errors.New("boom")
		reader := &cascadeSnapshotReaderStub{err: sentinel}
		_, err := services.NewPlanHierarchyService(reader, wf, nil, services.PlanHierarchyEdgeReaders{}).DescribeDispatchableChildren(context.Background(), "feature", "E07-F01")
		require.ErrorIs(t, err, sentinel)
	})
}

func assertLeafShortCircuit(t *testing.T, wf *workflow.Service) {
	t.Helper()
	reader := &cascadeSnapshotReaderStub{err: errors.New("must not be called")}
	svc := services.NewPlanHierarchyService(reader, wf, nil, services.PlanHierarchyEdgeReaders{})
	for _, et := range []string{"task", "bug", "change", "tech_debt", "unknown"} {
		state, err := svc.DescribeDispatchableChildren(context.Background(), et, "X")
		require.NoError(t, err)
		assert.Equal(t, services.CascadeChildrenState{}, state)
	}
	assert.Zero(t, reader.calls)
}

func assertFeatureDispatchableChildren(t *testing.T, wf *workflow.Service) {
	t.Helper()
	reader := &cascadeSnapshotReaderStub{
		snapshot: planhierarchyrepo.Snapshot{
			ParentFound: true,
			Children: []planhierarchyrepo.Child{
				{Key: "E07-F01-001", Status: "todo", EntityType: models.EntityTypeTask, Claimed: true},
				{Key: "E07-F01-002", Status: "shipped", EntityType: models.EntityTypeTask},
				{Key: "E07-F01-003", Status: "todo", EntityType: models.EntityTypeTask,
					Dependencies: []planhierarchyrepo.Dependency{{Key: "DEP-1", Status: "shipped"}}},
				{Key: "E07-F01-004", Status: "todo", EntityType: models.EntityTypeTask,
					Dependencies: []planhierarchyrepo.Dependency{{Key: "DEP-2", Status: "completed"}}},
			},
		},
	}
	state, err := services.NewPlanHierarchyService(reader, wf, nil, services.PlanHierarchyEdgeReaders{}).DescribeDispatchableChildren(context.Background(), "feature", "E07-F01")
	require.NoError(t, err)
	assert.Equal(t, 4, state.TotalChildren)
	assert.Equal(t, 3, state.NonTerminalChildren)
	require.Len(t, state.Children, 2)
	assert.Equal(t, "E07-F01-001", state.Children[0].Key)
	assert.Equal(t, "E07-F01-003", state.Children[1].Key)
}

func assertEpicDispatchableChildren(t *testing.T, wf *workflow.Service) {
	t.Helper()
	reader := &cascadeSnapshotReaderStub{
		snapshot: planhierarchyrepo.Snapshot{
			ParentFound: true,
			Children: []planhierarchyrepo.Child{
				{Key: "E07-F03", Status: "active", EntityType: models.EntityTypeFeature, Claimed: true},
				{Key: "E07-F02", Status: "shipped", EntityType: models.EntityTypeFeature},
				{Key: "E07-F01", Status: "draft", EntityType: models.EntityTypeFeature},
			},
		},
	}
	state, err := services.NewPlanHierarchyService(reader, wf, nil, services.PlanHierarchyEdgeReaders{}).DescribeDispatchableChildren(context.Background(), "epic", "E07")
	require.NoError(t, err)
	assert.Equal(t, 3, state.TotalChildren)
	assert.Equal(t, 2, state.NonTerminalChildren)
	assert.Equal(t, []services.CascadeChild{
		{Key: "E07-F03", EntityType: models.EntityTypeFeature},
		{Key: "E07-F01", EntityType: models.EntityTypeFeature},
	}, state.Children)
}
