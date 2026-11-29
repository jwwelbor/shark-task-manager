package services

import (
	"context"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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
	if td.Status != "identified" {
		t.Errorf("expected status identified, got %s", td.Status)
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

// b093StatusWriters counts calls to the entity repository's status writers.
type b093StatusWriters struct {
	*mockTDEntityRepo
	calls int
}

func (w *b093StatusWriters) UpdateStatus(context.Context, int64, string) error {
	w.calls++
	return nil
}

func (w *b093StatusWriters) UpdateStatusIfCurrent(context.Context, int64, string, string) (bool, error) {
	w.calls++
	return true, nil
}

// B093 plan assertion A2: triage reports and writes back the stored status, and
// calls no status writer.
func TestB093A2TriageKeepsStoredStatus(t *testing.T) {
	for _, status := range []string{"identified", "blocked", "in_progress"} {
		t.Run(status, func(t *testing.T) {
			var written []models.TechDebt
			repo := b093Repo(status, &written)
			repo.updateStatusFn = func(context.Context, int64, models.TechDebtStatus) error {
				t.Error("triage called TechDebtRepository.UpdateStatus")
				return nil
			}
			writers := &b093StatusWriters{mockTDEntityRepo: &mockTDEntityRepo{tdRepo: repo}}
			svc := NewTechDebtService(repo, NewEntityService(newTDWorkflowSvc()), writers, "", nil)

			got, err := svc.TriageTechDebt(context.Background(), "TD-001",
				TriageTechDebtInput{Severity: "low", Category: "testing", EffortEstimate: "XL"})

			require.NoError(t, err)
			want := b093Item(status)
			want.Severity, want.Category = models.TechDebtSeverityLow, models.TechDebtCategoryTesting
			want.EffortEstimate = b093Ptr("XL")
			assert.Equal(t, want, got)
			assert.Equal(t, []models.TechDebt{*want}, written)
			assert.Zero(t, writers.calls)
		})
	}
}
