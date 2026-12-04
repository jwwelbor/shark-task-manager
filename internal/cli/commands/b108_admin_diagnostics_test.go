package commands

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/sharkdata"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"
)

func TestB108InstallConfigFailureRemainsAdvisory(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	t.Chdir(root)
	setJSONMode(t, true)
	configPath := filepath.Join(root, ".sharkconfig.json")
	require.NoError(t, os.Mkdir(configPath, 0700))
	dataRoot := filepath.Join(root, "shark-data")
	const embeddedPath = "workflow/task.yaml"
	fixture, err := sharkdata.ReadEmbedded(embeddedPath)
	require.NoError(t, err)
	install := func() error { return runSharkInstallData(&cobra.Command{}, nil) }

	out, stderr, err := b108CaptureRun(t, install)
	require.NoError(t, err, "%s", stderr)
	assertB108InstallOutput(t, out, dataRoot, "extracted")
	_, _, configErr := ensureWorkflowConfigField(root, defaultWorkflowConfigDir)
	require.Error(t, configErr)
	require.Equal(t, "warning: failed to update .sharkconfig.json: "+configErr.Error()+"\n", stderr)

	out = b108CaptureWithRejectingStderr(t, install)
	assertB108InstallOutput(t, out, dataRoot, "already_exists")
	require.DirExists(t, configPath)
	files, err := os.ReadDir(configPath)
	require.NoError(t, err)
	require.Empty(t, files)
	actual, err := os.ReadFile(filepath.Join(dataRoot, embeddedPath))
	require.NoError(t, err)
	require.Equal(t, fixture, actual)
	setJSONMode(t, false)
	out, stderr, err = b108CaptureRun(t, install)
	require.NoError(t, err)
	require.Equal(t, "Content bundle already exists at "+dataRoot+". Run 'shark admin upgrade' to refresh.\n", out)
	require.Equal(t, "warning: failed to update .sharkconfig.json: "+configErr.Error()+"\n", stderr)
}

func assertB108InstallOutput(t *testing.T, stdout, path, status string) {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(stdout))
	var got map[string]any
	require.NoError(t, dec.Decode(&got))
	require.ErrorIs(t, dec.Decode(new(struct{})), io.EOF)
	require.Equal(t, map[string]any{"status": status, "path": path, "config_updated": false, "migrated_from": ""}, got)
}

func TestB108UpgradeStatusFailureRemainsAdvisory(t *testing.T) {
	for _, dryRun := range []bool{true, false} {
		name := "upgrade"
		if dryRun {
			name = "dry-run"
		}
		t.Run(name, func(t *testing.T) { verifyB108UpgradeStatusFailure(t, dryRun) })
	}
}

func verifyB108UpgradeStatusFailure(t *testing.T, dryRun bool) {
	t.Helper()
	_, dataRoot := setupUpgradeFixtureRoot(t)
	setJSONMode(t, true)
	withUpgradeDryRun(t, dryRun)
	overrides := filepath.Join(dataRoot, "overrides")
	require.NoError(t, os.Remove(overrides))
	require.NoError(t, os.Symlink("overrides", overrides))
	file := filepath.Join(dataRoot, upgradeCurrentFixturePath)
	before := []byte("fixture canonical file before upgrade\n")
	require.NoError(t, os.WriteFile(file, before, 0600))
	canonical, err := sharkdata.ReadEmbedded(upgradeCurrentFixturePath)
	require.NoError(t, err)
	status, err := sharkdata.UpgradeAt(dataRoot, true)
	require.NoError(t, err)
	_, reportErr := sharkdata.OverrideStatusAt(dataRoot)
	require.Error(t, reportErr)
	upgrade := func() error { return runSharkUpgrade(&cobra.Command{}, nil) }

	out, stderr, err := b108CaptureRun(t, upgrade)
	require.NoError(t, err)
	require.Equal(t, "warning: shark admin upgrade: failed to compute overrides status: "+reportErr.Error()+"\n", stderr)
	assertB108UpgradeOutput(t, out, dryRun, status)
	got, err := os.ReadFile(file)
	require.NoError(t, err)
	if dryRun {
		require.Equal(t, before, got)
	} else {
		require.Equal(t, canonical, got)
		require.NoError(t, os.WriteFile(file, before, 0600))
	}
	broken := b108CaptureWithRejectingStderr(t, upgrade)
	require.Equal(t, out, broken)
	target, err := os.Readlink(overrides)
	require.NoError(t, err)
	require.Equal(t, "overrides", target)
}

func assertB108UpgradeOutput(t *testing.T, stdout string, dryRun bool, summary *sharkdata.DiffSummary) {
	t.Helper()
	parse := json.NewDecoder(strings.NewReader(stdout))
	var got map[string]json.RawMessage
	require.NoError(t, parse.Decode(&got))
	require.ErrorIs(t, parse.Decode(new(struct{})), io.EOF)
	want := map[string]any{
		"dry_run": dryRun, "added": summary.Added, "updated": summary.Updated, "unchanged": summary.Unchanged,
		"skipped_overrides": summary.SkippedOverrides,
		"overrides":         map[string]int{"current": 0, "upstream_changed": 0, "baseline_unknown": 0, "identical_redundant": 0, "orphaned": 0},
	}
	require.Len(t, got, len(want))
	for key, value := range want {
		encoded, err := json.Marshal(value)
		require.NoError(t, err)
		require.JSONEq(t, string(encoded), string(got[key]), "%s", key)
	}
}

func b108CaptureWithRejectingStderr(t *testing.T, run func() error) string {
	t.Helper()
	oldStderr := os.Stderr
	os.Stderr = rejectingFile(t)
	defer func() { os.Stderr = oldStderr }()
	return captureStdout(t, func() { require.NoError(t, run()) })
}
