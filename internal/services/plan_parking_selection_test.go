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
			"stuck":         {Phase: "blocked"},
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

// stuck sits in the blocked phase without being a parking step, so only the
// phase branch of isHaltedWorkflowStatus can exclude it.
func TestFilterSelectablePlanChildrenSkipsBlockedPhaseNonParkingStatus(t *testing.T) {
	wf := planParkingTestWorkflows()
	require.False(t, wf.ForLevel("feature").IsParkingStatus("stuck"))
	require.True(t, wf.ForLevel("feature").IsBlockedStatus("stuck"))
	children := []PlanHierarchyChild{
		{Key: "E07-F01", Status: "stuck", EntityType: models.EntityTypeFeature},
		{Key: "E07-F02", Status: "active", EntityType: models.EntityTypeFeature},
	}

	got := FilterSelectablePlanChildren(wf, "epic", children)

	require.Len(t, got, 1)
	assert.Equal(t, "E07-F02", got[0].Key)
}

func TestIsHaltedWorkflowStatus(t *testing.T) {
	task := planParkingTestWorkflows().ForLevel("task")
	tests := []struct {
		name   string
		wf     *workflow.Service
		status string
		want   bool
	}{
		{"parking only", task, "on_hold", true},
		{"blocked phase only", task, "stuck", true},
		{"parking and blocked phase", task, "blocked", true},
		{"neither", task, "development", false},
		{"terminal", task, "completed", false},
		{"unknown status", task, "no_such_status", false},
		{"nil workflow service", nil, "blocked", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, isHaltedWorkflowStatus(tt.wf, tt.status))
		})
	}
}

// nilLevelWorkflows models a provider that has no workflow for the level.
type nilLevelWorkflows struct{}

func (nilLevelWorkflows) ForLevel(string) *workflow.Service { return nil }

func planChildKeys(children []PlanHierarchyChild) []string {
	keys := make([]string, 0, len(children))
	for _, child := range children {
		keys = append(keys, child.Key)
	}
	return keys
}

func TestFilterSelectablePlanChildrenBoundaries(t *testing.T) {
	feature := func(key, status string) PlanHierarchyChild {
		return PlanHierarchyChild{Key: key, Status: status, EntityType: models.EntityTypeFeature}
	}
	wf := planParkingTestWorkflows()

	t.Run("nil workflows provider returns children unchanged", func(t *testing.T) {
		children := []PlanHierarchyChild{feature("E07-F01", "on_hold"), feature("E07-F02", "active")}
		got := FilterSelectablePlanChildren(nil, "epic", children)
		assert.Equal(t, children, got)
	})
	t.Run("empty children", func(t *testing.T) {
		assert.Empty(t, FilterSelectablePlanChildren(wf, "epic", []PlanHierarchyChild{}))
		assert.Empty(t, FilterSelectablePlanChildren(wf, "epic", nil))
	})
	t.Run("unknown parent type has no child workflow and returns children unchanged", func(t *testing.T) {
		children := []PlanHierarchyChild{feature("E07-F01", "on_hold"), feature("E07-F02", "stuck")}
		got := FilterSelectablePlanChildren(nilLevelWorkflows{}, "sprint", children)
		assert.Equal(t, children, got)
	})
	t.Run("all children halted yields an empty non-nil slice", func(t *testing.T) {
		children := []PlanHierarchyChild{
			feature("E07-F01", "on_hold"), feature("E07-F02", "blocked"), feature("E07-F03", "stuck"),
		}
		got := FilterSelectablePlanChildren(wf, "epic", children)
		assert.NotNil(t, got)
		assert.Empty(t, got)
	})
	t.Run("none halted keeps every child in the original order", func(t *testing.T) {
		children := []PlanHierarchyChild{
			feature("E07-F09", "development"), feature("E07-F01", "active"), feature("E07-F05", "specification"),
		}
		got := FilterSelectablePlanChildren(wf, "epic", children)
		assert.Equal(t, []string{"E07-F09", "E07-F01", "E07-F05"}, planChildKeys(got))
	})
	t.Run("ordering is preserved around halted children", func(t *testing.T) {
		children := []PlanHierarchyChild{
			feature("E07-F09", "active"), feature("E07-F02", "on_hold"), feature("E07-F07", "specification"),
			feature("E07-F03", "stuck"), feature("E07-F01", "development"),
		}
		got := FilterSelectablePlanChildren(wf, "epic", children)
		assert.Equal(t, []string{"E07-F09", "E07-F07", "E07-F01"}, planChildKeys(got))
	})
}

// planParkingSprintWorkflows is an explicit sprint-pull fixture so the test
// never depends on the ambient default workflow. Every step lists the
// developer role, including the halted ones, so a role filter alone would let
// them through.
func planParkingSprintWorkflows() *workflow.Service {
	steps := func() map[string]*config.Step {
		dev := []string{"developer"}
		return map[string]*config.Step{
			"development": {Phase: "development", AgentTypes: dev},
			"on_hold":     {Phase: "paused", Parking: true, AgentTypes: dev},
			"blocked":     {Phase: "blocked", Parking: true, AgentTypes: dev},
			"stuck":       {Phase: "blocked", AgentTypes: dev},
			"review":      {Phase: "review", AgentTypes: []string{"reviewer"}},
			"completed":   {Phase: "done", Terminal: true},
		}
	}
	return workflow.NewServiceFromMultiLevel(&config.MultiLevelWorkflow{
		Epic:    portfolioTestWorkflow(steps()),
		Feature: portfolioTestWorkflow(steps()),
		Task:    portfolioTestWorkflow(steps()),
		Bug:     portfolioTestWorkflow(steps()),
		Change:  portfolioTestWorkflow(steps()),
	})
}

func planParkingSprintItems() []*sprint.BacklogItem {
	order1, order2, order3, order4, order5 := 1, 2, 3, 4, 5
	now := time.Now()
	return []*sprint.BacklogItem{
		{EntityType: "task", Key: "T-E01-F01-001", Title: "On hold task", Status: "on_hold", SprintOrder: &order1, AssignedAt: now},
		{EntityType: "bug", Key: "B001", Title: "Blocked bug", Status: "blocked", SprintOrder: &order2, AssignedAt: now},
		{EntityType: "task", Key: "T-E01-F01-002", Title: "Blocked phase task", Status: "stuck", SprintOrder: &order3, AssignedAt: now},
		{EntityType: "task", Key: "T-E01-F01-003", Title: "Reviewable task", Status: "review", SprintOrder: &order4, AssignedAt: now},
		{EntityType: "task", Key: "T-E01-F01-004", Title: "Runnable task", Status: "development", SprintOrder: &order5, AssignedAt: now},
	}
}

func TestSelectSprintAndGetNextTaskSkipHaltedWithoutRoleFilter(t *testing.T) {
	svc := newGetNextTaskTestServiceWithWorkflow(t, planParkingSprintItems(), planParkingSprintWorkflows())

	selection, err := svc.SelectSprint(context.Background(), SprintSelectionInput{SprintKey: "S001", AgentType: "", Limit: 5})
	require.NoError(t, err)
	var keys []string
	for _, item := range selection.Items {
		keys = append(keys, item.Key)
	}
	assert.Equal(t, []string{"T-E01-F01-003", "T-E01-F01-004"}, keys)

	next, err := svc.GetNextTask(context.Background(), "")
	require.NoError(t, err)
	require.NotNil(t, next)
	assert.Equal(t, "T-E01-F01-003", next.Key)
}

// With a requested role the role branch of sprintPullWorkflowIndex.allows
// runs: halted statuses listing the role must still be refused.
func TestSelectSprintAndGetNextTaskSkipHaltedWithRoleFilter(t *testing.T) {
	svc := newGetNextTaskTestServiceWithWorkflow(t, planParkingSprintItems(), planParkingSprintWorkflows())

	selection, err := svc.SelectSprint(context.Background(), SprintSelectionInput{SprintKey: "S001", AgentType: "developer", Limit: 5})
	require.NoError(t, err)
	require.Len(t, selection.Items, 1)
	assert.Equal(t, "T-E01-F01-004", selection.Items[0].Key)

	next, err := svc.GetNextTask(context.Background(), "developer")
	require.NoError(t, err)
	require.NotNil(t, next)
	assert.Equal(t, "T-E01-F01-004", next.Key)
}
