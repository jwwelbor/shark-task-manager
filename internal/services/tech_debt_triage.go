package services

import (
	"context"
	"fmt"

	"github.com/jwwelbor/shark-task-manager/internal/models"
)

// TriageTechDebt triages a tech-debt item by setting category, severity, and effort estimate.
// It advances the status from "identified" to "research" if currently in "identified" status.
// If already past "identified", it updates fields without changing status.
func (s *TechDebtService) TriageTechDebt(ctx context.Context, key string, input TriageTechDebtInput) (*models.TechDebt, error) {
	td, err := s.repo.GetByKey(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("failed to get tech-debt %s: %w", key, err)
	}

	// Apply triage fields if provided
	if input.Severity != "" {
		sev := models.TechDebtSeverity(input.Severity)
		if !models.ValidTechDebtSeverities[sev] {
			return nil, fmt.Errorf("invalid severity %q: must be one of critical, high, medium, low", input.Severity)
		}
		td.Severity = sev
	}

	if input.Category != "" {
		cat := models.TechDebtCategory(input.Category)
		if !models.ValidTechDebtCategories[cat] {
			return nil, fmt.Errorf("invalid category %q: must be one of code-quality, architecture, dependency, testing, performance, documentation", input.Category)
		}
		td.Category = cat
	}

	if input.EffortEstimate != "" {
		td.EffortEstimate = &input.EffortEstimate
	}

	// Classification is captured first; the item then enters mandatory research.
	validTransitions := s.workflowSvc.GetValidTransitions(string(td.Status))
	for _, t := range validTransitions {
		if t == "research" {
			td.Status = "research"
			break
		}
	}

	if err := s.repo.Update(ctx, td); err != nil {
		return nil, fmt.Errorf("failed to triage tech-debt %s: %w", key, err)
	}
	if err := indexEntityIfConfigured(ctx, s.searchIndexer, models.EntityTypeTechDebt, td.ID); err != nil {
		return nil, err
	}

	return td, nil
}
