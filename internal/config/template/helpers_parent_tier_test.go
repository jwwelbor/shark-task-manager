package template

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// B095: a task prompt needs the tier research stored on the task's feature.
func TestB095_TaskPlaceholdersCarryTheFeatureTier(t *testing.T) {
	enrichment := &TemplateEnrichmentData{ParentContextData: `{"metadata":{"complexity_tier":"SIMPLE"}}`}

	task := map[string]string{}
	ApplyEnrichmentData(enrichment, task)
	require.Equal(t, "SIMPLE", task["complexity_tier"])

	feature := map[string]string{"complexity_tier": "COMPLEX"}
	ApplyEnrichmentData(enrichment, feature)
	require.Equal(t, "COMPLEX", feature["complexity_tier"], "an entity's own tier wins")
}
