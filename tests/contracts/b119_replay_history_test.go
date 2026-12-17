package contracts

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/test/researchrig"
)

const b119ReplayRun = "b119-replay-history"

func (c b119CLI) applyResearch(t *testing.T, session, workdir string) ([]byte, string, error) {
	t.Helper()
	args := []string{"run", researchrig.Key, "--apply-result=apply.json", "--run-id=" + b119ReplayRun, "--session=" + session}
	if workdir != "" {
		args = append(args, "--workdir="+workdir)
	}
	return c.command(t, args...)
}

func (c b119CLI) matchingGateNotes(t *testing.T) []byte {
	t.Helper()
	return c.success(t, "notes", "search", "Completed research", "--entity-type=feature")
}

func TestB119O3FreshInvalidBindingLeavesNoTrackerWrites(t *testing.T) {
	c := newB119CLI(t, b119RecordingCLI(t), b119StructuredFeatureWorkflow())
	c.recordWorkers(t, b119Result, researchrig.ValidReport, "93")
	foreign := t.TempDir()
	initCC044Baseline(t, foreign)
	b119Write(t, c.dir, c.report, researchrig.ValidReport)
	b119Write(t, foreign, c.report, researchrig.ValidReport)
	b119Write(t, c.dir, "apply.json", b119Result)
	session := c.claim(t, researchrig.Key)
	before, notes := c.history(t), c.matchingGateNotes(t)

	out, stderr, err := c.command(t, "run", researchrig.Key, "--apply-result=apply.json", "--run-id="+b119ReplayRun, "--session="+session, "--workdir="+foreign)
	require.Error(t, err)
	require.Contains(t, string(out)+stderr, "research working directory")
	require.Contains(t, string(out)+stderr, foreign)
	c.requireFeatureStatus(t, "research")
	require.Equal(t, before, c.history(t))
	require.Equal(t, notes, c.matchingGateNotes(t))
	require.Empty(t, c.launches(t))
}

func TestB119O3CompletedResearchReplaysWithoutReportAndRejectsConflict(t *testing.T) {
	c := newB119CLI(t, b119RecordingCLI(t), b119StructuredFeatureWorkflow())
	c.recordWorkers(t, b119Result, researchrig.ValidReport, "93")
	b119Write(t, c.dir, c.report, researchrig.ValidReport)
	b119Write(t, c.dir, "apply.json", b119Result)
	before := c.history(t)
	session := c.claim(t, researchrig.Key)

	out, stderr, err := c.applyResearch(t, session, "")
	require.NoError(t, err, "%s\n%s", out, stderr)
	requireTransition(t, out, true)
	history := c.history(t)
	require.Len(t, history, len(before)+1)
	notes := c.matchingGateNotes(t)

	require.NoError(t, os.Remove(filepath.Join(c.dir, c.report)))

	// Identical replay succeeds without requiring the report to remain on disk.
	out, stderr, err = c.applyResearch(t, session, "")
	require.NoError(t, err, "%s\n%s", out, stderr)
	requireTransition(t, out, false)
	c.requireFeatureStatus(t, "specification")
	require.Equal(t, history, c.history(t))
	require.Equal(t, notes, c.matchingGateNotes(t))
	require.Empty(t, c.launches(t))

	// A conflicting workdir on replay fails closed.
	worker := filepath.Join(t.TempDir(), "linked")
	researchrig.Git(t, c.dir, "worktree", "add", "--detach", worker, "HEAD")
	out, stderr, err = c.applyResearch(t, session, worker)
	require.Error(t, err)
	require.Contains(t, string(out)+stderr, "conflicts with completed run")
	c.requireFeatureStatus(t, "specification")
	require.Equal(t, notes, c.matchingGateNotes(t))

	// A conflicting envelope digest under the same run_id fails closed.
	b119Write(t, c.dir, "apply.json", `{"kind":"final","recommended_outcome":"pass","evidence":[],"gate_result":{"schema_version":1,"summary":"Conflicting summary"}}`)
	out, stderr, err = c.applyResearch(t, session, "")
	require.Error(t, err)
	require.Contains(t, string(out)+stderr, "conflict")
	require.Equal(t, history, c.history(t))
	require.Equal(t, notes, c.matchingGateNotes(t))
}
