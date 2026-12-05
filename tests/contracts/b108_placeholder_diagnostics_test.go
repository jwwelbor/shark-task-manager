package contracts

import (
	"bytes"
	"encoding/json"
	"io"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/cli/commands"
	"github.com/stretchr/testify/require"
)

func TestB108R16AKeyedNextAndPlanKeepPlaceholderDiagnosticsAdvisory(t *testing.T) {
	c := newB119CLIWithStatus(t, b119RecordingCLI(t), b108CascadeWorkflow, "active")
	b108ConfigureNativeTask(t, c)
	const prompt = "shark-data/prompts/task/b108-native-dispatch.md"
	b119Write(t, c.dir, prompt, "Implement <task_id> and report the result.\n")
	for _, command := range []string{"next", "plan"} {
		t.Run(command, func(t *testing.T) {
			out, stderr, err := c.command(t, command, b108TaskKey)
			require.NoError(t, err, "%s\n%s", out, stderr)
			require.Equal(t, "[shark-stats] WARN: "+b108TaskKey+" has 1 unresolved placeholders\n", stderr)
			assertB108UnresolvedPlaceholders(t, out, []string{"<task_id>"})
			require.Equal(t, string(out), string(b108CommandWithRejectingStderr(t, c, command, b108TaskKey)))
		})
	}
	b119Write(t, c.dir, prompt, "Implement the task and report the result.\n")
	for _, command := range []string{"next", "plan"} {
		out, stderr, err := c.command(t, command, b108TaskKey)
		require.NoError(t, err, "%s\n%s", out, stderr)
		require.Empty(t, stderr)
		assertB108UnresolvedPlaceholders(t, out, nil)
	}
}

func assertB108UnresolvedPlaceholders(t *testing.T, out []byte, want []string) {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(out))
	var response commands.NextResponse
	require.NoError(t, dec.Decode(&response), "%s", out)
	require.ErrorIs(t, dec.Decode(new(struct{})), io.EOF)
	require.Equal(t, b108TaskKey, response.EntityKey)
	require.Equal(t, want, response.UnresolvedPlaceholders)
}
