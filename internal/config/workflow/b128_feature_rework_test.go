package workflow

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestB128_DefaultFeaturePreTaskGenerationReworkOutcomes(t *testing.T) {
	cfg := DefaultFeatureWorkflow()
	require.NotNil(t, cfg)

	preSteps := []string{"draft", "assessment", "research", "specification", "test_planning"}
	taskGenAndLater := []string{"task_generation", "task_review", "active", "code_review", "qa", "approval"}
	parkingAndTerminal := []string{"blocked", "on_hold", "completed", "cancelled"}

	seen := make(map[string]bool, len(cfg.Steps))
	for _, name := range preSteps {
		step, ok := cfg.Steps[name]
		require.True(t, ok, "expected step %q in embedded feature.yaml", name)
		seen[name] = true
		got := step.ReworkOutcomes["fail"]
		require.NotEqual(t, "task_generation", got, "step %q must not route rework fail to task_generation", name)
		require.Equal(t, name, got, "step %q rework_outcomes[fail] should route back to itself", name)
	}

	for _, name := range taskGenAndLater {
		step, ok := cfg.Steps[name]
		require.True(t, ok, "expected step %q in embedded feature.yaml", name)
		seen[name] = true
		require.Equal(t, "task_generation", step.ReworkOutcomes["fail"], "step %q should retain task_generation rework target", name)
	}

	for _, name := range parkingAndTerminal {
		_, ok := cfg.Steps[name]
		require.True(t, ok, "expected step %q in embedded feature.yaml", name)
		seen[name] = true
	}

	require.Len(t, seen, len(cfg.Steps), "every step in embedded feature.yaml must be explicitly categorized")
}
