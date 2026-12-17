package contracts

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/test/researchrig"
)

func b119LaterGateWorkflow() string {
	return strings.Replace(b119StructuredFeatureWorkflow(), "action: pause", `action: pause
    result_contract: gate_result_v1
    outcome_roles: {pass: success}
    outcomes: {pass: done}
  done:
    phase: done
    terminal: true`, 1)
}

func TestB119R14UnrelatedDirectApplyAcceptsNonGitWorkdir(t *testing.T) {
	c := newB119CLI(t, b119RecordingCLI(t), b119LaterGateWorkflow())
	c.success(t, "status", "set", researchrig.Key, "specification", "--force", "--reason=fixture advanced")
	b119Write(t, c.dir, "apply.json", b119Result)
	before := c.history(t)
	out, stderr, err := c.applyResearch(t, c.claim(t, researchrig.Key), t.TempDir())
	require.NoError(t, err, "%s\n%s", out, stderr)
	c.requireFeatureStatus(t, "done")
	history := c.history(t)
	require.Len(t, history, len(before)+1)
	require.Equal(t, "specification", history[0].OldStatus)
	require.Equal(t, "done", history[0].NewStatus)
	require.Empty(t, c.launches(t))
}
