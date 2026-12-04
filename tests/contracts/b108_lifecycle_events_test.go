package contracts

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestB108R14_04RunLifecycleUsesDryRunFlagAndCanBeDisabled(t *testing.T) {
	binary := b119RecordingCLI(t)
	t.Setenv("SHARK_OTEL_ENABLED", "")
	c := newB119CLIWithStatus(t, binary, b108CascadeWorkflow, "active")
	b108ConfigureNativeTask(t, c)

	out, stderr, err := c.command(t, "run", b108TaskKey, "--dry-run")
	require.NoError(t, err, "%s\n%s", out, stderr)
	start := b108FindEvent(t, stderr, "run.start", b108TaskKey)
	end := b108FindEvent(t, stderr, "run.end", b108TaskKey)
	require.NotEmpty(t, start["run_id"])
	require.Equal(t, start["run_id"], end["run_id"])
	require.Equal(t, "INFO", start["level"])
	require.Equal(t, "INFO", end["level"])
	require.Equal(t, "task", start["entity_type"])
	require.Equal(t, true, start["dry_run"])
	require.Equal(t, false, start["worktree"])
	require.Equal(t, "", start["worktree_path"])
	require.Empty(t, c.launches(t))

	b119Write(t, c.dir, ".sharkconfig.json", `{"workflow_config":"shark-data/workflow","observability":{"enabled":false}}`)
	out, stderr, err = c.command(t, "run", b108TaskKey, "--dry-run")
	require.NoError(t, err, "%s\n%s", out, stderr)
	require.NotContains(t, stderr, `"msg":"run.start"`)
	require.NotContains(t, stderr, `"msg":"run.end"`)
	require.Empty(t, c.launches(t))
}
