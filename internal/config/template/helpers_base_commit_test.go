package template

import (
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
)

// TestEpicPlaceholders_BaseCommit pins {{.base_commit}}: the stored value from
// the epic's context_data when present, and a blank (never a guessed value) when
// absent so EpicService can apply the entity_history fallback.
func TestEpicPlaceholders_BaseCommit(t *testing.T) {
	stored := `{"base_commit":"418c25fd34394f60f31b0a652c3a7ed74812bfa9","progress":{"current_step":"x"}}`
	m := EpicPlaceholders(&models.Epic{BaseEntity: models.BaseEntity{Key: "E40", ContextData: &stored}})
	if got := m["base_commit"]; got != "418c25fd34394f60f31b0a652c3a7ed74812bfa9" {
		t.Errorf("base_commit = %q, want the stored sha", got)
	}

	m = EpicPlaceholders(&models.Epic{BaseEntity: models.BaseEntity{Key: "E41"}})
	if got, ok := m["base_commit"]; !ok || got != "" {
		t.Errorf("base_commit = %q (present=%v), want present and blank without stored context", got, ok)
	}
}
