package services

// B096 preservation inventory (plan assertion A1): rows Q2 to Q12 of the
// transition flow, pinned before the split of entity_service.go. The rework,
// guard and status-write rows are in the sibling preservation files.

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var errPreservationBoom = errors.New("boom")

// preservationRig records every write a transition can make.
type preservationRig struct {
	noopEntityRepo
	status    string
	stale     bool
	updateErr error
	updates   []string
	history   *preservationHistory
	notes     *preservationNotes
	guard     *preservationGuard
}

func (r *preservationRig) GetByKey(_ context.Context, key string) (models.Entity, error) {
	return &models.Task{BaseEntity: models.BaseEntity{ID: 7, Key: key}, Status: models.TaskStatus(r.status)}, nil
}

func (r *preservationRig) UpdateStatus(_ context.Context, _ int64, status string) error {
	r.updates = append(r.updates, "set:"+status)
	return r.updateErr
}

func (r *preservationRig) UpdateStatusIfCurrent(_ context.Context, _ int64, from, status string) (bool, error) {
	r.updates = append(r.updates, "cas:"+from+">"+status)
	return !r.stale, r.updateErr
}

func (r *preservationRig) GetByKeyTx(ctx context.Context, _ *sql.Tx, key string) (models.Entity, error) {
	return r.GetByKey(ctx, key)
}

func (r *preservationRig) GetByIDTx(ctx context.Context, _ *sql.Tx, id int64) (models.Entity, error) {
	return r.GetByID(ctx, id)
}

func (r *preservationRig) UpdateStatusTx(ctx context.Context, _ *sql.Tx, id int64, status string) error {
	return r.UpdateStatus(ctx, id, status)
}

func (r *preservationRig) UpdateStatusIfCurrentTx(ctx context.Context, _ *sql.Tx, id int64, from, status string) (bool, error) {
	return r.UpdateStatusIfCurrent(ctx, id, from, status)
}

// requireNoWrite asserts no status, history, note or ledger write.
func (r *preservationRig) requireNoWrite(t *testing.T) {
	t.Helper()
	assert.Empty(t, r.updates, "status writes")
	assert.Empty(t, r.history.rows, "history writes")
	assert.Empty(t, r.notes.calls, "note writes")
	assert.Empty(t, r.guard.recorded, "ledger writes")
}

// preservationHistory is a transaction-aware history recorder.
type preservationHistory struct {
	rows []*models.EntityHistory
	err  error
}

func (h *preservationHistory) Create(_ context.Context, row *models.EntityHistory) error {
	h.rows = append(h.rows, row)
	return h.err
}

func (h *preservationHistory) CreateTx(ctx context.Context, _ *sql.Tx, row *models.EntityHistory) error {
	return h.Create(ctx, row)
}

// preservationNotes is a transaction-aware rejection-note recorder.
type preservationNotes struct {
	calls []string
	docs  []*string
	err   error
}

func (n *preservationNotes) CreateRejectionNote(_ context.Context, _ models.EntityType, _, _ int64,
	from, to, reason, _ string, doc *string) (*models.EntityNote, error) {
	n.calls = append(n.calls, from+">"+to+":"+reason)
	n.docs = append(n.docs, doc)
	return &models.EntityNote{}, n.err
}

func (n *preservationNotes) CreateRejectionNoteWithTx(ctx context.Context, _ *sql.Tx, entityType models.EntityType,
	entityID, historyID int64, from, to, reason, by string, doc *string) (*models.EntityNote, error) {
	return n.CreateRejectionNote(ctx, entityType, entityID, historyID, from, to, reason, by, doc)
}

func newPreservationRig(status string) *preservationRig {
	return &preservationRig{status: status, history: &preservationHistory{}, notes: &preservationNotes{}, guard: &preservationGuard{}}
}

// service wires the rig into a shipped workflow of one level.
func (r *preservationRig) service(level string) *EntityService {
	root := workflow.NewServiceFromMultiLevel(&config.MultiLevelWorkflow{})
	return r.wire(NewEntityService(root).ForLevel(level))
}

func (r *preservationRig) wire(svc *EntityService) *EntityService {
	svc.SetHistoryRepo(r.history)
	svc.SetNoteRepo(r.notes)
	return svc
}

// preservationMove is one transition request against a rig.
type preservationMove struct {
	level, target string
	tx            *sql.Tx
	opts          TransitionOptions
	features      TransitionFeatures
}

func (r *preservationRig) apply(svc *EntityService, m preservationMove) (*TransitionResult, error) {
	entityType := models.EntityType(m.level)
	if m.tx != nil {
		return svc.TransitionStatusWithTx(context.Background(), m.tx, r, entityType, "KEY", m.target, m.opts, m.features, nil)
	}
	return svc.TransitionStatus(context.Background(), r, entityType, "KEY", m.target, m.opts, m.features, nil)
}

func (r *preservationRig) move(m preservationMove) (*TransitionResult, error) {
	return r.apply(r.service(m.level), m)
}

// backwardTask is a task transition that is backward in the shipped workflow.
func backwardTask(opts TransitionOptions) preservationMove {
	return preservationMove{level: workflow.LevelTask, target: "draft", opts: opts, features: DefaultTransitionFeatures()}
}

func TestB096Preservation_Q2_AliasSourceKeepsStoredStatus(t *testing.T) {
	rig := newPreservationRig("reported")
	result, err := rig.move(preservationMove{level: workflow.LevelBug, target: "research"})
	require.NoError(t, err)
	assert.Equal(t, "reported", result.FromStatus)
	require.Len(t, rig.history.rows, 1)
	require.NotNil(t, rig.history.rows[0].FromStatus)
	assert.Equal(t, "reported", *rig.history.rows[0].FromStatus)
	assert.Equal(t, []string{"cas:reported>research"}, rig.updates)
}

func TestB096Preservation_Q6_AdmittedBugNeedsCurrentFromStatus(t *testing.T) {
	for name, from := range map[string]string{"empty": "", "stale": "qa"} {
		t.Run(name, func(t *testing.T) {
			rig := newPreservationRig("development")
			_, err := rig.move(preservationMove{level: workflow.LevelBug, target: "code_review",
				opts: TransitionOptions{GateAdmissionVerified: true, FromStatus: from}})
			require.ErrorIs(t, err, ErrAdvanceGuardStaleFromStatus)
			rig.requireNoWrite(t)
		})
	}
}

func TestB096Preservation_Q9_TransactionHistory(t *testing.T) {
	move := preservationMove{level: workflow.LevelTask, target: "development", tx: new(sql.Tx)}
	t.Run("recorder_not_transaction_aware", func(t *testing.T) {
		rig := newPreservationRig("draft")
		svc := rig.service(workflow.LevelTask)
		svc.SetHistoryRepo(&mockEntityHistoryRecorder{})
		_, err := rig.apply(svc, move)
		require.ErrorContains(t, err, "transactional task transition requires transaction-aware history repository")
	})
	t.Run("history_error_fails_the_transition", func(t *testing.T) {
		rig := newPreservationRig("draft")
		rig.history.err = errPreservationBoom
		_, err := rig.move(move)
		require.ErrorIs(t, err, errPreservationBoom)
		require.ErrorContains(t, err, "record task transition history")
	})
}

type preservationNoteCase struct {
	status   string
	move     preservationMove
	expected []string
}

func preservationNoteCases() map[string]preservationNoteCase {
	reason := TransitionOptions{Reason: "why"}
	disabled := backwardTask(reason)
	disabled.features = SimpleTransitionFeatures()
	forced := preservationMove{level: workflow.LevelTask, target: "completed",
		opts: TransitionOptions{Force: true, Reason: "why"}, features: DefaultTransitionFeatures()}
	forward := preservationMove{level: workflow.LevelTask, target: "development", opts: reason, features: DefaultTransitionFeatures()}
	noReason := forward
	noReason.opts = TransitionOptions{}
	return map[string]preservationNoteCase{
		"backward":  {status: "development", move: backwardTask(reason), expected: []string{"development>draft:why"}},
		"forced":    {status: "draft", move: forced, expected: []string{"draft>completed:why"}},
		"disabled":  {status: "development", move: disabled},
		"forward":   {status: "draft", move: forward},
		"no_reason": {status: "draft", move: noReason},
	}
}

func TestB096Preservation_Q11_NoteConditions(t *testing.T) {
	for name, tc := range preservationNoteCases() {
		t.Run(name, func(t *testing.T) {
			rig := newPreservationRig(tc.status)
			_, err := rig.move(tc.move)
			require.NoError(t, err)
			assert.Equal(t, tc.expected, rig.notes.calls)
		})
	}
}

func TestB096Preservation_Q11_NoteDocumentPath(t *testing.T) {
	rig := newPreservationRig("development")
	_, err := rig.move(backwardTask(TransitionOptions{Reason: "why", DocumentPath: "docs/review.md"}))
	require.NoError(t, err)
	require.Len(t, rig.notes.docs, 1)
	require.NotNil(t, rig.notes.docs[0])
	assert.Equal(t, "docs/review.md", *rig.notes.docs[0])
}

func TestB096Preservation_Q11_TransactionNote(t *testing.T) {
	move := backwardTask(TransitionOptions{Reason: "why"})
	move.tx = new(sql.Tx)
	t.Run("recorder_not_transaction_aware", func(t *testing.T) {
		rig := newPreservationRig("development")
		svc := rig.service(workflow.LevelTask)
		svc.SetNoteRepo(&mockRejectionNoteCreator{})
		_, err := rig.apply(svc, move)
		require.ErrorContains(t, err, "transactional task transition requires transaction-aware rejection-note repository")
	})
	t.Run("note_error_fails_the_transition", func(t *testing.T) {
		rig := newPreservationRig("development")
		rig.notes.err = errPreservationBoom
		_, err := rig.move(move)
		require.ErrorIs(t, err, errPreservationBoom)
		require.ErrorContains(t, err, "create task rejection note")
	})
}
