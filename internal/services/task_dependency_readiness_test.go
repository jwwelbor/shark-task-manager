package services

import (
	"context"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	planrepo "github.com/jwwelbor/shark-task-manager/internal/repository/planhierarchy"
	"github.com/stretchr/testify/require"
)

type readinessTaskRepo struct{ status models.TaskStatus }

func (r readinessTaskRepo) ListByFeatureKey(context.Context, string) ([]*models.Task, error) {
	return []*models.Task{{BaseEntity: models.BaseEntity{Key: "child"}, Status: "queued"}}, nil
}
func (r readinessTaskRepo) GetTaskDependencies(context.Context, string) ([]*models.Task, error) {
	return []*models.Task{{BaseEntity: models.BaseEntity{Key: "prerequisite"}, Status: r.status}}, nil
}

type readinessSnapshot struct{ status string }

func (r readinessSnapshot) ReadDirectChildren(context.Context, string, string, time.Duration, time.Time) (planrepo.Snapshot, error) {
	return planrepo.Snapshot{ParentFound: true, Children: []planrepo.Child{{Key: "child", Status: "queued", EntityType: models.EntityTypeTask, Dependencies: []planrepo.Dependency{{Key: "prerequisite", Status: r.status}}}}}, nil
}

func TestTaskDependencyReadinessReadersAgreeOnStoredAliases(t *testing.T) {
	wf := selectionTaskWorkflow(t, "")
	for _, tc := range []struct {
		status string
		ready  bool
	}{{"shipped", true}, {"SHIPPED", true}, {"legacy_done", true}, {"LEGACY_DONE", true}, {"active", false}} {
		t.Run(tc.status, func(t *testing.T) {
			ctx := context.Background()
			repo := readinessTaskRepo{status: models.TaskStatus(tc.status)}
			cascade := NewCascadeService(repo, nil, nil, wf)
			state, err := cascade.DescribeDispatchableChildren(ctx, "feature", "E01-F01")
			require.NoError(t, err)
			require.Equal(t, tc.ready, len(state.Children) == 1)
			hierarchy := NewPlanHierarchyService(readinessSnapshot{status: tc.status}, wf, nil, PlanHierarchyEdgeReaders{})
			planned, err := hierarchy.DescribeChildren(ctx, "feature", "E01-F01")
			require.NoError(t, err)
			require.Equal(t, tc.ready, len(planned.Children) == 1)
			taskRepo := &MockTaskRepository{GetTaskDependenciesFunc: repo.GetTaskDependencies}
			service := NewTaskService(taskRepo, NewEntityService(wf), nil)
			err = service.ValidateDependencies(ctx, "child", "active")
			require.Equal(t, tc.ready, err == nil)
		})
	}
}
