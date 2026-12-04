package runner

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/trackerattempts"
)

const b099Envelope = `{"kind": "final", "recommended_outcome": "pass", "evidence": [],` +
	` "gate_result": {"schema_version": 1, "summary": "all checks passed"}}`

type b099FailingReleaser struct{}

func (b099FailingReleaser) Release(context.Context, string, string, string, string, bool) (bool, error) {
	return false, errB099
}

func b099GateStep(status string, targets ...string) b099Read {
	read := b099Status(status, targets...)
	read.info.ResultContract = resultContractGateResultV1
	read.info.OutcomeRoles = map[string]gateresult.OutcomeRole{"pass": gateresult.RoleSuccess}
	read.info.Outcomes = map[string]string{"pass": "completed"}
	return read
}

// P5 and P7: gate ingestion failures never fall back to the text parser.
func TestB099_P5_GateIngestFailures(t *testing.T) {
	store := &fakeTransitioner{status: map[string]string{b099Key: "in_progress"}}
	failingRelease := gatepersist.NewCoordinator(
		&fakeNoteWriter{}, fakeNoteReader{}, fakeHistoryReader{},
		fakeStatusValidator{valid: map[string]bool{"in_progress": true, "completed": true}},
		store, store, b099FailingReleaser{}, store,
	)
	for _, tc := range []struct {
		name, errText, stdout string
		gate                  *GateIngestDeps
	}{
		{name: "missing coordinator", stdout: b099Envelope, errText: "requires a configured GateResult persistence coordinator"},
		{name: "retirement", stdout: b099Envelope, errText: "release lease", gate: &GateIngestDeps{Coordinator: failingRelease}},
		{name: "malformed envelope", stdout: "done", errText: "invalid worker-control envelope (shape)", gate: &GateIngestDeps{Coordinator: newFakeCoordinator(b099Key)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			transitioner := &b099Transitioner{reads: []b099Read{b099GateStep("in_progress", "completed")}}
			deps := b099Deps(transitioner, b099Actions(map[string]string{"in_progress": config.ActionSpawnAgent}))
			deps.Dispatchers = b099Dispatch(&DispatchResult{ExitCode: 0, Stdout: tc.stdout}, nil)
			deps.GateIngest = tc.gate
			opts := RunOptions{EntityType: "task", ProjectRoot: t.TempDir(), RunID: "run-b099", SessionID: "sess-1"}
			b099Run(t, deps, opts, b099Want{
				outcome: "failed", final: "in_progress", phase: "gate_ingest",
				errText: tc.errText, completed: 0, stages: 1,
			})
		})
	}
}

// b099Capture records the dispatch input and returns an empty successful reply.
func b099Capture(input *DispatchInput) map[string]AgentDispatcher {
	return map[string]AgentDispatcher{"anthropic": &MockDispatcher{DispatchFunc: func(_ context.Context, in DispatchInput) (*DispatchResult, error) {
		*input = in
		return &DispatchResult{ExitCode: 0}, nil
	}}}
}

// P6: prompt assembly failures stop before dispatch.
func TestB099_P6_PromptFailures(t *testing.T) {
	failingAssembler := PromptAssemblerFunc(func(context.Context, PromptAssemblyInput) (string, error) { return "", errB099 })
	failingPlan := func(context.Context, string, string) (ApprovedPlan, error) { return ApprovedPlan{}, errB099 }
	for _, tc := range []struct {
		phase, entityType string
		assembler         PromptAssembler
		plan              func(context.Context, string, string) (ApprovedPlan, error)
	}{
		{phase: "prompt_assembly", entityType: "task", assembler: failingAssembler},
		{phase: "approved_plan", entityType: "bug", plan: failingPlan},
	} {
		t.Run(tc.phase, func(t *testing.T) {
			var input DispatchInput
			transitioner := &b099Transitioner{reads: []b099Read{b099Status("development", "code_review")}}
			deps := b099Deps(transitioner, b099Actions(map[string]string{"development": config.ActionSpawnAgent}))
			deps.PromptAssembler, deps.ApprovedBugPlan, deps.Dispatchers = tc.assembler, tc.plan, b099Capture(&input)
			b099Run(t, deps, RunOptions{EntityType: tc.entityType}, b099Want{
				outcome: "failed", final: "development", phase: tc.phase, errText: errB099.Error(),
			})
			assert.Empty(t, input.Instruction, "nothing may be dispatched")
		})
	}
}

// P6: a bug step after plan review receives the approved plan.
func TestB099_P6_ApprovedPlanAppended(t *testing.T) {
	var input DispatchInput
	transitioner := &b099Transitioner{reads: []b099Read{b099Status("development", "code_review"), b099Status("development")}}
	deps := b099Deps(transitioner, b099Actions(map[string]string{"development": config.ActionSpawnAgent}))
	plan := ApprovedPlan{Pointer: "docs/plan.md", Bytes: []byte("approved body")}
	deps.ApprovedBugPlan = func(context.Context, string, string) (ApprovedPlan, error) { return plan, nil }
	deps.Dispatchers = b099Capture(&input)

	b099Run(t, deps, RunOptions{EntityType: "bug"}, b099Want{outcome: "completed", final: "development", completed: 1, stages: 1})

	assert.Equal(t, AppendApprovedBugPlan("do work", plan), input.Instruction)
}

// P6: a measured bug code review hands the worker the tracker attempt ledger,
// and fails before dispatch when the ledger cannot be created.
func TestB099_P6_TrackerAttemptLedger(t *testing.T) {
	const runID = "run-b099-ledger"
	for _, planted := range []bool{false, true} {
		t.Run(map[bool]string{false: "environment", true: "failure"}[planted], func(t *testing.T) {
			root := t.TempDir()
			runDir, err := gaterun.RunDir(root, gateStageRunID(runID, b099Key, 1))
			require.NoError(t, err)
			ledger := filepath.Join(runDir, trackerattempts.LedgerName)
			want := b099Want{outcome: "completed", final: "code_review", completed: 1, stages: 1}
			if planted {
				require.NoError(t, os.MkdirAll(runDir, 0o700))
				require.NoError(t, os.WriteFile(ledger, nil, 0o600))
				want = b099Want{outcome: "failed", final: "code_review", phase: "tracker_attempt_ledger", errText: "tracker attempt ledger"}
			}
			var input DispatchInput
			transitioner := &b099Transitioner{reads: []b099Read{b099Status("code_review", "qa"), b099Status("code_review")}}
			deps := b099Deps(transitioner, b099Actions(map[string]string{"code_review": config.ActionSpawnAgent}))
			deps.GateIngest = &GateIngestDeps{Coordinator: newFakeCoordinator(b099Key)}
			deps.Dispatchers = b099Capture(&input)

			b099Run(t, deps, RunOptions{EntityType: "bug", ProjectRoot: root, RunID: runID}, want)

			if planted {
				assert.Empty(t, input.Instruction, "nothing may be dispatched")
				return
			}
			assert.Equal(t, []string{
				trackerattempts.EnvLog + "=" + ledger,
				trackerattempts.EnvRun + "=" + gateStageRunID(runID, b099Key, 1),
			}, input.Env)
		})
	}
}
