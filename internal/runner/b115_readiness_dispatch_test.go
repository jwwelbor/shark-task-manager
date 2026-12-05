package runner

import (
	"context"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/stretchr/testify/require"
)

// Pair this controller boundary with the real-database alias-readiness service
// test: the controller must dispatch the task returned by the cascade reader.
func TestB115CascadeDispatchesReadyTask(t *testing.T) {
	const childKey = "T-E01-F02-002"
	deps := b099Deps(&b099Transitioner{reads: []b099Read{b099Status("active"), b099Status("active")}}, b099Actions(map[string]string{"active": config.ActionCascade}))
	calls := 0
	deps.ChildrenSvc = &MockCascadeChildrenService{DescribeDispatchableChildrenFunc: func(_ context.Context, kind, key string) (services.CascadeChildrenState, error) {
		require.Equal(t, "feature", kind)
		require.Equal(t, "E01-F02", key)
		calls++
		if calls == 1 {
			return services.CascadeChildrenState{Children: []services.CascadeChild{{Key: childKey, EntityType: "task"}}, TotalChildren: 1, NonTerminalChildren: 1}, nil
		}
		return services.CascadeChildrenState{TotalChildren: 1, NonTerminalChildren: 1}, nil
	}}
	var dispatched []string
	deps.RunChild = func(_ context.Context, kind, key string, opts RunOptions) (*RunResult, error) {
		require.Equal(t, "task", kind)
		require.Equal(t, "task", opts.EntityType)
		dispatched = append(dispatched, key)
		return &RunResult{Outcome: "completed"}, nil
	}
	controller, err := NewRunController(deps)
	require.NoError(t, err)
	result, err := controller.Run(context.Background(), "E01-F02", RunOptions{EntityType: "feature", RunID: "b115-readiness"})
	require.NoError(t, err)
	require.Equal(t, []string{childKey}, dispatched)
	require.Equal(t, "paused", result.Outcome)
	require.Equal(t, 2, calls)
}
