package services

import (
	"context"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
)

// --- AdvanceStatus tests ---

func TestTechDebtService_AdvanceStatus_Success(t *testing.T) {
	ctx := context.Background()

	repo := &mockTechDebtRepo{
		getByKeyFn: func(_ context.Context, key string) (*models.TechDebt, error) {
			return &models.TechDebt{
				BaseEntity: models.BaseEntity{ID: 1, Key: key, Title: "Test"},
				Status:     "identified",
				Category:   models.TechDebtCategoryCodeQuality,
				Severity:   models.TechDebtSeverityMedium,
			}, nil
		},
		updateStatusFn: func(_ context.Context, _ int64, status models.TechDebtStatus) error {
			if status != "triaged" {
				t.Errorf("expected status triaged, got %s", status)
			}
			return nil
		},
	}

	svc := newTechDebtService(repo)

	info, err := svc.GetNextStatus(ctx, "TD-001")
	if err != nil {
		t.Fatalf("GetNextStatus() error = %v", err)
	}
	if len(info.AvailableTransitions) == 0 {
		t.Fatal("expected at least one transition from identified")
	}
}

func TestTechDebtService_AdvanceStatus_TerminalState(t *testing.T) {
	ctx := context.Background()

	repo := &mockTechDebtRepo{
		getByKeyFn: func(_ context.Context, key string) (*models.TechDebt, error) {
			return &models.TechDebt{
				BaseEntity: models.BaseEntity{ID: 1, Key: key, Title: "Test"},
				Status:     "resolved",
				Category:   models.TechDebtCategoryCodeQuality,
				Severity:   models.TechDebtSeverityMedium,
			}, nil
		},
	}

	svc := newTechDebtService(repo)

	info, err := svc.GetNextStatus(ctx, "TD-001")
	if err != nil {
		t.Fatalf("GetNextStatus() error = %v", err)
	}
	if len(info.AvailableTransitions) != 0 {
		t.Errorf("expected no transitions from resolved, got %d", len(info.AvailableTransitions))
	}
}

// --- SetStatus tests ---

func TestTechDebtService_SetStatus_ValidTransition(t *testing.T) {
	ctx := context.Background()

	repo := &mockTechDebtRepo{
		getByKeyFn: func(_ context.Context, key string) (*models.TechDebt, error) {
			return &models.TechDebt{
				BaseEntity: models.BaseEntity{ID: 1, Key: key, Title: "Test"},
				Status:     "identified",
				Category:   models.TechDebtCategoryCodeQuality,
				Severity:   models.TechDebtSeverityMedium,
			}, nil
		},
		updateStatusFn: func(_ context.Context, _ int64, status models.TechDebtStatus) error {
			return nil
		},
	}

	svc := newTechDebtService(repo)

	result, err := svc.TransitionStatus(ctx, "TD-001", "research", TransitionOptions{})
	if err != nil {
		t.Fatalf("TransitionStatus() error = %v", err)
	}
	if result.ToStatus != "research" {
		t.Errorf("expected to_status research, got %s", result.ToStatus)
	}
}

func TestTechDebtService_SetStatus_InvalidTransition(t *testing.T) {
	ctx := context.Background()

	repo := &mockTechDebtRepo{
		getByKeyFn: func(_ context.Context, key string) (*models.TechDebt, error) {
			return &models.TechDebt{
				BaseEntity: models.BaseEntity{ID: 1, Key: key, Title: "Test"},
				Status:     "identified",
				Category:   models.TechDebtCategoryCodeQuality,
				Severity:   models.TechDebtSeverityMedium,
			}, nil
		},
	}

	svc := newTechDebtService(repo)

	// "resolved" is not a valid transition from "identified" (must go through triaged first)
	_, err := svc.TransitionStatus(ctx, "TD-001", "resolved", TransitionOptions{})
	if err == nil {
		t.Fatal("expected error for invalid transition")
	}
}

func TestTechDebtService_SetStatus_Force(t *testing.T) {
	ctx := context.Background()

	repo := &mockTechDebtRepo{
		getByKeyFn: func(_ context.Context, key string) (*models.TechDebt, error) {
			return &models.TechDebt{
				BaseEntity: models.BaseEntity{ID: 1, Key: key, Title: "Test"},
				Status:     "identified",
				Category:   models.TechDebtCategoryCodeQuality,
				Severity:   models.TechDebtSeverityMedium,
			}, nil
		},
		updateStatusFn: func(_ context.Context, _ int64, _ models.TechDebtStatus) error {
			return nil
		},
	}

	svc := newTechDebtService(repo)

	// Force bypasses transition validation (requires reason)
	result, err := svc.TransitionStatus(ctx, "TD-001", "resolved", TransitionOptions{Force: true, Reason: "testing force"})
	if err != nil {
		t.Fatalf("TransitionStatus() with force error = %v", err)
	}
	if result.ToStatus != "resolved" {
		t.Errorf("expected to_status resolved, got %s", result.ToStatus)
	}
}

// --- GetStatusOptions tests ---

func TestTechDebtService_GetStatusOptions(t *testing.T) {
	ctx := context.Background()

	repo := &mockTechDebtRepo{
		getByKeyFn: func(_ context.Context, key string) (*models.TechDebt, error) {
			return &models.TechDebt{
				BaseEntity: models.BaseEntity{ID: 1, Key: key, Title: "Test"},
				Status:     "identified",
				Category:   models.TechDebtCategoryCodeQuality,
				Severity:   models.TechDebtSeverityMedium,
			}, nil
		},
	}

	svc := newTechDebtService(repo)

	options, err := svc.GetStatusOptions(ctx, "TD-001")
	if err != nil {
		t.Fatalf("GetStatusOptions() error = %v", err)
	}
	if len(options) == 0 {
		t.Error("expected at least one status option from identified")
	}
	// Verify "research" is a valid option from "identified"
	found := false
	for _, opt := range options {
		if opt == "research" {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("expected 'research' in options, got %v", options)
	}
}
