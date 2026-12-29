package config_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/modelclass"
	"github.com/jwwelbor/shark-task-manager/internal/routing"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func loadConfigFromJSON(t *testing.T, body string) *config.Config {
	t.Helper()
	path := filepath.Join(t.TempDir(), ".sharkconfig.json")
	require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
	cfg, err := config.NewManager(path).Load()
	require.NoError(t, err, "Manager.Load must succeed even when routing block is malformed (TD-03)")
	// Remove file after Load to prove (*Config).Routing() performs zero extra disk I/O (REQ-NF-001).
	require.NoError(t, os.Remove(path))
	return cfg
}

func TestTC21a_ConfigRouting_ValidAndAbsent(t *testing.T) {
	var nilCfg *config.Config
	got, err := nilCfg.Routing()
	require.NoError(t, err)
	assert.Nil(t, got)

	absent := loadConfigFromJSON(t, `{"color_enabled": true}`)
	got, err = absent.Routing()
	require.NoError(t, err)
	assert.Nil(t, got)

	emptyObj := loadConfigFromJSON(t, `{"routing": {}}`)
	got, err = emptyObj.Routing()
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Empty(t, got.Classes)
	assert.Empty(t, got.Steps)

	valid := loadConfigFromJSON(t, `{
		"routing": {
			"classes": {
				"balanced": ["codex:fixture-terra", "agy:fixture-neon"]
			},
			"steps": {
				"feature.specification": "agy:fixture-neon",
				"tech-debt.in_progress": "deep"
			}
		}
	}`)
	got, err = valid.Routing()
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, []routing.Route{
		{Launcher: routing.LauncherCodex, Model: "fixture-terra"},
		{Launcher: routing.LauncherAgy, Model: "fixture-neon"},
	}, got.Classes[modelclass.Balanced])
	assert.Equal(t, "agy:fixture-neon", got.Steps["feature.specification"].String())
	assert.Equal(t, modelclass.Deep, got.Steps["tech_debt.in_progress"].Class)
}

func TestTC21a_ConfigRouting_MalformedFailsOnDemandOnly(t *testing.T) {
	max128 := strings.Repeat("a", 128)
	over129 := strings.Repeat("a", 129)

	validMax := loadConfigFromJSON(t, `{"routing":{"classes":{"fast":["claude:`+max128+`"]}}}`)
	got, err := validMax.Routing()
	require.NoError(t, err)
	require.NotNil(t, got)
	require.Len(t, got.Classes[modelclass.Fast], 1)
	assert.Equal(t, max128, got.Classes[modelclass.Fast][0].Model)

	cases := []struct {
		name     string
		jsonBody string
		wantPath string
	}{
		{name: "null_routing", jsonBody: `{"routing": null}`, wantPath: "routing"},
		{name: "extra_member", jsonBody: `{"routing": {"extra": 1}}`, wantPath: "routing.extra"},
		{name: "unknown_class", jsonBody: `{"routing": {"classes": {"turbo": ["claude:opus"]}}}`, wantPath: "routing.classes.turbo"},
		{name: "empty_list", jsonBody: `{"routing": {"classes": {"deep": []}}}`, wantPath: "routing.classes.deep"},
		{name: "nine_routes", jsonBody: `{"routing": {"classes": {"deep": ["claude:1","claude:2","claude:3","claude:4","claude:5","claude:6","claude:7","claude:8","claude:9"]}}}`, wantPath: "routing.classes.deep"},
		{name: "duplicate_route", jsonBody: `{"routing": {"classes": {"deep": ["claude:opus","claude:opus"]}}}`, wantPath: "routing.classes.deep[1]"},
		{name: "model_over_128", jsonBody: `{"routing": {"classes": {"deep": ["claude:` + over129 + `"]}}}`, wantPath: "routing.classes.deep[0]"},
		{name: "model_whitespace", jsonBody: `{"routing": {"classes": {"deep": ["claude:son net"]}}}`, wantPath: "routing.classes.deep[0]"},
		{name: "model_nul", jsonBody: `{"routing": {"classes": {"deep": ["claude:a\u0000b"]}}}`, wantPath: "routing.classes.deep[0]"},
		{name: "model_colon", jsonBody: `{"routing": {"classes": {"deep": ["claude:a:b"]}}}`, wantPath: "routing.classes.deep[0]"},
		{name: "unknown_launcher", jsonBody: `{"routing": {"classes": {"deep": ["claude:opus","badlauncher:x"]}}}`, wantPath: "routing.classes.deep[1]"},
		{name: "bare_launcher", jsonBody: `{"routing": {"classes": {"deep": ["claude"]}}}`, wantPath: "routing.classes.deep[0]"},
		{name: "wrong_class_type", jsonBody: `{"routing": {"classes": {"deep": "claude:opus"}}}`, wantPath: "routing.classes.deep"},
		{name: "bad_step_key_no_dot", jsonBody: `{"routing": {"steps": {"development": "fast"}}}`, wantPath: "routing.steps.development"},
		{name: "bad_step_key_entity", jsonBody: `{"routing": {"steps": {"bad.step": "fast"}}}`, wantPath: "routing.steps.bad.step"},
	}

	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			cfg := loadConfigFromJSON(t, tt.jsonBody)
			_, err := cfg.Routing()
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.wantPath)
		})
	}
}
