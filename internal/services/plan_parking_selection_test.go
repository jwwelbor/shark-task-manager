package services

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	portfoliorepo "github.com/jwwelbor/shark-task-manager/internal/repository/portfolio"
	"github.com/jwwelbor/shark-task-manager/internal/repository/sprint"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

func planParkingTestWorkflows() *workflow.Service {
	steps := func() map[string]*config.Step {
		return map[string]*config.Step{
			"active":        {Phase: "execution"},
			"specification": {Phase: "specification"},
			"development":   {Phase: "development"},
			"on_hold":       {Phase: "paused", Parking: true},
			"blocked":       {Phase: "blocked", Parking: true},
			"completed":     {Phase: "done", Terminal: true},
			"cancelled":     {Phase: "done", Terminal: true},
		}
	}
	return workflow.NewServiceFromMultiLevel(&config.MultiLevelWorkflow{
		Epic:    portfolioTestWorkflow(steps()),
		Feature: portfolioTestWorkflow(steps()),
		Task:    portfolioTestWorkflow(steps()),
	})
}

func TestPortfolioPlanExcludesOnHoldEpic(t *testing.T) {
	source := &stubPortfolioSnapshotSource{snapshot: portfoliorepo.Snapshot{
		Epics: []*models.Epic{
			portfolioTestEpic(1, "E38", "Shark Attack", "on_hold", models.PriorityHigh, nil),
			portfolioTestEpic(2, "E07", "Enhancements", "active", models.PriorityMedium, nil),
		},
	}}
	service := NewPortfolioAdviceServiceFromSnapshot(source, &stubPortfolioClaimFilter{}, planParkingTestWorkflows())

	advice, err := service.Advise(context.Background())
	require.NoError(t, err)

	e38 := requirePortfolioEvidence(t, advice.Epics, "E38")
	assert.Equal(t, models.PortfolioEligibilityIneligible, e38.Eligibility)
	assert.Equal(t, []string{"epic_workflow_blocked"}, e38.EligibilityReasons)

	plan := NewPortfolioPlanningService().Plan(advice)
	assert.Equal(t, []string{"E07"}, plan.RootKeys)
}

func TestPortfolioPlanExcludesEpicWhenAllRemainingFeaturesOnHold(t *testing.T) {
	source := &stubPortfolioSnapshotSource{snapshot: portfoliorepo.Snapshot{
		Epics: []*models.Epic{
			portfolioTestEpic(1, "E38", "Shark Attack", "active", models.PriorityHigh, nil),
			portfolioTestEpic(2, "E07", "Enhancements", "active", models.PriorityMedium, nil),
		},
		Children: []portfoliorepo.ChildStateRow{
			portfolioTestChild(1, "E38", models.EntityTypeFeature, "E38-F09", "Done", "completed", "E38", floatPointer(100)),
			portfolioTestChild(1, "E38", models.EntityTypeFeature, "E38-F10", "Killed", "cancelled", "E38", floatPointer(0)),
			portfolioTestChild(1, "E38", models.EntityTypeFeature, "E38-F11", "Parked", "on_hold", "E38", floatPointer(0)),
			portfolioTestChild(2, "E07", models.EntityTypeFeature, "E07-F48", "Ready", "active", "E07", floatPointer(0)),
		},
	}}
	service := NewPortfolioAdviceServiceFromSnapshot(source, &stubPortfolioClaimFilter{}, planParkingTestWorkflows())

	advice, err := service.Advise(context.Background())
	require.NoError(t, err)

	e38 := requirePortfolioEvidence(t, advice.Epics, "E38")
	assert.Equal(t, models.PortfolioEligibilityIneligible, e38.Eligibility)
	assert.Equal(t, []string{"all_direct_features_blocked"}, e38.EligibilityReasons)
	assert.Equal(t, []models.PortfolioBlockedItem{{
		Kind:       models.PortfolioBlockerWorkflowBlocked,
		EntityType: "feature",
		EntityKey:  "E38-F11",
		Title:      "Parked",
		Status:     "on_hold",
	}}, e38.BlockedItems)

	plan := NewPortfolioPlanningService().Plan(advice)
	assert.Equal(t, []string{"E07"}, plan.RootKeys)
}

func TestFilterSelectablePlanChildrenSkipsOnHoldAndBlocked(t *testing.T) {
	wf := planParkingTestWorkflows()
	children := []PlanHierarchyChild{
		{Key: "E07-F01", Status: "on_hold", EntityType: models.EntityTypeFeature},
		{Key: "E07-F02", Status: "blocked", EntityType: models.EntityTypeFeature},
		{Key: "E07-F03", Status: "specification", EntityType: models.EntityTypeFeature},
		{Key: "E07-F04", Status: "active", EntityType: models.EntityTypeFeature},
	}

	got := FilterSelectablePlanChildren(wf, "epic", children)
	require.Len(t, got, 2)
	assert.Equal(t, "E07-F03", got[0].Key)
	assert.Equal(t, "E07-F04", got[1].Key)

	tasks := []PlanHierarchyChild{
		{Key: "T-E07-F03-001", Status: "on_hold", EntityType: models.EntityTypeTask},
		{Key: "T-E07-F03-002", Status: "blocked", EntityType: models.EntityTypeTask},
		{Key: "T-E07-F03-003", Status: "development", EntityType: models.EntityTypeTask},
	}
	gotTasks := FilterSelectablePlanChildren(wf, "feature", tasks)
	require.Len(t, gotTasks, 1)
	assert.Equal(t, "T-E07-F03-003", gotTasks[0].Key)
}

func TestSelectSprintAndGetNextTaskSkipOnHoldAndBlockedWithoutRoleFilter(t *testing.T) {
	order1, order2, order3 := 1, 2, 3
	now := time.Now()
	items := []*sprint.BacklogItem{
		{EntityType: "task", Key: "T-E01-F01-001", Title: "On hold task", Status: "on_hold", SprintOrder: &order1, AssignedAt: now},
		{EntityType: "bug", Key: "B001", Title: "Blocked bug", Status: "blocked", SprintOrder: &order2, AssignedAt: now},
		{EntityType: "task", Key: "T-E01-F01-002", Title: "Runnable task", Status: "in_development", SprintOrder: &order3, AssignedAt: now},
	}
	svc := newGetNextTaskTestServiceWithWorkflow(t, items, workflow.NewService(""))

	selection, err := svc.SelectSprint(context.Background(), SprintSelectionInput{SprintKey: "S001", AgentType: "", Limit: 5})
	require.NoError(t, err)
	require.Len(t, selection.Items, 1)
	assert.Equal(t, "T-E01-F01-002", selection.Items[0].Key)

	next, err := svc.GetNextTask(context.Background(), "")
	require.NoError(t, err)
	require.NotNil(t, next)
	assert.Equal(t, "T-E01-F01-002", next.Key)
}
