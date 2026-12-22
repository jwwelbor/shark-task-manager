package commands

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/templates"
)

// The final review must ask for the QA report on COMPLEX work. It never did
// while nothing stored the tier: the prompt compared an empty value. `shark
// next` and `shark run` both build their prompt values with
// config.FeaturePlaceholders.
func TestStoredTierReachesFeaturePrompts(t *testing.T) {
	renderer, err := templates.NewOrchestratorRenderer(findRepoPromptsDir(t))
	require.NoError(t, err)

	render := func(prompt string, contextData *string) string {
		feature := &models.Feature{}
		feature.Key, feature.Title, feature.ContextData = "E07-F01", "Tier", contextData
		out, err := renderer.Render(prompt, config.FeaturePlaceholders(feature))
		require.NoError(t, err)
		return out
	}
	stored := func(tier string) *string {
		data := `{"metadata":{"complexity_tier":"` + tier + `"}}`
		return &data
	}

	const required, conditional = "(4) QA report: ", "(4) QA report, required if"
	assert.Contains(t, render("feature/approval.md", stored("COMPLEX")), required)
	for _, tier := range []string{"SIMPLE", "STANDARD"} {
		out := render("feature/approval.md", stored(tier))
		assert.NotContains(t, out, "(4) QA report", tier)
	}
	assert.Contains(t, render("feature/approval.md", nil), conditional,
		"a feature that left research before tiers were stored must fall back to its report")

	for _, prompt := range []string{"feature/task_generation.md", "feature/code_review.md"} {
		assert.Contains(t, render(prompt, stored("COMPLEX")), "Complexity tier: **COMPLEX**", prompt)
		assert.Contains(t, render(prompt, nil), "Complexity tier: not stored", prompt)
	}
}
