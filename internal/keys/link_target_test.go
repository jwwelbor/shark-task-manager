package keys

import (
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
)

func TestClassifyQuestionLinkTarget_TechDebtAllowedAndIdeaRejected(t *testing.T) {
	t.Run("tech_debt uppercase allowed", func(t *testing.T) {
		gotType, gotKey, err := ClassifyQuestionLinkTarget("TD-001")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if gotType != models.EntityTypeTechDebt || gotKey != "TD-001" {
			t.Fatalf("got (%q, %q), want (%q, %q)", gotType, gotKey, models.EntityTypeTechDebt, "TD-001")
		}
	})

	t.Run("tech_debt lowercase normalized", func(t *testing.T) {
		gotType, gotKey, err := ClassifyQuestionLinkTarget("td-042")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if gotType != models.EntityTypeTechDebt || gotKey != "TD-042" {
			t.Fatalf("got (%q, %q), want (%q, %q)", gotType, gotKey, models.EntityTypeTechDebt, "TD-042")
		}
	})

	t.Run("idea rejected as invalid", func(t *testing.T) {
		if _, _, err := ClassifyQuestionLinkTarget("I-2026-01-01-01"); err == nil {
			t.Fatal("expected idea key to be rejected by ClassifyQuestionLinkTarget, got nil error")
		}
	})
}
