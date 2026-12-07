package gatepersist

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/stretchr/testify/require"
)

func TestTC001FailedReviewTransitionCarriesRunProvenance(t *testing.T) {
	root := t.TempDir()
	world := newFakeWorld()
	world.setStatus(models.EntityTypeBug, "B001", "code_review")
	coord := newTestCoordinator(world, newFakeStatusValidator().allow(models.EntityTypeBug, "code_review", "development"))
	req := bugAdmissionRequest(t, root, "review-fail", "complete review")
	req.SourceStatus, req.Gate, req.TargetStatus = "code_review", "code_review", "development"
	req.Role, req.OutcomeKey = gateresult.RoleRouteRework, "fail"
	req.EnvelopeJSON, _ = json.Marshal(map[string]any{"kind": "final", "recommended_outcome": "fail", "gate_result": req.Result})
	coord.Admission = func(context.Context, Request) error { return nil }
	_, err := coord.Persist(context.Background(), req)
	require.NoError(t, err)
	state, exists, err := gaterun.LoadOperationState(req.RunDir)
	require.NoError(t, err)
	require.True(t, exists)
	require.Equal(t, CurrentAdmissionVersion, state.AdmissionVersion)
	entries, err := world.GetHistory(context.Background(), models.EntityTypeBug, "B001")
	require.NoError(t, err)
	require.NotEmpty(t, entries)
	require.Equal(t, BoundTransitionReason("code_review", "fail", req.RunID, state.OperationDigest), *entries[0].Notes)
}

func TestTC002OtherBugFailuresCarryRunProvenance(t *testing.T) {
	for _, gate := range []string{"qa", "development"} {
		t.Run(gate, func(t *testing.T) {
			req := bugAdmissionRequest(t, t.TempDir(), "other-fail", "failure")
			req.Gate, req.SourceStatus = gate, gate
			req.Role, req.OutcomeKey = gateresult.RoleRouteRework, "fail"
			require.True(t, needsBoundAdmission(&Coordinator{Admission: func(context.Context, Request) error { return nil }}, req))
		})
	}
}
