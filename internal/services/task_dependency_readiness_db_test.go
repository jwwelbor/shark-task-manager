package services_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	workflowconfig "github.com/jwwelbor/shark-task-manager/internal/config/workflow"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	planrepo "github.com/jwwelbor/shark-task-manager/internal/repository/planhierarchy"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"github.com/stretchr/testify/require"
)

const b115ReadinessWorkflow = `version: "1.0"
start: queued
steps:
  queued: {phase: planning, action: pause, outcomes: {pass: active}}
  active: {phase: development, action: pause, outcomes: {pass: shipped}}
  shipped: {phase: done, action: archive, terminal: true, aliases: [legacy_done]}
`

func TestB115ReadinessParityAcrossRealDependencyStores(t *testing.T) {
	taskConfig, err := workflowconfig.ParseWorkflowYAMLBytes([]byte(b115ReadinessWorkflow), "readiness")
	require.NoError(t, err)
	wf := workflow.NewServiceFromMultiLevel(&config.MultiLevelWorkflow{Task: taskConfig})
	for _, source := range []string{"legacy", "relationship"} {
		for _, tc := range []struct {
			status string
			ready  bool
		}{{"shipped", true}, {"SHIPPED", true}, {"legacy_done", true}, {"LEGACY_DONE", true}, {"active", false}} {
			t.Run(fmt.Sprintf("%s/%s", source, tc.status), func(t *testing.T) {
				fixture := newPlanEdgeFixture(t)
				epic := fixture.insertEpic(t, "E07")
				childFeature := fixture.insertFeature(t, epic, "E07-F01", "active", nil)
				rootFeature := fixture.insertFeature(t, epic, "E07-F02", "active", nil)
				root := fixture.insertTask(t, rootFeature, "T-E07-F02-001", tc.status, nil, nil)
				var legacy *string
				if source == "legacy" {
					value := `["T-E07-F02-001"]`
					legacy = &value
				}
				child := fixture.insertTask(t, childFeature, "T-E07-F01-001", "queued", nil, legacy)
				if source == "relationship" {
					fixture.link(t, models.EntityTypeTask, child, models.EntityTypeTask, root, models.EntityRelDependsOn)
				}
				repoDB := repository.NewDB(fixture.db)
				taskRepo := repository.NewTaskRepository(repoDB)
				taskSvc := services.NewTaskService(taskRepo, services.NewEntityService(wf), nil)
				cascade := services.NewCascadeService(taskRepo, nil, nil, wf)
				hierarchy := services.NewPlanHierarchyService(planrepo.NewRepository(repoDB), wf, nil, services.PlanHierarchyEdgeReaders{})
				ctx := context.Background()
				err := taskSvc.ValidateDependencies(ctx, "T-E07-F01-001", "active")
				require.Equal(t, tc.ready, err == nil)
				children, err := cascade.DescribeDispatchableChildren(ctx, "feature", "E07-F01")
				require.NoError(t, err)
				require.Equal(t, tc.ready, len(children.Children) == 1)
				planned, err := hierarchy.DescribeChildren(ctx, "feature", "E07-F01")
				require.NoError(t, err)
				require.Equal(t, tc.ready, len(planned.Children) == 1)
				if tc.ready {
					require.Equal(t, "T-E07-F01-001", children.Children[0].Key)
					require.Equal(t, models.EntityTypeTask, planned.Children[0].EntityType)
				}
			})
		}
	}
}
