package services

import (
	"context"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	cfgworkflow "github.com/jwwelbor/shark-task-manager/internal/config/workflow"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"github.com/stretchr/testify/require"
)

const selectionTaskYAML = `
version: "1.0"
start: queued
steps:
  queued: {phase: planning, outcomes: {pass: active}}
  active: {phase: development, aliases: [legacy_active], outcomes: {pass: shipped}}
  shipped: {phase: done, terminal: true, aliases: [legacy_done]}
`

func TestTaskDependencyPolicy_SelectsConfiguredHoldAndClassifiesStoredAliases(t *testing.T) {
	for _, tc := range []struct {
		name, holds, target string
		blocked, primaries  []string
	}{
		{"non-first primary", `
  awaiting_customer: {phase: blocked, parking: true, aliases: [legacy_wait]}
  dependency_hold: {phase: blocked, parking: true, primary: true}
`, "dependency_hold", []string{"awaiting_customer", "dependency_hold", "legacy_wait"}, nil},
		{"opposing primary", `
  awaiting_customer: {phase: blocked, parking: true, primary: true, aliases: [legacy_wait]}
  dependency_hold: {phase: blocked, parking: true}
`, "awaiting_customer", []string{"awaiting_customer", "dependency_hold", "legacy_wait"}, nil},
		{"only candidate", "  dependency_hold: {phase: blocked, parking: true}\n", "dependency_hold", []string{"dependency_hold"}, nil},
		{"no candidates", "", "", nil, nil},
		{"zero primaries", `
  awaiting_customer: {phase: blocked, parking: true}
  dependency_hold: {phase: blocked, parking: true}
`, "", []string{"awaiting_customer", "dependency_hold"}, []string{}},
		{"two primaries", `
  awaiting_customer: {phase: blocked, parking: true, primary: true}
  dependency_hold: {phase: blocked, parking: true, primary: true}
`, "", []string{"awaiting_customer", "dependency_hold"}, []string{"awaiting_customer", "dependency_hold"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wf := selectionTaskWorkflow(t, tc.holds)
			policy := resolveTaskDependencyPolicy(wf)
			require.True(t, policy.BlockedPhaseConfigured)
			require.Equal(t, models.TaskStatus(tc.target), policy.BlockTarget)
			require.ElementsMatch(t, tc.blocked, policy.BlockedStatuses)
			require.ElementsMatch(t, []string{"shipped", "legacy_done"}, policy.TerminalStatuses)
			require.Equal(t, models.TaskStatus("queued"), policy.UnblockedStatus)
			requireHoldSelectionError(t, policy.BlockTargetError, tc.primaries)
		})
	}
}

func requireHoldSelectionError(t *testing.T, err error, primaries []string) {
	t.Helper()
	if primaries == nil {
		require.NoError(t, err)
		return
	}
	var selection *models.DependencyHoldSelectionError
	var ambiguity *cfgworkflow.AmbiguousSelectionError
	require.ErrorAs(t, err, &selection)
	require.ErrorAs(t, err, &ambiguity)
	require.ErrorContains(t, err, "task workflow: ambiguous \"blocked\"-phase selection")
	require.ErrorContains(t, err, "primary: true")
	require.Equal(t, []string{"awaiting_customer", "dependency_hold"}, ambiguity.Candidates)
	require.ElementsMatch(t, primaries, ambiguity.Primaries)
}

func TestTaskDependencyPolicy_LegacyPhaseUsesExistingSelectionOrder(t *testing.T) {
	wf := workflow.NewServiceFromMultiLevel(&config.MultiLevelWorkflow{Task: &config.WorkflowConfig{
		StatusMetadata: map[string]config.StatusMetadata{
			"z_hold": {Phase: "blocked"},
			"a_hold": {Phase: "blocked"},
		},
	}})
	policy := resolveTaskDependencyPolicy(wf)
	require.NoError(t, policy.BlockTargetError)
	require.Equal(t, models.TaskStatus("a_hold"), policy.BlockTarget)
	require.Equal(t, []string{"a_hold", "z_hold"}, policy.BlockedStatuses)
}

func TestTaskDependencyPolicy_CanonicalStatusTakesPrecedenceOverAlias(t *testing.T) {
	wf := selectionTaskWorkflow(t, `
  awaiting_customer: {phase: blocked, parking: true, aliases: [active, legacy_wait]}
`)
	require.Equal(t, "active", wf.ForLevel(workflow.LevelTask).ResolveAlias("active"))
	policy := resolveTaskDependencyPolicy(wf)
	require.ElementsMatch(t, []string{"awaiting_customer", "legacy_wait"}, policy.BlockedStatuses)
}

func TestTaskDependencyPolicy_AdaptersPropagateConfiguredEmptyPhase(t *testing.T) {
	for _, holds := range []string{"", "  awaiting_customer: {phase: blocked, parking: true, aliases: [legacy_wait]}\n"} {
		verifyTaskDependencyAdapterPolicy(t, holds)
	}
}

func verifyTaskDependencyAdapterPolicy(t *testing.T, holds string) {
	t.Helper()
	ctx := context.Background()
	task := &models.Task{BaseEntity: models.BaseEntity{ID: 1, Key: "T-E91-F01-001"}, Status: "active"}
	var captured []models.StatusUpdateParams
	repo := &MockTaskRepository{
		GetByKeyFunc: func(context.Context, string) (*models.Task, error) { return task, nil },
		StatusUpdateRawFunc: func(_ context.Context, p models.StatusUpdateParams) ([]string, error) {
			captured = append(captured, p)
			return nil, nil
		},
	}
	svc := NewTaskService(repo, NewEntityService(selectionTaskWorkflow(t, holds)), nil)
	adapter := svc.makeTaskEntityAdapter(TransitionOptions{})
	_, err := adapter.GetByKey(ctx, task.Key)
	require.NoError(t, err)
	require.NoError(t, adapter.UpdateStatus(ctx, task.ID, "shipped"))
	changed, err := adapter.UpdateStatusIfCurrent(ctx, task.ID, "active", "shipped")
	require.NoError(t, err)
	require.True(t, changed)
	require.Len(t, captured, 2)
	var blocked []string
	if holds != "" {
		blocked = []string{"awaiting_customer", "legacy_wait"}
	}
	for _, p := range captured {
		require.True(t, p.Guarded, "both writer paths protect the observed source")
		require.True(t, p.ExactSourceStatus, "service writers preserve the observed spelling")
		require.True(t, p.BlockedPhaseConfigured)
		require.ElementsMatch(t, blocked, p.BlockedStatuses)
		require.ElementsMatch(t, []string{"shipped", "legacy_done"}, p.TerminalStatuses)
		require.Equal(t, models.TaskStatus("queued"), p.UnblockedStatus)
	}
}

func selectionTaskWorkflow(t *testing.T, holds string) *workflow.Service {
	t.Helper()
	task, err := cfgworkflow.ParseWorkflowYAMLBytes([]byte(selectionTaskYAML+holds), "test:selection-task.yaml")
	require.NoError(t, err)
	return workflow.NewServiceFromMultiLevel(&config.MultiLevelWorkflow{Task: task})
}
