package workflow

import (
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config/action"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// canonicalWorkflowDir resolves the embedded canonical workflow directory by
// walking up from this test file. The path is internal/sharkdata/default_data/workflow.
func canonicalWorkflowDir(t *testing.T) string {
	t.Helper()
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	// thisFile: <repo>/internal/config/workflow/canonical_provider_test.go
	// target:   <repo>/internal/sharkdata/default_data/workflow
	repoRoot := filepath.Join(filepath.Dir(thisFile), "..", "..", "..")
	return filepath.Join(repoRoot, "internal", "sharkdata", "default_data", "workflow")
}

// TestCanonicalWorkflows_SpawnAndResumeActionsSetProvider guards against the
// Phase 3 regression: every spawn_agent / check_or_resume action shipped in
// the canonical workflow YAMLs must declare a provider so `shark next`
// returns a populated provider field for AI-DLC dispatch.
func TestCanonicalWorkflows_SpawnAndResumeActionsSetProvider(t *testing.T) {
	mlw, err := LoadMultiLevelWorkflowFromYAMLDir(canonicalWorkflowDir(t), "")
	if err != nil {
		t.Fatalf("failed to load canonical workflows: %v", err)
	}

	slots := map[string]any{
		"epic":     mlw.Epic,
		"feature":  mlw.Feature,
		"task":     mlw.Task,
		"bug":      mlw.Bug,
		"change":   mlw.Change,
		"sprint":   mlw.Sprint,
		"techDebt": mlw.TechDebt,
	}

	loaded := 0
	for slot, cfg := range slots {
		if cfg == nil {
			continue
		}
		wf, ok := cfg.(*WorkflowConfig)
		if !ok || wf == nil {
			continue
		}
		loaded++

		assertDispatchActionsSetProvider(t, slot, wf)
	}

	if loaded == 0 {
		t.Fatalf("no canonical workflows loaded from %s; check fixture layout", canonicalWorkflowDir(t))
	}
}

func assertDispatchActionsSetProvider(t *testing.T, slot string, wf *WorkflowConfig) {
	t.Helper()
	for status, meta := range wf.StatusMetadata {
		oa := meta.OrchestratorAction
		if oa == nil || (oa.Action != "spawn_agent" && oa.Action != "check_or_resume") {
			continue
		}
		if strings.TrimSpace(oa.Provider) == "" {
			t.Errorf("canonical %s workflow: status %q action %q has empty provider — set provider (anthropic/openai/...) so `shark next` populates .provider",
				slot, status, oa.Action)
		}
	}
}

// TestCanonicalVerificationStepsUseClaude keeps the independent review gates on
// the Claude CLI. The model is pinned so the reviewer cannot silently become
// whatever the CLI defaults to.
func TestCanonicalVerificationStepsUseClaude(t *testing.T) {
	mlw, err := LoadMultiLevelWorkflowFromYAMLDir(canonicalWorkflowDir(t), "")
	require.NoError(t, err, "failed to load canonical workflows")

	gates := []struct {
		workflow string
		step     string
		config   *WorkflowConfig
	}{
		{workflow: "epic", step: "feature_review", config: mlw.Epic},
		{workflow: "epic", step: "integration_review", config: mlw.Epic},
		{workflow: "feature", step: "approval", config: mlw.Feature},
		{workflow: "feature", step: "task_review", config: mlw.Feature},
	}
	for _, gate := range gates {
		t.Run(gate.workflow+"/"+gate.step, func(t *testing.T) {
			step := canonicalStep(t, gate.config, gate.step)
			assert.Equal(t, action.ActionSpawnAgent, step.Action)
			assert.Equal(t, "anthropic", step.Provider)
			assert.NotEmpty(t, step.Model, "pin the reviewer's model")
		})
	}
}

// TestCanonicalReviewersDifferFromAuthors guards the independence that remains
// when Claude reviews Claude: the final gate must not run the model that wrote
// the code, and task review must not run the model that wrote the tasks.
func TestCanonicalReviewersDifferFromAuthors(t *testing.T) {
	mlw, err := LoadMultiLevelWorkflowFromYAMLDir(canonicalWorkflowDir(t), "")
	require.NoError(t, err, "failed to load canonical workflows")

	assert.NotEqual(t,
		canonicalStep(t, mlw.Task, "development").Model,
		canonicalStep(t, mlw.Feature, "approval").Model,
		"feature approval must use a different model from task development")
	assert.NotEqual(t,
		canonicalStep(t, mlw.Feature, "task_generation").Model,
		canonicalStep(t, mlw.Feature, "task_review").Model,
		"task review must use a different model from task generation")
}

func canonicalStep(t *testing.T, config *WorkflowConfig, name string) *Step {
	t.Helper()
	require.NotNil(t, config, "canonical workflow is unavailable")
	step := config.Steps[name]
	require.NotNil(t, step, "canonical workflow is missing step %q", name)
	return step
}
