package gatepersist

import (
	"bytes"
	"fmt"

	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

// requireResearchResultIdentity runs under the coordinator's lock. Existing
// result bytes cannot be adopted using a later live source. Outside research,
// a verified initialized legacy journal can still identify an older result.
func (c *Coordinator) requireResearchResultIdentity(req Request) error {
	if req.EntityType == models.EntityTypeBug {
		return nil
	}
	_, hasIdentity, err := gaterun.ReadIdentity(req.RunDir)
	if err != nil {
		return fmt.Errorf("gatepersist: read run identity for %s: %w", req.RunID, err)
	}
	if hasIdentity {
		return nil
	}
	result, hasResult, err := gaterun.ReadResult(req.RunDir)
	if err != nil {
		return fmt.Errorf("gatepersist: read result for run %s without identity: %w", req.RunID, err)
	}
	if !hasResult {
		return nil
	}
	return c.verifyLegacyResultIdentity(req, result)
}

func (c *Coordinator) verifyLegacyResultIdentity(req Request, result []byte) error {
	state, found, err := gaterun.LoadOperationState(req.RunDir)
	if err != nil {
		return fmt.Errorf("gatepersist: read legacy identity journal for run %s: %w", req.RunID, err)
	}
	if !found || state.RunID != req.RunID || state.Gate != req.Gate || !bytes.Equal(result, req.EnvelopeJSON) {
		return fmt.Errorf("gatepersist: run %s has a durable result but no durable identity binding", req.RunID)
	}
	if validator, ok := c.Validator.(*WorkflowStatusValidator); ok && services.CanReadResearchAt(validator.workflowSvc.ForLevel(string(req.EntityType)), req.SourceStatus) {
		return fmt.Errorf("gatepersist: run %s has a durable result but no durable identity binding", req.RunID)
	}
	digest, err := requestOperationDigest(req)
	if err != nil {
		return fmt.Errorf("gatepersist: compute identity digest for run %s: %w", req.RunID, err)
	}
	if err := gaterun.VerifyResumeIdentity(state, req.EntityKey, string(req.EntityType), req.SourceStatus, digest); err != nil {
		return fmt.Errorf("gatepersist: verify legacy identity for run %s: %w", req.RunID, err)
	}
	return nil
}
