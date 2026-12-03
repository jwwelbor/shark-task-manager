package runner

// B119 O3: a selected non-bug checkout is persisted in the run identity once,
// replay uses only the persisted registration, and old parent-bound runs keep
// their identity.

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/checkout"
	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/models"
)

// bindingRecorder records the binding each transition received.
type bindingRecorder struct {
	*fakeTransitioner
	seen []*checkout.Binding
}

func (r *bindingRecorder) Transition(ctx context.Context, et models.EntityType, key, target, reason, agent string, guard gatepersist.TransitionGuard) (string, bool, error) {
	r.seen = append(r.seen, checkout.FromContext(ctx))
	return r.fakeTransitioner.Transition(ctx, et, key, target, reason, agent, guard)
}

type b119Ingest struct {
	t           *testing.T
	project     string
	transitions *bindingRecorder
	coordinator *gatepersist.Coordinator
}

func newB119Ingest(t *testing.T, project string) *b119Ingest {
	t.Helper()
	tr := &bindingRecorder{fakeTransitioner: &fakeTransitioner{status: map[string]string{"E01-F01": "research"}}}
	coordinator := gatepersist.NewCoordinator(&fakeNoteWriter{}, fakeNoteReader{}, fakeHistoryReader{},
		fakeStatusValidator{valid: map[string]bool{"research": true, "specification": true}},
		tr, tr, &fakeLeaseReleaser{}, tr)
	return &b119Ingest{t: t, project: project, transitions: tr, coordinator: coordinator}
}

const b119Envelope = `{"kind":"final","recommended_outcome":"pass","evidence":[],"gate_result":{"schema_version":1,"summary":"ok"}}`

func (i *b119Ingest) request(runID, workdir string) GateIngestRequest {
	return GateIngestRequest{
		EnvelopeBytes: []byte(b119Envelope), Coordinator: i.coordinator, ProjectRoot: i.project, WorkingDir: workdir,
		RunID: runID, EntityKey: "E01-F01", EntityType: models.EntityTypeFeature,
		SourceStatus: "research", Gate: "research", Session: gatepersist.Session{ID: "s"},
		OutcomeRoles: map[string]gateresult.OutcomeRole{"pass": gateresult.RoleSuccess},
		Outcomes:     map[string]string{"pass": "specification"},
	}
}

func (i *b119Ingest) identity(runID string) *gaterun.RunIdentity {
	i.t.Helper()
	dir, err := gaterun.RunDir(i.project, runID)
	require.NoError(i.t, err)
	identity, exists, err := gaterun.ReadIdentity(dir)
	require.NoError(i.t, err)
	require.True(i.t, exists)
	return identity
}

const b119Run = "run-b119o3"

func TestB119O3FreshRunPersistsBindingAndReplayUsesIt(t *testing.T) {
	parent, linked := b119Repo(t)
	in := newB119Ingest(t, parent)

	_, err := IngestSelectedGateResult(context.Background(), in.request(b119Run, linked), ResearchSelection{Gated: true})
	require.NoError(t, err)
	stored, err := checkout.Decode(in.identity(b119Run).EvidenceRoot)
	require.NoError(t, err)
	require.NotNil(t, stored, "the run identity must carry the checkout binding")
	assert.Equal(t, linked, stored.Root)
	require.Len(t, in.transitions.seen, 1)
	assert.Equal(t, stored, in.transitions.seen[0], "the transition receives the persisted binding")

	// Replay without any selection (resume) still uses the persisted binding.
	_, err = IngestSelectedGateResult(context.Background(), in.request(b119Run, ""), ResearchSelection{})
	require.NoError(t, err)
	for _, seen := range in.transitions.seen {
		assert.Equal(t, stored, seen)
	}
	// The same checkout may be re-supplied; the identity is not rebound.
	_, err = IngestSelectedGateResult(context.Background(), in.request(b119Run, linked), ResearchSelection{Gated: true})
	require.NoError(t, err)
}

func TestB119O3RejectsConflictingOrAttachedSelection(t *testing.T) {
	parent, linked := b119Repo(t)
	base := filepathDir(filepathDir(filepathDir(linked)))
	b119Git(t, parent, "worktree", "add", "-q", "-b", "other", base+"/other")
	other := base + "/other/sub/proj"

	t.Run("different_linked_checkout_cannot_rebind_a_bound_run", func(t *testing.T) {
		in := newB119Ingest(t, parent)
		_, err := IngestSelectedGateResult(context.Background(), in.request("run-b119-0", linked), ResearchSelection{Gated: true})
		require.NoError(t, err)
		before := len(in.transitions.seen)
		_, err = IngestSelectedGateResult(context.Background(), in.request("run-b119-0", other), ResearchSelection{Gated: true})
		require.ErrorContains(t, err, "conflicts")
		assert.Len(t, in.transitions.seen, before, "no new transition effect")
	})
	t.Run("selected_checkout_cannot_attach_to_a_parent_bound_run", func(t *testing.T) {
		in := newB119Ingest(t, parent)
		// A pre-change run: no selection, empty EvidenceRoot, baseline digest.
		_, err := IngestSelectedGateResult(context.Background(), in.request("run-b119-1", ""), ResearchSelection{})
		require.NoError(t, err)
		assert.Empty(t, in.identity("run-b119-1").EvidenceRoot, "pre-change identities keep the parent root")
		_, err = IngestSelectedGateResult(context.Background(), in.request("run-b119-1", linked), ResearchSelection{Gated: true})
		require.ErrorContains(t, err, "bound to the parent project")
	})
	t.Run("fresh_invalid_selection_is_rejected_before_any_persistence", func(t *testing.T) {
		in := newB119Ingest(t, parent)
		foreign := t.TempDir()
		b119Git(t, foreign, "init", "-q")
		_, err := IngestSelectedGateResult(context.Background(), in.request("run-fresh-bad", foreign), ResearchSelection{Gated: true})
		require.Error(t, err)
		dir, derr := gaterun.RunDir(parent, "run-fresh-bad")
		require.NoError(t, derr)
		_, exists, rerr := gaterun.ReadIdentity(dir)
		require.NoError(t, rerr)
		assert.False(t, exists, "no identity or result may be created")
		assert.Empty(t, in.transitions.seen)
	})
	t.Run("ungated_step_ignores_workdir", func(t *testing.T) {
		in := newB119Ingest(t, parent)
		_, err := IngestSelectedGateResult(context.Background(), in.request("run-b119-2", t.TempDir()), ResearchSelection{})
		require.NoError(t, err)
		assert.Empty(t, in.identity("run-b119-2").EvidenceRoot)
	})
}

func filepathDir(p string) string { return filepath.Dir(p) }

// O3: replay hands the service the registration persisted at first ingest, so a
// checkout re-created at the same path cannot satisfy the pending read.
func TestB119O3ReplayBindingRejectsRecreatedCheckout(t *testing.T) {
	parent, linked := b119Repo(t)
	in := newB119Ingest(t, parent)
	_, err := IngestSelectedGateResult(context.Background(), in.request(b119Run+"-re", linked), ResearchSelection{Gated: true})
	require.NoError(t, err)

	wt := filepathDir(filepathDir(linked))
	b119Git(t, parent, "worktree", "remove", "--force", wt)
	b119Git(t, parent, "branch", "-D", "w")
	b119Git(t, parent, "worktree", "add", "-q", "-b", "w", wt)

	_, err = IngestSelectedGateResult(context.Background(), in.request(b119Run+"-re", ""), ResearchSelection{})
	require.NoError(t, err)
	replayed := in.transitions.seen[len(in.transitions.seen)-1]
	require.NotNil(t, replayed, "replay must carry the persisted binding")
	_, err = replayed.Open(context.Background())
	require.ErrorIs(t, err, checkout.ErrMismatch)
}
