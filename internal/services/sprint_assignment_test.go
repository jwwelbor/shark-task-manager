package services

import (
	"context"
	"strings"
	"testing"
)

func TestResolveEntityTypeAndID_TechDebtAndIdea(t *testing.T) {
	t.Run("tech_debt routes via KeyService.Parse", func(t *testing.T) {
		var gotKey string
		repo := &MockSprintRepository{
			GetTechDebtIDByKeyFunc: func(_ context.Context, key string) (int64, error) {
				gotKey = key
				return 42, nil
			},
		}

		entityType, id, err := resolveEntityTypeAndID(context.Background(), repo, "td-007")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if entityType != "tech_debt" || id != 42 {
			t.Fatalf("got (%q, %d), want (\"tech_debt\", 42)", entityType, id)
		}
		if gotKey != "TD-007" {
			t.Fatalf("lookup key = %q, want \"TD-007\"", gotKey)
		}
	})

	t.Run("idea emits unsupported entity type idea error", func(t *testing.T) {
		repo := &MockSprintRepository{}
		_, _, err := resolveEntityTypeAndID(context.Background(), repo, "I-2026-01-01-01")
		if err == nil {
			t.Fatal("expected error for idea key, got nil")
		}
		const want = `unsupported entity type "idea" for sprint assignment`
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error = %q, want substring %q", err.Error(), want)
		}
	})
}
