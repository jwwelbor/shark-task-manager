package runner

// B119 O3/O5: structured ingestion against the real transition service, so
// the copy of the research report that decided a transition is observable.

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/checkout"
	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/test/researchrig"
)

func rigRequest(r *researchrig.Rig, runID, workdir string) GateIngestRequest {
	return GateIngestRequest{
		EnvelopeBytes: []byte(b119Envelope), Coordinator: r.Coordinator, ProjectRoot: r.Parent, WorkingDir: workdir,
		RunID: runID, EntityKey: researchrig.Key, EntityType: models.EntityTypeFeature,
		SourceStatus: "research", Gate: "research", Session: gatepersist.Session{ID: "s"},
		OutcomeRoles: map[string]gateresult.OutcomeRole{"pass": gateresult.RoleSuccess},
		Outcomes:     map[string]string{"pass": "specification"},
	}
}

func rigIngest(r *researchrig.Rig, runID, workdir string, gated bool) error {
	_, err := IngestSelectedGateResult(context.Background(), rigRequest(r, runID, workdir), ResearchSelection{Gated: gated})
	return err
}

func requireAdvanced(t *testing.T, r *researchrig.Rig) {
	t.Helper()
	assert.Equal(t, "specification", r.Status())
	_, history := r.Writes()
	assert.Equal(t, 1, history, "exactly one history entry")
}

// TC-O3-opposing: the selected checkout decides, in both directions.
func TestB119O3SelectedCheckoutDecidesTransition(t *testing.T) {
	t.Run("worker_valid_parent_absent_advances", func(t *testing.T) {
		r := researchrig.New(t)
		r.WriteReport(t, r.Linked, researchrig.ValidReport)
		require.NoError(t, rigIngest(r, "run-a", r.Linked, true))
		requireAdvanced(t, r)
	})
	t.Run("worker_invalid_parent_valid_fails_without_writes", func(t *testing.T) {
		r := researchrig.New(t)
		r.WriteReport(t, r.Parent, researchrig.ValidReport)
		r.WriteReport(t, r.Linked, researchrig.InvalidReport)
		require.Error(t, rigIngest(r, "run-b", r.Linked, true))
		r.RequireNoWrites(t)
	})
}

// TC-O3-parent: with no selection the parent decides, in both directions.
func TestB119O3NoSelectionParentDecidesTransition(t *testing.T) {
	t.Run("parent_valid_worker_invalid_advances", func(t *testing.T) {
		r := researchrig.New(t)
		r.WriteReport(t, r.Parent, researchrig.ValidReport)
		r.WriteReport(t, r.Linked, researchrig.InvalidReport)
		require.NoError(t, rigIngest(r, "run-c", "", false))
		requireAdvanced(t, r)
	})
	t.Run("parent_invalid_worker_valid_fails_without_writes", func(t *testing.T) {
		r := researchrig.New(t)
		r.WriteReport(t, r.Parent, researchrig.InvalidReport)
		r.WriteReport(t, r.Linked, researchrig.ValidReport)
		require.Error(t, rigIngest(r, "run-d", "", false))
		r.RequireNoWrites(t)
	})
}

// failFirstIngest leaves a durable accepted result whose research transition
// did not apply because the selected checkout's report is missing.
func failFirstIngest(t *testing.T, runID string) *researchrig.Rig {
	t.Helper()
	r := researchrig.New(t)
	r.WriteReport(t, r.Parent, researchrig.InvalidReport)
	require.Error(t, rigIngest(r, runID, r.Linked, true))
	r.RequireNoWrites(t)
	return r
}

// TC-O3-pending: replay of stored bytes needs no cwd and reads the bound checkout.
func TestB119O3PendingReplayReadsBoundCheckoutOnly(t *testing.T) {
	t.Run("valid_worker_report_applies_once", func(t *testing.T) {
		r := failFirstIngest(t, "run-p1")
		r.WriteReport(t, r.Linked, researchrig.ValidReport)
		require.NoError(t, rigIngest(r, "run-p1", "", false))
		requireAdvanced(t, r)
	})
	t.Run("invalid_worker_report_fails_despite_valid_parent", func(t *testing.T) {
		r := failFirstIngest(t, "run-p2")
		r.WriteReport(t, r.Parent, researchrig.ValidReport)
		r.WriteReport(t, r.Linked, researchrig.InvalidReport)
		require.Error(t, rigIngest(r, "run-p2", "", false))
		r.RequireNoWrites(t)
	})
}

// TC-O3-replaced: a re-created or moved registration cannot satisfy the
// pending read, even with a valid report in place and a valid parent report.
func TestB119O3PendingReplayRejectsReplacedCheckout(t *testing.T) {
	replace := map[string]func(t *testing.T, r *researchrig.Rig){
		"recreated_same_path_name_and_commit": func(t *testing.T, r *researchrig.Rig) {
			wt := filepathDir(filepathDir(r.Linked))
			researchrig.Git(t, r.Repo, "worktree", "remove", "--force", wt)
			researchrig.Git(t, r.Repo, "branch", "-D", "w")
			researchrig.Git(t, r.Repo, "worktree", "add", "-q", "-b", "w", wt)
		},
		"other_registered_checkout_moved_onto_path": func(t *testing.T, r *researchrig.Rig) {
			wt := filepathDir(filepathDir(r.Linked))
			spare := filepathDir(wt) + "/spare"
			researchrig.Git(t, r.Repo, "worktree", "add", "-q", "-b", "spare", spare)
			researchrig.Git(t, r.Repo, "worktree", "remove", "--force", wt)
			researchrig.Git(t, r.Repo, "worktree", "move", spare, wt)
		},
	}
	for name, do := range replace {
		t.Run(name, func(t *testing.T) {
			r := failFirstIngest(t, "run-r")
			do(t, r)
			r.WriteReport(t, r.Linked, researchrig.ValidReport)
			r.WriteReport(t, r.Parent, researchrig.ValidReport)
			err := rigIngest(r, "run-r", "", false)
			require.ErrorIs(t, err, checkout.ErrMismatch)
			r.RequireNoWrites(t)
		})
	}
}

// TC-O3-completed: replay of an applied transition reads no report, so it
// survives removal of the checkout and adds no history.
func TestB119O3CompletedReplayPerformsNoReportRead(t *testing.T) {
	r := researchrig.New(t)
	r.WriteReport(t, r.Linked, researchrig.ValidReport)
	require.NoError(t, rigIngest(r, "run-done", r.Linked, true))
	worktree := filepathDir(filepathDir(r.Linked))
	researchrig.Git(t, r.Repo, "worktree", "remove", "--force", worktree)
	t.Run("checkout_removed", func(t *testing.T) {
		require.NoError(t, rigIngest(r, "run-done", "", false))
		requireAdvanced(t, r)
	})
	t.Run("checkout_replaced_at_same_path", func(t *testing.T) {
		researchrig.Git(t, r.Repo, "worktree", "add", "--detach", worktree, "HEAD")
		r.WriteReport(t, r.Linked, researchrig.InvalidReport)
		require.NoError(t, rigIngest(r, "run-done", "", false))
		requireAdvanced(t, r)
	})
	t.Run("live_target_diverged", func(t *testing.T) {
		r.SetStatus("research")
		err := rigIngest(r, "run-done", "", false)
		require.ErrorContains(t, err, "recorded transition_applied")
		require.Equal(t, "research", r.Status())
		require.Len(t, r.Updates, 1)
		require.Len(t, r.History, 1)
	})
}

// TC-O3-digest: a selected run's digest covers the binding; a parent-bound
// (pre-change) run keeps the baseline digest.
func TestB119O3DigestCoversSelectedBindingOnly(t *testing.T) {
	selected := researchrig.New(t)
	selected.WriteReport(t, selected.Linked, researchrig.ValidReport)
	require.NoError(t, rigIngest(selected, "run-ds", selected.Linked, true))
	parent := researchrig.New(t)
	parent.WriteReport(t, parent.Parent, researchrig.ValidReport)
	require.NoError(t, rigIngest(parent, "run-dp", "", false))

	baseline, err := gaterun.ComputeBoundOperationDigest(researchrig.Key, "feature", "research", "research", []byte(b119Envelope), "", "", "")
	require.NoError(t, err)
	assert.Equal(t, baseline, ingestIdentity(t, parent, "run-dp").OperationDigest, "parent-bound runs keep the baseline digest")
	chosen := ingestIdentity(t, selected, "run-ds")
	assert.NotEqual(t, baseline, chosen.OperationDigest, "a selected checkout is part of the operation")
	want, err := gaterun.BindSelectedCheckout(baseline, chosen.EvidenceRoot)
	require.NoError(t, err)
	assert.Equal(t, want, chosen.OperationDigest)
}

func ingestIdentity(t *testing.T, r *researchrig.Rig, runID string) *gaterun.RunIdentity {
	t.Helper()
	dir, err := gaterun.RunDir(r.Parent, runID)
	require.NoError(t, err)
	identity, exists, err := gaterun.ReadIdentity(dir)
	require.NoError(t, err)
	require.True(t, exists)
	return identity
}
