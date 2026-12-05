package services

import (
	"context"
	"fmt"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/models"
)

// ValidatePreviewTransition checks a projected nonparking transition without
// writing status, history, notes or guard ledgers. The caller supplies the
// projected source; the entity is loaded for the same evidence checks used by
// live transitions. Parking origins require separate history-aware handling.
func (s *EntityService) ValidatePreviewTransition(ctx context.Context, repo EntityRepository, entityType models.EntityType, key, source, target string, opts TransitionOptions, features TransitionFeatures) error {
	if s.workflowSvc.IsParkingStatus(source) {
		return fmt.Errorf("cannot validate a projected parking exit without its origin")
	}
	if opts.GuardAdvance {
		return fmt.Errorf("cannot validate an advance guard in a read-only preview")
	}
	entity, err := repo.GetByKey(ctx, key)
	if err != nil {
		return fmt.Errorf("failed to get %s: %w", entityType, err)
	}
	if entity == nil {
		return fmt.Errorf("%s not found: %s", entityType, key)
	}
	t := &transition{repo: repo, entityType: entityType, key: key, entity: entity,
		from: source, source: s.workflowSvc.NormalizeStatus(source), target: s.workflowSvc.NormalizeStatus(target), opts: opts}
	if strings.EqualFold(t.source, t.target) {
		return nil
	}
	return s.checkTransition(ctx, t, features)
}
