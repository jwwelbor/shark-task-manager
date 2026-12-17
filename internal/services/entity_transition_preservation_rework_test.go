package services

// B096 preservation inventory (plan assertion A1), rows Q3 and Q4: the order of
// the review-rework rejections and the options the configured route sets.

import (
	"context"
	"database/sql"
	"maps"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// reworkAttempt is one rework request against a completed task, whose shipped
// route for outcome "fail" is "development". The zero value of each field is
// the accepting one.
type reworkAttempt struct {
	opts        TransitionOptions
	outcome     string
	target      string
	undefined   bool // the configured route names an undefined status
	noBlocker   bool
	blocker     *QuestionBlock
	blockerErr  error
	leaseErr    error
	directCall  bool // call the flow with a route that holds no blocker
	wantErr     error
	wantMessage string
}

func (a reworkAttempt) workflowService() *workflow.Service {
	root := workflow.NewServiceFromMultiLevel(&config.MultiLevelWorkflow{})
	if !a.undefined {
		return root
	}
	wf := *root.ForLevel(workflow.LevelTask).GetWorkflow()
	steps := maps.Clone(wf.Steps)
	step := *steps["completed"]
	step.ReworkOutcomes = map[string]string{"fail": "nowhere"}
	steps["completed"] = &step
	wf.Steps = steps
	return workflow.NewServiceFromMultiLevel(&config.MultiLevelWorkflow{Task: &wf})
}

func (a reworkAttempt) run(rig *preservationRig) error {
	svc := rig.wire(NewEntityService(a.workflowService()).ForLevel(workflow.LevelTask))
	blocker := reviewReworkQuestionBlockerFunc(func(context.Context, *sql.Tx, models.EntityType, string, int64) (*QuestionBlock, error) {
		return a.blocker, a.blockerErr
	})
	if !a.noBlocker {
		svc.SetReviewReworkQuestionBlocker(blocker)
	}
	verifier := parentLeaseTxVerifierFunc(func(context.Context, *sql.Tx, models.EntityType, string, string) error {
		return a.leaseErr
	})
	parent := ParentLeaseAuthority{EntityType: models.EntityTypeFeature, EntityKey: "E01-F01", SessionID: "parent"}
	outcome, target := a.outcome, a.target
	if outcome == "" {
		outcome = "fail"
	}
	if target == "" {
		target = "development"
	}
	if a.directCall {
		_, err := svc.transitionStatus(context.Background(), new(sql.Tx), rig, models.EntityTypeTask, "KEY", target,
			a.opts, SimpleTransitionFeatures(), nil, &reviewReworkRoute{outcomeKey: outcome, targetAssertion: target}, &parent, verifier)
		return err
	}
	_, err := svc.TransitionReviewReworkWithTx(context.Background(), new(sql.Tx), rig, models.EntityTypeTask, "KEY",
		outcome, target, a.opts, SimpleTransitionFeatures(), nil, parent, verifier)
	return err
}

// Each case also makes the next check in the order fail, so the expected error
// proves which runs first.
func reworkRejections() map[string]reworkAttempt {
	forced := TransitionOptions{Force: true}
	block := &QuestionBlock{QuestionKey: "Q001"}
	return map[string]reworkAttempt{
		"force_before_route": {opts: forced, outcome: "missing", wantErr: ErrReviewReworkForceNotAllowed},
		"terminal_reopen":    {opts: TransitionOptions{ForceTerminalReopen: true}, outcome: "missing", wantErr: ErrReviewReworkForceNotAllowed},
		"missing_route_before_target": {outcome: "missing", target: "draft", wantErr: ErrReviewReworkRouteMissing,
			wantMessage: `no rework outcome "missing"`},
		"undefined_target_before_mismatch": {undefined: true, target: "draft", wantErr: ErrReviewReworkRouteMissing,
			wantMessage: `configured target "nowhere" is not a status`},
		"mismatch_before_blocker": {target: "draft", blocker: block, wantErr: ErrReviewReworkTargetMismatch},
		"nil_route_blocker": {directCall: true, leaseErr: errPreservationBoom,
			wantMessage: "transaction-bound Question blocker is required"},
		"nil_service_blocker": {noBlocker: true, leaseErr: errPreservationBoom,
			wantMessage: "transaction-bound Question blocker is required"},
		"blocker_error_before_block": {blocker: block, blockerErr: errPreservationBoom, wantErr: errPreservationBoom,
			wantMessage: "check Question hold in transaction"},
		"blocked_before_lease": {blocker: block, leaseErr: errPreservationBoom, wantErr: ErrReviewReworkQuestionBlocked},
		"lease":                {leaseErr: errPreservationBoom, wantErr: ErrReviewReworkLeaseUnauthorized},
	}
}

func TestB096Preservation_Q3_ReworkRejectionOrder(t *testing.T) {
	for name, attempt := range reworkRejections() {
		t.Run(name, func(t *testing.T) {
			rig := newPreservationRig("completed")
			err := attempt.run(rig)
			require.Error(t, err)
			if attempt.wantErr != nil {
				require.ErrorIs(t, err, attempt.wantErr)
			}
			require.ErrorContains(t, err, attempt.wantMessage)
			rig.requireNoWrite(t)
		})
	}
}

// Q4: the route overrides the caller's session, from-status, outcome and guard
// flag, and supplies the target.
func TestB096Preservation_Q4_ReworkRouteSetsGuardOptions(t *testing.T) {
	rig := newPreservationRig("completed")
	svc := rig.guarded(workflow.LevelTask, false)
	svc.SetReviewReworkQuestionBlocker(reviewReworkQuestionBlockerFunc(
		func(context.Context, *sql.Tx, models.EntityType, string, int64) (*QuestionBlock, error) {
			return nil, nil
		}))
	verifier := parentLeaseTxVerifierFunc(func(context.Context, *sql.Tx, models.EntityType, string, string) error { return nil })
	parent := ParentLeaseAuthority{EntityType: models.EntityTypeFeature, EntityKey: "E01-F01", SessionID: "parent"}
	stale := TransitionOptions{SessionID: "caller", FromStatus: "draft", Outcome: "caller", Reason: "review"}
	result, err := svc.TransitionReviewReworkWithTx(context.Background(), new(sql.Tx), rig, models.EntityTypeTask, "KEY",
		"fail", "development", stale, SimpleTransitionFeatures(), nil, parent, verifier)
	require.NoError(t, err)
	assert.Equal(t, "development", result.ToStatus)
	assert.Equal(t, []string{"parent|completed|fail"}, rig.guard.recorded, "guard on, with the route's tuple")
	assert.Equal(t, []string{"cas:completed>development"}, rig.updates)
}

func TestResolveReworkTarget_DerivesTargetWhenAssertionEmpty(t *testing.T) {
	rig := newPreservationRig("completed")
	svc := rig.guarded(workflow.LevelTask, false)
	svc.SetReviewReworkQuestionBlocker(reviewReworkQuestionBlockerFunc(
		func(context.Context, *sql.Tx, models.EntityType, string, int64) (*QuestionBlock, error) {
			return nil, nil
		}))
	verifier := parentLeaseTxVerifierFunc(func(context.Context, *sql.Tx, models.EntityType, string, string) error { return nil })
	parent := ParentLeaseAuthority{EntityType: models.EntityTypeFeature, EntityKey: "E01-F01", SessionID: "parent"}
	result, err := svc.TransitionReviewReworkWithTx(context.Background(), new(sql.Tx), rig, models.EntityTypeTask, "KEY",
		"fail", "", TransitionOptions{Reason: "review"}, SimpleTransitionFeatures(), nil, parent, verifier)
	require.NoError(t, err)
	assert.Equal(t, "development", result.ToStatus)
	assert.Equal(t, []string{"cas:completed>development"}, rig.updates)
}
