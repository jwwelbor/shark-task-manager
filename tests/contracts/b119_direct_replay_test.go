package contracts

import (
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/test/researchrig"
	"github.com/stretchr/testify/require"
)

func TestB119CompletedDirectApplyReplayNeedsNoCheckout(t *testing.T) {
	c := newB119CLI(t, b119RecordingCLI(t), b119StructuredFeatureWorkflow())
	c.recordWorkers(t, b119Result, researchrig.InvalidReport, "0")
	h := c.failedWorktreeRun(t, researchrig.Key)
	b119Write(t, h.path, c.report, researchrig.ValidReport)
	b119Write(t, c.dir, "apply.json", b119Result)
	session := c.claim(t, researchrig.Key)
	args := []string{"run", researchrig.Key, "--apply-result=apply.json", "--run-id=" + h.runID, "--session=" + session}
	out, stderr, err := c.command(t, args...)
	require.NoError(t, err, "%s\n%s", out, stderr)
	require.NoDirExists(t, h.path)
	history := c.history(t)
	args = append(args, "--workdir="+h.path)
	out, stderr, err = c.command(t, args...)
	require.NoError(t, err, "%s\n%s", out, stderr)
	require.Equal(t, history, c.history(t))
	args[len(args)-1] = "--workdir=" + c.dir
	out, stderr, err = c.command(t, args...)
	require.Error(t, err, "%s\n%s", out, stderr)
	require.Equal(t, history, c.history(t))
}
