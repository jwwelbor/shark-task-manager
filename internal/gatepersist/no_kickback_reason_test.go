package gatepersist

import (
	"context"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/stretchr/testify/require"
)

const (
	reasonRecordKind = "no_kickback_reason"
	reasonPrefix     = "[no_kickback_reason] "
	summaryNote      = "[code_review] two findings found, one fixed via sweep"
)

type reasonRun struct {
	world *fakeWorld
	coord *Coordinator
	req   Request
}

func newReasonRun(t *testing.T, sentinel string) reasonRun {
	t.Helper()
	world := newFakeWorld()
	world.setStatus(models.EntityTypeTask, mainEntityKey, "in_review")
	req := baseRequest(t)
	req.Result.NoKickbackReason = sentinel
	req.EnvelopeJSON = envelopeFor(req.Result)
	return reasonRun{world: world, coord: newTestCoordinator(world, defaultValidator()), req: req}
}

func (r reasonRun) persist() (*Result, error) {
	return r.coord.Persist(context.Background(), r.req)
}

func (r reasonRun) noteContents() []string {
	contents := make([]string, 0, len(r.world.notes))
	for _, n := range r.world.notes {
		contents = append(contents, n.Content)
	}
	return contents
}

func orderedNotes(sentinel string) []string {
	return []string{
		summaryNote,
		reasonPrefix + sentinel,
		"[high] errors are dropped instead of wrapped",
	}
}

func TestPersist_NoKickbackReasonOrderAndTransitionReason(t *testing.T) {
	const sentinel = "b097-a2 architect consultation on parse()"
	run := newReasonRun(t, sentinel)

	res, err := run.persist()
	require.NoError(t, err)

	require.Equal(t, orderedNotes(sentinel), run.noteContents())
	ops := buildOperations(run.req.Result, summaryNote)
	wantKinds := []string{"gate_summary", reasonRecordKind, "finding", "kickback"}
	require.Len(t, ops, len(wantKinds))
	wantIDs := make([]string, 0, len(ops))
	for i, op := range ops {
		require.Equal(t, wantKinds[i], op.kind)
		wantIDs = append(wantIDs, op.suboperationID(res.OperationDigest))
	}
	require.Equal(t, wantIDs, res.CompletedSuboperations)

	require.Len(t, run.world.transitionCalls, 2)
	require.Equal(t, "T-E34-F05-100", run.world.transitionCalls[0].entityKey)
	main := run.world.transitionCalls[1]
	require.Equal(t, mainEntityKey, main.entityKey)
	require.Equal(t, "gate code_review outcome fail", main.reason)
	for _, call := range run.world.transitionCalls {
		require.NotContains(t, call.reason, sentinel)
	}
}

func TestBuildOperations_NoKickbackReason(t *testing.T) {
	const sentinel = "b097-a3 unchanged reason text: limit 40, measured 52"
	without := buildOperations(fixtureResult(), summaryNote)
	for _, op := range without {
		require.NotEqual(t, reasonRecordKind, op.kind)
	}

	result := fixtureResult()
	result.NoKickbackReason = sentinel
	with := buildOperations(result, summaryNote)

	require.Len(t, with, len(without)+1)
	require.Equal(t, operation{
		kind:         reasonRecordKind,
		itemIdentity: reasonRecordKind,
		noteType:     "review",
		content:      reasonPrefix + sentinel,
		metadata:     map[string]interface{}{"record_kind": reasonRecordKind},
	}, with[1])
}

func TestPersist_NoKickbackReasonIdempotentAndConflictReplay(t *testing.T) {
	const sentinel = "b097-a6 replay sentinel"
	run := newReasonRun(t, sentinel)
	_, err := run.persist()
	require.NoError(t, err)
	require.Len(t, run.world.notes, 3)

	// Identical replay succeeds without duplicate writes.
	res, err := run.persist()
	require.NoError(t, err)
	require.True(t, res.TransitionApplied)
	require.Len(t, run.world.notes, 3)
	require.Len(t, run.world.transitionCalls, 2)

	// Different no_kickback_reason under the same run_id fails closed.
	changed := fixtureResult()
	changed.NoKickbackReason = "different reason"
	run.req.Result = changed
	run.req.EnvelopeJSON = envelopeFor(changed)
	_, err = run.persist()
	require.Error(t, err)
	require.True(t, gaterun.IsConflict(err))
}
