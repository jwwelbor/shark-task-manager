package services

import (
	"context"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
)

// --- Triage tests ---

func TestTechDebtService_Triage_FromIdentified(t *testing.T) {
	ctx := context.Background()

	var updatedTD *models.TechDebt
	repo := &mockTechDebtRepo{
		getByKeyFn: func(_ context.Context, key string) (*models.TechDebt, error) {
			return &models.TechDebt{
				BaseEntity: models.BaseEntity{ID: 1, Key: key, Title: "Test"},
				Status:     "identified",
				Category:   models.TechDebtCategoryCodeQuality,
				Severity:   models.TechDebtSeverityMedium,
			}, nil
		},
		updateFn: func(_ context.Context, td *models.TechDebt) error {
			updatedTD = td
			return nil
		},
	}

	svc := newTechDebtService(repo)

	td, err := svc.TriageTechDebt(ctx, "TD-001", TriageTechDebtInput{
		Severity: "critical",
		Category: "architecture",
	})
	if err != nil {
		t.Fatalf("TriageTechDebt() error = %v", err)
	}
	if td.Status != "research" {
		t.Errorf("expected status research, got %s", td.Status)
	}
	if updatedTD == nil {
		t.Fatal("expected update to be called")
	}
	if updatedTD.Severity != models.TechDebtSeverityCritical {
		t.Errorf("expected severity critical, got %s", updatedTD.Severity)
	}
	if updatedTD.Category != models.TechDebtCategoryArchitecture {
		t.Errorf("expected category architecture, got %s", updatedTD.Category)
	}
}

func TestTechDebtService_Triage_AlreadyTriaged(t *testing.T) {
	ctx := context.Background()

	var updatedTD *models.TechDebt
	repo := &mockTechDebtRepo{
		getByKeyFn: func(_ context.Context, key string) (*models.TechDebt, error) {
			return &models.TechDebt{
				BaseEntity: models.BaseEntity{ID: 1, Key: key, Title: "Test"},
				Status:     "in_progress",
				Category:   models.TechDebtCategoryCodeQuality,
				Severity:   models.TechDebtSeverityMedium,
			}, nil
		},
		updateFn: func(_ context.Context, td *models.TechDebt) error {
			updatedTD = td
			return nil
		},
	}

	svc := newTechDebtService(repo)

	td, err := svc.TriageTechDebt(ctx, "TD-001", TriageTechDebtInput{
		Severity: "high",
	})
	if err != nil {
		t.Fatalf("TriageTechDebt() error = %v", err)
	}
	// Status should NOT change from in_progress (already past identified)
	if td.Status != "in_progress" {
		t.Errorf("expected status in_progress (unchanged), got %s", td.Status)
	}
	if updatedTD.Severity != models.TechDebtSeverityHigh {
		t.Errorf("expected severity high, got %s", updatedTD.Severity)
	}
}
