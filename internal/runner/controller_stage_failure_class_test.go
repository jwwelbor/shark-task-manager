package runner

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/routing"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newAdmittedFailureMockTransitioner(postErr, transErr error) *MockTransitioner {
	calls := 0
	return &MockTransitioner{
		GetNextStatusFunc: func(_ context.Context, key string) (*services.NextStatusInfo, error) {
			calls++
			if calls > 1 && postErr != nil {
				return nil, postErr
			}
			info := ctlNextInfo("development", "completed")
			info.EntityKey = key
			info.Outcomes = map[string]string{"pass": "completed"}
			return info, nil
		},
		TransitionStatusFunc: func(_ context.Context, _, target string, _ services.TransitionOptions) (*services.TransitionResult, error) {
			if transErr != nil {
				return nil, transErr
			}
			return &services.TransitionResult{ToStatus: target}, nil
		},
	}
}

// TestTCSR_AdmittedStageFailureClassPreservesCause verifies C2 and d1: internal
// post_dispatch and transition failures record FailureUnrecognized rather than
// FailureInvalidOutput, while worker outcome validation errors stay invalid_output.
func TestTCSR_AdmittedStageFailureClassPreservesCause(t *testing.T) {
	cases := []struct {
		name      string
		stdout    string
		postErr   error
		transErr  error
		wantClass routing.FailureClass
	}{
		{name: "post_dispatch lookup error", stdout: "RECOMMENDED OUTCOME: pass", postErr: errors.New("db timeout"), wantClass: routing.FailureUnrecognized},
		{name: "transition error", stdout: "RECOMMENDED OUTCOME: pass", transErr: errors.New("db locked"), wantClass: routing.FailureUnrecognized},
		{name: "invalid worker outcome", stdout: "RECOMMENDED OUTCOME: bogus", wantClass: routing.FailureInvalidOutput},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := newRouteMockStepRunRepo()
			disp := &MockDispatcher{DispatchFunc: func(context.Context, DispatchInput) (*DispatchResult, error) {
				return &DispatchResult{ExitCode: 0, Stdout: tc.stdout}, nil
			}}
			ctrl := ctlNewRunController(t, RunControllerDeps{
				Transitioner: newAdmittedFailureMockTransitioner(tc.postErr, tc.transErr),
				ActionSvc:    classActionSvc("balanced", "", nil),
				WorkflowSvc:  defaultWorkflowSvc(),
				Dispatchers:  map[string]AgentDispatcher{"claude": disp},
				Router:       newTestRouteService(t, `{}`, repo),
			})
			res := ctlRun(t, ctrl, "T-E07-F46-001", RunOptions{EntityType: "task", MaxDispatches: 1})
			assert.Equal(t, "failed", res.Outcome)
			require.Len(t, repo.rows, 1)
			assert.Equal(t, models.StepRunResultPartwayFailed, repo.rows[0].Result)
			assert.Equal(t, string(tc.wantClass), repo.rows[0].FailureClass)
		})
	}
}

type gateIngestTypedErrorCase struct {
	name      string
	err       error
	wantClass routing.FailureClass
	wantMsg   string
}

func gateIngestTypedErrorCases() []gateIngestTypedErrorCase {
	return []gateIngestTypedErrorCase{
		{
			name:      "storage error mentioning kickback stays unrecognized",
			err:       errors.New("persist kickback: database is locked"),
			wantClass: routing.FailureUnrecognized,
			wantMsg:   "GateResult v1 ingestion failed",
		},
		{
			name:      "storage error mentioning recommended_outcome stays unrecognized",
			err:       errors.New("write recommended_outcome column: database is locked"),
			wantClass: routing.FailureUnrecognized,
			wantMsg:   "GateResult v1 ingestion failed",
		},
		{
			name:      "kickback question blocked error stays unrecognized",
			err:       fmt.Errorf("gate ingestion: %w", &gatepersist.KickbackQuestionBlockedError{EntityKey: "T-E07-F46-001", QuestionKey: "Q001"}),
			wantClass: routing.FailureUnrecognized,
			wantMsg:   "GateResult v1 ingestion failed",
		},
		{
			name:      "kickback conflict error stays unrecognized",
			err:       fmt.Errorf("gate ingestion: %w", &gatepersist.KickbackConflictError{EntityKey: "T-E07-F46-001"}),
			wantClass: routing.FailureUnrecognized,
			wantMsg:   "GateResult v1 ingestion failed",
		},
		{
			name:      "wrapped KickbackValidationError classifies as invalid output",
			err:       fmt.Errorf("outer wrap: %w", &gatepersist.KickbackValidationError{EntityKey: "private-entity", TargetStatus: "private-status"}),
			wantClass: routing.FailureInvalidOutput,
			wantMsg:   "invalid GateResult v1 kickback directive",
		},
		{
			name:      "wrapped ErrInvalidKickbackDirective classifies as invalid output",
			err:       fmt.Errorf("outer wrap without keyword: %w", gatepersist.ErrInvalidKickbackDirective),
			wantClass: routing.FailureInvalidOutput,
			wantMsg:   "invalid GateResult v1 kickback directive",
		},
		{
			name:      "wrapped errInvalidGateRecommendedOutcome classifies as invalid output",
			err:       fmt.Errorf("outer wrap without keyword: %w", errInvalidGateRecommendedOutcome),
			wantClass: routing.FailureInvalidOutput,
			wantMsg:   "invalid GateResult v1 recommended outcome",
		},
		{
			name:      "wrapped errInvalidGateEnvelopeShape is invalid_output with generic safe message",
			err:       fmt.Errorf("outer wrap: %w", errInvalidGateEnvelopeShape),
			wantClass: routing.FailureInvalidOutput,
			wantMsg:   "GateResult v1 ingestion failed",
		},
	}
}

// TestTCSR_GateIngestFailureClassificationUsesTypedErrors verifies f1:
// classifyGateIngestFailure and safeGateDispatchError classify via typed and
// sentinel errors rather than substring-matching err.Error(), so storage errors
// mentioning "kickback" or "recommended_outcome" remain FailureUnrecognized.
func TestTCSR_GateIngestFailureClassificationUsesTypedErrors(t *testing.T) {
	for _, tc := range gateIngestTypedErrorCases() {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.wantClass, classifyGateIngestFailure(tc.err))
			gotMsg := safeGateDispatchError(tc.err)
			assert.Equal(t, tc.wantMsg, gotMsg)
			assert.NotContains(t, gotMsg, "private-entity")
			assert.NotContains(t, gotMsg, "private-status")
		})
	}
}

type failingKickbackIdentityTransitioner struct {
	*e2eGateTransitioner
	resolveErrByKey map[string]error
}

func (t *failingKickbackIdentityTransitioner) ResolveEntityID(ctx context.Context, entityType models.EntityType, entityKey string) (int64, error) {
	if err, ok := t.resolveErrByKey[entityKey]; ok {
		return 0, err
	}
	return t.e2eGateTransitioner.ResolveEntityID(ctx, entityType, entityKey)
}

type gateRunClassificationCase struct {
	name            string
	stdout          string
	resolveErrByKey map[string]error
	wantErr         string
	wantClass       routing.FailureClass
}

// TestTCSR_RunGateIngestKickbackValidationVsStorageError drives RunController.Run
// end-to-end (f1): wrapped validation errors (invalid kickback status, missing
// kickback entity, unconfigured outcome, missing gate_result) persist
// FailureInvalidOutput, whereas storage errors mentioning "kickback" persist
// FailureUnrecognized.
func TestTCSR_RunGateIngestKickbackValidationVsStorageError(t *testing.T) {
	const kickbackEnvelope = `{"kind":"final","recommended_outcome":"fail","evidence":[],` +
		`"gate_result":{"schema_version":1,"summary":"rework required",` +
		`"kickbacks":[{"entity_key":"T-E07-F46-002","target_status":"not_a_status","reason":"fix"}]}}`
	const validTargetKickbackEnvelope = `{"kind":"final","recommended_outcome":"fail","evidence":[],` +
		`"gate_result":{"schema_version":1,"summary":"rework required",` +
		`"kickbacks":[{"entity_key":"T-E07-F46-002","target_status":"todo","reason":"fix"}]}}`

	cases := []gateRunClassificationCase{
		{
			name:      "invalid kickback target status is invalid_output",
			stdout:    kickbackEnvelope,
			wantErr:   "invalid GateResult v1 kickback directive",
			wantClass: routing.FailureInvalidOutput,
		},
		{
			name:            "nonexistent kickback entity sql.ErrNoRows is invalid_output",
			stdout:          validTargetKickbackEnvelope,
			resolveErrByKey: map[string]error{"T-E07-F46-002": fmt.Errorf("task not found: %w", sql.ErrNoRows)},
			wantErr:         "invalid GateResult v1 kickback directive",
			wantClass:       routing.FailureInvalidOutput,
		},
		{
			name:            "storage error mentioning kickback stays unrecognized",
			stdout:          validTargetKickbackEnvelope,
			resolveErrByKey: map[string]error{"T-E07-F46-002": errors.New("persist kickback: database is locked")},
			wantErr:         "GateResult v1 ingestion failed",
			wantClass:       routing.FailureUnrecognized,
		},
		{
			name:      "unconfigured recommended_outcome is invalid_output",
			stdout:    `{"kind":"final","recommended_outcome":"unknown_outcome","evidence":[],"gate_result":{"schema_version":1,"summary":"ok"}}`,
			wantErr:   "invalid GateResult v1 recommended outcome",
			wantClass: routing.FailureInvalidOutput,
		},
		{
			name:      "envelope missing gate_result is invalid_output with generic safe message",
			stdout:    `{"kind":"final","recommended_outcome":"pass","evidence":[]}`,
			wantErr:   "GateResult v1 ingestion failed",
			wantClass: routing.FailureInvalidOutput,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			runGateRunClassificationCase(t, tc)
		})
	}
}

func runGateRunClassificationCase(t *testing.T, tc gateRunClassificationCase) {
	t.Helper()
	repo := newRouteMockStepRunRepo()
	base := &e2eGateTransitioner{
		status:         map[string]string{"E07-F46": "todo"},
		resultContract: resultContractGateResultV1,
		outcomeRoles: map[string]gateresult.OutcomeRole{
			"pass": gateresult.RoleSuccess,
			"fail": gateresult.RoleKickbackRework,
		},
		outcomes: map[string]string{
			"pass": "completed",
			"fail": "rework",
		},
	}
	tr := &failingKickbackIdentityTransitioner{
		e2eGateTransitioner: base,
		resolveErrByKey:     tc.resolveErrByKey,
	}
	notes := &fakeNoteWriter{}
	coord := gatepersist.NewCoordinator(
		notes, notes, fakeHistoryReader{},
		fakeStatusValidator{valid: map[string]bool{"todo": true, "completed": true, "rework": true}},
		tr, tr, &fakeLeaseReleaser{}, tr,
	)
	ctrl := ctlNewRunController(t, RunControllerDeps{
		Transitioner: tr,
		ActionSvc:    classActionSvc("balanced", "", nil),
		WorkflowSvc:  defaultWorkflowSvc(),
		Dispatchers: map[string]AgentDispatcher{"claude": &MockDispatcher{DispatchFunc: func(context.Context, DispatchInput) (*DispatchResult, error) {
			return &DispatchResult{ExitCode: 0, Stdout: tc.stdout}, nil
		}}},
		GateIngest: &GateIngestDeps{Coordinator: coord},
		Router:     newTestRouteService(t, `{}`, repo),
	})
	res := ctlRun(t, ctrl, "E07-F46", RunOptions{EntityType: "feature", ProjectRoot: t.TempDir(), RunID: "run-f1-gate", SessionID: "sess-f1"})
	assert.Equal(t, "failed", res.Outcome)
	assert.Equal(t, tc.wantErr, res.Error)
	require.Len(t, repo.rows, 1)
	assert.Equal(t, models.StepRunResultPartwayFailed, repo.rows[0].Result)
	assert.Equal(t, string(tc.wantClass), repo.rows[0].FailureClass)
}
