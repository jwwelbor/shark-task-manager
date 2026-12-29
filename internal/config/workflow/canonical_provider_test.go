package workflow

import (
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config/action"
	"github.com/jwwelbor/shark-task-manager/internal/routing"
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
		"epic":      mlw.Epic,
		"feature":   mlw.Feature,
		"task":      mlw.Task,
		"bug":       mlw.Bug,
		"change":    mlw.Change,
		"sprint":    mlw.Sprint,
		"tech_debt": mlw.TechDebt,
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
		dec, err := routing.Resolve(routing.Input{
			EntityType:   slot,
			Step:         status,
			StepClass:    oa.Class,
			StepProvider: oa.Provider,
			StepModel:    oa.Model,
			Effort:       oa.Effort,
		})
		if err != nil {
			t.Errorf("canonical %s workflow: status %q action %q failed route resolution: %v", slot, status, oa.Action, err)
			continue
		}
		if strings.TrimSpace(routing.ProviderForLauncher(dec.Chosen.Launcher)) == "" || dec.Chosen.Model == "" {
			t.Errorf("canonical %s workflow: status %q action %q resolved empty provider/model (%q) — set class or provider/model",
				slot, status, oa.Action, dec.Chosen.String())
		}
	}
}

// TestCanonicalVerificationStepsUseClaude keeps the independent review gates on
// the Claude CLI. Per CC-056 and R-2026-12-28-03, all 6 shipped review gates
// resolve via class: balanced to anthropic/sonnet at high effort.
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
		{workflow: "bug", step: "code_review", config: mlw.Bug},
		{workflow: "change", step: "code_review", config: mlw.Change},
	}
	for _, gate := range gates {
		t.Run(gate.workflow+"/"+gate.step, func(t *testing.T) {
			step := canonicalStep(t, gate.config, gate.step)
			dec, err := routing.Resolve(routing.Input{
				EntityType:   gate.workflow,
				Step:         gate.step,
				StepClass:    step.Class,
				StepProvider: step.Provider,
				StepModel:    step.Model,
				Effort:       step.Effort,
			})
			require.NoError(t, err)
			assert.Equal(t, action.ActionSpawnAgent, step.Action)
			assert.Equal(t, "balanced", step.Class, "CC-056 review steps use balanced class")
			assert.Equal(t, "anthropic", routing.ProviderForLauncher(dec.Chosen.Launcher))
			assert.Equal(t, "sonnet", dec.Chosen.Model, "CC-056 pins review steps to sonnet")
			assert.Equal(t, "high", step.Effort, "CC-056 pins review steps to high effort")
		})
	}
}

func canonicalStep(t *testing.T, config *WorkflowConfig, name string) *Step {
	t.Helper()
	require.NotNil(t, config, "canonical workflow is unavailable")
	step := config.Steps[name]
	require.NotNil(t, step, "canonical workflow is missing step %q", name)
	return step
}
