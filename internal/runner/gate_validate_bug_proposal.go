package runner

import (
	"fmt"

	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/models"
)

// ValidateBugDevelopmentProposal applies the shared decoding and route checks
// without persisting, claiming, running checks, or transitioning an entity.
func ValidateBugDevelopmentProposal(req GateIngestRequest) error {
	if req.EntityType != models.EntityTypeBug || req.SourceStatus != "development" || req.Gate != "development" {
		return fmt.Errorf("proposal validation requires bug development")
	}
	env, result, err := decodeGateEnvelope(req)
	if err != nil {
		return err
	}
	role, target, err := resolveGateRoute(req, env, result)
	if err != nil {
		return err
	}
	if env.RecommendedOutcome != "pass" || role != gateresult.RoleSuccess || target != "code_review" {
		return fmt.Errorf("proposal validation requires pass to code_review")
	}
	return nil
}
