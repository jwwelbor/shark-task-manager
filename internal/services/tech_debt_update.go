package services

import (
	"context"
	"fmt"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/utils"
)

// UpdateTechDebt applies partial updates to a tech-debt item.
func (s *TechDebtService) UpdateTechDebt(ctx context.Context, key string, updates TechDebtUpdates) (*models.TechDebt, error) {
	td, err := s.repo.GetByKey(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("failed to get tech-debt %s: %w", key, err)
	}

	if err := applyTechDebtUpdates(td, updates); err != nil {
		return nil, err
	}

	if err := s.repo.Update(ctx, td); err != nil {
		return nil, fmt.Errorf("failed to update tech-debt %s: %w", key, err)
	}

	// `--tag` on update is additive only; detach goes through `shark td tag rm`.
	if err := attachTagsIfAny(ctx, s.tagSvc, models.EntityTypeTechDebt, td.ID, updates.Tags); err != nil {
		return nil, err
	}
	if err := indexEntityIfConfigured(ctx, s.searchIndexer, models.EntityTypeTechDebt, td.ID); err != nil {
		return nil, err
	}

	return td, nil
}

// applyTechDebtUpdates validates and applies the supplied fields in order,
// returning the first validation error.
func applyTechDebtUpdates(td *models.TechDebt, updates TechDebtUpdates) error {
	if err := applyTechDebtTitle(td, updates.Title); err != nil {
		return err
	}
	if updates.Description != nil {
		td.Description = updates.Description
	}
	if err := applyTechDebtClassification(td, updates.Category, updates.Severity); err != nil {
		return err
	}
	if updates.EffortEstimate != nil {
		td.EffortEstimate = updates.EffortEstimate
	}
	if updates.FilePath != nil {
		td.FilePath = updates.FilePath
	}
	applyTechDebtSize(td, updates)
	return nil
}

// applyTechDebtTitle sets the title and its derived slug.
func applyTechDebtTitle(td *models.TechDebt, title *string) error {
	if title == nil {
		return nil
	}
	if strings.TrimSpace(*title) == "" {
		return fmt.Errorf("tech-debt title cannot be empty")
	}
	td.Title = *title
	slug := utils.GenerateSlug(td.Title)
	td.Slug = &slug
	return nil
}

// applyTechDebtClassification validates and sets category, then severity.
func applyTechDebtClassification(td *models.TechDebt, category *models.TechDebtCategory, severity *models.TechDebtSeverity) error {
	if category != nil {
		if !models.ValidTechDebtCategories[*category] {
			return fmt.Errorf("invalid category %q: must be one of code-quality, architecture, dependency, testing, performance, documentation", *category)
		}
		td.Category = *category
	}
	if severity != nil {
		if !models.ValidTechDebtSeverities[*severity] {
			return fmt.Errorf("invalid severity %q: must be one of critical, high, medium, low", *severity)
		}
		td.Severity = *severity
	}
	return nil
}

// applyTechDebtSize applies the three-branch size update:
//
//	ClearSize=true       → set to NULL
//	Size != nil          → set to value
//	neither              → leave unchanged (no-op)
func applyTechDebtSize(td *models.TechDebt, updates TechDebtUpdates) {
	if updates.ClearSize {
		td.Size = nil
	} else if updates.Size != nil {
		td.Size = updates.Size
	}
}
