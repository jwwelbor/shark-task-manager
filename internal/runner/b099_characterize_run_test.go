package runner

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

// P1: errors before the loop are Go errors, not failed results.
func TestB099_P1_RunReturnsGoErrorBeforeTheLoop(t *testing.T) {
	blockerErr := mockQuestionBlocker{check: func(context.Context, models.EntityType, string) (*services.QuestionBlock, error) {
		return nil, errB099
	}}
	for _, tc := range []struct {
		name, errText string
		read          b099Read
		blocker       QuestionBlockChecker
	}{
		{name: "initial status", errText: "failed to get status for " + b099Key, read: b099Read{err: errB099}},
		{name: "question check", errText: "check Question block for " + b099Key, read: b099Status("in_progress"), blocker: blockerErr},
	} {
		t.Run(tc.name, func(t *testing.T) {
			transitioner := &b099Transitioner{reads: []b099Read{tc.read}}
			deps := b099Deps(transitioner, b099Actions(nil))
			deps.QuestionBlocker = tc.blocker
			ctrl, err := NewRunController(deps)
			require.NoError(t, err)

			result, err := ctrl.Run(context.Background(), b099Key, RunOptions{EntityType: "task"})

			require.ErrorIs(t, err, errB099)
			assert.ErrorContains(t, err, tc.errText)
			assert.Nil(t, result)
			assert.Empty(t, transitioner.targets)
		})
	}
}

// P1: the refresh between two live stages fails the run at the new status.
func TestB099_P1_NextStageStatusFailure(t *testing.T) {
	transitioner := &b099Transitioner{reads: []b099Read{
		b099Status("in_progress", "ready_for_review"),
		b099Status("in_progress", "ready_for_review"),
		{err: errB099},
	}}
	deps := b099Deps(transitioner, b099Actions(map[string]string{"in_progress": config.ActionAdvanceStatus}))

	b099Run(t, deps, RunOptions{EntityType: "task"}, b099Want{
		outcome: "failed", final: "ready_for_review", phase: "next_stage_status",
		errText: "failed to refresh status for " + b099Key, completed: 1, stages: 1,
		targets: []string{"ready_for_review"},
	})
}

// P4: the advance_status paths that no earlier test reaches.
func TestB099_P4_AdvanceStatus(t *testing.T) {
	forward := b099Status("in_progress", "ready_for_review")
	for _, tc := range []struct {
		name  string
		reads []b099Read
		dry   bool
		want  b099Want
	}{
		{
			name: "dry run follows the next outcome", dry: true, reads: []b099Read{forward},
			want: b099Want{outcome: "no_action", final: "ready_for_review", completed: 1, stages: 1},
		},
		{
			name: "no transition completes", reads: []b099Read{forward, b099Status("in_progress")},
			want: b099Want{outcome: "completed", final: "in_progress"},
		},
		{
			name: "non-terminal result continues", reads: []b099Read{forward, forward, b099Status("ready_for_review")},
			want: b099Want{outcome: "no_action", final: "ready_for_review", completed: 1, stages: 1, targets: []string{"ready_for_review"}},
		},
		{
			name: "status read failure", reads: []b099Read{forward, {err: errB099}},
			want: b099Want{outcome: "failed", final: "in_progress", phase: "advance_status", errText: errB099.Error()},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			transitioner := &b099Transitioner{reads: tc.reads}
			deps := b099Deps(transitioner, b099Actions(map[string]string{"in_progress": config.ActionAdvanceStatus}))
			b099Run(t, deps, RunOptions{EntityType: "task", DryRun: tc.dry}, tc.want)
		})
	}
}
