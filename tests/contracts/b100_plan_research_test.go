package contracts

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/test/researchrig"
	"github.com/stretchr/testify/require"
)

func TestB100PlanResearchEvidenceReadOnly(t *testing.T) {
	config := fmt.Sprintf(b119ParkedWorkflow, "advance_status", "", "pause", "")
	config = strings.ReplaceAll(config, "    agent: researcher\n", "")
	c := newB119CLIWithStatus(t, b119RecordingCLI(t), config, "discovery")
	before := c.history(t)
	out, stderr, err := c.command(t, "plan", researchrig.Key)
	require.Error(t, err, "%s %s", out, stderr)
	require.Contains(t, string(out)+stderr, "cannot advance feature "+researchrig.Key+" from research")
	c.requireFeatureStatus(t, "discovery")
	require.Equal(t, before, c.history(t))
	b119Write(t, c.dir, c.report, researchrig.ValidReport)
	out, stderr, err = c.command(t, "plan", researchrig.Key)
	require.NoError(t, err, "%s %s", out, stderr)
	var result map[string]any
	require.NoError(t, json.Unmarshal(out, &result), string(out))
	require.Equal(t, "design", result["status"])
	c.requireFeatureStatus(t, "discovery")
	require.Equal(t, before, c.history(t))
}
