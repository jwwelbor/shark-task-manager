package commands

import (
	"context"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config/action"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/stretchr/testify/require"
)

type keyedByEntityTransitioner struct {
	statuses map[string]string
}

func (t keyedByEntityTransitioner) GetNextStatus(_ context.Context, key string) (*services.NextStatusInfo, error) {
	return &services.NextStatusInfo{CurrentStatus: t.statuses[key]}, nil
}

func (t keyedByEntityTransitioner) TransitionStatus(context.Context, string, string, services.TransitionOptions) (*services.TransitionResult, error) {
	return &services.TransitionResult{}, nil
}

// TestResolveNextTraversesMultiLevelCascadeAndRecordsResolvedVia pins the
// 0e3f0103 keyed `shark next <epic>` contract this split restores: an epic at
// a cascade step traverses through a feature (also at a cascade step) down to
// the first dispatchable task, returning that task's concrete dispatch
// response with both parents recorded in resolved_via, in traversal order.
func TestResolveNextTraversesMultiLevelCascadeAndRecordsResolvedVia(t *testing.T) {
	originalDescribe := planDescribeDispatchableChildren
	defer func() { planDescribeDispatchableChildren = originalDescribe }()

	planDescribeDispatchableChildren = func(_ context.Context, entityType, key string) (services.PlanHierarchyChildrenState, error) {
		switch {
		case entityType == "epic" && key == "E01":
			return services.PlanHierarchyChildrenState{
				Children:            []services.PlanHierarchyChild{{Key: "E01-F01", EntityType: models.EntityTypeFeature}},
				TotalChildren:       1,
				NonTerminalChildren: 1,
			}, nil
		case entityType == "feature" && key == "E01-F01":
			return services.PlanHierarchyChildrenState{
				Children:            []services.PlanHierarchyChild{{Key: "T-E01-F01-001", EntityType: models.EntityTypeTask}},
				TotalChildren:       1,
				NonTerminalChildren: 1,
			}, nil
		default:
			return services.PlanHierarchyChildrenState{}, nil
		}
	}

	cache := multiLevelCascadeCache(keyedByEntityTransitioner{statuses: map[string]string{
		"E01":           "active",
		"E01-F01":       "active",
		"T-E01-F01-001": "in_progress",
	}})

	resp, err := resolveNext(context.Background(), cache, "epic", "E01", 0)
	require.NoError(t, err)
	require.Equal(t, "T-E01-F01-001", resp.EntityKey)
	require.Equal(t, "spawn_agent", resp.Action)
	require.Equal(t, []string{"E01", "E01-F01"}, resp.ResolvedVia)
}

// TC-103: cascade resolution must treat a ready Question as parked before
// responder rendering, then leave its parent paused rather than surfacing the
// child as a broken worker dispatch.
func TestResolveNextCascadeSkipsReadyQuestionBeforeResponderRendering_TC103(t *testing.T) {
	originalDescribe := planDescribeDispatchableChildren
	defer func() { planDescribeDispatchableChildren = originalDescribe }()
	planDescribeDispatchableChildren = func(_ context.Context, entityType, key string) (services.PlanHierarchyChildrenState, error) {
		if entityType == "feature" && key == "E01-F01" {
			return services.PlanHierarchyChildrenState{
				Children: []services.PlanHierarchyChild{{Key: "Q001", EntityType: models.EntityTypeQuestion}}, TotalChildren: 1, NonTerminalChildren: 1,
			}, nil
		}
		return services.PlanHierarchyChildrenState{}, nil
	}
	questionPlaceholderCalls := 0
	questionActionCalls := 0
	cache := &nextAdapterCache{entries: map[string]*nextAdapters{
		"feature": {
			transitioner: keyedByEntityTransitioner{statuses: map[string]string{"E01-F01": "active"}},
			generator:    fixedNextPlaceholders{vars: map[string]string{}},
			actionSvc: &action.MockActionService{GetStatusActionPopulatedFunc: func(_ context.Context, status string, _ map[string]string) (*action.PopulatedAction, error) {
				if status != "active" {
					t.Fatalf("parent action status = %q", status)
				}
				return &action.PopulatedAction{Action: "cascade", Instruction: "delegate"}, nil
			}},
		},
		"question": {
			transitioner: nextStatusOnlyTransitioner{next: &services.NextStatusInfo{EntityType: models.EntityTypeQuestion, EntityKey: "Q001", CurrentStatus: "ready_for_resolution", IsTerminal: true}},
			generator: runnerPlaceholderFunc(func(context.Context, string) (map[string]string, error) {
				questionPlaceholderCalls++
				return nil, context.Canceled
			}),
			actionSvc: &action.MockActionService{GetStatusActionPopulatedFunc: func(context.Context, string, map[string]string) (*action.PopulatedAction, error) {
				questionActionCalls++
				return nil, context.Canceled
			}},
		},
	}}

	resp, err := resolveNext(context.Background(), cache, "feature", "E01-F01", 0)
	if err != nil {
		t.Fatalf("resolveNext(cascade ready Question) error = %v", err)
	}
	if resp.EntityKey != "E01-F01" || resp.Action != action.ActionPause || resp.Prompt != "" {
		t.Fatalf("resolveNext(cascade ready Question) = %#v, want paused parent", resp)
	}
	if questionPlaceholderCalls != 0 || questionActionCalls != 0 {
		t.Fatalf("cascade ready Question rendered placeholders=%d actions=%d, want neither", questionPlaceholderCalls, questionActionCalls)
	}
}

// multiLevelCascadeCache wires epic, feature and task adapters over one
// transitioner: "active" is a cascade step, anything else spawns an agent.
func multiLevelCascadeCache(transitioner keyedByEntityTransitioner) *nextAdapterCache {
	actionSvc := &action.MockActionService{
		GetStatusActionPopulatedFunc: func(_ context.Context, status string, _ map[string]string) (*action.PopulatedAction, error) {
			if status == "active" {
				return &action.PopulatedAction{Action: "cascade", Instruction: "delegate"}, nil
			}
			return &action.PopulatedAction{
				Action: "spawn_agent", AgentType: "backend", Provider: "anthropic", Model: "sonnet",
				Instruction: "implement the task",
			}, nil
		},
	}
	adapters := func() *nextAdapters {
		return &nextAdapters{
			transitioner: transitioner,
			generator:    fixedNextPlaceholders{vars: map[string]string{}},
			actionSvc:    actionSvc,
		}
	}
	return &nextAdapterCache{
		entries:       map[string]*nextAdapters{"epic": adapters(), "feature": adapters(), "task": adapters()},
		actionSvcRoot: actionSvc,
	}
}
