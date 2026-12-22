package services

// B104: every forward research route needs the research report (repair plan
// assertions A1 to A7).

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	cfgworkflow "github.com/jwwelbor/shark-task-manager/internal/config/workflow"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	b104Rejected = "cannot advance feature KEY from research"
	b104Report   = "---\nresearch_schema: 2\nrigor: simple\ncategories: [backend]\nrelated_work: false\n---\n" +
		"# Research report\n\n## Scope\nFeature scope.\n\n## Research checklist\n" +
		"- [x] `scope_vocabulary` — Evidence: `feature.md`.\n" +
		"- [x] `affected_implementation_or_contract` — Evidence: `source.go`.\n" +
		"- [x] `related_work` — Evidence: `epic.md`.\n\n" +
		"## Capability map\n| Capability | Decision |\n|---|---|\n| Gate | REUSE |\n\n" +
		"## Findings\nCause found.\n\n## Decisions\nRepair the cause.\n\n## Sources\n- `source.go`\n"
)

// b104Routes are the outcomes shared by the research step and its non-research
// twin: a custom forward outcome, a second name for its target, a success
// terminal, a custom name for the fail target, parking and abandonment.
const b104Routes = "{pass: spec, fail: assess, blocked: blocked, simple: tasks, quick: tasks, " +
	"ship: done, recheck: assess, park: on_hold, drop: dropped}"

// b104Workflow holds the given steps beside the shared targets.
func b104Workflow(steps string) string {
	return `
version: "1.0"
start: research
steps:
  spec: {phase: planning, outcomes: {pass: done, fail: assess, blocked: blocked}}
  tasks: {phase: planning, outcomes: {pass: done, fail: assess, blocked: blocked}}
  assess: {phase: planning, outcomes: {pass: research, fail: assess, blocked: blocked}}
  blocked: {phase: blocked, parking: true, action: pause}
  on_hold: {phase: paused, parking: true, action: pause}
  done: {phase: done, terminal: true, primary: true}
  dropped: {phase: done, terminal: true, exclude_from_progress: true}
` + steps
}

func b104Root(t *testing.T, steps string) *workflow.Service {
	t.Helper()
	wf, err := cfgworkflow.ParseWorkflowYAMLBytes([]byte(b104Workflow(steps)), "test:b104.yaml")
	require.NoError(t, err)
	return workflow.NewServiceFromMultiLevel(&config.MultiLevelWorkflow{Feature: wf})
}

// b104Move moves a feature without a research report from the end of route.
func b104Move(root *workflow.Service, target string, opts TransitionOptions, route ...string) (*parkedFixture, error) {
	f := newParkedFixture(root, workflow.LevelFeature, route...)
	return f, f.exit(target, opts)
}

func b104RequireRejected(t *testing.T, f *parkedFixture, err error) {
	t.Helper()
	require.ErrorContains(t, err, b104Rejected)
	f.rig.requireNoWrite(t)
}

func b104RequireMoved(t *testing.T, f *parkedFixture, err error, target string) {
	t.Helper()
	require.NoError(t, err)
	require.Len(t, f.rig.updates, 1)
	assert.True(t, strings.HasSuffix(f.rig.updates[0], target), "update %q must write %q", f.rig.updates[0], target)
}

type b104Case struct {
	outcome, target string
	rejected        bool
}

func b104PredicateCases() map[string]b104Case {
	return map[string]b104Case{
		"pass":                      {outcome: "pass", target: "spec", rejected: true},
		"custom_forward":            {outcome: "simple", target: "tasks", rejected: true},
		"second_name_for_a_target":  {outcome: "quick", target: "tasks", rejected: true},
		"success_terminal":          {outcome: "ship", target: "done", rejected: true},
		"fail":                      {outcome: "fail", target: "assess"},
		"custom_sharing_the_fail":   {outcome: "recheck", target: "assess"},
		"parking":                   {outcome: "park", target: "on_hold"},
		"core_parking":              {outcome: "blocked", target: "blocked"},
		"abandonment_terminal":      {outcome: "drop", target: "dropped"},
		"unnamed_forward_by_target": {target: "tasks", rejected: true},
	}
}

// A1: a research step gates every forward outcome target.
func TestB104_A1_ResearchStepGatesForwardTargets(t *testing.T) {
	root := b104Root(t, "  research: {phase: research, outcomes: "+b104Routes+"}\n")
	for name, tc := range b104PredicateCases() {
		t.Run(name, func(t *testing.T) {
			f, err := b104Move(root, tc.target, TransitionOptions{Outcome: tc.outcome}, "research")
			if tc.rejected {
				b104RequireRejected(t, f, err)
				return
			}
			b104RequireMoved(t, f, err, tc.target)
		})
	}
}

// A1: the same routes on a step outside the research phase need no report.
func TestB104_A1_NonResearchStepIsUngated(t *testing.T) {
	root := b104Root(t, "  research: {phase: planning, outcomes: "+b104Routes+"}\n")
	for name, tc := range b104PredicateCases() {
		t.Run(name, func(t *testing.T) {
			f, err := b104Move(root, tc.target, TransitionOptions{Outcome: tc.outcome}, "research")
			b104RequireMoved(t, f, err, tc.target)
		})
	}
}

// A1: the pass target stays gated even when it is also an exempt target.
func TestB104_A1_PassTargetStaysGated(t *testing.T) {
	cases := map[string]struct{ outcomes, target string }{
		"abandonment_terminal": {outcomes: "{pass: dropped, fail: assess, blocked: blocked}", target: "dropped"},
		"fail_target":          {outcomes: "{pass: assess, fail: assess, blocked: blocked}", target: "assess"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			root := b104Root(t, "  research: {phase: research, outcomes: "+tc.outcomes+"}\n")
			f, err := b104Move(root, tc.target, TransitionOptions{}, "research")
			b104RequireRejected(t, f, err)
		})
	}
}

// b104ShippedGates classifies every shipped research outcome target. true means
// the target needs the report. A new research target must be added here.
func b104ShippedGates() map[string]map[string]bool {
	return map[string]map[string]bool{
		"bug research":    {"development": true, "research": false, "blocked": false, "on_hold": false},
		"change research": {"development": true, "draft": false, "blocked": false, "on_hold": false},
		"epic research":   {"design": true, "refinement": false, "blocked": false, "on_hold": false},
		"feature research": {"specification": true, "task_generation": true, "assessment": false,
			"blocked": false, "on_hold": false},
		"tech_debt research": {"triaged": true, "identified": false, "blocked": false, "wont_fix": false,
			"cancelled": false},
	}
}

// b104Classified applies the predicate to every research outcome target of one
// level, keyed by "<level> <step>".
func b104Classified(t *testing.T, level string, into map[string]map[string]bool) {
	t.Helper()
	svc := NewEntityService(shippedRoot()).ForLevel(level)
	wf := svc.workflowSvc.GetWorkflow()
	require.NotNil(t, wf, level)
	for step := range wf.Steps {
		if !svc.isResearchStatus(step) {
			continue
		}
		gates := map[string]bool{}
		for _, target := range svc.workflowSvc.GetOutcomes(step) {
			gates[target] = svc.requiresResearchEvidence(step, target)
		}
		into[level+" "+step] = gates
	}
}

// A2: the shipped research targets are all classified.
func TestB104_A2_ShippedResearchTargets(t *testing.T) {
	actual := map[string]map[string]bool{}
	for _, level := range cfgworkflow.KnownLevels {
		b104Classified(t, level, actual)
	}
	assert.Equal(t, b104ShippedGates(), actual)
}

// b104Feature is a feature whose entity file locates its research report.
type b104Feature struct{ *parkedBug }

func (f b104Feature) GetByKey(_ context.Context, key string) (models.Entity, error) {
	file := "docs/plan/E01/E01-F01/feature.md"
	return &models.Feature{BaseEntity: models.BaseEntity{ID: 7, Key: key, Title: "Feature", FilePath: &file},
		Status: models.FeatureStatus(f.status)}, nil
}

// b104ReportRoot is a project holding a valid feature research report.
func b104ReportRoot(t *testing.T) *workflow.Service {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, "docs", "plan", "E01", "E01-F01")
	require.NoError(t, os.MkdirAll(dir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "research-report.md"), []byte(b104Report), 0o600))
	return workflow.NewService(root)
}

// b104FeatureMove moves a shipped feature from the end of route.
func b104FeatureMove(root *workflow.Service, target string, route ...string) (*parkedFixture, error) {
	f := newParkedFixture(root, workflow.LevelFeature, route...)
	_, err := f.svc.TransitionStatus(context.Background(), b104Feature{f.rig}, models.EntityTypeFeature, "KEY",
		target, TransitionOptions{}, SimpleTransitionFeatures(), nil)
	return f, err
}

// A3: a valid report opens the simple route.
func TestB104_A3_SimpleRouteSucceedsWithReport(t *testing.T) {
	f, err := b104FeatureMove(b104ReportRoot(t), "task_generation", "research")
	b104RequireMoved(t, f, err, "task_generation")
}

// A4: a feature parked from research needs the report for the simple target.
func TestB104_A4_ParkedFeatureNeedsReport(t *testing.T) {
	t.Run("without_report", func(t *testing.T) {
		root := workflow.NewService(t.TempDir())
		f, err := b104FeatureMove(root, "task_generation", "research", "blocked")
		b104RequireRejected(t, f, err)
	})
	t.Run("with_report", func(t *testing.T) {
		f, err := b104FeatureMove(b104ReportRoot(t), "task_generation", "research", "blocked")
		b104RequireMoved(t, f, err, "task_generation")
	})
}

// A4: parked tech debt leaves research for its fail target without a report.
func TestB104_A4_ParkedTechDebtFailTarget(t *testing.T) {
	f := newParkedFixture(shippedRoot(), workflow.LevelTechDebt, "research", "blocked")
	b104RequireMoved(t, f, f.exit("identified", TransitionOptions{}), "identified")
}

// Preservation, not a gate row: a parking step lists no terminal step, so route
// validity rejects these exits before any evidence check.
func TestB104_ParkedTechDebtTerminalExitIsNotARoute(t *testing.T) {
	for _, target := range []string{"wont_fix", "cancelled"} {
		t.Run(target, func(t *testing.T) {
			f := newParkedFixture(shippedRoot(), workflow.LevelTechDebt, "research", "blocked")
			err := f.exit(target, TransitionOptions{})
			require.ErrorContains(t, err, "invalid transition from 'blocked' to '"+target+"'")
			f.rig.requireNoWrite(t)
		})
	}
}

// A5: a custom forward outcome alone makes a workflow gated.
func TestB104_A5_CustomForwardOutcomeGatesWorkflow(t *testing.T) {
	wf := parseGateWorkflow(t, "research: {phase: research, outcomes: {simple: spec, fail: alpha, blocked: blocked}}\n"+
		"  spec: {phase: planning, outcomes: {pass: done, fail: alpha, blocked: blocked}}")
	root := workflow.NewServiceFromMultiLevel(&config.MultiLevelWorkflow{Change: wf})
	f := newParkedFixture(root, workflow.LevelChange, "alpha", "blocked")
	require.ErrorIs(t, f.exit("research", TransitionOptions{}), ErrParkingExitNotAllowed)
	f.rig.requireNoWrite(t)
}

// A5: exempt outcomes alone gate nothing, so history is not read.
func TestB104_A5_ExemptOutcomesStayUngated(t *testing.T) {
	wf := parseGateWorkflow(t, "research: {phase: research, outcomes: "+
		"{fail: alpha, recheck: alpha, blocked: blocked, drop: dropped}}\n"+
		"  dropped: {phase: done, terminal: true, exclude_from_progress: true}")
	root := workflow.NewServiceFromMultiLevel(&config.MultiLevelWorkflow{Change: wf})
	f := newParkedFixture(root, workflow.LevelChange, "alpha", "blocked")
	b104RequireMoved(t, f, f.exit("research", TransitionOptions{}), "research")
	assert.Zero(t, f.reader.reads)
}

// b104Rework runs a configured review rework of a feature in research.
func b104Rework(root *workflow.Service, target string) (*parkedFixture, error) {
	f := newParkedFixture(root, workflow.LevelFeature, "research")
	f.svc.SetReviewReworkQuestionBlocker(reviewReworkQuestionBlockerFunc(
		func(context.Context, *sql.Tx, models.EntityType, string, int64) (*QuestionBlock, error) {
			return nil, nil
		}))
	verifier := parentLeaseTxVerifierFunc(func(context.Context, *sql.Tx, models.EntityType, string, string) error { return nil })
	parent := ParentLeaseAuthority{EntityType: models.EntityTypeEpic, EntityKey: "E01", SessionID: "parent"}
	_, err := f.svc.TransitionReviewReworkWithTx(context.Background(), new(sql.Tx), f.rig, models.EntityTypeFeature,
		"KEY", "fail", target, TransitionOptions{Reason: "review"}, SimpleTransitionFeatures(), nil, parent, verifier)
	return f, err
}

// A6: review rework follows rework_outcomes, so only the pass target gates it.
func TestB104_A6_ReviewRework(t *testing.T) {
	t.Run("forward_target_needs_no_report", func(t *testing.T) {
		root := b104Root(t, "  research: {phase: research, outcomes: "+b104Routes+", rework_outcomes: {fail: tasks}}\n")
		f, err := b104Rework(root, "tasks")
		b104RequireMoved(t, f, err, "tasks")
	})
	t.Run("pass_target_stays_gated", func(t *testing.T) {
		root := b104Root(t, "  research: {phase: research, outcomes: "+b104Routes+", rework_outcomes: {fail: spec}}\n")
		f, err := b104Rework(root, "spec")
		b104RequireRejected(t, f, err)
	})
}

// A7: force with a reason leaves research without a report.
func TestB104_A7_ForceLeavesResearch(t *testing.T) {
	f, err := b104Move(shippedRoot(), "task_generation", TransitionOptions{Force: true}, "research")
	require.ErrorIs(t, err, ErrForceReasonRequired)
	f.rig.requireNoWrite(t)
	require.NoError(t, f.exit("task_generation", TransitionOptions{Force: true, Reason: "override"}))
	assert.Equal(t, []string{"set:task_generation"}, f.rig.updates)
}
