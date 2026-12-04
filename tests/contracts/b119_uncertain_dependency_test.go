package contracts

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/checkout"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/test/researchrig"
	"github.com/stretchr/testify/require"
)

func TestB119SiblingIdentityWithConflictingCheckoutBindingRetainsCheckout(t *testing.T) {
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
	identityPath := filepath.Join(dir, "identity.json")
	identityBytes, err := os.ReadFile(identityPath)
	require.NoError(t, err)
	var identity gaterun.RunIdentity
	require.NoError(t, json.Unmarshal(identityBytes, &identity))
	require.NotEmpty(t, identity.OperationDigest)
	originalDigest := identity.OperationDigest
	competingBinding, err := checkout.Bind(context.Background(), c.dir)
	require.NoError(t, err)
	identity.EvidenceRoot, err = competingBinding.Encode()
	require.NoError(t, err)
	identityBytes, err = identity.Marshal()
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(identityPath, identityBytes, 0600))
	b119Write(t, h.path, c.report, researchrig.ValidReport)
	launchesBefore := c.launches(t)
	historyBefore := c.history(t)
	siblingHistoryBefore := c.historyFor(t, secondKey)
	out, stderr, err := c.resume(t, researchrig.Key, h.runID, c.claim(t, researchrig.Key))
	require.NoError(t, err, "%s\n%s", out, stderr)
	requireTransition(t, out, true)
	require.FileExists(t, filepath.Join(h.path, "docs/other/research-report.md"))
	require.Contains(t, stderr, "keeping checkout")
	require.Equal(t, launchesBefore, c.launches(t), "uncertain sibling must not be relaunched")
	require.NotEqual(t, historyBefore, c.history(t), "the resumed dependency should record its single transition")
	require.Equal(t, siblingHistoryBefore, c.historyFor(t, secondKey), "the uncertain sibling must not receive a transition")
	var after gaterun.RunIdentity
	identityBytes, err = os.ReadFile(identityPath)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(identityBytes, &after))
	require.Equal(t, originalDigest, after.OperationDigest, "the sibling operation digest must remain unchanged")
	require.Equal(t, identity.EvidenceRoot, after.EvidenceRoot, "reaping must not rewrite uncertain sibling provenance")
}
