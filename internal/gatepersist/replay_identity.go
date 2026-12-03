package gatepersist

import (
	"fmt"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

// requireResearchResultIdentity runs under the coordinator's lock. A durable
// non-bug research result cannot turn missing provenance into a fresh run.
func (c *Coordinator) requireResearchResultIdentity(req Request) error {
	validator, ok := c.Validator.(*WorkflowStatusValidator)
	if !ok || !validator.isNonBugResearchSource(req.EntityType, req.SourceStatus) {
		return nil
	}
	_, hasIdentity, err := gaterun.ReadIdentity(req.RunDir)
	if err != nil {
		return fmt.Errorf("gatepersist: read run identity for %s: %w", req.RunID, err)
	}
	if hasIdentity {
		return nil
	}
	_, hasResult, err := gaterun.ReadResult(req.RunDir)
	if err != nil {
		return fmt.Errorf("gatepersist: read result for run %s without identity: %w", req.RunID, err)
	}
	if hasResult {
		return fmt.Errorf("gatepersist: run %s has a durable result but no durable identity binding", req.RunID)
	}
	return nil
}

// A parking step can inherit the research gate from its recorded origin.
func (v *WorkflowStatusValidator) isNonBugResearchSource(entityType models.EntityType, source string) bool {
	if entityType == models.EntityTypeBug {
		return false
	}
	level := v.workflowSvc.ForLevel(string(entityType))
	return services.HasResearchGate(level) &&
		(strings.EqualFold(level.GetStatusMetadata(source).Phase, "research") || level.IsParkingStatus(source))
}
