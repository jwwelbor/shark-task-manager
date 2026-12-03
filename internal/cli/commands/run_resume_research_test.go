package commands

// B119 O3: both --resume-run branches replay a stored research result against
// the real transition service. A selected run reads only its bound checkout;
// a run recorded before this change (empty evidence root, baseline digest)
// reads only the parent.

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/jwwelbor/shark-task-manager/internal/test/researchrig"
)

const b119ResumeEnvelope = `{"kind":"final","recommended_outcome":"pass","evidence":[],"gate_result":{"schema_version":1,"summary":"ok"}}`

const b119BaselineResumeDigest = "a1ef9d6e9c425b4fc6e7c4bfaff372adf4ff5f4a7d80475a960988dc9d2f9eed"

var b119ResumeOutcomes = map[string]string{"pass": "specification"}
var b119ResumeRoles = map[string]gateresult.OutcomeRole{"pass": gateresult.RoleSuccess}

// seedPendingResearchRun accepts a result whose research transition cannot
// apply yet (no report anywhere), leaving a durable pending run.
func seedPendingResearchRun(t *testing.T, r *researchrig.Rig, runID, workdir string) {
	t.Helper()
	if workdir == "" {
		seedPreChangePendingResearch(t, r, runID)
		return
	}
	_, err := runner.IngestSelectedGateResult(context.Background(), runner.GateIngestRequest{
		EnvelopeBytes: []byte(b119ResumeEnvelope), Coordinator: r.Coordinator, ProjectRoot: r.Parent, WorkingDir: workdir,
		RunID: runID, EntityKey: researchrig.Key, EntityType: models.EntityTypeFeature,
		SourceStatus: "research", Gate: "research", Session: gatepersist.Session{ID: "s"},
		OutcomeRoles: b119ResumeRoles, Outcomes: b119ResumeOutcomes,
	}, runner.ResearchSelection{Gated: true})
	require.Error(t, err, "no report exists, so the transition cannot apply")
	r.RequireNoWrites(t)
}

// seedPreChangePendingResearch writes the baseline sidecar format with the
// known digest for this envelope, independently of the candidate ingester.
func seedPreChangePendingResearch(t *testing.T, r *researchrig.Rig, runID string) {
	t.Helper()
	dir, err := gaterun.RunDir(r.Parent, runID)
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(dir, 0o700))
	created, err := gaterun.CreateIdentity(dir, gaterun.RunIdentity{
		RunID: runID, EntityKey: researchrig.Key, EntityType: "feature",
		SourceStatus: "research", Gate: "research", OperationDigest: b119BaselineResumeDigest,
	})
	require.NoError(t, err)
	require.True(t, created)
	created, err = gaterun.CreateResult(dir, []byte(b119ResumeEnvelope))
	require.NoError(t, err)
	require.True(t, created)
	state := gaterun.NewOperationState(runID, researchrig.Key, "feature", "research", "research", b119BaselineResumeDigest)
	require.NoError(t, state.Save(dir))
}

// resumeBranch drives one of the two --resume-run branches against a rig.
type resumeBranch func(t *testing.T, r *researchrig.Rig, runID string) (*resumeRunOutput, error)

func setResumeGlobals(t *testing.T, r *researchrig.Rig, runID string) {
	t.Helper()
	oldID, oldSession := runResumeID, runSession
	oldWF, oldCo, oldTr := runResumeWorkflowServiceOverride, runResumeCoordinatorOverride, runResumeTransitionerOverride
	t.Cleanup(func() {
		runResumeID, runSession = oldID, oldSession
		runResumeWorkflowServiceOverride, runResumeCoordinatorOverride, runResumeTransitionerOverride = oldWF, oldCo, oldTr
	})
	runResumeID, runSession = runID, "sess-resume"
	runResumeCoordinatorOverride = r.Coordinator
	runResumeWorkflowServiceOverride = &fakeGateStepResolver{resultContract: "gate_result_v1", outcomes: b119ResumeOutcomes, outcomeRoles: b119ResumeRoles}
	runResumeTransitionerOverride = &fakeParityTransitioner{status: map[string]string{researchrig.Key: "research"},
		outcomes: b119ResumeOutcomes, resultContract: "gate_result_v1", outcomeRoles: b119ResumeRoles}
}

func resumeInitialized(t *testing.T, r *researchrig.Rig, runID string) (*resumeRunOutput, error) {
	t.Helper()
	setResumeGlobals(t, r, runID)
	out, decision, err := resolveResumeStatusAndDecision(r.Parent, runID, "feature", researchrig.Key, time.Now())
	require.NoError(t, err)
	require.NotNil(t, decision.State, "initialized branch: operation state exists")
	return out, resumeGateIngestIfConfigured(context.Background(), r.Parent, "feature", researchrig.Key, decision, out)
}

func resumeUninitialized(t *testing.T, r *researchrig.Rig, runID string) (*resumeRunOutput, error) {
	t.Helper()
	dir, err := gaterun.RunDir(r.Parent, runID)
	require.NoError(t, err)
	require.NoError(t, os.Remove(filepath.Join(dir, "operation-state.json")))
	setResumeGlobals(t, r, runID)
	out, decision, err := resolveResumeStatusAndDecision(r.Parent, runID, "feature", researchrig.Key, time.Now())
	require.NoError(t, err)
	require.Nil(t, decision.State, "state-absent branch")
	return out, resumeGateIngestForUninitializedState(context.Background(), r.Parent, "feature", researchrig.Key, decision, out)
}

type resumeCase struct {
	name           string
	selected       bool // the run was accepted with a selected checkout
	worker, parent string
	advances       bool
}

var b119ResumeCases = []resumeCase{
	{"selected_worker_valid_parent_invalid_advances", true, researchrig.ValidReport, researchrig.InvalidReport, true},
	{"selected_worker_invalid_parent_valid_fails", true, researchrig.InvalidReport, researchrig.ValidReport, false},
	{"pre_change_parent_valid_worker_invalid_advances", false, researchrig.InvalidReport, researchrig.ValidReport, true},
	{"pre_change_parent_invalid_worker_valid_fails", false, researchrig.ValidReport, researchrig.InvalidReport, false},
}

func runResumeCases(t *testing.T, branch resumeBranch) {
	for _, c := range b119ResumeCases {
		t.Run(c.name, func(t *testing.T) {
			r := researchrig.New(t)
			workdir := ""
			if c.selected {
				workdir = r.Linked
			}
			runID := "run-resume-" + c.name
			seedPendingResearchRun(t, r, runID, workdir)
			r.WriteReport(t, r.Linked, c.worker)
			r.WriteReport(t, r.Parent, c.parent)

			out, err := branch(t, r, runID)
			if !c.advances {
				require.Error(t, err)
				r.RequireNoWrites(t)
				return
			}
			require.NoError(t, err)
			assert.True(t, out.Transitioned)
			assert.Equal(t, "specification", r.Status())
			_, history := r.Writes()
			assert.Equal(t, 1, history)
		})
	}
}

// TC-O3-resume-initialized: the saved-state branch.
func TestB119O3ResumeInitializedBranchReadsBoundCopyOnly(t *testing.T) {
	runResumeCases(t, resumeInitialized)
}

// TC-O3-resume-uninitialized: the result-present, state-absent branch.
func TestB119O3ResumeUninitializedBranchReadsBoundCopyOnly(t *testing.T) {
	runResumeCases(t, resumeUninitialized)
}

// TC-O3-baseline-sidecar: a run recorded before this change is parent-bound,
// keeps its baseline digest, and cannot be re-attached to a checkout.
func TestB119O3PreChangeSidecarKeepsBaselineDigest(t *testing.T) {
	r := researchrig.New(t)
	seedPendingResearchRun(t, r, "run-baseline", "")
	dir, err := gaterun.RunDir(r.Parent, "run-baseline")
	require.NoError(t, err)
	identity, _, err := gaterun.ReadIdentity(dir)
	require.NoError(t, err)
	baseline, err := gaterun.ComputeBoundOperationDigest(researchrig.Key, "feature", "research", "research", []byte(b119ResumeEnvelope), "", "", "")
	require.NoError(t, err)
	assert.Empty(t, identity.EvidenceRoot)
	assert.Equal(t, baseline, identity.OperationDigest)

	require.NoError(t, verifyUninitializedResumeIdentity(identity, "run-baseline", researchrig.Key, "feature", "research", []byte(b119ResumeEnvelope)))
}

// TC-O3-apply-attach: direct --apply-result cannot attach a selected checkout
// to a run recorded as parent-bound, and writes nothing.
func TestB119O3ApplyResultCannotRebindParentBoundRun(t *testing.T) {
	r := researchrig.New(t)
	seedPendingResearchRun(t, r, "run-apply", "")
	r.WriteReport(t, r.Linked, researchrig.ValidReport)
	r.WriteReport(t, r.Parent, researchrig.InvalidReport)
	deps := applyResultDeps{
		Transitioner: &fakeParityTransitioner{status: map[string]string{researchrig.Key: "research"}, outcomes: b119ResumeOutcomes,
			resultContract: "gate_result_v1", outcomeRoles: b119ResumeRoles},
		Coordinator: r.Coordinator, ProjectRoot: r.Parent, WorkingDir: r.Linked, RunID: "run-apply",
		EntityType: "feature", EntityKey: researchrig.Key, SessionID: "s", WorkflowSvc: r.Workflow().ForLevel("feature"),
	}
	_, err := applyResultIngest(context.Background(), deps, []byte(b119ResumeEnvelope))
	require.ErrorContains(t, err, "bound to the parent project")
	r.RequireNoWrites(t)
}
