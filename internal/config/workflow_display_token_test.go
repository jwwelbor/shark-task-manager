package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config/workflow"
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
		wfCfg := mlw.GetWorkflowForLevel(entityType)
		if wfCfg == nil {
			t.Fatalf("missing workflow for %q", entityType)
		}
		seen := make(map[string]string)
		for status, meta := range wfCfg.StatusMetadata {
			if meta.DisplayToken == "" {
				continue
			}
			if prev, dup := seen[meta.DisplayToken]; dup {
				t.Errorf("%s workflow: duplicate display_token %q on %q and %q", entityType, meta.DisplayToken, prev, status)
			}
			seen[meta.DisplayToken] = status
		}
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
		wfCfg := mlw.GetWorkflowForLevel(entityType)
		for step, wantToken := range steps {
			meta, ok := wfCfg.StatusMetadata[step]
			if !ok {
				t.Errorf("%s workflow: missing step %q", entityType, step)
				continue
			}
			if meta.DisplayToken != wantToken {
				t.Errorf("%s.%s display_token = %q, want %q", entityType, step, meta.DisplayToken, wantToken)
			}
		}
	}
}
