package contracts

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/jwwelbor/shark-task-manager/internal/test/researchrig"
)

const b119NestedProject = "sub/project"

func TestB119O2NestedCheckoutFlagsLaunchInCorrespondingProject(t *testing.T) {
	binary := b119RecordingCLI(t)
	for _, flag := range []string{"workdir", "worktree"} {
		t.Run(flag, func(t *testing.T) {
			t.Run("worker_valid_parent_invalid", func(t *testing.T) {
				checkB119NestedLaunch(t, binary, flag, researchrig.ValidReport, researchrig.InvalidReport, true)
			})
			t.Run("worker_invalid_parent_valid", func(t *testing.T) {
				checkB119NestedLaunch(t, binary, flag, researchrig.InvalidReport, researchrig.ValidReport, false)
			})
		})
	}
}

func checkB119NestedLaunch(t *testing.T, binary, flag, workerReport, parentReport string, advances bool) {
	t.Helper()
	repo, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	config := strings.Replace(b119FeatureWorkflow, "%s", "provider: codex\n", 1)
	c := newB119CLIAt(t, binary, config, repo, b119NestedProject, "research")
	c.recordWorkers(t, "RECOMMENDED OUTCOME: pass", workerReport, "0")
	t.Setenv("B119_RECORD_REPO", "yes")
	b119Write(t, c.dir, c.report, parentReport)
	before := c.history(t)

	arg := "--worktree"
	var selectedRepo string
	if flag == "workdir" {
		selectedRepo = filepath.Join(t.TempDir(), "linked")
		researchrig.Git(t, repo, "worktree", "add", "--detach", selectedRepo, "HEAD")
		arg = "--workdir=" + filepath.Join(selectedRepo, b119NestedProject)
	}
	out, stderr, err := c.command(t, "run", researchrig.Key, arg)
	require.NoError(t, err, "%s\n%s", out, stderr)
	require.Equal(t, []string{"codex"}, c.launches(t))
	data, err := os.ReadFile(filepath.Join(c.recorder, "repo"))
	require.NoError(t, err)
	workerRepo := strings.TrimSpace(string(data))
	require.NotEqual(t, repo, workerRepo)
	if selectedRepo != "" {
		require.Equal(t, selectedRepo, workerRepo)
	}
	require.Equal(t, filepath.Join(workerRepo, b119NestedProject), c.launchCWD(t))

	var result runner.RunResult
	require.NoError(t, json.Unmarshal(out, &result), "%s", out)
	requireB119NestedTransition(t, c, result, before, advances)
}

func requireB119NestedTransition(t *testing.T, c b119CLI, result runner.RunResult, before []b119HistoryRow, advances bool) {
	t.Helper()
	if !advances {
		require.Equal(t, "failed", result.Outcome)
		require.Contains(t, result.Error, "cannot advance feature "+researchrig.Key+" from research")
		c.requireFeatureStatus(t, "research")
		require.Equal(t, before, c.history(t))
		return
	}
	c.requireFeatureStatus(t, "specification")
	after := c.history(t)
	require.Len(t, after, len(before)+1)
	require.Equal(t, "research", after[0].OldStatus)
	require.Equal(t, "specification", after[0].NewStatus)
}

func TestB119O7NextRefusesNonBugKeyedWorkdir(t *testing.T) {
	config := strings.Replace(b119FeatureWorkflow, "%s", "provider: codex\n", 1)
	c := newB119CLI(t, b119RecordingCLI(t), config)
	c.recordWorkers(t, "RECOMMENDED OUTCOME: pass", researchrig.ValidReport, "0")
	before := c.history(t)
	out, stderr, err := c.command(t, "next", researchrig.Key, "--workdir="+c.dir)
	require.Error(t, err, "%s", out)
	require.Contains(t, string(out)+stderr, "--workdir is only supported for bug dispatch")
	require.Empty(t, c.launches(t))
	c.requireFeatureStatus(t, "research")
	require.Equal(t, before, c.history(t))
}
