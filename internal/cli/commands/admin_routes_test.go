package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/config"
	configworkflow "github.com/jwwelbor/shark-task-manager/internal/config/workflow"
	"github.com/jwwelbor/shark-task-manager/internal/db"
	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/jwwelbor/shark-task-manager/internal/testcapture"
	"github.com/pterm/pterm"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubPreflightDispatcher struct {
	name         string
	preflightErr error
}

func (s *stubPreflightDispatcher) Dispatch(_ context.Context, _ runner.DispatchInput) (*runner.DispatchResult, error) {
	return nil, errors.New("not called in admin routes")
}

func (s *stubPreflightDispatcher) Name() string { return s.name }

func (s *stubPreflightDispatcher) BuildCommand(_ runner.DispatchInput) (string, error) {
	return s.name, nil
}

func (s *stubPreflightDispatcher) Preflight(_ runner.DispatchInput) error {
	return s.preflightErr
}

func runAdminRoutesForTest(
	t *testing.T,
	rawJSON string,
	multiWF *configworkflow.MultiLevelWorkflow,
	dispatchers map[string]runner.AgentDispatcher,
	jsonMode bool,
) (string, error) {
	t.Helper()
	cfg := loadTestRoutingConfig(t, rawJSON)
	origLoadCfg := adminRoutesLoadConfig
	origLoadWF := adminRoutesLoadWorkflows
	origDispatchers := adminRoutesDispatchers
	origJSON := cli.GlobalConfig.JSON
	adminRoutesLoadConfig = func() (*config.Config, error) { return cfg, nil }
	adminRoutesLoadWorkflows = func() (*configworkflow.MultiLevelWorkflow, error) { return multiWF, nil }
	adminRoutesDispatchers = func() map[string]runner.AgentDispatcher { return dispatchers }
	cli.GlobalConfig.JSON = jsonMode
	t.Cleanup(func() {
		adminRoutesLoadConfig = origLoadCfg
		adminRoutesLoadWorkflows = origLoadWF
		adminRoutesDispatchers = origDispatchers
		cli.GlobalConfig.JSON = origJSON
	})

	cmd := newAdminRoutesCommand()
	cmd.SilenceErrors = true
	cmd.SilenceUsage = true
	var runErr error
	if !jsonMode {
		var ptermBuf bytes.Buffer
		pterm.SetDefaultOutput(&ptermBuf)
		defer pterm.SetDefaultOutput(os.Stdout)
		runErr = cmd.Execute()
		return ptermBuf.String(), runErr
	}
	out := capturingOutput(func() {
		runErr = cmd.Execute()
	})
	return out, runErr
}

func canonicalWorkflowFixture(t *testing.T) *configworkflow.MultiLevelWorkflow {
	t.Helper()
	mw := config.LoadMultiLevelWorkflowOrDefault(filepath.Join(t.TempDir(), "nonexistent.json"))
	// Populate concrete level pointers from defaults so tests can inspect/override steps.
	mw.Epic = mw.GetWorkflowForLevel("epic")
	mw.Feature = mw.GetWorkflowForLevel("feature")
	mw.Task = mw.GetWorkflowForLevel("task")
	mw.Sprint = mw.GetWorkflowForLevel("sprint")
	mw.Bug = mw.GetWorkflowForLevel("bug")
	mw.Change = mw.GetWorkflowForLevel("change")
	mw.TechDebt = mw.GetWorkflowForLevel("tech_debt")
	mw.Question = mw.GetWorkflowForLevel("question")
	return mw
}

func allAvailableDispatchers() map[string]runner.AgentDispatcher {
	claude := &stubPreflightDispatcher{name: "claude"}
	codex := &stubPreflightDispatcher{name: "codex"}
	agy := &stubPreflightDispatcher{name: "agy"}
	return map[string]runner.AgentDispatcher{
		"": claude, "anthropic": claude, "claude": claude,
		"codex": codex, "openai": codex, "agy": agy,
	}
}

// TestTC04a_ThreeSurfaceParity verifies TC-04a (AC-04):
// shark next --json, shark run --dry-run (via real runInvocation.prepare and
// controllerDeps/launch stderr route line), and shark admin routes --json
// agree on route, model_class, and route_source against the same fixture.
func TestTC04a_ThreeSurfaceParity(t *testing.T) {
	root := setupTC04aThreeSurfaceFixture(t)
	assertTC04aNextSurface(t)
	assertTC04aRunDryRunSurface(t, root)
	assertTC04aAdminRoutesSurface(t)
}

func setupTC04aThreeSurfaceFixture(t *testing.T) string {
	t.Helper()
	fakeBin := t.TempDir()
	for _, bin := range []string{"codex", "claude"} {
		writeTC04aStubBinary(t, fakeBin, bin)
	}
	t.Setenv("PATH", fakeBin+string(os.PathListSeparator)+os.Getenv("PATH"))

	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	cfgPath := filepath.Join(root, ".sharkconfig.json")
	cfgBody := `{"color_enabled":false,"interactive_mode":false,"database":{"backend":"local","url":"tc04a.db"},"routing":{"classes":{"deep":["codex:fixture-sol","claude:opus"]}}}`
	require.NoError(t, os.WriteFile(cfgPath, []byte(cfgBody), 0o600))

	dbPath := filepath.Join(root, "tc04a.db")
	seedTC04aFeatureDB(t, dbPath)

	oldCfg := *cli.GlobalConfig
	origDryRun, origOnce := runDryRun, runOnce
	t.Cleanup(func() {
		cli.ResetServices()
		cli.ResetWorkflowService()
		cli.ResetDB()
		config.ClearWorkflowCache()
		resetB036TemplateState()
		*cli.GlobalConfig = oldCfg
		runDryRun, runOnce = origDryRun, origOnce
	})

	t.Chdir(root)
	cli.ResetServices()
	cli.ResetWorkflowService()
	cli.ResetDB()
	config.ClearWorkflowCache()
	resetB036TemplateState()
	cli.GlobalConfig.DBPath = dbPath
	cli.GlobalConfig.ConfigFile = cfgPath
	cli.GlobalConfig.JSON = true
	return root
}

func writeTC04aStubBinary(t *testing.T, dir, name string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name+".exe"), nil, 0o600))
		return
	}
	require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\nexit 97\n"), 0o700))
}

func seedTC04aFeatureDB(t *testing.T, dbPath string) {
	t.Helper()
	sqlDB, err := db.InitImmediateDB(dbPath)
	require.NoError(t, err)
	defer func() { _ = sqlDB.Close() }()
	ctx := context.Background()
	res, err := sqlDB.ExecContext(ctx, `INSERT INTO epics (key, title, status, priority) VALUES ('E07', 'Enhancements', 'active', 'medium')`)
	require.NoError(t, err)
	epicID, err := res.LastInsertId()
	require.NoError(t, err)
	_, err = sqlDB.ExecContext(ctx, `INSERT INTO features (epic_id, key, title, slug, status) VALUES (?, 'E07-F46', 'Routing', 'routing', 'specification')`, epicID)
	require.NoError(t, err)
}

func assertTC04aNextSurface(t *testing.T) {
	t.Helper()
	cli.GlobalConfig.JSON = true
	cmd := newNextCommand()
	cmd.SilenceErrors, cmd.SilenceUsage = true, true
	cmd.SetArgs([]string{"E07-F46"})
	var runErr error
	nextOut := capturingOutput(func() { runErr = cmd.Execute() })
	require.NoError(t, runErr)
	nextMap := decodeNextMap(t, nextOut)
	assert.Equal(t, "codex:fixture-sol", nextMap["route"])
	assert.Equal(t, "codex", nextMap["launcher"])
	assert.Equal(t, "openai", nextMap["provider"])
	assert.Equal(t, "fixture-sol", nextMap["model"])
	assert.Equal(t, "deep", nextMap["model_class"])
	assert.Equal(t, "workflow_step", nextMap["route_source"])
	assert.Equal(t, []any{"claude:opus"}, nextMap["fallback_routes"])
}

func assertTC04aRunDryRunSurface(t *testing.T, root string) {
	t.Helper()
	cli.GlobalConfig.JSON = true
	runDryRun, runOnce = true, true

	inv := &runInvocation{
		args:       []string{"E07-F46"},
		runID:      generateRunID(),
		entityType: "feature",
		key:        "E07-F46",
		project:    root,
	}
	ctx := context.Background()
	paused, err := inv.prepare(ctx)
	require.NoError(t, err)
	require.False(t, paused)
	assert.Nil(t, inv.lease, "dry-run must not acquire a claim")

	runStdout, runStderr, runErr, capErr := captureCommandStreams(testcapture.NewDrainingPipe, func() error {
		return inv.launch(ctx)
	})
	require.NoError(t, capErr)
	require.NoError(t, runErr)
	assertSingleStderrRouteLine(t, runStderr, "codex:fixture-sol", "deep", "workflow_step")

	dec := json.NewDecoder(strings.NewReader(runStdout))
	var parsedRun runner.RunResult
	require.NoError(t, dec.Decode(&parsedRun))
	assert.Equal(t, "E07-F46", parsedRun.EntityKey)
	var extra json.RawMessage
	assert.Equal(t, io.EOF, dec.Decode(&extra), "stdout must contain only one RunResult")
}

func assertSingleStderrRouteLine(t *testing.T, stderr, route, modelClass, source string) {
	t.Helper()
	want := "route: " + route + " class=" + modelClass + " source=" + source
	for _, line := range strings.Split(stderr, "\n") {
		if strings.Contains(line, want) {
			return
		}
	}
	t.Fatalf("expected one stderr line containing %q, got:\n%s", want, stderr)
}

func assertTC04aAdminRoutesSurface(t *testing.T) {
	t.Helper()
	cli.GlobalConfig.JSON = true
	cmd := newAdminRoutesCommand()
	cmd.SilenceErrors, cmd.SilenceUsage = true, true
	var runErr error
	adminJSON := capturingOutput(func() { runErr = cmd.Execute() })
	require.NoError(t, runErr)

	var entries []AdminRouteEntry
	require.NoError(t, json.Unmarshal([]byte(adminJSON), &entries))
	entry := findAdminRouteEntry(t, entries, "feature.specification")
	assert.Equal(t, "codex:fixture-sol", entry.Route)
	assert.Equal(t, "deep", entry.Class)
	assert.Equal(t, "workflow_step", entry.RouteSource)
	assert.Equal(t, []string{"codex:fixture-sol", "claude:opus"}, entry.Candidates)
	assert.Empty(t, entry.MissingCLI)
	assert.Empty(t, entry.Error)

	cli.GlobalConfig.JSON = false
	var ptermBuf bytes.Buffer
	pterm.SetDefaultOutput(&ptermBuf)
	defer pterm.SetDefaultOutput(os.Stdout)
	tableCmd := newAdminRoutesCommand()
	tableCmd.SilenceErrors, tableCmd.SilenceUsage = true, true
	require.NoError(t, tableCmd.Execute())
	assert.Contains(t, ptermBuf.String(), "feature.specification")
	assert.Contains(t, ptermBuf.String(), "codex:fixture-sol")
}

func findAdminRouteEntry(t *testing.T, entries []AdminRouteEntry, step string) AdminRouteEntry {
	t.Helper()
	for _, e := range entries {
		if e.Step == step {
			return e
		}
	}
	t.Fatalf("admin routes output missing step %q", step)
	return AdminRouteEntry{}
}

// TestTC04b_AdminRoutesMissingCLIMatrix verifies TC-04b (REQ-F-010, REQ-F-012):
// admin routes skips missing CLIs when another is usable, and reports candidate 1
// plus missing_cli without failing when all CLIs are absent.
func TestTC04b_AdminRoutesMissingCLIMatrix(t *testing.T) {
	rawCfg := `{"routing":{"classes":{"deep":["codex:fixture-sol","agy:fixture-neon"]}}}`
	multiWF := canonicalWorkflowFixture(t)
	meta := multiWF.Feature.StatusMetadata["specification"]
	meta.OrchestratorAction = &config.OrchestratorAction{
		Action: config.ActionSpawnAgent, AgentType: "architect", Class: "deep",
	}
	multiWF.Feature.StatusMetadata["specification"] = meta

	t.Run("partial_missing_picks_agy", func(t *testing.T) {
		dispatchers := allAvailableDispatchers()
		dispatchers["codex"] = &stubPreflightDispatcher{name: "codex", preflightErr: errors.New("codex missing")}
		dispatchers["openai"] = dispatchers["codex"]
		out, err := runAdminRoutesForTest(t, rawCfg, multiWF, dispatchers, true)
		require.NoError(t, err)
		var entries []AdminRouteEntry
		require.NoError(t, json.Unmarshal([]byte(out), &entries))
		e := findAdminRouteEntry(t, entries, "feature.specification")
		assert.Equal(t, "agy:fixture-neon", e.Route)
		assert.Equal(t, []string{"codex:fixture-sol"}, e.MissingCLI)
	})

	t.Run("all_missing_returns_first_candidate_without_error", func(t *testing.T) {
		dispatchers := allAvailableDispatchers()
		dispatchers["codex"] = &stubPreflightDispatcher{name: "codex", preflightErr: errors.New("codex missing")}
		dispatchers["openai"] = dispatchers["codex"]
		dispatchers["agy"] = &stubPreflightDispatcher{name: "agy", preflightErr: errors.New("agy missing")}
		out, err := runAdminRoutesForTest(t, rawCfg, multiWF, dispatchers, true)
		require.NoError(t, err)
		var entries []AdminRouteEntry
		require.NoError(t, json.Unmarshal([]byte(out), &entries))
		e := findAdminRouteEntry(t, entries, "feature.specification")
		assert.Equal(t, "codex:fixture-sol", e.Route)
		assert.Equal(t, []string{"codex:fixture-sol", "agy:fixture-neon"}, e.MissingCLI)
	})
}

// TestTC04c_AdminRoutesRejectsUnknownRoutingStepKey verifies TC-04c (REQ-F-008):
// shark admin routes reports unknown routing.steps keys with non-empty error
// and exits non-zero.
func TestTC04c_AdminRoutesRejectsUnknownRoutingStepKey(t *testing.T) {
	rawCfg := `{"routing":{"steps":{"task.nonexistent_step":"fast","task.development":"balanced"}}}`
	multiWF := canonicalWorkflowFixture(t)
	out, err := runAdminRoutesForTest(t, rawCfg, multiWF, allAvailableDispatchers(), true)
	require.Error(t, err, "shark admin routes must exit non-zero on unknown routing.steps key")

	var entries []AdminRouteEntry
	require.NoError(t, json.Unmarshal([]byte(out), &entries))
	e := findAdminRouteEntry(t, entries, "task.nonexistent_step")
	assert.Contains(t, e.Error, "task.nonexistent_step")
}

// TestTC21b_AdminRoutesFailsOnMalformedRoutingConfig verifies TC-21b (REQ-F-007):
// shark admin routes fails naming the offending JSON path.
func TestTC21b_AdminRoutesFailsOnMalformedRoutingConfig(t *testing.T) {
	badCfg := `{"routing":{"classes":{"deep":["claude:opus","badlauncher:x"]}}}`
	_, err := runAdminRoutesForTest(t, badCfg, canonicalWorkflowFixture(t), allAvailableDispatchers(), true)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "routing.classes.deep[1]")
}

// TestAdminCmd_RegistersRoutesSubcommand ensures production adminCmd exposes routes.
func TestAdminCmd_RegistersRoutesSubcommand(t *testing.T) {
	found := false
	for _, sub := range adminCmd.Commands() {
		if sub.Name() == "routes" {
			found = true
			break
		}
	}
	assert.True(t, found, "adminCmd must register routes subcommand")
	assert.Contains(t, adminCmd.Long, "routes")
}

// Verify admin routes does not need or open a database (read-only guarantee).
func TestAdminRoutes_RequiresNoDatabase(t *testing.T) {
	origDB := cli.GlobalConfig.DBPath
	cli.GlobalConfig.DBPath = filepath.Join(t.TempDir(), "does-not-exist", "blocked.db")
	t.Cleanup(func() { cli.GlobalConfig.DBPath = origDB })

	out, err := runAdminRoutesForTest(t, `{}`, canonicalWorkflowFixture(t), allAvailableDispatchers(), true)
	require.NoError(t, err)
	assert.NotEmpty(t, out)
	_, statErr := os.Stat(cli.GlobalConfig.DBPath)
	assert.True(t, os.IsNotExist(statErr), "shark admin routes must not create or touch a DB file")
}

// TestAdminRoutes_ReportsPhase2IndependentOf verifies REQ-F-012 and REQ-F-022:
// shark admin routes --json and table output surface independent_of for all 7
// canonical review steps and [] for non-review steps.
func TestAdminRoutes_ReportsPhase2IndependentOf(t *testing.T) {
	multiWF := canonicalWorkflowFixture(t)
	jsonOut, err := runAdminRoutesForTest(t, `{}`, multiWF, allAvailableDispatchers(), true)
	require.NoError(t, err)

	var entries []AdminRouteEntry
	require.NoError(t, json.Unmarshal([]byte(jsonOut), &entries))

	want := map[string][]string{
		"feature.task_review":     {"feature.test_planning", "feature.task_generation"},
		"feature.code_review":     {"task.development"},
		"feature.approval":        {"task.development"},
		"bug.code_review":         {"bug.development"},
		"change.code_review":      {"change.development"},
		"epic.feature_review":     {"epic.decomposition"},
		"epic.integration_review": {"task.development"},
	}
	for step, expected := range want {
		e := findAdminRouteEntry(t, entries, step)
		assert.Equal(t, expected, e.IndependentOf, "step %s independent_of mismatch", step)
	}
	dev := findAdminRouteEntry(t, entries, "task.development")
	assert.NotNil(t, dev.IndependentOf)
	assert.Empty(t, dev.IndependentOf)

	tableOut, err := runAdminRoutesForTest(t, `{}`, multiWF, allAvailableDispatchers(), false)
	require.NoError(t, err)
	assert.Contains(t, tableOut, "INDEPENDENT OF")
	assert.Contains(t, tableOut, "task.development")
}

// TestTC21b_AdminRoutesConfigLoadErrorsAndMissingFileDefaults verifies F1 (config-load):
// admin routes propagates invalid JSON and unreadable config errors while
// preserving shipped defaults when the config file does not exist.
func TestTC21b_AdminRoutesConfigLoadErrorsAndMissingFileDefaults(t *testing.T) {
	corruptPath := filepath.Join(t.TempDir(), "corrupt.json")
	require.NoError(t, os.WriteFile(corruptPath, []byte(`{"routing":`), 0o600))
	unreadablePath := t.TempDir()
	missingPath := filepath.Join(t.TempDir(), "missing.json")
	multiWF := canonicalWorkflowFixture(t)

	for _, tc := range []struct {
		name    string
		path    string
		wantErr bool
	}{
		{name: "invalid_json_fails", path: corruptPath, wantErr: true},
		{name: "unreadable_config_fails", path: unreadablePath, wantErr: true},
		{name: "missing_file_uses_shipped_defaults", path: missingPath, wantErr: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			origCfg, origLoadWF, origDisp, origJSON := cli.GlobalConfig.ConfigFile, adminRoutesLoadWorkflows, adminRoutesDispatchers, cli.GlobalConfig.JSON
			cli.GlobalConfig.ConfigFile = tc.path
			adminRoutesLoadWorkflows = func() (*configworkflow.MultiLevelWorkflow, error) { return multiWF, nil }
			adminRoutesDispatchers = allAvailableDispatchers
			cli.GlobalConfig.JSON = true
			t.Cleanup(func() {
				cli.GlobalConfig.ConfigFile, adminRoutesLoadWorkflows, adminRoutesDispatchers, cli.GlobalConfig.JSON = origCfg, origLoadWF, origDisp, origJSON
			})

			cmd := newAdminRoutesCommand()
			cmd.SilenceErrors, cmd.SilenceUsage = true, true
			var runErr error
			out := capturingOutput(func() { runErr = cmd.Execute() })
			if tc.wantErr {
				require.Error(t, runErr)
				assert.Contains(t, runErr.Error(), "load config")
				return
			}
			require.NoError(t, runErr)
			var entries []AdminRouteEntry
			require.NoError(t, json.Unmarshal([]byte(out), &entries))
			assert.Equal(t, "claude:opus", findAdminRouteEntry(t, entries, "feature.specification").Route)
		})
	}
}
