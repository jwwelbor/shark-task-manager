package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config/workflow"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func loadEmbeddedMultiLevelWorkflow(t *testing.T) *workflow.MultiLevelWorkflow {
	t.Helper()
	tmp := t.TempDir()
	configPath := filepath.Join(tmp, ".sharkconfig.json")
	if err := os.WriteFile(configPath, []byte(`{}`), 0644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	ClearWorkflowCache()
	t.Cleanup(ClearWorkflowCache)

	mlw, err := LoadMultiLevelWorkflow(configPath)
	if err != nil {
		t.Fatalf("LoadMultiLevelWorkflow: %v", err)
	}
	return mlw
}

// TestEmbeddedWorkflows_DisplayTokensUnique ensures no entity workflow reuses
// the same display_token for multiple statuses.
func TestEmbeddedWorkflows_DisplayTokensUnique(t *testing.T) {
	mlw := loadEmbeddedMultiLevelWorkflow(t)
	for _, entityType := range workflow.EntityTypes() {
		t.Run(entityType, func(t *testing.T) {
			wfCfg := mlw.GetWorkflowForLevel(entityType)
			require.NotNil(t, wfCfg)
			seen := make(map[string]string)
			for status, meta := range wfCfg.StatusMetadata {
				if meta.DisplayToken == "" {
					continue
				}
				prev, dup := seen[meta.DisplayToken]
				assert.False(t, dup, "duplicate display_token %q on %q and %q", meta.DisplayToken, prev, status)
				seen[meta.DisplayToken] = status
			}
		})
	}
}

// TestEmbeddedWorkflows_DisplayTokensAligned verifies embedded default
// workflows use 2.x-aligned display tokens (notably DEV for development).
func TestEmbeddedWorkflows_DisplayTokensAligned(t *testing.T) {
	expected := map[string]map[string]string{
		"task":      {"development": "DEV"},
		"bug":       {"development": "DEV"},
		"change":    {"development": "DEV"},
		"tech_debt": {"resolved": "CMP"},
		"epic":      {"assessment": "ASM", "decomposition": "DEC", "design": "DSN", "feature_review": "FRV", "refinement": "REF"},
		"feature":   {"assessment": "ASM", "specification": "SPC", "task_generation": "TGN", "task_review": "TRV", "test_planning": "TPL"},
	}

	mlw := loadEmbeddedMultiLevelWorkflow(t)
	for entityType, steps := range expected {
		t.Run(entityType, func(t *testing.T) {
			wfCfg := mlw.GetWorkflowForLevel(entityType)
			require.NotNil(t, wfCfg)
			for step, wantToken := range steps {
				meta, ok := wfCfg.StatusMetadata[step]
				require.True(t, ok, "missing step %q", step)
				assert.Equal(t, wantToken, meta.DisplayToken, "step %q", step)
			}
		})
	}
}
