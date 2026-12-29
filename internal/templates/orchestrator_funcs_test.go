package templates

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestTC20b_ModelClassAndAgyTemplateHelpers verifies TC-20b (REQ-F-011, AC-20):
// templates.NewOrchestratorRenderer.Render supports isDeep, isBalanced, isFast,
// and isAgy with case-insensitive matching and safe empty-string handling.
func TestTC20b_ModelClassAndAgyTemplateHelpers(t *testing.T) {
	dir := t.TempDir()
	tmplPath := filepath.Join(dir, "task", "class_probe.md")
	require.NoError(t, os.MkdirAll(filepath.Dir(tmplPath), 0o755))
	const body = `{{if isDeep .model_class}}D{{end}}{{if isBalanced .model_class}}B{{end}}{{if isFast .model_class}}F{{end}}{{if isAgy .harness}}A{{end}}`
	require.NoError(t, os.WriteFile(tmplPath, []byte(body), 0o644))

	renderer, err := NewOrchestratorRenderer(dir)
	require.NoError(t, err)

	tests := []struct {
		name       string
		modelClass string
		harness    string
		want       string
	}{
		{name: "deep and agy", modelClass: "deep", harness: "agy", want: "DA"},
		{name: "DEEP uppercase and AGY uppercase", modelClass: "DEEP", harness: "AGY", want: "DA"},
		{name: "balanced and claude", modelClass: "balanced", harness: "claude", want: "B"},
		{name: "fast and codex", modelClass: "fast", harness: "codex", want: "F"},
		{name: "empty model_class and empty harness", modelClass: "", harness: "", want: ""},
		{name: "unknown model_class and agy", modelClass: "ultra", harness: "agy", want: "A"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := renderer.Render("task/class_probe.md", map[string]string{
				"model_class": tt.modelClass,
				"harness":     tt.harness,
			})
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}
