package commands

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/config/action"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

func stubPlanParkingFilter(t *testing.T) {
	t.Helper()
	wf := workflow.NewService("")
	original := planFilterSelectableChildren
	t.Cleanup(func() { planFilterSelectableChildren = original })
	planFilterSelectableChildren = func(parentType string, children []services.PlanHierarchyChild) []services.PlanHierarchyChild {
		return services.FilterSelectablePlanChildren(wf, parentType, children)
	}
}

func newCascadeEpicPlanCache(epicKey string) (*planAdapterCache, *b100WriteRecorder) {
	recorder := &b100WriteRecorder{status: "active"}
	actionSvc := &action.MockActionService{
		GetStatusActionPopulatedFunc: func(_ context.Context, status string, _ map[string]string) (*action.PopulatedAction, error) {
			if status == "active" {
				return &action.PopulatedAction{Action: "cascade", Instruction: "delegate children"}, nil
			}
			return &action.PopulatedAction{Action: "pause"}, nil
		},
	}
	cache := &planAdapterCache{
		nextAdapterCache: &nextAdapterCache{
			entries: map[string]*nextAdapters{
				"epic": {
					transitioner: recorder,
					generator:    fixedNextPlaceholders{vars: map[string]string{}},
					actionSvc:    actionSvc,
				},
			},
			actionSvcRoot: actionSvc,
		},
		maxParallelItems: 5,
	}
	_ = epicKey
	return cache, recorder
}

func TestResolvePlanDispatchHierarchySkipsOnHoldLeadingChild(t *testing.T) {
	stubPlanParkingFilter(t)
	originalDescribe := planDescribeDispatchableChildren
	t.Cleanup(func() { planDescribeDispatchableChildren = originalDescribe })

	order1, order2 := 1, 2
	planDescribeDispatchableChildren = func(context.Context, string, string) (services.PlanHierarchyChildrenState, error) {
		return services.PlanHierarchyChildrenState{
			Children: []services.PlanHierarchyChild{
				{Key: "E07-F01", Title: "Held", Status: "on_hold", EntityType: models.EntityTypeFeature, ExecutionOrder: &order1},
				{Key: "E07-F02", Title: "Ready", Status: "specification", EntityType: models.EntityTypeFeature, ExecutionOrder: &order2},
			},
			TotalChildren:       2,
			NonTerminalChildren: 2,
		}, nil
	}

	cache, recorder := newCascadeEpicPlanCache("E07")
	resp, err := resolvePlanDispatch(context.Background(), cache, "epic", "E07", 0)
	require.NoError(t, err)
	assert.Empty(t, recorder.writes)
	require.NotNil(t, resp.selection)
	assert.Equal(t, "select_feature", resp.selection.Action)
	require.NotNil(t, resp.selection.Entity)
	assert.Equal(t, "E07-F02", resp.selection.Entity.EntityKey)
}

func TestResolvePlanDispatchHierarchyPausesWithoutAutoAdvanceWhenOnlyChildOnHold(t *testing.T) {
	stubPlanParkingFilter(t)
	originalDescribe := planDescribeDispatchableChildren
	t.Cleanup(func() { planDescribeDispatchableChildren = originalDescribe })

	planDescribeDispatchableChildren = func(context.Context, string, string) (services.PlanHierarchyChildrenState, error) {
		return services.PlanHierarchyChildrenState{
			Children: []services.PlanHierarchyChild{
				{Key: "E38-F11", Title: "Parked qualification", Status: "on_hold", EntityType: models.EntityTypeFeature},
			},
			TotalChildren:       2,
			NonTerminalChildren: 1,
		}, nil
	}

	cache, recorder := newCascadeEpicPlanCache("E38")
	resp, err := resolvePlanDispatch(context.Background(), cache, "epic", "E38", 0)
	require.NoError(t, err)
	assert.Nil(t, resp.selection)
	assert.Equal(t, "pause", resp.Action)
	assert.Empty(t, recorder.writes, "must not auto-advance when a non-terminal child is on_hold")
}
