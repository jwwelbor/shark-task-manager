package services_test

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/config/action"
	cfgworkflow "github.com/jwwelbor/shark-task-manager/internal/config/workflow"
	"github.com/jwwelbor/shark-task-manager/internal/modelclass"
	"github.com/jwwelbor/shark-task-manager/internal/routing"
	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

type goldenStockRow struct {
	level        string
	step         string
	wantAction   string
	wantClass    string
	wantRoute    string
	wantModel    string
	wantEffort   string
	legacyModel  string
	legacyEffort string
}

// goldenStockRoutes enumerates all 33 dispatch steps from spec.md §2.7
// (23 balanced, 3 deep, 5 fast, 2 question unchanged).
var goldenStockRoutes = []goldenStockRow{
	{level: "bug", step: "research", wantAction: action.ActionSpawnAgent, wantClass: modelclass.Fast, wantRoute: "claude:haiku", wantModel: "haiku", legacyModel: "haiku"},
	{level: "bug", step: "development", wantAction: action.ActionSpawnAgent, wantClass: modelclass.Balanced, wantRoute: "claude:sonnet", wantModel: "sonnet", legacyModel: "sonnet"},
	{level: "bug", step: "code_review", wantAction: action.ActionSpawnAgent, wantClass: modelclass.Balanced, wantRoute: "claude:sonnet", wantModel: "sonnet", wantEffort: "high", legacyModel: "sonnet", legacyEffort: "high"},
	{level: "bug", step: "qa", wantAction: action.ActionSpawnAgent, wantClass: modelclass.Balanced, wantRoute: "claude:sonnet", wantModel: "sonnet", legacyModel: "sonnet"},
	{level: "change", step: "research", wantAction: action.ActionSpawnAgent, wantClass: modelclass.Fast, wantRoute: "claude:haiku", wantModel: "haiku", legacyModel: "haiku"},
	{level: "change", step: "development", wantAction: action.ActionSpawnAgent, wantClass: modelclass.Balanced, wantRoute: "claude:sonnet", wantModel: "sonnet", legacyModel: "sonnet"},
	{level: "change", step: "code_review", wantAction: action.ActionSpawnAgent, wantClass: modelclass.Balanced, wantRoute: "claude:sonnet", wantModel: "sonnet", wantEffort: "high", legacyModel: "sonnet", legacyEffort: "high"},
	{level: "change", step: "qa", wantAction: action.ActionSpawnAgent, wantClass: modelclass.Balanced, wantRoute: "claude:sonnet", wantModel: "sonnet", legacyModel: "sonnet"},
	{level: "epic", step: "assessment", wantAction: action.ActionSpawnAgent, wantClass: modelclass.Fast, wantRoute: "claude:haiku", wantModel: "haiku", wantEffort: "low", legacyModel: "haiku", legacyEffort: "low"},
	{level: "epic", step: "research", wantAction: action.ActionSpawnAgent, wantClass: modelclass.Balanced, wantRoute: "claude:sonnet", wantModel: "sonnet", legacyModel: "sonnet"},
	{level: "epic", step: "refinement", wantAction: action.ActionSpawnAgent, wantClass: modelclass.Deep, wantRoute: "claude:opus", wantModel: "opus", wantEffort: "high", legacyModel: "opus", legacyEffort: "high"},
	{level: "epic", step: "design", wantAction: action.ActionSpawnAgent, wantClass: modelclass.Deep, wantRoute: "claude:opus", wantModel: "opus", wantEffort: "high", legacyModel: "opus", legacyEffort: "high"},
	{level: "epic", step: "decomposition", wantAction: action.ActionSpawnAgent, wantClass: modelclass.Balanced, wantRoute: "claude:sonnet", wantModel: "sonnet", legacyModel: "sonnet"},
	{level: "epic", step: "feature_review", wantAction: action.ActionSpawnAgent, wantClass: modelclass.Balanced, wantRoute: "claude:sonnet", wantModel: "sonnet", wantEffort: "high", legacyModel: "sonnet", legacyEffort: "high"},
	{level: "epic", step: "integration_review", wantAction: action.ActionSpawnAgent, wantClass: modelclass.Balanced, wantRoute: "claude:sonnet", wantModel: "sonnet", wantEffort: "high", legacyModel: "sonnet", legacyEffort: "high"},
	{level: "feature", step: "assessment", wantAction: action.ActionSpawnAgent, wantClass: modelclass.Fast, wantRoute: "claude:haiku", wantModel: "haiku", wantEffort: "low", legacyModel: "haiku", legacyEffort: "low"},
	{level: "feature", step: "research", wantAction: action.ActionSpawnAgent, wantClass: modelclass.Balanced, wantRoute: "claude:sonnet", wantModel: "sonnet", legacyModel: "sonnet"},
	{level: "feature", step: "specification", wantAction: action.ActionSpawnAgent, wantClass: modelclass.Deep, wantRoute: "claude:opus", wantModel: "opus", wantEffort: "high", legacyModel: "opus", legacyEffort: "high"},
	{level: "feature", step: "test_planning", wantAction: action.ActionSpawnAgent, wantClass: modelclass.Balanced, wantRoute: "claude:sonnet", wantModel: "sonnet", legacyModel: "sonnet"},
	{level: "feature", step: "task_generation", wantAction: action.ActionSpawnAgent, wantClass: modelclass.Balanced, wantRoute: "claude:sonnet", wantModel: "sonnet", legacyModel: "sonnet"},
	{level: "feature", step: "task_review", wantAction: action.ActionSpawnAgent, wantClass: modelclass.Balanced, wantRoute: "claude:sonnet", wantModel: "sonnet", wantEffort: "high", legacyModel: "sonnet", legacyEffort: "high"},
	{level: "feature", step: "qa", wantAction: action.ActionSpawnAgent, wantClass: modelclass.Balanced, wantRoute: "claude:sonnet", wantModel: "sonnet", wantEffort: "high", legacyModel: "sonnet", legacyEffort: "high"},
	{level: "feature", step: "code_review", wantAction: action.ActionSpawnAgent, wantClass: modelclass.Balanced, wantRoute: "claude:sonnet", wantModel: "sonnet", wantEffort: "xhigh", legacyModel: "sonnet", legacyEffort: "xhigh"},
	{level: "feature", step: "approval", wantAction: action.ActionSpawnAgent, wantClass: modelclass.Balanced, wantRoute: "claude:sonnet", wantModel: "sonnet", wantEffort: "high", legacyModel: "sonnet", legacyEffort: "high"},
	{level: "sprint", step: "planning", wantAction: action.ActionSpawnAgent, wantClass: modelclass.Balanced, wantRoute: "claude:sonnet", wantModel: "sonnet", legacyModel: "sonnet"},
	{level: "sprint", step: "active", wantAction: action.ActionSpawnAgent, wantClass: modelclass.Balanced, wantRoute: "claude:sonnet", wantModel: "sonnet", legacyModel: "sonnet"},
	{level: "sprint", step: "closing", wantAction: action.ActionSpawnAgent, wantClass: modelclass.Balanced, wantRoute: "claude:sonnet", wantModel: "sonnet", legacyModel: "sonnet"},
	{level: "task", step: "development", wantAction: action.ActionSpawnAgent, wantClass: modelclass.Balanced, wantRoute: "claude:sonnet", wantModel: "sonnet", wantEffort: "high", legacyModel: "sonnet", legacyEffort: "high"},
	{level: "tech_debt", step: "research", wantAction: action.ActionSpawnAgent, wantClass: modelclass.Fast, wantRoute: "claude:haiku", wantModel: "haiku", legacyModel: "haiku"},
	{level: "tech_debt", step: "triaged", wantAction: action.ActionSpawnAgent, wantClass: modelclass.Balanced, wantRoute: "claude:sonnet", wantModel: "sonnet", legacyModel: "sonnet"},
	{level: "tech_debt", step: "in_progress", wantAction: action.ActionCheckOrResume, wantClass: modelclass.Balanced, wantRoute: "claude:sonnet", wantModel: "sonnet", legacyModel: "sonnet"},
	{level: "question", step: "open", wantAction: action.ActionSpawnAgent, wantClass: "", wantRoute: "claude", wantModel: "", legacyModel: ""},
	{level: "question", step: "answering", wantAction: action.ActionSpawnAgent, wantClass: "", wantRoute: "claude", wantModel: "", legacyModel: ""},
}

func loadCanonicalMultiLevelWorkflow(t *testing.T) *cfgworkflow.MultiLevelWorkflow {
	t.Helper()
	_, thisFile, _, ok := runtime.Caller(0)
	require.True(t, ok, "runtime.Caller failed")
	dir := filepath.Join(filepath.Dir(thisFile), "..", "sharkdata", "default_data", "workflow")
	mlw, err := cfgworkflow.LoadMultiLevelWorkflowFromYAMLDir(dir, "")
	require.NoError(t, err, "load canonical workflows")
	return mlw
}

func canonicalActionFor(t *testing.T, mlw *cfgworkflow.MultiLevelWorkflow, level, step string) *config.OrchestratorAction {
	t.Helper()
	wf := mlw.GetWorkflowForLevel(level)
	require.NotNil(t, wf, "workflow missing for level %s", level)
	meta, ok := wf.StatusMetadata[step]
	require.True(t, ok, "status %s.%s missing", level, step)
	require.NotNil(t, meta.OrchestratorAction, "orchestrator action missing for %s.%s", level, step)
	return meta.OrchestratorAction
}

func TestTC01_GoldenStockRoutesAndCanonicalBaseline(t *testing.T) {
	mlw := loadCanonicalMultiLevelWorkflow(t)
	routeSvc := services.NewRouteService(nil, nil, func(routing.Route, string) error { return nil })
	claude := runner.NewClaudeDispatcher()

	assertGoldenInventoryExhaustive(t, mlw)
	assertShippedClassesClaudeOnly(t)

	for _, row := range goldenStockRoutes {
		t.Run(row.level+"."+row.step, func(t *testing.T) {
			oa := canonicalActionFor(t, mlw, row.level, row.step)
			assertGoldenStockRow(t, routeSvc, claude, row, oa)
		})
	}
}

func assertGoldenStockRow(
	t *testing.T,
	routeSvc *services.RouteService,
	claude *runner.ClaudeDispatcher,
	row goldenStockRow,
	oa *config.OrchestratorAction,
) {
	t.Helper()
	assert.Equal(t, row.wantAction, oa.Action)
	assert.Equal(t, row.wantClass, oa.Class)
	assert.Empty(t, oa.Provider, "migrated canonical step must not pin provider")
	assert.Empty(t, oa.Model, "migrated canonical step must not pin model")
	assert.Equal(t, row.wantEffort, oa.Effort)

	dec, err := routeSvc.Resolve(context.Background(), services.RouteRequest{
		EntityType: row.level,
		Step:       row.step,
		Action:     oa,
	})
	require.NoError(t, err)
	assert.Equal(t, routing.SourceWorkflowStep, dec.Source)
	assert.Equal(t, row.wantClass, dec.Class)
	assert.Equal(t, row.wantRoute, dec.Chosen.String())
	assert.Equal(t, routing.LauncherClaude, dec.Chosen.Launcher)
	assert.Equal(t, row.wantModel, dec.Chosen.Model)
	assert.Equal(t, "anthropic", routing.ProviderForLauncher(dec.Chosen.Launcher))
	if row.wantClass != "" {
		assert.Equal(t, routing.ListOriginShipped, dec.ListOrigin)
	}

	assertBuildCommandParity(t, claude, row, dec)
}

func assertBuildCommandParity(t *testing.T, claude *runner.ClaudeDispatcher, row goldenStockRow, dec routing.Decision) {
	t.Helper()
	gotCmd, err := claude.BuildCommand(runner.DispatchInput{
		Instruction: "prompt",
		EntityType:  row.level,
		Status:      row.step,
		Model:       dec.Chosen.Model,
		Effort:      row.wantEffort,
	})
	require.NoError(t, err)
	wantCmd, err := claude.BuildCommand(runner.DispatchInput{
		Instruction: "prompt",
		EntityType:  row.level,
		Status:      row.step,
		Model:       row.legacyModel,
		Effort:      row.legacyEffort,
	})
	require.NoError(t, err)
	assert.Equal(t, wantCmd, gotCmd)
	if row.wantModel == "" {
		assert.NotContains(t, gotCmd, "--model")
	}
	if row.wantEffort == "" {
		assert.NotContains(t, gotCmd, "--effort")
	}
}

func assertGoldenInventoryExhaustive(t *testing.T, mlw *cfgworkflow.MultiLevelWorkflow) {
	t.Helper()
	expected := make(map[string]bool, len(goldenStockRoutes))
	for _, row := range goldenStockRoutes {
		expected[row.level+"."+row.step] = true
	}
	found := make(map[string]bool)
	for _, level := range cfgworkflow.KnownLevels {
		wf := mlw.GetWorkflowForLevel(level)
		require.NotNil(t, wf, "workflow missing for level %s", level)
		for status, meta := range wf.StatusMetadata {
			oa := meta.OrchestratorAction
			if oa == nil || (oa.Action != action.ActionSpawnAgent && oa.Action != action.ActionCheckOrResume) {
				continue
			}
			found[level+"."+status] = true
		}
	}
	assert.Equal(t, expected, found, "§2.7 golden table must match every canonical dispatch step")
}

func assertShippedClassesClaudeOnly(t *testing.T) {
	t.Helper()
	for _, class := range modelclass.All() {
		routes := routing.ShippedClassRoutes(class)
		require.NotEmpty(t, routes, "shipped class %s must not be empty", class)
		for _, r := range routes {
			assert.Equal(t, routing.LauncherClaude, r.Launcher, "R-2026-12-28-03 1A: shipped class %s must be Claude-only", class)
		}
	}
}

func loadTempConfig(t *testing.T, rawJSON string) *config.Config {
	t.Helper()
	cfgPath := filepath.Join(t.TempDir(), ".sharkconfig.json")
	require.NoError(t, os.WriteFile(cfgPath, []byte(rawJSON), 0o600))
	cfg, err := config.NewManager(cfgPath).Load()
	require.NoError(t, err)
	return cfg
}

func TestTC02_ProjectClassListReplaceOnlyOverride(t *testing.T) {
	mlw := loadCanonicalMultiLevelWorkflow(t)
	cfg := loadTempConfig(t, `{"routing":{"classes":{"balanced":["codex:fixture-terra"]}}}`)
	routeSvc := services.NewRouteService(cfg, nil, func(routing.Route, string) error { return nil })

	counts := map[string]int{}
	for _, row := range goldenStockRoutes {
		oa := canonicalActionFor(t, mlw, row.level, row.step)
		dec, err := routeSvc.Resolve(context.Background(), services.RouteRequest{
			EntityType: row.level,
			Step:       row.step,
			Action:     oa,
		})
		require.NoError(t, err, "%s.%s", row.level, row.step)
		counts[row.wantClass]++
		assertProjectBalancedOverrideRow(t, row, dec)
	}

	assert.Equal(t, 23, counts[modelclass.Balanced], "23 balanced steps in §2.7")
	assert.Equal(t, 3, counts[modelclass.Deep], "3 deep steps in §2.7")
	assert.Equal(t, 5, counts[modelclass.Fast], "5 fast steps in §2.7")
	assert.Equal(t, 2, counts[""], "2 question steps in §2.7")
}

func assertProjectBalancedOverrideRow(t *testing.T, row goldenStockRow, dec routing.Decision) {
	t.Helper()
	key := row.level + "." + row.step
	if row.wantClass == modelclass.Balanced {
		assert.Equal(t, "codex:fixture-terra", dec.Chosen.String(), key)
		assert.Equal(t, routing.LauncherCodex, dec.Chosen.Launcher, key)
		assert.Equal(t, "openai", routing.ProviderForLauncher(dec.Chosen.Launcher), key)
		assert.Equal(t, "fixture-terra", dec.Chosen.Model, key)
		assert.Equal(t, modelclass.Balanced, dec.Class, key)
		assert.Equal(t, routing.ListOriginProject, dec.ListOrigin, key)
		assert.Len(t, dec.Candidates, 1, "replace-only must not merge shipped claude:sonnet (%s)", key)
		assert.Empty(t, dec.Fallbacks, key)
		return
	}
	assert.Equal(t, row.wantRoute, dec.Chosen.String(), key)
	assert.Equal(t, row.wantClass, dec.Class, key)
	if row.wantClass != "" {
		assert.Equal(t, routing.ListOriginShipped, dec.ListOrigin, key)
	}
}

func TestTC02_ProjectClassListMultiRouteReplaceOnly(t *testing.T) {
	mlw := loadCanonicalMultiLevelWorkflow(t)
	cfg := loadTempConfig(t, `{"routing":{"classes":{"balanced":["codex:fixture-terra","agy:fixture-neon"]}}}`)
	routeSvc := services.NewRouteService(cfg, nil, func(routing.Route, string) error { return nil })

	oa := canonicalActionFor(t, mlw, "task", "development")
	dec, err := routeSvc.Resolve(context.Background(), services.RouteRequest{
		EntityType: "task",
		Step:       "development",
		Action:     oa,
	})
	require.NoError(t, err)
	assert.Equal(t, "codex:fixture-terra", dec.Chosen.String())
	assert.Equal(t, routing.ListOriginProject, dec.ListOrigin)
	require.Len(t, dec.Candidates, 2)
	require.Len(t, dec.Fallbacks, 1)
	assert.Equal(t, "agy:fixture-neon", dec.Fallbacks[0].String())
	for _, cand := range dec.Candidates {
		assert.NotEqual(t, "claude:sonnet", cand.String(), "shipped route must not be appended")
	}
}
