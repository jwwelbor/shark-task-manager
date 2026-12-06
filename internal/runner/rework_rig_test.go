package runner

// The B092 rig drives the production Run() path against the embedded
// workflows, the production action service and the production gate
// coordinator. Only the entity store and the agent process are faked.

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/workercontrol"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

// reworkDispatchCap stops an unbounded loop so a missing guard fails the test.
const reworkDispatchCap = 40

// reworkTuple is the dispatch configuration the production action resolves.
type reworkTuple struct {
	agent, provider, model, effort string
	skills                         string
}

type reworkDispatch struct {
	status string
	tuple  reworkTuple
	input  DispatchInput
}

type reworkRig struct {
	t           *testing.T
	level, key  string
	repo        string
	root        *workflow.Service
	service     *workflow.Service
	items       *fakeTransitioner
	notes       *fakeNoteWriter
	lease       *fakeLeaseReleaser
	actions     config.ActionService
	reply       func(status string, visit int) string
	beforeReply func(status string, visit int)
	dispatched  []reworkDispatch
	visits      map[string]int
	resolved    *config.PopulatedAction
	ctrl        *RunController
	coordinator *gatepersist.Coordinator
	runs        int
	planRef     string
	baseline    string
	workdir     string
	// gateMoves counts transitions the gate coordinator applied.
	gateMoves     int
	transitionErr error
}

// reworkTransitioner counts the coordinator's transitions and can fail the
// runner's own.
type reworkTransitioner struct {
	embeddedTransitioner
	rig *reworkRig
}

func (t reworkTransitioner) Transition(ctx context.Context, entityType models.EntityType, key, target, reason, agent string, guard gatepersist.TransitionGuard) (string, bool, error) {
	from, applied, err := t.embeddedTransitioner.Transition(ctx, entityType, key, target, reason, agent, guard)
	if applied {
		t.rig.gateMoves++
	}
	return from, applied, err
}

func (t reworkTransitioner) TransitionStatus(ctx context.Context, key, target string, opts services.TransitionOptions) (*services.TransitionResult, error) {
	if t.rig.transitionErr != nil {
		return nil, t.rig.transitionErr
	}
	return t.embeddedTransitioner.TransitionStatus(ctx, key, target, opts)
}

// recordingActions remembers the action the controller resolved last.
type recordingActions struct {
	config.ActionService
	rig *reworkRig
}

func (a recordingActions) GetStatusActionPopulated(ctx context.Context, status string, vars map[string]string) (*config.PopulatedAction, error) {
	action, err := a.ActionService.GetStatusActionPopulated(ctx, status, vars)
	a.rig.resolved = action
	return action, err
}

func reworkGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false"}, args...)...)
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "git %v: %s", args, out)
	return strings.TrimSpace(string(out))
}

func reworkWrite(t *testing.T, root, name, content string) {
	t.Helper()
	path := filepath.Join(root, name)
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
}

// reworkRepo is a committed repository with no ignore rules.
func reworkRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	reworkGit(t, dir, "init", "-q")
	_, sourceFile, _, ok := runtime.Caller(0)
	require.True(t, ok, "locate rework rig source file")
	root := filepath.Clean(filepath.Join(filepath.Dir(sourceFile), "..", ".."))
	for _, relative := range []string{"Makefile", "go.mod", filepath.Join("scripts", "check_file_length.go")} {
		data, readErr := os.ReadFile(filepath.Join(root, relative))
		require.NoError(t, readErr)
		target := filepath.Join(dir, relative)
		require.NoError(t, os.MkdirAll(filepath.Dir(target), 0o755))
		require.NoError(t, os.WriteFile(target, data, 0o644))
	}
	reworkWrite(t, dir, "source.txt", "one\n")
	reworkGit(t, dir, "add", "-A")
	reworkGit(t, dir, "commit", "-qm", "base")
	return dir
}

// newReworkRig builds a rig whose process directory is a fresh repository, so
// the empty WorkingDir inherits it as a production dispatcher would.
func newReworkRig(t *testing.T, level, start string) *reworkRig {
	t.Helper()
	rig := &reworkRig{t: t, level: level, key: "KEY-1", repo: reworkRepo(t), visits: map[string]int{}}
	t.Chdir(rig.repo)
	rig.root = workflow.NewService("")
	rig.service = rig.root.ForLevel(level)
	rig.items = &fakeTransitioner{status: map[string]string{rig.key: start}}
	rig.notes, rig.lease = &fakeNoteWriter{}, &fakeLeaseReleaser{}
	actions, err := config.NewActionService(filepath.Join(t.TempDir(), ".sharkconfig.json"))
	require.NoError(t, err)
	rig.actions = actions.ForEntity(level)
	if level == workflow.LevelBug {
		rig.commitPlan()
	}
	rig.build()
	return rig
}

func (rig *reworkRig) build() {
	transitioner := reworkTransitioner{embeddedTransitioner{fakeTransitioner: rig.items, workflowSvc: rig.service}, rig}
	coordinator := gatepersist.NewCoordinator(rig.notes, fakeNoteReader{}, fakeHistoryReader{},
		embeddedStatusValidator{workflowSvc: rig.service}, transitioner, transitioner, rig.lease, transitioner)
	dispatcher := &MockDispatcher{DispatchFunc: rig.dispatch}
	ctrl, err := NewRunController(RunControllerDeps{
		Transitioner: transitioner,
		ActionSvc:    recordingActions{ActionService: rig.actions, rig: rig},
		WorkflowSvc:  rig.root,
		Dispatchers:  map[string]AgentDispatcher{"": dispatcher, "anthropic": dispatcher, "openai": dispatcher},
		GateIngest:   &GateIngestDeps{Coordinator: coordinator},
		ChildrenSvc:  settledChildren{},
		RunChild: func(context.Context, string, string, RunOptions) (*RunResult, error) {
			return nil, errors.New("no child is dispatchable")
		},
	})
	require.NoError(rig.t, err)
	// Plan approval needs a snapshot hook; the shipped one writes to the
	// bug service, which this rig has no database for.
	coordinator.BeforeTransition = func(context.Context, gatepersist.Request) error { return nil }
	rig.ctrl, rig.coordinator = ctrl, coordinator
}

// settledChildren lets a cascade step pass: its only child is already terminal.
type settledChildren struct{}

func (settledChildren) DescribeDispatchableChildren(context.Context, string, string) (services.CascadeChildrenState, error) {
	return services.CascadeChildrenState{TotalChildren: 1}, nil
}

func (rig *reworkRig) dispatch(_ context.Context, input DispatchInput) (*DispatchResult, error) {
	if len(rig.dispatched) >= reworkDispatchCap {
		return nil, errors.New("unbounded re-dispatch")
	}
	a := rig.resolved
	rig.dispatched = append(rig.dispatched, reworkDispatch{status: input.Status, input: input, tuple: reworkTuple{
		agent: a.AgentType, provider: a.Provider, model: a.Model, effort: a.Effort, skills: strings.Join(a.Skills, ","),
	}})
	rig.visits[input.Status]++
	if rig.beforeReply != nil {
		rig.beforeReply(input.Status, rig.visits[input.Status])
	}
	return &DispatchResult{ExitCode: 0, Stdout: rig.reply(input.Status, rig.visits[input.Status])}, nil
}

func (rig *reworkRig) run() *RunResult {
	rig.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	rig.runs++
	result, err := rig.ctrl.Run(ctx, rig.key, RunOptions{
		ProjectRoot: rig.repo, RunID: fmt.Sprintf("run-b092-%d", rig.runs), SessionID: "sess-1", EntityType: rig.level,
		WorkingDir: rig.workdir,
	})
	require.NoError(rig.t, err)
	return result
}

func (rig *reworkRig) statuses() []string {
	var out []string
	for _, d := range rig.dispatched {
		out = append(out, d.status)
	}
	return out
}

// render writes a worker reply in the contract of the dispatched step.
func (rig *reworkRig) render(status, outcome, summary string) string {
	if rig.service.GetResultContract(status) != resultContractGateResultV1 {
		return summary + "\nRECOMMENDED OUTCOME: " + outcome
	}
	if rig.level == workflow.LevelBug && status == "plan_review" && outcome == "pass" {
		return reworkEnvelope(outcome, summary, rig.planRef)
	}
	if rig.level == workflow.LevelBug && status == "development" && outcome == "pass" {
		baseline, err := json.Marshal(workercontrol.EvidenceRef{Kind: "bug_review_baseline", Pointer: rig.baseline})
		require.NoError(rig.t, err)
		return reworkEnvelope(outcome, summary, string(baseline))
	}
	return reworkEnvelope(outcome, summary)
}

func reworkEnvelope(outcome, summary string, evidence ...string) string {
	return fmt.Sprintf(`{"kind":"final","recommended_outcome":%q,"evidence":[%s],"gate_result":{"schema_version":1,"summary":%q}}`,
		outcome, strings.Join(evidence, ","), summary)
}

// commitPlan commits the repair plan a bug plan approval has to cite.
func (rig *reworkRig) commitPlan() {
	plan := []byte("repair plan\n")
	commitTestBugPlan(rig.t, rig.repo, "docs/plan/bugs/plan.md", plan)
	rig.planRef = fmt.Sprintf(`{"kind":"bug_repair_plan","pointer":"docs/plan/bugs/plan.md","summary":"sha256:%x"}`, sha256.Sum256(plan))
	rig.baseline = reworkGit(rig.t, rig.repo, "rev-parse", "HEAD")
}

// script fails the named step with the named outcome and passes every other.
func (rig *reworkRig) script(source, outcome string) {
	rig.reply = func(status string, _ int) string {
		if status == source {
			return rig.render(status, outcome, "gate finding")
		}
		return rig.render(status, "pass", "done")
	}
}
