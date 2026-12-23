package templates

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// B095: SIMPLE features skip spec.md and test-plan.md, so a task prompt that
// demands them sends the worker to `blocked` on correct input.
func TestB095_TaskPromptReadsWhatTheTierProduces(t *testing.T) {
	render := func(tier string) string {
		out, err := newCanonicalOrchestratorRenderer(t).Render("task/development.md", map[string]string{
			"id": "E01-F01-001", "title": "Test Task", "file_path": "docs/plan/task.md", "complexity_tier": tier,
		})
		require.NoError(t, err)
		return out
	}

	simple := render("SIMPLE")
	require.NotContains(t, simple, "(referenced in task spec)")
	require.NotContains(t, simple, "Caller-Path Contract entrypoint from test-plan.md")
	require.Contains(t, simple, "capability map in `research-report.md`")
	require.Contains(t, simple, "the acceptance criteria and test cases in the task spec")

	for _, tier := range []string{"STANDARD", "COMPLEX", ""} {
		out := render(tier)
		require.Contains(t, out, "feature spec.md (referenced in task spec)", tier)
		require.Contains(t, out, "feature test-plan.md (referenced in task spec)", tier)
	}
	require.Contains(t, render(""), "On a SIMPLE feature", "an unknown tier must still allow for SIMPLE")
}
