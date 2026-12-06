package templates

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestTC007_RenderedBugDevelopmentPrecheck(t *testing.T) {
	rendered := renderDevelopmentPrompt(t, newCanonicalOrchestratorRenderer(t), "bug/development.md")
	check := strings.Index(rendered, "make check-file-length BASELINE=<full accepted baseline commit>")
	suite := strings.Index(rendered, "Run the resolved quality gate commands before advancing")
	require.GreaterOrEqual(t, check, 0)
	require.Greater(t, suite, check)
	require.Contains(t, rendered, "new file exceeds the Craft Rubric file-length limit")
	require.Contains(t, rendered, "An over-limit file that stays the same length or shrinks passes")
	require.NotContains(t, rendered, "{{include:")
}
