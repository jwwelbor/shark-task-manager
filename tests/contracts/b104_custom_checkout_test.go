package contracts

import (
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/checkout"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/test/researchrig"
	"github.com/stretchr/testify/require"
)

func TestB104_CustomForwardBindsCheckoutForReplay(t *testing.T) {
	binary := b119RecordingCLI(t)
	config := strings.Replace(b119StructuredFeatureWorkflow(), "pass: success", "simple: success", 1)
	config = strings.Replace(config, "pass: specification", "simple: specification", 1)
	c := newB119CLI(t, binary, config)
	payload := strings.Replace(b119Result, `"pass"`, `"simple"`, 1)
	before := c.history(t)
	c.recordWorkers(t, payload, researchrig.InvalidReport, "0")
	h := c.failedWorktreeRun(t, researchrig.Key)
	require.Equal(t, before, c.history(t))
	root, err := gaterun.RunDir(c.dir, h.runID)
	require.NoError(t, err)
	identity, exists, err := gaterun.ReadIdentity(root)
	require.NoError(t, err)
	require.True(t, exists)
	binding, err := checkout.Decode(identity.EvidenceRoot)
	require.NoError(t, err)
	require.NotNil(t, binding)
	require.Equal(t, h.path, binding.Root)
	b119Write(t, h.path, c.report, researchrig.ValidReport)
	c.finishRecovery(t, h, c.claim(t, researchrig.Key), before)
}
