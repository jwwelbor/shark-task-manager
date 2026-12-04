package contracts

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/test/researchrig"
)

func TestB119R06ApplyCannotAdoptOrphanResultAtLaterGate(t *testing.T) {
	c := newB119CLI(t, b119RecordingCLI(t), b119LaterGateWorkflow())
	c.seedPreChangeResearch(t, gaterun.PersistenceStatePending)
	dir := c.replayDirectory(t)
	require.NoError(t, os.Remove(filepath.Join(dir, "identity.json")))
	require.NoError(t, os.Remove(filepath.Join(dir, "operation-state.json")))
	c.success(t, "status", "set", researchrig.Key, "specification", "--force", "--reason=fixture advanced")
	b119Write(t, c.dir, "apply.json", b119Result)
	session := c.claim(t, researchrig.Key)
	before, notes := c.history(t), c.matchingGateNotes(t)

	out, stderr, err := c.applyResearch(t, session, "")
	require.Error(t, err, "%s\n%s", out, stderr)
	require.Contains(t, string(out)+stderr, "no durable identity binding")
	require.Contains(t, string(out)+stderr, b119ReplayRun)
	c.requireFeatureStatus(t, "specification")
	require.Equal(t, before, c.history(t))
	require.Equal(t, notes, c.matchingGateNotes(t))
	require.NoFileExists(t, filepath.Join(dir, "identity.json"))
	require.NoFileExists(t, filepath.Join(dir, "operation-state.json"))
	require.Equal(t, b119Result, readB119Artifact(t, dir, "result.json"))
}

func TestB119R07StateAbsentResumeRejectsLegacySourceDrift(t *testing.T) {
	c := newB119CLI(t, b119RecordingCLI(t), b119StructuredFeatureWorkflow())
	c.seedPreChangeResearch(t, gaterun.PersistenceStatePending)
	dir := c.replayDirectory(t)
	require.NoError(t, os.Remove(filepath.Join(dir, "operation-state.json")))
	c.success(t, "status", "set", researchrig.Key, "specification", "--force", "--reason=fixture advanced")
	session := c.claim(t, researchrig.Key)
	before, notes := c.history(t), c.matchingGateNotes(t)

	out, stderr, err := c.resume(t, researchrig.Key, b119ReplayRun, session)
	require.Error(t, err, "%s\n%s", out, stderr)
	require.Contains(t, string(out)+stderr, "resume identity mismatch")
	require.Contains(t, string(out)+stderr, b119ReplayRun)
	c.requireFeatureStatus(t, "specification")
	require.Equal(t, before, c.history(t))
	require.Equal(t, notes, c.matchingGateNotes(t))
	require.NoFileExists(t, filepath.Join(dir, "operation-state.json"))
}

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
