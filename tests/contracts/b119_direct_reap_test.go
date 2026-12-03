package contracts

import (
	"path/filepath"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/test/researchrig"
	"github.com/stretchr/testify/require"
)

func TestB119DirectApplyReapsLastDependent(t *testing.T) {
	c := newB119CLI(t, b119RecordingCLI(t), b119StructuredFeatureWorkflow())
	c.recordWorkers(t, b119Result, researchrig.InvalidReport, "0")
	h := c.failedWorktreeRun(t, researchrig.Key)
	b119Write(t, h.path, c.report, researchrig.ValidReport)
	b119Write(t, c.dir, "apply.json", b119Result)
	session := c.claim(t, researchrig.Key)
	out, stderr, err := c.command(t, "run", researchrig.Key, "--apply-result=apply.json", "--run-id="+h.runID, "--session="+session)
	require.NoError(t, err, "%s\n%s", out, stderr)
	requireTransition(t, out, true)
	require.NoDirExists(t, filepath.Clean(h.path))
	require.Equal(t, []string{"codex"}, c.launches(t))
}
