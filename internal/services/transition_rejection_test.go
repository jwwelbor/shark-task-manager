package services

// B103: producers mark the transition rejections a caller can correct (plan
// assertion A1) and leave every other failure unmarked (A2).

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	cfgworkflow "github.com/jwwelbor/shark-task-manager/internal/config/workflow"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// requireRejected asserts a marked rejection that keeps the wrapped error.
func requireRejected(t *testing.T, err error) *TransitionRejectedError {
	t.Helper()
	var rejected *TransitionRejectedError
	require.ErrorAs(t, err, &rejected)
	assert.Equal(t, rejected.Err.Error(), err.Error())
	return rejected
}

func requireUnmarked(t *testing.T, err error) {
	t.Helper()
	require.Error(t, err)
	var rejected *TransitionRejectedError
	assert.False(t, errors.As(err, &rejected), "must stay unmarked: %v", err)
}

func TestB103_A1_InvalidTransitionIsMarked(t *testing.T) {
	cases := map[string]struct{ from, target string }{
		"unlisted_target":  {from: "draft", target: "completed"},
		"undefined_source": {from: "nonsense", target: "development"},
		"terminal_source":  {from: "completed", target: "draft"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			rig := newPreservationRig(tc.from)
			_, err := rig.move(preservationMove{level: workflow.LevelTask, target: tc.target})
			rejected := requireRejected(t, err)
			assert.Equal(t, "Transition is not allowed; inspect the entity status and available transitions.", rejected.ClientMessage)
			var invalid *cfgworkflow.WorkflowValidationError
			require.ErrorAs(t, err, &invalid)
			rig.requireNoWrite(t)
		})
	}
}

func TestB103_A1_ParkingExitIsMarked(t *testing.T) {
	f := newParkedFixture(shippedRoot(), workflow.LevelBug, "draft", "blocked")
	err := f.exit("repair_plan", TransitionOptions{})
	rejected := requireRejected(t, err)
	assert.Equal(t, "Parking exit is not allowed; use shark status advance to resume or use --force with --reason.", rejected.ClientMessage)
	require.ErrorIs(t, err, ErrParkingExitNotAllowed)
	f.rig.requireNoWrite(t)
}

func TestB103_A1_UnresolvedHistoryContentIsMarked(t *testing.T) {
	for _, name := range []string{"no_rows", "mismatch", "terminal_origin"} {
		t.Run(name, func(t *testing.T) {
			f := newParkedFixture(shippedRoot(), workflow.LevelBug, "research", "blocked")
			unresolvedHistories()[name](f)
			err := f.exit("repair_plan", TransitionOptions{})
			rejected := requireRejected(t, err)
			assert.Equal(t, "Parking resume is unresolved; inspect shark status history and correct the history or use --force with --reason.", rejected.ClientMessage)
			require.ErrorIs(t, err, ErrParkingResumeUnresolved)
			f.rig.requireNoWrite(t)
		})
	}
}

func TestB103_A2_UnreadHistoryIsUnmarked(t *testing.T) {
	for _, name := range []string{"read_error", "nil_recorder", "write_only_recorder"} {
		t.Run(name, func(t *testing.T) {
			f := newParkedFixture(shippedRoot(), workflow.LevelBug, "research", "blocked")
			unresolvedHistories()[name](f)
			err := f.exit("repair_plan", TransitionOptions{})
			requireUnmarked(t, err)
			require.ErrorIs(t, err, ErrParkingResumeUnresolved)
			f.rig.requireNoWrite(t)
		})
	}
}

const researchReportPath = "docs/plan/KEY/research-report.md"

// researchRig is an epic or feature whose entity file locates its report.
type researchRig struct {
	preservationRig
	entityType models.EntityType
	file       *string
}

func (r *researchRig) GetByKey(_ context.Context, key string) (models.Entity, error) {
	base := models.BaseEntity{ID: 7, Key: key, FilePath: r.file}
	if r.entityType == models.EntityTypeEpic {
		return &models.Epic{BaseEntity: base, Status: models.EpicStatus(r.status)}, nil
	}
	return &models.Feature{BaseEntity: base, Status: models.FeatureStatus(r.status)}, nil
}

// researchPass is a research pass request, direct or from a parked step.
type researchPass struct {
	level, target string
	parked        bool
}

func researchPasses() map[string]researchPass {
	return map[string]researchPass{
		"epic":           {level: workflow.LevelEpic, target: "design"},
		"parked_epic":    {level: workflow.LevelEpic, target: "design", parked: true},
		"feature":        {level: workflow.LevelFeature, target: "specification"},
		"parked_feature": {level: workflow.LevelFeature, target: "specification", parked: true},
	}
}

func newResearchRig(p researchPass) *researchRig {
	file := "docs/plan/KEY/entity.md"
	status := "research"
	if p.parked {
		status = "blocked"
	}
	return &researchRig{preservationRig: *newPreservationRig(status),
		entityType: models.EntityType(p.level), file: &file}
}

func (r *researchRig) pass(ctx context.Context, root string, p researchPass) error {
	svc := r.wire(NewEntityService(workflow.NewService(root)).ForLevel(p.level))
	svc.SetHistoryRepo(&parkedReader{preservationHistory: r.history, past: parkedPath("research", "blocked")})
	_, err := svc.TransitionStatus(ctx, r, r.entityType, "KEY", p.target, TransitionOptions{},
		SimpleTransitionFeatures(), nil)
	return err
}

func writeProjectFile(t *testing.T, root, relative, content string) {
	t.Helper()
	path := filepath.Join(root, relative)
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
}

// reportFailures lists the caller-correctable report faults. An empty content
// writes no report. Validator reasons name no path.
func reportFailures() map[string]struct{ content, fragment string } {
	return map[string]struct{ content, fragment string }{
		"missing_report":       {fragment: researchReportPath},
		"missing_front_matter": {content: "# Report\n", fragment: researchReportPath + " is missing YAML front matter"},
		"failing_validation": {content: "---\nresearch_schema: 9\n---\n",
			fragment: "unsupported research_schema 9"},
	}
}

func requireResearchRejection(t *testing.T, p researchPass, content, fragment string) {
	t.Helper()
	root := t.TempDir()
	if content != "" {
		writeProjectFile(t, root, researchReportPath, content)
	}
	rig := newResearchRig(p)
	err := rig.pass(context.Background(), root, p)
	rejected := requireRejected(t, err)
	assert.Equal(t, "Research report is missing or invalid; inspect the entity research report and correct its contents.", rejected.ClientMessage)
	assert.Contains(t, err.Error(), fragment)
	assert.NotContains(t, rejected.ClientMessage, root)
	rig.requireNoWrite(t)
}

func TestB103_A1_ResearchReportFailureIsMarked(t *testing.T) {
	for passName, p := range researchPasses() {
		for failure, tc := range reportFailures() {
			t.Run(passName+"/"+failure, func(t *testing.T) {
				requireResearchRejection(t, p, tc.content, tc.fragment)
			})
		}
	}
}

func TestB103_A1_ResearchRejectionKeepsFullErrorText(t *testing.T) {
	root := t.TempDir()
	p := researchPasses()["feature"]
	err := newResearchRig(p).pass(context.Background(), root, p)
	requireRejected(t, err)
	require.ErrorIs(t, err, os.ErrNotExist)
	assert.ErrorContains(t, err, filepath.Join(root, researchReportPath))
}

// researchFaults damages a research pass in ways the caller cannot correct.
func researchFaults() map[string]func(*testing.T, string, *researchRig) context.Context {
	background := context.Background()
	return map[string]func(*testing.T, string, *researchRig) context.Context{
		"unreadable_report": func(t *testing.T, root string, _ *researchRig) context.Context {
			require.NoError(t, os.MkdirAll(filepath.Join(root, researchReportPath), 0o700))
			return background
		},
		"broken_catalog": func(t *testing.T, root string, _ *researchRig) context.Context {
			writeProjectFile(t, root, "shark-data/overrides/research/recipes.yaml", "version: [")
			return background
		},
		"no_file_path": func(_ *testing.T, _ string, rig *researchRig) context.Context {
			rig.file = nil
			return background
		},
		"done_context": func(*testing.T, string, *researchRig) context.Context {
			ctx, cancel := context.WithCancel(background)
			cancel()
			return ctx
		},
	}
}

func TestB103_A2_ResearchInfrastructureFaultIsUnmarked(t *testing.T) {
	for name, damage := range researchFaults() {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			p := researchPasses()["feature"]
			rig := newResearchRig(p)
			ctx := damage(t, root, rig)
			err := rig.pass(ctx, root, p)
			requireUnmarked(t, err)
			assert.ErrorContains(t, err, "cannot advance feature KEY from research")
			rig.requireNoWrite(t)
		})
	}
}

// unmarkedBugMoves are bug and option rejections that stay as they were.
func unmarkedBugMoves(t *testing.T) map[string]func() error {
	parked := func(root *workflow.Service, target string, route ...string) func() error {
		f := newParkedFixture(root, workflow.LevelBug, route...)
		return func() error { return f.exit(target, TransitionOptions{}) }
	}
	noPass := parseGateWorkflow(t, "research: {phase: research, outcomes: {fail: alpha, blocked: blocked}}")
	invalid := workflow.NewServiceFromMultiLevel(&config.MultiLevelWorkflow{Bug: noPass})
	return map[string]func() error{
		"bug_research":         parked(workflow.NewService(t.TempDir()), "repair_plan", "draft", "research"),
		"bug_admission":        parked(shippedRoot(), "code_review", "draft", "development"),
		"invalid_bug_workflow": parked(invalid, "blocked", "draft", "alpha"),
	}
}

func TestB103_A2_BugRejectionsAreUnmarked(t *testing.T) {
	fragments := map[string]string{
		"bug_research":         "cannot advance bug KEY from research",
		"bug_admission":        "a validated gate result is required",
		"invalid_bug_workflow": "invalid bug workflow",
	}
	for name, move := range unmarkedBugMoves(t) {
		t.Run(name, func(t *testing.T) {
			err := move()
			requireUnmarked(t, err)
			assert.ErrorContains(t, err, fragments[name])
		})
	}
}

func TestB103_A2_OptionRejectionsAreUnmarked(t *testing.T) {
	t.Run("force_without_reason", func(t *testing.T) {
		_, err := newPreservationRig("draft").move(preservationMove{level: workflow.LevelTask,
			target: "completed", opts: TransitionOptions{Force: true}})
		requireUnmarked(t, err)
		assert.ErrorIs(t, err, ErrForceReasonRequired)
	})
	t.Run("backward_without_reason", func(t *testing.T) {
		_, err := newPreservationRig("development").move(backwardTask(TransitionOptions{}))
		requireUnmarked(t, err)
		assert.ErrorIs(t, err, ErrReasonRequired)
	})
	t.Run("guard", func(t *testing.T) {
		rig := newPreservationRig("draft")
		_, err := rig.apply(rig.guarded(workflow.LevelTask, false),
			guardedTaskMove(TransitionOptions{GuardAdvance: true}))
		requireUnmarked(t, err)
		assert.ErrorIs(t, err, ErrAdvanceGuardSessionRequired)
	})
}
