package contracts

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/jwwelbor/shark-task-manager/internal/test/researchrig"
)

const b119ReplayRun = "b119-replay-history"

// Produced by the pre-B119 digest contract for b119Result, E01-F01, feature,
// research, research, with no bound root or plan provenance.
const b119PreChangeDigest = "de670793306c6d46b1c3aec74fbc1b233c64d351bc9791f85b0bde45f3cf4d30"

func (c b119CLI) applyResearch(t *testing.T, session, workdir string) ([]byte, string, error) {
	t.Helper()
	args := []string{"run", researchrig.Key, "--apply-result=apply.json", "--run-id=" + b119ReplayRun, "--session=" + session}
	if workdir != "" {
		args = append(args, "--workdir="+workdir)
	}
	return c.command(t, args...)
}

func (c b119CLI) replayDirectory(t *testing.T) string {
	t.Helper()
	dir, err := gaterun.RunDir(c.dir, b119ReplayRun)
	require.NoError(t, err)
	return dir
}

func (c b119CLI) matchingGateNotes(t *testing.T) []byte {
	t.Helper()
	return c.success(t, "notes", "search", "Completed research", "--entity-type=feature")
}

func TestB119O3FreshInvalidBindingLeavesNoResultOrTrackerWrites(t *testing.T) {
	c := newB119CLI(t, b119RecordingCLI(t), b119StructuredFeatureWorkflow())
	c.recordWorkers(t, b119Result, researchrig.ValidReport, "93")
	foreign := t.TempDir()
	initCC044Baseline(t, foreign)
	b119Write(t, c.dir, c.report, researchrig.ValidReport)
	b119Write(t, foreign, c.report, researchrig.ValidReport)
	b119Write(t, c.dir, "apply.json", b119Result)
	session := c.claim(t, researchrig.Key)
	_, err := runner.PrepareTrackerAttemptEnv(c.dir, b119ReplayRun)
	require.NoError(t, err)
	observationPath := filepath.Join(c.replayDirectory(t), "parent-triage-observation.json")
	observation := []byte(`{"actions":[]}`)
	require.NoError(t, os.WriteFile(observationPath, observation, 0600))
	before, notes := c.history(t), c.matchingGateNotes(t)

	out, stderr, err := c.command(t, "run", researchrig.Key, "--apply-result=apply.json", "--run-id="+b119ReplayRun, "--session="+session, "--workdir="+foreign, "--parent-triage-observation="+observationPath)
	require.Error(t, err)
	require.Contains(t, string(out)+stderr, "research working directory")
	require.Contains(t, string(out)+stderr, foreign)
	c.requireFeatureStatus(t, "research")
	require.Equal(t, before, c.history(t))
	require.Equal(t, notes, c.matchingGateNotes(t))
	afterObservation, readErr := os.ReadFile(observationPath)
	require.NoError(t, readErr)
	require.Equal(t, observation, afterObservation, "invalid checkout selection must not rewrite the parent observation")
	require.Empty(t, c.launches(t))
	for _, name := range []string{"identity.json", "result.json", "operation-state.json"} {
		require.NoFileExists(t, filepath.Join(c.replayDirectory(t), name))
	}
}

func TestB119O3DurableResultWithoutIdentityRejectsReplay(t *testing.T) {
	binary := b119RecordingCLI(t)
	for _, entry := range []string{"resume_initialized", "resume_state_absent", "apply_result"} {
		t.Run(entry, func(t *testing.T) {
			checkB119MissingIdentity(t, binary, entry)
		})
	}
}

func checkB119MissingIdentity(t *testing.T, binary, entry string) {
	t.Helper()
	c := newB119CLI(t, binary, b119StructuredFeatureWorkflow())
	c.recordWorkers(t, b119Result, researchrig.ValidReport, "93")
	b119Write(t, c.dir, "apply.json", b119Result)
	session := c.claim(t, researchrig.Key)
	// Admit the result while the report is absent, then lose its identity.
	out, stderr, err := c.applyResearch(t, session, "")
	require.Error(t, err)
	require.Contains(t, string(out)+stderr, "cannot advance feature "+researchrig.Key+" from research")
	dir := c.replayDirectory(t)
	require.Equal(t, b119Result, readB119Artifact(t, dir, "result.json"))
	require.NoError(t, os.Remove(filepath.Join(dir, "identity.json")))
	if entry != "resume_initialized" {
		require.NoError(t, os.Remove(filepath.Join(dir, "operation-state.json")))
	}
	before, notes := c.history(t), c.matchingGateNotes(t)
	b119Write(t, c.dir, c.report, researchrig.ValidReport)

	if entry == "apply_result" {
		out, stderr, err = c.applyResearch(t, session, "")
	} else {
		out, stderr, err = c.resume(t, researchrig.Key, b119ReplayRun, session)
	}
	require.Error(t, err, "%s\n%s", out, stderr)
	require.Contains(t, string(out)+stderr, "identity")
	require.Contains(t, string(out)+stderr, b119ReplayRun)
	require.NoFileExists(t, filepath.Join(dir, "identity.json"))
	require.Equal(t, b119Result, readB119Artifact(t, dir, "result.json"))
	c.requireFeatureStatus(t, "research")
	require.Equal(t, before, c.history(t))
	require.Equal(t, notes, c.matchingGateNotes(t))
	require.Empty(t, c.launches(t))
}

func TestB119O3CompletedPreChangeResearchReplaysWithoutReport(t *testing.T) {
	binary := b119RecordingCLI(t)
	for _, state := range []gaterun.PersistenceState{gaterun.PersistenceStateTransitioned, gaterun.PersistenceStateComplete} {
		t.Run(string(state), func(t *testing.T) { checkB119OldHistory(t, binary, state) })
	}
}

func checkB119OldHistory(t *testing.T, binary string, persistence gaterun.PersistenceState) {
	t.Helper()
	c := newB119CLI(t, binary, b119StructuredFeatureWorkflow())
	c.recordWorkers(t, b119Result, researchrig.ValidReport, "93")
	b119Write(t, c.dir, c.report, researchrig.ValidReport)
	before := c.history(t)
	c.success(t, "status", "set", researchrig.Key, "specification", "--reason=gate research outcome pass")
	history := c.history(t)
	require.Len(t, history, len(before)+1)
	require.Equal(t, "research", history[0].OldStatus)
	require.Equal(t, "specification", history[0].NewStatus)
	require.Equal(t, "gate research outcome pass", history[0].Notes)
	require.NoError(t, os.Remove(filepath.Join(c.dir, c.report)))
	c.seedPreChangeResearch(t, persistence)
	notes := c.matchingGateNotes(t)

	session := c.claim(t, researchrig.Key)
	out, stderr, err := c.resume(t, researchrig.Key, b119ReplayRun, session)
	require.NoError(t, err, "%s\n%s", out, stderr)
	requireTransition(t, out, false)
	c.requireFeatureStatus(t, "specification")
	require.Equal(t, history, c.history(t))
	require.Equal(t, notes, c.matchingGateNotes(t))
	require.Empty(t, c.launches(t))
	require.NoFileExists(t, filepath.Join(c.dir, c.report))
	state, found, err := gaterun.LoadOperationState(c.replayDirectory(t))
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, gaterun.PersistenceStateTransitioned, state.PersistenceState)
	require.Equal(t, b119PreChangeDigest, state.OperationDigest)
}

func (c b119CLI) seedPreChangeResearch(t *testing.T, persistence gaterun.PersistenceState) {
	t.Helper()
	dir := c.replayDirectory(t)
	require.NoError(t, os.MkdirAll(dir, 0o700))
	created, err := gaterun.CreateIdentity(dir, gaterun.RunIdentity{
		RunID: b119ReplayRun, EntityKey: researchrig.Key, EntityType: "feature",
		SourceStatus: "research", Gate: "research", OperationDigest: b119PreChangeDigest,
	})
	require.NoError(t, err)
	require.True(t, created)
	require.NotContains(t, readB119Artifact(t, dir, "identity.json"), "evidence_root")
	created, err = gaterun.CreateResult(dir, []byte(b119Result))
	require.NoError(t, err)
	require.True(t, created)
	state := gaterun.NewOperationState(b119ReplayRun, researchrig.Key, "feature", "research", "research", b119PreChangeDigest)
	state.PersistenceState = persistence
	require.NoError(t, state.Save(dir))
	require.NotContains(t, readB119Artifact(t, dir, "operation-state.json"), "admission_version")
}

func readB119Artifact(t *testing.T, dir, file string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, file))
	require.NoError(t, err)
	return string(data)
}

func TestB119O3PendingPreChangeResumeRefusesWorkdirOverride(t *testing.T) {
	c := newB119CLI(t, b119RecordingCLI(t), b119StructuredFeatureWorkflow())
	c.recordWorkers(t, b119Result, researchrig.ValidReport, "93")
	c.seedPreChangeResearch(t, gaterun.PersistenceStatePending)
	worker := filepath.Join(t.TempDir(), "linked")
	researchrig.Git(t, c.dir, "worktree", "add", "--detach", worker, "HEAD")
	b119Write(t, worker, c.report, researchrig.ValidReport)
	b119Write(t, c.dir, c.report, researchrig.ValidReport)
	session := c.claim(t, researchrig.Key)
	before, notes := c.history(t), c.matchingGateNotes(t)
	stateBefore := readB119Artifact(t, c.replayDirectory(t), "operation-state.json")

	out, stderr, err := c.command(t, "run", researchrig.Key, "--resume-run="+b119ReplayRun, "--session="+session, "--workdir="+worker)
	require.Error(t, err)
	require.Contains(t, string(out)+stderr, "--workdir cannot be combined with --resume-run")
	require.Contains(t, string(out)+stderr, "drop --workdir")
	require.Equal(t, stateBefore, readB119Artifact(t, c.replayDirectory(t), "operation-state.json"))
	c.requireFeatureStatus(t, "research")
	require.Equal(t, before, c.history(t))
	require.Equal(t, notes, c.matchingGateNotes(t))
	require.Empty(t, c.launches(t))
}

func TestB119O3DamagedResearchIdentityFailsBeforeResumeEffects(t *testing.T) {
	binary := b119RecordingCLI(t)
	for _, tc := range []struct{ name, damaged string }{
		{"corrupt_json", "{"},
		{"mismatched_digest", "incorrect-digest"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkB119DamagedResearchIdentity(t, binary, tc.damaged)
		})
	}
}

func checkB119DamagedResearchIdentity(t *testing.T, binary, damaged string) {
	t.Helper()
	c := newB119CLI(t, binary, b119StructuredFeatureWorkflow())
	c.recordWorkers(t, b119Result, researchrig.ValidReport, "93")
	c.seedPreChangeResearch(t, gaterun.PersistenceStatePending)
	dir := c.replayDirectory(t)
	data := readB119Artifact(t, dir, "identity.json")
	if damaged != "{" {
		damaged = strings.Replace(data, b119PreChangeDigest, damaged, 1)
		require.NotEqual(t, data, damaged)
	}
	b119Write(t, dir, "identity.json", damaged)
	b119Write(t, c.dir, c.report, researchrig.ValidReport)
	session := c.claim(t, researchrig.Key)
	before, notes := c.history(t), c.matchingGateNotes(t)
	stateBefore := readB119Artifact(t, dir, "operation-state.json")

	out, stderr, err := c.resume(t, researchrig.Key, b119ReplayRun, session)
	require.Error(t, err)
	require.Contains(t, string(out)+stderr, "identity")
	require.Contains(t, string(out)+stderr, b119ReplayRun)
	require.Equal(t, stateBefore, readB119Artifact(t, dir, "operation-state.json"))
	require.Equal(t, damaged, readB119Artifact(t, dir, "identity.json"))
	require.Equal(t, b119Result, readB119Artifact(t, dir, "result.json"))
	c.requireFeatureStatus(t, "research")
	require.Equal(t, before, c.history(t))
	require.Equal(t, notes, c.matchingGateNotes(t))
	require.Empty(t, c.launches(t))
}
