package services

// B096: an unforced exit from a parking step reaches nothing the parked-from
// step could not reach directly with the same evidence (plan assertions A2 to
// A5 and A7).

import (
	"context"
	"database/sql"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	cfgworkflow "github.com/jwwelbor/shark-task-manager/internal/config/workflow"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const parkedReportPath = "docs/plan/bugs/KEY.research-report.md"

const parkedValidReport = "---\nresearch_schema: 2\nrigor: simple\ncategories: [backend]\nrelated_work: false\n---\n" +
	"# Research report\n\n## Scope\nBug scope.\n\n## Research checklist\n" +
	"- [x] `scope_vocabulary` — Evidence: `KEY.md`.\n" +
	"- [x] `affected_implementation_or_contract` — Evidence: `source.go`.\n\n" +
	"## Findings\nCause found.\n\n## Decisions\nRepair the cause.\n\n## Sources\n- `source.go`\n"

// parkedBug is a bug whose entity file locates its research report.
type parkedBug struct{ preservationRig }

func (p *parkedBug) GetByKey(_ context.Context, key string) (models.Entity, error) {
	file := "docs/plan/bugs/" + key + ".md"
	return &models.Bug{BaseEntity: models.BaseEntity{ID: 7, Key: key, Title: "Parked", FilePath: &file},
		Status: models.BugStatus(p.status), Severity: models.BugSeverityHigh}, nil
}

func (p *parkedBug) GetByKeyTx(ctx context.Context, _ *sql.Tx, key string) (models.Entity, error) {
	return p.GetByKey(ctx, key)
}

// parkedReader counts history reads over the rows it is given.
type parkedReader struct {
	*preservationHistory
	past  []*models.EntityHistory
	err   error
	reads int
}

func (r *parkedReader) ListByEntity(context.Context, models.EntityType, int64) ([]*models.EntityHistory, error) {
	r.reads++
	return r.past, r.err
}

// parkedFixture is an entity parked with a given history.
type parkedFixture struct {
	rig    *parkedBug
	reader *parkedReader
	svc    *EntityService
	level  string
}

// parkedPath turns a route of statuses into history rows, oldest first.
func parkedPath(route ...string) []*models.EntityHistory {
	rows := make([]*models.EntityHistory, 0, len(route))
	for i := 1; i < len(route); i++ {
		rows = append(rows, resumeRow(int64(i), route[i-1], route[i]))
	}
	return rows
}

// newParkedFixture parks an entity at the last status of route.
func newParkedFixture(root *workflow.Service, level string, route ...string) *parkedFixture {
	rig := &parkedBug{preservationRig: *newPreservationRig(route[len(route)-1])}
	reader := &parkedReader{preservationHistory: rig.history, past: parkedPath(route...)}
	svc := NewEntityService(root).ForLevel(level)
	svc.SetHistoryRepo(reader)
	svc.SetNoteRepo(rig.notes)
	return &parkedFixture{rig: rig, reader: reader, svc: svc, level: level}
}

func shippedRoot() *workflow.Service {
	return workflow.NewServiceFromMultiLevel(&config.MultiLevelWorkflow{})
}

func (f *parkedFixture) exit(target string, opts TransitionOptions) error {
	_, err := f.svc.TransitionStatus(context.Background(), f.rig, models.EntityType(f.level), "KEY", target,
		opts, SimpleTransitionFeatures(), nil)
	return err
}

func (f *parkedFixture) requireExit(t *testing.T, target string) {
	t.Helper()
	require.NoError(t, f.exit(target, TransitionOptions{}))
	require.Len(t, f.rig.updates, 1)
	assert.Contains(t, f.rig.updates[0], ">"+target)
}

type parkedExitCase struct {
	route   []string
	target  string
	opts    TransitionOptions
	want    error
	message string
}

func admitted() TransitionOptions {
	return TransitionOptions{GateAdmissionVerified: true, FromStatus: "blocked"}
}

// A2: a resume needs no evidence, whatever the origin.
func TestB096_A2_ResumeNeedsNoEvidence(t *testing.T) {
	cases := map[string][]string{
		"research":      {"research", "blocked"},
		"development":   {"development", "on_hold"},
		"chained_parks": {"qa", "on_hold", "blocked"},
		"aliases":       {"reported", "blocked"},
	}
	targets := map[string]string{"research": "research", "development": "development", "chained_parks": "qa", "aliases": "draft"}
	for name, route := range cases {
		t.Run(name, func(t *testing.T) {
			newParkedFixture(shippedRoot(), workflow.LevelBug, route...).requireExit(t, targets[name])
		})
	}
}

func parkedExitRejections() map[string]parkedExitCase {
	admission := "from development: a validated gate result is required"
	research := "cannot advance bug KEY from research"
	return map[string]parkedExitCase{
		"research_pass_without_report": {route: []string{"research", "blocked"}, target: "development", message: research},
		"chained_research_origin":      {route: []string{"research", "on_hold", "blocked"}, target: "development", message: research},
		"success_without_admission":    {route: []string{"development", "blocked"}, target: "code_review", message: admission},
		"no_admission_for_a_park": {route: []string{"development", "blocked"}, target: "code_review",
			opts: admitted(), message: admission},
		"unlisted_target": {route: []string{"research", "blocked"}, target: "code_review", want: ErrParkingExitNotAllowed},
		"jump_past_research": {route: []string{"draft", "blocked"}, target: "development",
			want: ErrParkingExitNotAllowed},
		"unlisted_after_aliases": {route: []string{"reported", "blocked"}, target: "code_review", want: ErrParkingExitNotAllowed},
	}
}

// A2: other targets run the gates of the parked-from step, or are rejected.
func TestB096_A2_ParkedExitUsesOriginRules(t *testing.T) {
	for name, tc := range parkedExitRejections() {
		t.Run(name, func(t *testing.T) {
			f := newParkedFixture(shippedRoot(), workflow.LevelBug, tc.route...)
			err := f.exit(tc.target, tc.opts)
			require.Error(t, err)
			if tc.want != nil {
				require.ErrorIs(t, err, tc.want)
			}
			require.ErrorContains(t, err, tc.message)
			f.rig.requireNoWrite(t)
		})
	}
}

func TestB096_A2_NotAllowedMessageNamesTheWayOut(t *testing.T) {
	f := newParkedFixture(shippedRoot(), workflow.LevelBug, "draft", "blocked")
	err := f.exit("development", TransitionOptions{})
	require.ErrorIs(t, err, ErrParkingExitNotAllowed)
	for _, fragment := range []string{"bug KEY", `"blocked"`, `"development"`, `"draft"`, "shark status advance KEY",
		`shark status set KEY development --force --reason "<why>"`} {
		assert.ErrorContains(t, err, fragment)
	}
}

// commitReport initializes a repository holding a committed research report.
func commitReport(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		flags := []string{"-C", root, "-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null",
			"-c", "user.name=Test", "-c", "user.email=test@example.invalid"}
		out, err := exec.Command("git", append(flags, args...)...).CombinedOutput()
		require.NoError(t, err, string(out))
	}
	git("init", "-b", "main")
	report := filepath.Join(root, parkedReportPath)
	require.NoError(t, os.MkdirAll(filepath.Dir(report), 0o700))
	require.NoError(t, os.WriteFile(report, []byte(parkedValidReport), 0o600))
	git("add", "--", parkedReportPath)
	git("commit", "-m", "Record research")
	return root
}

func TestB096_A2_ResearchPassSucceedsWithReport(t *testing.T) {
	f := newParkedFixture(workflow.NewService(commitReport(t)), workflow.LevelBug, "research", "blocked")
	f.requireExit(t, "development")
}

// unresolvedHistories lists every way history can fail to name the origin.
func unresolvedHistories() map[string]func(*parkedFixture) {
	history := func(rows ...*models.EntityHistory) func(*parkedFixture) {
		return func(f *parkedFixture) { f.reader.past = rows }
	}
	return map[string]func(*parkedFixture){
		"nil_recorder":        func(f *parkedFixture) { f.svc.SetHistoryRepo(nil) },
		"write_only_recorder": func(f *parkedFixture) { f.svc.SetHistoryRepo(f.rig.history) },
		"read_error":          func(f *parkedFixture) { f.reader.err = errPreservationBoom },
		"no_rows":             history(),
		"mismatch":            history(resumeRow(1, "research", "on_hold")),
		"terminal_origin":     history(resumeRow(1, "completed", "blocked")),
	}
}

// A3: an unresolved origin rejects every exit, names --force and writes nothing.
func TestB096_A3_UnresolvedOriginFailsClosed(t *testing.T) {
	for name, damage := range unresolvedHistories() {
		for _, target := range []string{"development", "draft"} {
			t.Run(name+"/"+target, func(t *testing.T) {
				f := newParkedFixture(shippedRoot(), workflow.LevelBug, "research", "blocked")
				damage(f)
				err := f.exit(target, TransitionOptions{})
				require.ErrorIs(t, err, ErrParkingResumeUnresolved)
				for _, fragment := range []string{"bug KEY", `"blocked"`, "shark status history KEY",
					`shark status set KEY <status> --force --reason "<why>"`} {
					assert.ErrorContains(t, err, fragment)
				}
				f.rig.requireNoWrite(t)
			})
		}
	}
}

// A4: force leaves a parking step without reading history; it needs a reason.
func TestB096_A4_ForceSkipsHistory(t *testing.T) {
	for name, damage := range unresolvedHistories() {
		t.Run(name, func(t *testing.T) {
			f := newParkedFixture(shippedRoot(), workflow.LevelBug, "research", "blocked")
			damage(f)
			require.ErrorIs(t, f.exit("qa", TransitionOptions{Force: true}), ErrForceReasonRequired)
			f.rig.requireNoWrite(t)
			require.NoError(t, f.exit("qa", TransitionOptions{Force: true, Reason: "override"}))
			assert.Equal(t, []string{"set:qa"}, f.rig.updates)
			assert.Zero(t, f.reader.reads)
		})
	}
}

// A5: a configured review rework leaves a parking step even when history is
// unreadable.
func TestB096_A5_ReviewReworkLeavesParkingStep(t *testing.T) {
	f := newParkedFixture(shippedRoot(), workflow.LevelFeature, "research", "blocked")
	f.reader.err = errPreservationBoom
	f.svc.SetReviewReworkQuestionBlocker(reviewReworkQuestionBlockerFunc(
		func(context.Context, *sql.Tx, models.EntityType, string, int64) (*QuestionBlock, error) {
			return nil, nil
		}))
	verifier := parentLeaseTxVerifierFunc(func(context.Context, *sql.Tx, models.EntityType, string, string) error { return nil })
	parent := ParentLeaseAuthority{EntityType: models.EntityTypeEpic, EntityKey: "E01", SessionID: "parent"}
	result, err := f.svc.TransitionReviewReworkWithTx(context.Background(), new(sql.Tx), f.rig, models.EntityTypeFeature,
		"KEY", "fail", "task_generation", TransitionOptions{Reason: "review"}, SimpleTransitionFeatures(), nil, parent, verifier)
	require.NoError(t, err)
	assert.Equal(t, "task_generation", result.ToStatus)
	assert.Zero(t, f.reader.reads)
}

// triageWorkflowYAML has an evidence gate, a parking step and "triaged", which
// "alpha" does not list.
const triageWorkflowYAML = `
version: "1.0"
start: alpha
steps:
  alpha: {phase: planning, outcomes: {pass: research, fail: alpha, blocked: blocked}}
  research: {phase: research, outcomes: {pass: triaged, fail: alpha, blocked: blocked}}
  triaged: {phase: development, outcomes: {pass: done, fail: alpha, blocked: blocked}}
  blocked: {phase: blocked, parking: true, action: pause}
  done: {phase: done, terminal: true}
`

// A7: TriageBug obeys the rule.
func TestB096_A7_TriageBugParkedExit(t *testing.T) {
	cases := map[string]parkedExitCase{
		"unlisted":      {route: []string{"alpha", "blocked"}, want: ErrParkingExitNotAllowed},
		"research_gate": {route: []string{"research", "blocked"}, message: "cannot advance bug B001 from research"},
	}
	wf, err := cfgworkflow.ParseWorkflowYAMLBytes([]byte(triageWorkflowYAML), "test:triage.yaml")
	require.NoError(t, err)
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			root := workflow.NewServiceFromMultiLevel(&config.MultiLevelWorkflow{Bug: wf})
			bug := &models.Bug{BaseEntity: models.BaseEntity{ID: 7, Key: "B001"}, Status: "blocked"}
			repo := &mockBugRepo{
				getByKeyFn: func(context.Context, string) (*models.Bug, error) { return bug, nil },
				updateFn: func(context.Context, *models.Bug) error {
					assert.Fail(t, "a rejected triage must not write")
					return nil
				},
			}
			entitySvc := NewEntityService(root)
			reader := &parkedReader{preservationHistory: &preservationHistory{}, past: parkedPath(tc.route...)}
			entitySvc.SetHistoryRepo(reader)
			svc := NewBugService(repo, entitySvc, &mockBugEntityRepo{bugRepo: repo},
				&bugLinkEpicRepo{}, &bugLinkFeatureRepo{}, &bugLinkTaskRepo{}, "", nil)
			_, err := svc.TriageBug(context.Background(), "B001", TriageBugInput{Severity: "high"})
			require.Error(t, err)
			if tc.want != nil {
				require.ErrorIs(t, err, tc.want)
			}
			require.ErrorContains(t, err, tc.message)
			assert.Empty(t, reader.rows)
		})
	}
}

// gatePredicateWorkflow isolates one arm of the evidence-gate check. alpha lists
// neither research nor review.
func gatePredicateWorkflow(extraStep string) string {
	return `
version: "1.0"
start: alpha
steps:
  alpha: {phase: planning, outcomes: {pass: done, fail: alpha, blocked: blocked}}
  blocked: {phase: blocked, parking: true, action: pause}
  done: {phase: done, terminal: true}
  ` + extraStep + "\n"
}

func parseGateWorkflow(t *testing.T, extraStep string) *cfgworkflow.WorkflowConfig {
	t.Helper()
	wf, err := cfgworkflow.ParseWorkflowYAMLBytes([]byte(gatePredicateWorkflow(extraStep)), "test:gate.yaml")
	require.NoError(t, err)
	return wf
}

// A2: an admitted success outcome alone gates a bug workflow with no research
// step.
func TestB096_A2_AdmittedSuccessAloneGatesBugs(t *testing.T) {
	wf := parseGateWorkflow(t, "review: {phase: review, result_contract: gate_result_v1, "+
		"outcome_roles: {pass: success, fail: route_rework, blocked: blocked}, "+
		"outcomes: {pass: done, fail: alpha, blocked: blocked}}")
	root := workflow.NewServiceFromMultiLevel(&config.MultiLevelWorkflow{Bug: wf})
	f := newParkedFixture(root, workflow.LevelBug, "alpha", "blocked")
	require.ErrorIs(t, f.exit("review", TransitionOptions{}), ErrParkingExitNotAllowed)
	f.rig.requireNoWrite(t)
}

// A6: a research step with only fail and parking outcomes gates nothing.
// The historical test name is retained for B096 evidence references.
func TestB096_A6_ResearchWithoutPassIsUngated(t *testing.T) {
	wf := parseGateWorkflow(t, "research: {phase: research, outcomes: {fail: alpha, blocked: blocked}}")
	root := workflow.NewServiceFromMultiLevel(&config.MultiLevelWorkflow{Change: wf})
	f := newParkedFixture(root, workflow.LevelChange, "alpha", "blocked")
	require.NoError(t, f.exit("research", TransitionOptions{}))
	assert.Equal(t, []string{"set:research"}, f.rig.updates)
	assert.Zero(t, f.reader.reads)
}

// ungatedReviewSteps declares review steps that each miss one condition of the
// admission gate.
func ungatedReviewSteps() map[string]struct{ level, contract, role string } {
	return map[string]struct{ level, contract, role string }{
		"not_a_bug":           {level: workflow.LevelTask, contract: "gate_result_v1", role: "success"},
		"legacy_contract":     {level: workflow.LevelBug, contract: "legacy", role: "success"},
		"no_success_outcomes": {level: workflow.LevelBug, contract: "gate_result_v1", role: "route_rework"},
	}
}

// A6: only a bug's gate_result_v1 success outcome gates on admission.
func TestB096_A6_UnadmittedReviewIsUngated(t *testing.T) {
	for name, tc := range ungatedReviewSteps() {
		t.Run(name, func(t *testing.T) {
			wf := parseGateWorkflow(t, "review: {phase: review, result_contract: "+tc.contract+
				", outcome_roles: {pass: "+tc.role+", fail: route_rework, blocked: blocked}, "+
				"outcomes: {pass: done, fail: alpha, blocked: blocked}}")
			require.Empty(t, wf.ValidateResultContracts())
			levels := &config.MultiLevelWorkflow{Bug: wf, Task: wf}
			f := newParkedFixture(workflow.NewServiceFromMultiLevel(levels), tc.level, "alpha", "blocked")
			require.NoError(t, f.exit("review", TransitionOptions{}))
			require.Len(t, f.rig.updates, 1)
			assert.Zero(t, f.reader.reads)
		})
	}
}

// The plain advance remedy stays usable where the rule rejects it.
func TestB096_A10_UnresolvedAdvanceNamesForce(t *testing.T) {
	err := unresolvedResume(resumeInfo("blocked"), errPreservationBoom)
	require.ErrorIs(t, err, ErrParkingResumeUnresolved)
	require.ErrorContains(t, err, "Add `--force` if that command is rejected")
}
