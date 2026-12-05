package runner

import (
	"context"
	"errors"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/stretchr/testify/require"
)

const b110GateFail = `{"kind":"final","recommended_outcome":"fail","evidence":[],"gate_result":{"schema_version":1,"summary":"Rework required"}}`

type b110GateCall struct {
	target, reason string
	guard          gatepersist.TransitionGuard
}

type b110GateTransitions struct {
	fakeTransitioner
	calls []b110GateCall
}

func (g *b110GateTransitions) Transition(ctx context.Context, typ models.EntityType, key, target, reason, agent string, guard gatepersist.TransitionGuard) (string, bool, error) {
	g.calls = append(g.calls, b110GateCall{target, reason, guard})
	return g.fakeTransitioner.Transition(ctx, typ, key, target, reason, agent, guard)
}

type b110StructuredRig struct {
	t           *testing.T
	notes       *fakeNoteWriter
	transition  *b110GateTransitions
	admitted    []string
	coordinator *gatepersist.Coordinator
	opts        RunOptions
}

func newB110StructuredRig(t *testing.T) *b110StructuredRig {
	t.Helper()
	tr := &b110GateTransitions{fakeTransitioner: fakeTransitioner{status: map[string]string{b099Key: "code_review"}}}
	r := &b110StructuredRig{t: t, notes: &fakeNoteWriter{}, transition: tr,
		opts: RunOptions{ProjectRoot: t.TempDir(), EntityType: "task", SessionID: "structured-session", RunID: "b110-structured"}}
	r.coordinator = gatepersist.NewCoordinator(
		r.notes, fakeNoteReader{}, fakeHistoryReader{},
		fakeStatusValidator{valid: map[string]bool{"code_review": true, "development": true}},
		tr, tr, &fakeLeaseReleaser{}, tr,
	)
	r.coordinator.Admission = func(_ context.Context, req gatepersist.Request) error {
		r.admitted = append(r.admitted, req.OutcomeKey)
		if req.OutcomeKey != "fail" || req.SourceStatus != "code_review" || req.TargetStatus != "development" || req.Session.ID != r.opts.SessionID {
			return errors.New("unexpected structured admission request")
		}
		return nil
	}
	return r
}

func (r *b110StructuredRig) dispatch(stdout string) *RunResult {
	r.t.Helper()
	step := b099Step("code_review", map[string]string{"fail": "development"}, "development")
	step.info.ResultContract = resultContractGateResultV1
	step.info.OutcomeRoles = map[string]gateresult.OutcomeRole{"fail": gateresult.RoleRouteRework}
	legacy := &b099Transitioner{reads: []b099Read{step, step, b099Status("development")}}
	deps := b099Deps(legacy, b099Actions(map[string]string{"code_review": config.ActionSpawnAgent}))
	deps.Dispatchers = b099Dispatch(&DispatchResult{Stdout: stdout}, nil)
	deps.GateIngest = &GateIngestDeps{Coordinator: r.coordinator}
	ctrl, err := NewRunController(deps)
	require.NoError(r.t, err)
	result, err := ctrl.Run(context.Background(), b099Key, r.opts)
	require.NoError(r.t, err)
	b110Witness(r.t, "structured.legacy-calls", 0, len(legacy.targets))
	return result
}

func TestB110_StructuredFailKeepsGateProvenanceAndReplay(t *testing.T) {
	r := newB110StructuredRig(t)
	first := r.dispatch(b110GateFail)
	require.Empty(t, first.Error)
	require.Equal(t, "development", first.FinalStatus)
	b110Witness(t, "structured.admission", []string{"fail", "fail"}, r.admitted)
	want := []b110GateCall{{
		"development", "gate code_review outcome fail",
		gatepersist.TransitionGuard{SessionID: "structured-session", FromStatus: "code_review", Outcome: "fail", AdmissionVerified: true},
	}}
	b110Witness(t, "structured.provenance", want, r.transition.calls)
	require.NotEmpty(t, r.notes.notes)
	noteCount := len(r.notes.notes)
	replay := r.dispatch(b110GateFail)
	require.Empty(t, replay.Error)
	require.Equal(t, "development", replay.FinalStatus)
	b110Witness(t, "structured.replay-calls", want, r.transition.calls)
	b110Witness(t, "structured.replay-notes", noteCount, len(r.notes.notes))
}

func TestB110_InvalidStructuredEnvelopeDoesNotFallBack(t *testing.T) {
	r := newB110StructuredRig(t)
	result := r.dispatch("RECOMMENDED OUTCOME: fail")
	require.Equal(t, "failed", result.Outcome)
	require.Equal(t, "invalid worker-control envelope (shape)", result.Error)
	b110Witness(t, "structured.invalid-status", "code_review", result.FinalStatus)
	b110Witness(t, "structured.invalid-writes", [3]int{}, [3]int{len(r.admitted), len(r.transition.calls), len(r.notes.notes)})
}
