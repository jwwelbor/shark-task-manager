package routing_test

import (
	"errors"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/modelclass"
	"github.com/jwwelbor/shark-task-manager/internal/routing"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTC02_ShippedDefaultsAndProjectReplaceOnly(t *testing.T) {
	shipped := routing.ShippedClasses()
	assert.Equal(t, []routing.Route{{Launcher: "claude", Model: "opus"}}, shipped[modelclass.Deep])
	assert.Equal(t, []routing.Route{{Launcher: "claude", Model: "sonnet"}}, shipped[modelclass.Balanced])
	assert.Equal(t, []routing.Route{{Launcher: "claude", Model: "haiku"}}, shipped[modelclass.Fast])

	cfg, err := routing.ParseConfig(map[string]interface{}{
		"classes": map[string]interface{}{
			"balanced": []interface{}{"codex:fixture-terra"},
		},
	})
	require.NoError(t, err)

	bal, err := routing.Resolve(routing.Input{EntityType: "task", Step: "development", StepClass: modelclass.Balanced, Config: cfg})
	require.NoError(t, err)
	assert.Equal(t, "codex:fixture-terra", bal.Chosen.String())
	assert.Equal(t, "openai", routing.ProviderForLauncher(bal.Chosen.Launcher))
	assert.Equal(t, modelclass.Balanced, bal.Class)
	assert.Equal(t, routing.SourceWorkflowStep, bal.Source)
	assert.Equal(t, routing.ListOriginProject, bal.ListOrigin)
	assert.Len(t, bal.Candidates, 1, "project class list must replace shipped list, never merge")
	assert.Empty(t, bal.Fallbacks)

	deep, err := routing.Resolve(routing.Input{EntityType: "feature", Step: "specification", StepClass: modelclass.Deep, Config: cfg})
	require.NoError(t, err)
	assert.Equal(t, "claude:opus", deep.Chosen.String())
	assert.Equal(t, routing.ListOriginShipped, deep.ListOrigin)

	fast, err := routing.Resolve(routing.Input{EntityType: "bug", Step: "research", StepClass: modelclass.Fast, Config: cfg})
	require.NoError(t, err)
	assert.Equal(t, "claude:haiku", fast.Chosen.String())
	assert.Equal(t, routing.ListOriginShipped, fast.ListOrigin)

	q, err := routing.Resolve(routing.Input{EntityType: "question", Step: "open", Config: cfg})
	require.NoError(t, err)
	assert.Equal(t, "claude", q.Chosen.String())
	assert.Empty(t, q.Class)
}

func TestTC02_MultiRouteProjectClassFallbacks(t *testing.T) {
	cfg, err := routing.ParseConfig(map[string]interface{}{
		"classes": map[string]interface{}{
			"balanced": []interface{}{"codex:fixture-terra", "agy:fixture-neon"},
		},
	})
	require.NoError(t, err)

	dec, err := routing.Resolve(routing.Input{EntityType: "task", Step: "development", StepClass: modelclass.Balanced, Config: cfg})
	require.NoError(t, err)
	assert.Equal(t, "codex:fixture-terra", dec.Chosen.String())
	assert.Equal(t, []routing.Route{{Launcher: "agy", Model: "fixture-neon"}}, dec.Fallbacks)
	assert.Len(t, dec.Candidates, 2)
}

func TestTC03_LegacyStepAndConfigStepOverride(t *testing.T) {
	t.Run("direct_route_override", func(t *testing.T) {
		cfg, err := routing.ParseConfig(map[string]interface{}{
			"steps": map[string]interface{}{"feature.specification": "agy:fixture-neon"},
		})
		require.NoError(t, err)
		dec, err := routing.Resolve(routing.Input{
			EntityType: "feature", Step: "specification",
			StepProvider: "anthropic", StepModel: "opus", Effort: "high", Config: cfg,
		})
		require.NoError(t, err)
		assert.Equal(t, "agy:fixture-neon", dec.Chosen.String())
		assert.Equal(t, "agy", routing.ProviderForLauncher(dec.Chosen.Launcher))
		assert.Empty(t, dec.Class)
		assert.Equal(t, routing.SourceConfigStep, dec.Source)
	})

	t.Run("class_override_and_step_key_normalization", func(t *testing.T) {
		cfg, err := routing.ParseConfig(map[string]interface{}{
			"classes": map[string]interface{}{"deep": []interface{}{"codex:fixture-sol"}},
			"steps":   map[string]interface{}{"tech-debt.in_progress": "deep"},
		})
		require.NoError(t, err)
		dec, err := routing.Resolve(routing.Input{
			EntityType: "tech_debt", Step: "in_progress",
			StepProvider: "anthropic", StepModel: "sonnet", Config: cfg,
		})
		require.NoError(t, err)
		assert.Equal(t, "codex:fixture-sol", dec.Chosen.String())
		assert.Equal(t, "openai", routing.ProviderForLauncher(dec.Chosen.Launcher))
		assert.Equal(t, modelclass.Deep, dec.Class)
		assert.Equal(t, routing.SourceConfigStep, dec.Source)
		assert.Equal(t, routing.ListOriginProject, dec.ListOrigin)
	})

	t.Run("legacy_without_override", func(t *testing.T) {
		dec, err := routing.Resolve(routing.Input{
			EntityType: "feature", Step: "specification",
			StepProvider: "openai", StepModel: "gpt-5.3-codex",
		})
		require.NoError(t, err)
		assert.Equal(t, "codex:gpt-5.3-codex", dec.Chosen.String())
		assert.Equal(t, "openai", routing.ProviderForLauncher(dec.Chosen.Launcher))
		assert.Empty(t, dec.Class)
		assert.Equal(t, routing.SourceWorkflowStep, dec.Source)
	})
}

func TestTC16a_ThreeTierPrecedence(t *testing.T) {
	cfg, err := routing.ParseConfig(map[string]interface{}{
		"steps": map[string]interface{}{"feature.specification": "codex:fixture-sol"},
	})
	require.NoError(t, err)

	base := routing.Input{EntityType: "feature", Step: "specification", StepClass: modelclass.Deep, Config: cfg}

	withDirectFlag := base
	withDirectFlag.Override = "agy:fixture-neon"
	dec, err := routing.Resolve(withDirectFlag)
	require.NoError(t, err)
	assert.Equal(t, "agy:fixture-neon", dec.Chosen.String())
	assert.Equal(t, routing.SourceFlag, dec.Source)
	assert.Empty(t, dec.Class, "direct route override must not leak workflow class")

	withClassFlag := base
	withClassFlag.Override = modelclass.Fast
	dec, err = routing.Resolve(withClassFlag)
	require.NoError(t, err)
	assert.Equal(t, "claude:haiku", dec.Chosen.String())
	assert.Equal(t, routing.SourceFlag, dec.Source)
	assert.Equal(t, modelclass.Fast, dec.Class)
	assert.Equal(t, routing.ListOriginShipped, dec.ListOrigin)

	dec, err = routing.Resolve(base)
	require.NoError(t, err)
	assert.Equal(t, "codex:fixture-sol", dec.Chosen.String())
	assert.Equal(t, routing.SourceConfigStep, dec.Source)
	assert.Empty(t, dec.Class)

	withoutConfig := base
	withoutConfig.Config = nil
	dec, err = routing.Resolve(withoutConfig)
	require.NoError(t, err)
	assert.Equal(t, "claude:opus", dec.Chosen.String())
	assert.Equal(t, routing.SourceWorkflowStep, dec.Source)
	assert.Equal(t, modelclass.Deep, dec.Class)
	assert.Equal(t, routing.ListOriginShipped, dec.ListOrigin)
}

func TestTC21a_ParseRouteBoundaries(t *testing.T) {
	maxModel := strings.Repeat("a", 128)
	tooLongModel := strings.Repeat("a", 129)

	tests := []struct {
		name    string
		raw     string
		wantErr bool
	}{
		{name: "min_len_1", raw: "claude:x"},
		{name: "max_len_128", raw: "codex:" + maxModel},
		{name: "valid_punctuation", raw: "agy:gemini-4.0_neon/v1+fast@2026"},
		{name: "empty_model", raw: "claude:", wantErr: true},
		{name: "over_max_129", raw: "codex:" + tooLongModel, wantErr: true},
		{name: "bare_launcher_rejected", raw: "claude", wantErr: true},
		{name: "unknown_launcher", raw: "gemini:pro", wantErr: true},
		{name: "whitespace_space", raw: "claude:son net", wantErr: true},
		{name: "whitespace_tab", raw: "claude:son\tnet", wantErr: true},
		{name: "whitespace_newline", raw: "claude:son\nnet", wantErr: true},
		{name: "nul_byte", raw: "claude:a\x00b", wantErr: true},
		{name: "extra_colon", raw: "claude:a:b", wantErr: true},
		{name: "shell_semicolon", raw: "agy:fixture-model;rm", wantErr: true},
		{name: "shell_subshell", raw: "agy:$(id)", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := routing.ParseRoute(tt.raw)
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.raw, got.String())
		})
	}
}

func TestTC21a_ParseConfigValidationErrors(t *testing.T) {
	eightRoutes := []interface{}{"claude:m1", "claude:m2", "claude:m3", "claude:m4", "claude:m5", "claude:m6", "claude:m7", "claude:m8"}
	nineRoutes := append(append([]interface{}{}, eightRoutes...), "claude:m9")

	cfg, err := routing.ParseConfig(map[string]interface{}{
		"classes": map[string]interface{}{"deep": eightRoutes},
	})
	require.NoError(t, err)
	require.NoError(t, routing.ValidateConfig(cfg))

	badCases := []struct {
		name     string
		raw      interface{}
		wantPath string
	}{
		{name: "wrong_root_type", raw: "not-an-object", wantPath: "routing"},
		{name: "unknown_top_member", raw: map[string]interface{}{"extra": true}, wantPath: "routing.extra"},
		{name: "unknown_class_key", raw: map[string]interface{}{"classes": map[string]interface{}{"turbo": []interface{}{"claude:opus"}}}, wantPath: "routing.classes.turbo"},
		{name: "empty_class_list", raw: map[string]interface{}{"classes": map[string]interface{}{"deep": []interface{}{}}}, wantPath: "routing.classes.deep"},
		{name: "over_8_routes", raw: map[string]interface{}{"classes": map[string]interface{}{"deep": nineRoutes}}, wantPath: "routing.classes.deep"},
		{name: "duplicate_route", raw: map[string]interface{}{"classes": map[string]interface{}{"deep": []interface{}{"claude:opus", "claude:opus"}}}, wantPath: "routing.classes.deep[1]"},
		{name: "wrong_class_value_type", raw: map[string]interface{}{"classes": map[string]interface{}{"deep": "claude:opus"}}, wantPath: "routing.classes.deep"},
		{name: "bare_launcher_in_class", raw: map[string]interface{}{"classes": map[string]interface{}{"deep": []interface{}{"claude"}}}, wantPath: "routing.classes.deep[0]"},
		{name: "bare_launcher_in_step", raw: map[string]interface{}{"steps": map[string]interface{}{"task.development": "claude"}}, wantPath: "routing.steps.task.development"},
		{name: "malformed_step_no_dot", raw: map[string]interface{}{"steps": map[string]interface{}{"development": "fast"}}, wantPath: "routing.steps.development"},
		{name: "malformed_step_bad_entity", raw: map[string]interface{}{"steps": map[string]interface{}{"bad.step": "fast"}}, wantPath: "routing.steps.bad.step"},
	}

	for _, tt := range badCases {
		t.Run(tt.name, func(t *testing.T) {
			_, err := routing.ParseConfig(tt.raw)
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.wantPath)
		})
	}
}

func TestResolve_UsabilityFilteringAndFailureClasses(t *testing.T) {
	cfg, err := routing.ParseConfig(map[string]interface{}{
		"classes": map[string]interface{}{"deep": []interface{}{"codex:fixture-sol", "agy:fixture-neon"}},
	})
	require.NoError(t, err)

	partial, err := routing.Resolve(routing.Input{
		EntityType: "feature", Step: "specification", StepClass: modelclass.Deep, Config: cfg,
		Usable: func(r routing.Route, _ string) error {
			if r.Launcher == routing.LauncherCodex {
				return errors.New("codex not found")
			}
			return nil
		},
	})
	require.NoError(t, err)
	assert.Equal(t, "agy:fixture-neon", partial.Chosen.String())
	assert.False(t, partial.AllUnavailable)
	require.Len(t, partial.Skipped, 1)
	assert.Equal(t, routing.SkipReasonMissingCLI, partial.Skipped[0].Reason)

	noneUsable, err := routing.Resolve(routing.Input{
		EntityType: "feature", Step: "specification", StepClass: modelclass.Deep, Config: cfg,
		Usable: func(r routing.Route, _ string) error { return errors.New(r.Launcher + " missing") },
	})
	require.NoError(t, err)
	assert.Equal(t, "codex:fixture-sol", noneUsable.Chosen.String())
	assert.True(t, noneUsable.AllUnavailable)
	assert.Equal(t, routing.SkipReasonMissingCLI, noneUsable.Notice)
	assert.Len(t, noneUsable.Skipped, 2)

	assert.True(t, routing.FailureMissingCLI.IsPreWorkEligible())
	assert.True(t, routing.FailureRejectedModel.IsPreWorkEligible())
	assert.True(t, routing.FailureAuthRequired.IsPreWorkEligible())
	assert.True(t, routing.FailureQuotaExhausted.IsPreWorkEligible())
	assert.False(t, routing.FailureInvalidOutput.IsPreWorkEligible())
	assert.False(t, routing.FailureUnrecognized.IsPreWorkEligible())
	assert.False(t, routing.FailureNone.IsPreWorkEligible())
}

func TestRouting_DefensiveEdgeCases(t *testing.T) {
	_, err := routing.Resolve(routing.Input{Step: "dev", StepClass: modelclass.Balanced, StepModel: "sonnet"})
	require.ErrorContains(t, err, "dev")

	_, err = routing.Resolve(routing.Input{Step: "dev", StepClass: "ultra"})
	require.ErrorContains(t, err, "ultra")

	_, err = routing.Resolve(routing.Input{Step: "dev", Override: "bad-target"})
	require.ErrorContains(t, err, "bad-target")

	_, err = routing.LauncherFromProvider("unknown-provider")
	require.ErrorContains(t, err, "unknown-provider")

	_, err = routing.ParseConfig(map[string]interface{}{
		"steps": map[string]interface{}{
			"tech-debt.in_progress": "fast",
			"tech_debt.in_progress": "deep",
		},
	})
	require.ErrorContains(t, err, "duplicates normalized step key")

	badCfg := &routing.Config{Classes: map[string][]routing.Route{"deep": {{Launcher: "claude", Model: "opus"}, {Launcher: "claude", Model: "opus"}}}}
	require.ErrorContains(t, routing.ValidateConfig(badCfg), "routing.classes.deep[1]")
}

func TestRoutingPackagePureImports(t *testing.T) {
	_, thisFile, _, ok := runtime.Caller(0)
	require.True(t, ok)
	dir := filepath.Dir(thisFile)

	entries, err := os.ReadDir(dir)
	require.NoError(t, err)

	fset := token.NewFileSet()
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, filepath.Join(dir, name), nil, parser.ImportsOnly)
		require.NoError(t, err)
		for _, imp := range file.Imports {
			p := strings.Trim(imp.Path.Value, `"`)
			if strings.Contains(p, ".") {
				assert.True(t,
					p == "github.com/jwwelbor/shark-task-manager/internal/modelclass" ||
						p == "github.com/jwwelbor/shark-task-manager/internal/entitytype",
					"internal/routing/%s has disallowed non-stdlib import %q", name, p)
			}
			assert.NotEqual(t, "os", p, "internal/routing/%s must not do disk I/O", name)
			assert.NotEqual(t, "io/fs", p, "internal/routing/%s must not do disk I/O", name)
		}
	}
}
