package services

// The feature complexity tier. The research report decides it: leaving research
// stores the report's rigor, and every later step reads the stored value.

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/config/workflow"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/research"
)

// tierByRigor maps a research report's rigor to the stored tier. A catalog may
// define other rigor values; those store no tier.
var tierByRigor = map[string]string{"simple": "SIMPLE", "standard": "STANDARD", "complex": "COMPLEX"}

// tierForExit returns the tier to store for a feature that leaves research with
// a validated report. It rejects a target that only another tier's outcome
// reaches. Targets of custom outcomes name no tier and are allowed.
func (s *EntityService) tierForExit(entityType models.EntityType, source, target, rigor string) (string, error) {
	tier, known := tierByRigor[rigor]
	if entityType != models.EntityTypeFeature || !known {
		return "", nil
	}
	outcome := rigor
	outcomes := s.workflowSvc.GetOutcomes(source)
	if _, ok := outcomes[outcome]; !ok {
		outcome = workflow.OutcomePass
	}
	// Without a route of its own the tier has no other target to require.
	if outcomes[outcome] == "" || s.isOutcomeTarget(source, outcome, target) {
		return tier, nil
	}
	for other := range tierByRigor {
		if s.isOutcomeTarget(source, other, target) {
			return "", &research.ValidationFailure{Source: research.SourceValidation, Err: fmt.Errorf(
				"research report has rigor %q, but %s is the %q route; use the %q outcome or correct the report",
				rigor, target, other, outcome)}
		}
	}
	return tier, nil
}

// contextTxWriter is implemented by adapters that can write context_data inside
// the caller's transaction.
type contextTxWriter interface {
	UpdateContextDataTx(ctx context.Context, tx *sql.Tx, id int64, data *string) error
}

// storeTier writes the tier into the feature's context metadata, replacing any
// earlier tier. It runs before the status write, so a failure leaves the
// feature in research.
func (s *EntityService) storeTier(ctx context.Context, t *transition) error {
	if t.tier == "" {
		return nil
	}
	merged, err := contextWithTier(t.entity.GetContextData(), t.tier)
	if err != nil {
		return fmt.Errorf("store complexity tier for %s: %w", t.key, err)
	}
	if err := updateContextData(ctx, t, &merged); err != nil {
		return fmt.Errorf("store complexity tier for %s: %w", t.key, err)
	}
	t.entity.SetContextData(&merged)
	return nil
}

func updateContextData(ctx context.Context, t *transition, data *string) error {
	if t.tx == nil {
		return t.repo.UpdateContextData(ctx, t.entity.GetID(), data)
	}
	repo := t.repo
	if wrapped, ok := repo.(*transactionalEntityRepo); ok {
		repo = wrapped.EntityRepository
	}
	writer, ok := repo.(contextTxWriter)
	if !ok {
		return fmt.Errorf("entity repository %T cannot write context data in a transaction", repo)
	}
	return writer.UpdateContextDataTx(ctx, t.tx, t.entity.GetID(), data)
}

// contextWithTier sets metadata.complexity_tier and keeps every other field.
func contextWithTier(raw *string, tier string) (string, error) {
	fields := map[string]json.RawMessage{}
	if raw != nil && strings.TrimSpace(*raw) != "" {
		if err := json.Unmarshal([]byte(*raw), &fields); err != nil {
			return "", fmt.Errorf("decode context data: %w", err)
		}
	}
	metadata := map[string]json.RawMessage{}
	if existing, ok := fields["metadata"]; ok {
		if err := json.Unmarshal(existing, &metadata); err != nil {
			return "", fmt.Errorf("decode context metadata: %w", err)
		}
	}
	// JSON null decodes to a nil map.
	if metadata == nil {
		metadata = map[string]json.RawMessage{}
	}
	if fields == nil {
		fields = map[string]json.RawMessage{}
	}
	value, err := json.Marshal(tier)
	if err != nil {
		return "", err
	}
	metadata["complexity_tier"] = value
	if fields["metadata"], err = json.Marshal(metadata); err != nil {
		return "", err
	}
	merged, err := json.Marshal(fields)
	return string(merged), err
}
