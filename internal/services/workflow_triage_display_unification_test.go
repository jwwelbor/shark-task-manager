package services

import (
	"context"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newMockBugTriageService(t *testing.T, bug *models.Bug, bugYAML string) *BugService {
	t.Helper()
	wf := workflow.NewServiceFromMultiLevel(&config.MultiLevelWorkflow{
		Bug: parseCustomTestWorkflow(t, bugYAML),
	})
	repo := &mockBugRepo{
		getByKeyFn: func(context.Context, string) (*models.Bug, error) { return bug, nil },
		updateFn:   func(context.Context, *models.Bug) error { return nil },
	}
	return NewBugService(repo, NewEntityService(wf), &mockBugEntityRepo{bugRepo: repo}, nil, nil, nil, "", nil)
}

const bugDevFirstYAML = `
version: "1.0"
start: intake
steps:
  intake: {phase: planning, outcomes: {dev: coding, triage: assessing, blocked: stalled}}
  coding: {phase: development, outcomes: {pass: resolved}}
  assessing: {phase: triage, outcomes: {pass: coding}}
  stalled: {phase: blocked, parking: true, action: pause, outcomes: {resume: assessing}}
  resolved: {phase: done, terminal: true, primary: true, action: archive}
`

const bugAmbiguousTriageYAML = `
version: "1.0"
start: intake
steps:
  intake: {phase: planning, outcomes: {done: resolved}}
  triage_a: {phase: triage, outcomes: {pass: resolved}}
  triage_b: {phase: triage, outcomes: {pass: resolved}}
  resolved: {phase: done, terminal: true, primary: true, action: archive}
`

func TestBugTriage_StatusGuardsAndTargetPrecedence(t *testing.T) {
	t.Run("working_status_not_advanced", func(t *testing.T) {
		bug := &models.Bug{BaseEntity: models.BaseEntity{ID: 1, Key: "B001"}, Status: "coding", Severity: models.BugSeverityLow}
		svc := newMockBugTriageService(t, bug, bugDevFirstYAML)
		updated, err := svc.TriageBug(context.Background(), "B001", TriageBugInput{Severity: "high"})
		require.NoError(t, err)
		assert.Equal(t, models.BugStatus("coding"), updated.Status)
		assert.Equal(t, models.BugSeverityHigh, updated.Severity)
	})

	t.Run("parked_status_advances_to_triage_over_development", func(t *testing.T) {
		bug := &models.Bug{BaseEntity: models.BaseEntity{ID: 2, Key: "B002"}, Status: "stalled", Severity: models.BugSeverityLow}
		svc := newMockBugTriageService(t, bug, bugDevFirstYAML)
		updated, err := svc.TriageBug(context.Background(), "B002", TriageBugInput{Severity: "medium"})
		require.NoError(t, err)
		assert.Equal(t, models.BugStatus("assessing"), updated.Status)
	})

	t.Run("initial_prefers_triage_over_earlier_development", func(t *testing.T) {
		bug := &models.Bug{BaseEntity: models.BaseEntity{ID: 3, Key: "B003"}, Status: "intake", Severity: models.BugSeverityLow}
		svc := newMockBugTriageService(t, bug, bugDevFirstYAML)
		updated, err := svc.TriageBug(context.Background(), "B003", TriageBugInput{Severity: "critical"})
		require.NoError(t, err)
		assert.Equal(t, models.BugStatus("assessing"), updated.Status)
	})

	t.Run("ambiguous_triage_phase_returns_error", func(t *testing.T) {
		bug := &models.Bug{BaseEntity: models.BaseEntity{ID: 4, Key: "B004"}, Status: "intake", Severity: models.BugSeverityLow}
		svc := newMockBugTriageService(t, bug, bugAmbiguousTriageYAML)
		_, err := svc.TriageBug(context.Background(), "B004", TriageBugInput{Severity: "high"})
		var ambErr *config.AmbiguousSelectionError
		require.ErrorAs(t, err, &ambErr)
	})
}

func TestBuildWorkflowPosition_SkipsLegacyBlockedAndExcludedFirst(t *testing.T) {
	wfCfg := &config.WorkflowConfig{
		Version: "1.0",
		StatusFlow: map[string][]string{
			"draft":   {"blocked", "cancelled", "active"},
			"active":  {"done"},
			"done":    {},
			"blocked": {"active"},
		},
		StatusMetadata: map[string]config.StatusMetadata{
			"draft":     {Phase: "planning"},
			"blocked":   {Phase: "any"},
			"cancelled": {Phase: "done", ExcludeFromProgress: true},
			"active":    {Phase: "development"},
			"done":      {Phase: "done"},
		},
		SpecialStatuses: map[string][]string{
			config.StartStatusKey: {"draft"},
		},
	}
	wfSvc := workflow.NewServiceFromMultiLevel(&config.MultiLevelWorkflow{Feature: wfCfg})
	displaySvc := NewDisplayService(DisplayServiceDeps{}, wfSvc)
	pos := displaySvc.BuildWorkflowPosition("draft", wfCfg)
	require.NotNil(t, pos)
	assert.Equal(t, []string{"draft", "active", "done"}, pos.Statuses)
}
