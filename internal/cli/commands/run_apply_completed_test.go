package commands

import (
	"context"
	"errors"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/test/researchrig"
	"github.com/stretchr/testify/require"
)

type unavailableNextStatus struct{ *fakeParityTransitioner }

type completedApplyResolver struct{ *fakeGateStepResolver }

func (*completedApplyResolver) IsTerminalStatus(string) bool { return false }

func (*unavailableNextStatus) GetNextStatus(context.Context, string) (*services.NextStatusInfo, error) {
	return nil, errors.New("live next-status unavailable")
}

func TestB119CompletedApplyUsesRecordedGateWithoutNextStatus(t *testing.T) {
	r := researchrig.New(t)
	const runID = "completed-apply-no-next"
	seedPendingResearchRun(t, r, runID, r.Linked)
	r.WriteReport(t, r.Linked, researchrig.ValidReport)
	out, err := resumeInitialized(t, r, runID)
	require.NoError(t, err)
	require.True(t, out.Transitioned)
	result, err := applyResultIngest(context.Background(), applyResultDeps{
		Transitioner: &unavailableNextStatus{}, Coordinator: r.Coordinator, ProjectRoot: r.Parent,
		RunID: runID, EntityType: "feature", EntityKey: researchrig.Key, SessionID: "sess-resume",
		WorkflowSvc: &completedApplyResolver{&fakeGateStepResolver{outcomes: b119ResumeOutcomes, outcomeRoles: b119ResumeRoles}},
	}, []byte(b119ResumeEnvelope))
	require.NoError(t, err)
	require.False(t, result.Transitioned)
	require.Equal(t, "specification", result.ToStatus)
}
