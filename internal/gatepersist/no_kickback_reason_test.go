package gatepersist

import (
	"context"
	"encoding/json"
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

// reasonRun is one fixture run (finding, sweep, impact, kickback) whose
// result also carries a no_kickback_reason.
type reasonRun struct {
	world *fakeWorld
	coord *Coordinator
	req   Request
}

func newReasonRun(t *testing.T, sentinel string) reasonRun {
	t.Helper()
	world := newFakeWorld()
	world.setStatus(models.EntityTypeTask, mainEntityKey, "in_review")
	req := baseRequest(t, newTestRunDir(t))
	req.Result.NoKickbackReason = sentinel
	req.EnvelopeJSON = envelopeFor(req.Result)
	return reasonRun{world: world, coord: newTestCoordinator(world, defaultValidator()), req: req}
}

func (r reasonRun) persist() (*Result, error) {
	return r.coord.Persist(context.Background(), r.req)
}

// failAfterNote injects a crash right after the named review note commits.
func (r reasonRun) failAfterNote(t *testing.T, content string) {
	t.Helper()
	r.world.failNoteContent[noteTypeReview+"|"+content] = true
	_, err := r.persist()
	require.ErrorContains(t, err, "injected failure")
}

func (r reasonRun) noteContents() []string {
	contents := make([]string, 0, len(r.world.notes))
	for _, n := range r.world.notes {
		contents = append(contents, n.Content)
	}
	return contents
}

func (r reasonRun) mainTransitions() []transitionCall {
	var calls []transitionCall
	for _, call := range r.world.transitionCalls {
		if call.entityKey == mainEntityKey {
			calls = append(calls, call)
		}
	}
	return calls
}

func orderedNotes(sentinel string) []string {
	return []string{
		summaryNote,
		reasonPrefix + sentinel,
		"[high] errors are dropped instead of wrapped",
		"[complete] errors are dropped instead of wrapped (matching=1 fixed=1 dispositioned=0 open=0)",
		"[tech_debt/TD-042] error wrapping helper introduced (accounted)",
	}
}

// A2: the reason note sits between the gate summary and the findings, and the
// text reaches no transition reason.
func TestPersist_NoKickbackReasonOrderAndTransitionReason(t *testing.T) {
	const sentinel = "b097-a2 architect consultation on parse()"
	run := newReasonRun(t, sentinel)

	res, err := run.persist()
	require.NoError(t, err)

	require.Equal(t, orderedNotes(sentinel), run.noteContents())
	ops := buildOperations(run.req.Result, summaryNote)
	wantKinds := []string{"gate_summary", reasonRecordKind, "finding", "sweep", "impact", "kickback"}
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

// A3: the field adds exactly one operation, at index 1.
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

// A4 and A5: a crash after either of the first two notes commits resumes
// without a conflict or a duplicate. The gate-summary case is also the state a
// binary without the reason note can leave behind.
func TestPersist_NoKickbackReasonResumes(t *testing.T) {
	for _, tc := range []struct {
		name, sentinel, failAfter string
		committed                 int
	}{
		{name: "after_reason_note", sentinel: "b097-a4 resume sentinel", failAfter: reasonPrefix + "b097-a4 resume sentinel", committed: 2},
		{name: "after_gate_summary_note", sentinel: "b097-a5 upgrade sentinel", failAfter: summaryNote, committed: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run := newReasonRun(t, tc.sentinel)
			run.failAfterNote(t, tc.failAfter)
			require.Len(t, run.world.notes, tc.committed)
			require.Empty(t, run.world.transitionCalls)

			res, err := run.persist()
			require.NoError(t, err)

			require.True(t, res.TransitionApplied)
			require.Equal(t, orderedNotes(tc.sentinel), run.noteContents())
			require.Len(t, run.world.transitionCalls, 2)
			require.Len(t, run.mainTransitions(), 1)
		})
	}
}

// A6: a durable note under the reason suboperation ID with other content is a
// conflicting replay.
func TestPersist_NoKickbackReasonConflictingDurableRecordFailsClosed(t *testing.T) {
	const sentinel = "b097-a6 conflict sentinel"
	run := newReasonRun(t, sentinel)
	run.failAfterNote(t, reasonPrefix+sentinel)
	require.Len(t, run.world.notes, 2)
	state, exists, err := gaterun.LoadOperationState(run.req.RunDir)
	require.NoError(t, err)
	require.True(t, exists)

	var meta map[string]interface{}
	require.NoError(t, json.Unmarshal([]byte(*run.world.notes[1].Metadata), &meta))
	require.Equal(t, gaterun.DeriveSuboperationID(state.OperationDigest, reasonRecordKind, reasonRecordKind), meta["suboperation_id"])
	meta["content_digest"] = "another-content-digest"
	encoded, err := json.Marshal(meta)
	require.NoError(t, err)
	altered := string(encoded)
	run.world.notes[1].Metadata = &altered

	_, err = run.persist()

	var conflict *conflictingDurableRecordError
	require.ErrorAs(t, err, &conflict)
	require.Equal(t, reasonRecordKind, conflict.Kind)
	require.Len(t, run.world.notes, 2)
	require.Empty(t, run.world.transitionCalls)
}
