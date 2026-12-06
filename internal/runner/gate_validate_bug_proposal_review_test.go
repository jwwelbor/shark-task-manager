package runner

import (
	"encoding/json"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/stretchr/testify/require"
)

func TestTC007_ProposalValidationUsesConfiguredRoleAndTarget(t *testing.T) {
	root, baseline := newFilePrecheckRepo(t)
	req := bugPrecheckRequest(root, baseline)
	req.Coordinator = newFakeCoordinator("B001")
	env := successfulDevelopmentEnvelope(baseline)
	env.RecommendedOutcome = "ship"
	var err error
	req.EnvelopeBytes, err = json.Marshal(env)
	require.NoError(t, err)
	req.OutcomeRoles = map[string]gateresult.OutcomeRole{"ship": gateresult.RoleSuccess}
	req.Outcomes = map[string]string{"ship": "code_review"}
	require.NoError(t, ValidateBugDevelopmentProposal(req))
	req.Outcomes["ship"] = "development"
	require.ErrorContains(t, ValidateBugDevelopmentProposal(req), "successful route")
}
