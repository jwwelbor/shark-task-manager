package templates

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/stretchr/testify/require"
)

// Quality commands belong to the client project, which may not have make or Go.
func TestTC007_RenderedBugDevelopmentUsesLocalQualityGate(t *testing.T) {
	rendered := renderDevelopmentPrompt(t, newCanonicalOrchestratorRenderer(t), "bug/development.md")
	require.Contains(t, rendered, "the **Quality Gate** section of `docs/architecture/tech-stack.md`")
	require.NotContains(t, rendered, "check-file-length")
	require.NotContains(t, rendered, "Go source")
	require.NotContains(t, rendered, "{{include:")
}

func TestBundledInstructionsPrescribeNoMakeCommand(t *testing.T) {
	command := regexp.MustCompile("(?m)(^|`|&& )make [a-z]")
	bundle := filepath.Join("..", "sharkdata", "default_data")
	files := []string{filepath.Join(bundle, "skills", "shark-attack", "workflows", "parallel-team.md")}
	require.NoError(t, filepath.WalkDir(filepath.Join(bundle, "prompts"), func(path string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			files = append(files, path)
		}
		return err
	}))
	for _, file := range files {
		content, err := os.ReadFile(file)
		require.NoError(t, err)
		require.False(t, command.Match(content), "%s prescribes a make command", file)
	}
}
