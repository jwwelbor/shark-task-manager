package runner

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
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
	failingNotes := &fakeNoteWriter{}
	failingRelease := gatepersist.NewCoordinator(
		failingNotes, failingNotes, fakeHistoryReader{},
		fakeStatusValidator{valid: map[string]bool{"in_progress": true, "completed": true}},
		store, store, b099FailingReleaser{}, store,
	)
	for _, tc := range []struct {
		name, errText, stdout string
		gate                  *GateIngestDeps
	}{
		{name: "missing coordinator", stdout: b099Envelope, errText: "GateResult v1 ingestion failed"},
		{name: "retirement", stdout: b099Envelope, errText: "GateResult v1 ingestion failed", gate: &GateIngestDeps{Coordinator: failingRelease}},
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
	var input DispatchInput
	transitioner := &b099Transitioner{reads: []b099Read{b099Status("development", "code_review")}}
	deps := b099Deps(transitioner, b099Actions(map[string]string{"development": config.ActionSpawnAgent}))
	deps.PromptAssembler, deps.Dispatchers = failingAssembler, b099Capture(&input)
	b099Run(t, deps, RunOptions{EntityType: "task"}, b099Want{
		outcome: "failed", final: "development", phase: "prompt_assembly", errText: errB099.Error(),
	})
	assert.Empty(t, input.Instruction, "nothing may be dispatched")
}
