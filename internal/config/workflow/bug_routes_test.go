package workflow

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestBugEvidenceRoutes(t *testing.T) {
	cfg := &WorkflowConfig{Steps: map[string]*Step{
		"research": {Outcomes: map[string]string{"pass": "development"}},
		"development": {
			ResultContract: ResultContractGateResultV1,
			Outcomes:       map[string]string{"pass": "code_review", "also_pass": "code_review", "retry": "development", "also_retry": "development"},
			OutcomeRoles:   map[string]string{"pass": "success", "also_pass": "success", "retry": "route_rework", "also_retry": "kickback_rework"},
		},
		"code_review": {Aliases: []string{"old_code_review"}},
	}}
	require.NoError(t, ValidateBugEvidenceRoutes(cfg))
	cfg.Steps["development"].Outcomes["retry"] = "old_code_review"
	require.ErrorContains(t, ValidateBugEvidenceRoutes(cfg), "same target")
	cfg.Steps["development"].Outcomes["retry"] = "development"
	delete(cfg.Steps["research"].Outcomes, "pass")
	require.ErrorContains(t, ValidateBugEvidenceRoutes(cfg), "no pass outcome")
}
