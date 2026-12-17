package commands

import (
	"context"
	"errors"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/test/researchrig"
	"github.com/stretchr/testify/require"
)

const b119ResumeEnvelope = `{"kind":"final","recommended_outcome":"pass","evidence":[],"gate_result":{"schema_version":1,"summary":"ok"}}`

var b119ResumeOutcomes = map[string]string{"pass": "specification"}
var b119ResumeRoles = map[string]gateresult.OutcomeRole{"pass": gateresult.RoleSuccess}

type fakeGateStepResolver struct {
	resultContract string
	outcomes       map[string]string
	outcomeRoles   map[string]gateresult.OutcomeRole
}

func (f *fakeGateStepResolver) GetResultContract(string) string      { return f.resultContract }
func (f *fakeGateStepResolver) GetOutcomes(string) map[string]string { return f.outcomes }
func (f *fakeGateStepResolver) GetOutcomeRoles(string) map[string]gateresult.OutcomeRole {
	return f.outcomeRoles
}

type unavailableNextStatus struct{ *fakeParityTransitioner }

type completedApplyResolver struct{ *fakeGateStepResolver }

func (*completedApplyResolver) IsTerminalStatus(string) bool { return false }

func (*unavailableNextStatus) GetNextStatus(context.Context, string) (*services.NextStatusInfo, error) {
	return nil, errors.New("live next-status unavailable")
}

func TestB119CompletedApplyUsesRecordedGateWithoutNextStatus(t *testing.T) {
	r := researchrig.New(t)
	const runID = "completed-apply-no-next"
	r.WriteReport(t, r.Parent, researchrig.ValidReport)

	firstDeps := applyResultDeps{
		Transitioner: &fakeParityTransitioner{
			status:         map[string]string{researchrig.Key: "research"},
			outcomes:       b119ResumeOutcomes,
			resultContract: "gate_result_v1",
			outcomeRoles:   b119ResumeRoles,
		},
		Coordinator: r.Coordinator,
		ProjectRoot: r.Parent,
		RunID:       runID,
		EntityType:  "feature",
		EntityKey:   researchrig.Key,
		SessionID:   "sess-resume",
		WorkflowSvc: &completedApplyResolver{&fakeGateStepResolver{outcomes: b119ResumeOutcomes, outcomeRoles: b119ResumeRoles}},
	}
	first, err := applyResultIngest(context.Background(), firstDeps, []byte(b119ResumeEnvelope))
	require.NoError(t, err)
	require.True(t, first.Transitioned)

	result, err := applyResultIngest(context.Background(), applyResultDeps{
		Transitioner: &unavailableNextStatus{}, Coordinator: r.Coordinator, ProjectRoot: r.Parent,
		RunID: runID, EntityType: "feature", EntityKey: researchrig.Key, SessionID: "sess-resume",
		WorkflowSvc: &completedApplyResolver{&fakeGateStepResolver{outcomes: b119ResumeOutcomes, outcomeRoles: b119ResumeRoles}},
	}, []byte(b119ResumeEnvelope))
	require.NoError(t, err)
	require.False(t, result.Transitioned)
	require.Equal(t, "specification", result.ToStatus)
}
