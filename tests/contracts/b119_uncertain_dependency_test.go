package contracts

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/test/researchrig"
	"github.com/stretchr/testify/require"
)

func TestB119CorruptSiblingIdentityRetainsCheckout(t *testing.T) {
	c := newB119CLI(t, b119RecordingCLI(t), b119StructuredFeatureWorkflow())
	const secondKey, secondRun = "E01-F02", "uncertain-sibling"
	c.success(t, "feature", "create", "E01", "Dependent feature", "--status=research", "--file=docs/other/feature.md")
	c.recordWorkers(t, b119Result, researchrig.InvalidReport, "0")
	h := c.failedWorktreeRun(t, researchrig.Key)
	b119Write(t, c.dir, "apply.json", b119Result)
	b119Write(t, h.path, "docs/other/research-report.md", researchrig.InvalidReport)
	session := c.claim(t, secondKey)
	_, _, err := c.command(t, "run", secondKey, "--apply-result=apply.json", "--run-id="+secondRun, "--session="+session, "--workdir="+h.path)
	require.Error(t, err)
	dir, err := gaterun.RunDir(c.dir, secondRun)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "identity.json"), []byte(`{}`), 0600))
	b119Write(t, h.path, c.report, researchrig.ValidReport)
	out, stderr, err := c.resume(t, researchrig.Key, h.runID, c.claim(t, researchrig.Key))
	require.NoError(t, err, "%s\n%s", out, stderr)
	requireTransition(t, out, true)
	require.FileExists(t, filepath.Join(h.path, "docs/other/research-report.md"))
	require.Contains(t, stderr, "keeping checkout")
}
