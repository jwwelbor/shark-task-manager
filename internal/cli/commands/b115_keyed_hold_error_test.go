package commands

import (
	"context"
	"errors"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config/action"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"github.com/stretchr/testify/require"
)

func TestB115KeyedNextReportsHoldSelectionFailure(t *testing.T) {
	for _, actionName := range []string{"cascade", "advance_status"} {
		t.Run(actionName, func(t *testing.T) {
			cause := &models.DependencyHoldSelectionError{Cause: errors.New("task blocked phase ambiguous: set primary: true")}
			transitioner := &failingCascadeTransitioner{transitionErr: cause, transitions: []services.TransitionInfoWithAction{{TransitionInfo: workflow.TransitionInfo{TargetStatus: "code_review"}}}}
			originalBuilder, originalPlaceholders, originalChildren := nextBuildTransitioner, nextBuildPlaceholderGenerator, planDescribeDispatchableChildren
			t.Cleanup(func() {
				nextBuildTransitioner, nextBuildPlaceholderGenerator, planDescribeDispatchableChildren = originalBuilder, originalPlaceholders, originalChildren
			})
			nextBuildTransitioner = func(context.Context, string) (runner.EntityTransitioner, error) { return transitioner, nil }
			nextBuildPlaceholderGenerator = func(context.Context, string) runner.PlaceholderGenerator {
				return fixedNextPlaceholders{vars: map[string]string{}}
			}
			planDescribeDispatchableChildren = func(context.Context, string, string) (services.PlanHierarchyChildrenState, error) {
				return services.PlanHierarchyChildrenState{TotalChildren: 1}, nil
			}
			actions := &action.MockActionService{GetStatusActionPopulatedFunc: func(context.Context, string, map[string]string) (*action.PopulatedAction, error) {
				return &action.PopulatedAction{Action: actionName, Instruction: "go"}, nil
			}}
			cache := &nextAdapterCache{entries: map[string]*nextAdapters{}, actionSvcRoot: actions}
			kind, key := "feature", "E03-F02"
			if actionName == "advance_status" {
				kind, key = "task", "T-E03-F02-001"
			}
			_, err := resolveNext(context.Background(), cache, kind, key, 0)
			require.Error(t, err)
			require.Contains(t, err.Error(), cause.Error())
		})
	}
}
