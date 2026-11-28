package services

// B096 preservation inventory (plan assertion A1), rows U1, U2, E1 and E3 to
// E5: the status write and the advance guard.

import (
	"context"
	"database/sql"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// preservationGuard is a transaction-aware advance-guard ledger.
type preservationGuard struct {
	consumed            bool
	checkErr, recordErr error
	recorded, deleted   []string
}

func (g *preservationGuard) WasConsumed(context.Context, string, int64, string, string, string) (bool, error) {
	return g.consumed, g.checkErr
}

func (g *preservationGuard) RecordConsumed(_ context.Context, _ string, _ int64, session, from, outcome string) error {
	if g.recordErr == nil {
		g.recorded = append(g.recorded, session+"|"+from+"|"+outcome)
	}
	return g.recordErr
}

func (g *preservationGuard) DeleteConsumed(_ context.Context, _ string, _ int64, session, from, outcome string) error {
	g.deleted = append(g.deleted, session+"|"+from+"|"+outcome)
	return nil
}

func (g *preservationGuard) WasConsumedWithTx(ctx context.Context, _ *sql.Tx, entityType string, id int64, session, from, outcome string) (bool, error) {
	return g.WasConsumed(ctx, entityType, id, session, from, outcome)
}

func (g *preservationGuard) RecordConsumedWithTx(ctx context.Context, _ *sql.Tx, entityType string, id int64, session, from, outcome string) error {
	return g.RecordConsumed(ctx, entityType, id, session, from, outcome)
}

// guarded returns the rig's service with the advance guard enabled.
func (r *preservationRig) guarded(level string, allowRepeat bool) *EntityService {
	svc := r.service(level)
	svc.SetAdvanceGuard(config.AdvanceGuardConfig{Enabled: true, AllowRepeatWithForce: allowRepeat}, r.guard)
	return svc
}

func guardedTaskMove(opts TransitionOptions) preservationMove {
	return preservationMove{level: workflow.LevelTask, target: "development", opts: opts}
}

func fullGuardOpts() TransitionOptions {
	return TransitionOptions{GuardAdvance: true, SessionID: "s1", FromStatus: "draft", Outcome: "pass"}
}

func TestB096Preservation_U1_ConditionalUpdateErrorText(t *testing.T) {
	moves := map[string]struct {
		status string
		move   preservationMove
	}{
		"unforced_bug": {status: "draft", move: preservationMove{level: workflow.LevelBug, target: "research"}},
		"terminal_reopen": {status: "completed", move: preservationMove{level: workflow.LevelTask, target: "draft",
			opts: TransitionOptions{Force: true, ForceTerminalReopen: true, FromStatus: "completed", Reason: "why"}}},
	}
	for name, tc := range moves {
		t.Run(name, func(t *testing.T) {
			rig := newPreservationRig(tc.status)
			rig.updateErr = errPreservationBoom
			_, err := rig.move(tc.move)
			require.ErrorIs(t, err, errPreservationBoom)
			require.ErrorContains(t, err, "failed to update "+tc.move.level+" status: boom")
			require.Len(t, rig.updates, 1)
			assert.Contains(t, rig.updates[0], "cas:", "the write must be conditional")
		})
	}
}

func TestB096Preservation_U2_TransactionSkipsCompensation(t *testing.T) {
	for name, stale := range map[string]bool{"stale": true, "error": false} {
		t.Run(name, func(t *testing.T) {
			rig := newPreservationRig("draft")
			rig.stale = stale
			if !stale {
				rig.updateErr = errPreservationBoom
			}
			move := guardedTaskMove(fullGuardOpts())
			move.tx = new(sql.Tx)
			_, err := rig.apply(rig.guarded(workflow.LevelTask, false), move)
			require.Error(t, err)
			assert.Len(t, rig.guard.recorded, 1)
			assert.Empty(t, rig.guard.deleted)
		})
	}
}

func TestB096Preservation_E1_TerminalReopen(t *testing.T) {
	cases := map[string]struct {
		status, from string
		want         error
	}{
		"missing_from_status": {status: "completed", want: ErrAdvanceGuardFromStatusRequired},
		"source_changed":      {status: "development", from: "completed", want: ErrAdvanceGuardStaleFromStatus},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			rig := newPreservationRig(tc.status)
			_, err := rig.move(preservationMove{level: workflow.LevelTask, target: "draft",
				opts: TransitionOptions{Force: true, ForceTerminalReopen: true, FromStatus: tc.from, Reason: "why"}})
			require.ErrorIs(t, err, tc.want)
			rig.requireNoWrite(t)
		})
	}
}

type guardRejection struct {
	edit        func(*TransitionOptions)
	ledger      preservationGuard
	allowRepeat bool
	want        error
	message     string
}

func repeatOpts(reason string) func(*TransitionOptions) {
	return func(o *TransitionOptions) { o.ForceRepeat, o.Reason = true, reason }
}

func guardRejections() map[string]guardRejection {
	return map[string]guardRejection{
		"e3_session":           {edit: func(o *TransitionOptions) { o.SessionID = " " }, want: ErrAdvanceGuardSessionRequired},
		"e3_from_status":       {edit: func(o *TransitionOptions) { o.FromStatus = " " }, want: ErrAdvanceGuardFromStatusRequired},
		"e3_stale":             {edit: func(o *TransitionOptions) { o.FromStatus = "development" }, want: ErrAdvanceGuardStaleFromStatus},
		"e4_repeat_disallowed": {edit: repeatOpts("why"), want: ErrAdvanceGuardForceRepeatNotAllowed},
		"e4_repeat_reason":     {edit: repeatOpts(" "), allowRepeat: true, want: ErrAdvanceGuardForceRepeatReasonRequired},
		"e5_outcome":           {edit: func(o *TransitionOptions) { o.Outcome = " " }, message: "advance guard requires an outcome for guarded advances"},
		"e5_check_error": {ledger: preservationGuard{checkErr: errPreservationBoom}, want: errPreservationBoom,
			message: "advance guard check failed"},
		"e5_consumed": {ledger: preservationGuard{consumed: true}, want: ErrAdvanceGuardRepeatRejected},
		"e5_record_error": {ledger: preservationGuard{recordErr: errPreservationBoom}, want: errPreservationBoom,
			message: "advance guard record failed"},
		"e5_already_consumed": {ledger: preservationGuard{recordErr: models.ErrAdvanceGuardAlreadyConsumed},
			want: ErrAdvanceGuardRepeatRejected},
	}
}

func TestB096Preservation_E3_E5_GuardRejections(t *testing.T) {
	for name, tc := range guardRejections() {
		t.Run(name, func(t *testing.T) {
			rig := newPreservationRig("draft")
			*rig.guard = tc.ledger
			opts := fullGuardOpts()
			if tc.edit != nil {
				tc.edit(&opts)
			}
			_, err := rig.apply(rig.guarded(workflow.LevelTask, tc.allowRepeat), guardedTaskMove(opts))
			require.Error(t, err)
			if tc.want != nil {
				require.ErrorIs(t, err, tc.want)
			}
			require.ErrorContains(t, err, tc.message)
			rig.requireNoWrite(t)
		})
	}
}

func TestB096Preservation_E4_RepeatAllowed(t *testing.T) {
	rig := newPreservationRig("draft")
	rig.guard.consumed = true
	opts := fullGuardOpts()
	repeatOpts("operator repeat")(&opts)
	_, err := rig.apply(rig.guarded(workflow.LevelTask, true), guardedTaskMove(opts))
	require.NoError(t, err)
	assert.Empty(t, rig.guard.recorded)
	assert.Equal(t, []string{"cas:draft>development"}, rig.updates)
}

type guardRepositoryCase struct {
	repo    AdvanceGuardRecorder
	inTx    bool
	message string
}

func TestB096Preservation_E5_GuardRepository(t *testing.T) {
	cases := map[string]guardRepositoryCase{
		"none": {message: "advance guard is enabled but no guard repository is configured"},
		"not_transaction_aware": {repo: &mockAdvanceGuardRecorder{}, inTx: true,
			message: "transactional task transition requires transaction-aware advance-guard repository"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			rig := newPreservationRig("draft")
			svc := rig.service(workflow.LevelTask)
			svc.SetAdvanceGuard(config.AdvanceGuardConfig{Enabled: true}, tc.repo)
			move := guardedTaskMove(fullGuardOpts())
			if tc.inTx {
				move.tx = new(sql.Tx)
			}
			_, err := rig.apply(svc, move)
			require.ErrorContains(t, err, tc.message)
			rig.requireNoWrite(t)
		})
	}
}
