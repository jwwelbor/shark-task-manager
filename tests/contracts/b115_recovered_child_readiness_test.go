package contracts

import (
	"context"
	"database/sql"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/repository"
	planrepo "github.com/jwwelbor/shark-task-manager/internal/repository/planhierarchy"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"github.com/stretchr/testify/require"
)

// Pair actual CLI recovery with both real-database feature readiness readers.
func assertB115RecoveredChildReadiness(t *testing.T, c b119CLI, db *sql.DB, ready bool) {
	t.Helper()
	ctx := context.Background()
	wf := workflow.NewService(c.dir)
	database := repository.NewDB(db)
	tasks := repository.NewTaskRepository(database)
	cascade := services.NewCascadeService(tasks, nil, nil, wf)
	state, err := cascade.DescribeDispatchableChildren(ctx, "feature", "E01-F02")
	require.NoError(t, err)
	found := false
	for _, child := range state.Children {
		if child.Key == "T-E01-F02-001" {
			found = true
			require.Equal(t, "task", string(child.EntityType))
		}
	}
	require.Equal(t, ready, found, "cascade readiness after actual recovery")
	if ready {
		require.Len(t, state.Children, 1)
	}
	hierarchy := services.NewPlanHierarchyService(planrepo.NewRepository(database), wf, nil, services.PlanHierarchyEdgeReaders{})
	planned, err := hierarchy.DescribeChildren(ctx, "feature", "E01-F02")
	require.NoError(t, err)
	found = false
	for _, child := range planned.Children {
		if child.Key == "T-E01-F02-001" {
			found = true
			require.Equal(t, "task", string(child.EntityType))
		}
	}
	require.Equal(t, ready, found, "plan readiness after actual recovery")
	if ready {
		require.Len(t, planned.Children, 1)
	}
}
