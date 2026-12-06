package services

import (
	"context"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// B110: the reason synthesized by the shared flow must reach the task's own
// durable writer (StatusUpdateParams.RejectionReason, which feeds task_history
// and the repository rejection note), for guarded and unguarded writes alike.
func TestB110_TaskServiceWritersCarrySynthesizedReason(t *testing.T) {
	cases := map[string]TransitionOptions{
		"unguarded": {Outcome: "fail", SynthesizeBackwardReason: "fail"},
		"guarded": {Outcome: "fail", SynthesizeBackwardReason: "fail",
			SessionID: "s1", FromStatus: "development", GuardAdvance: true},
	}
	for name, opts := range cases {
		t.Run(name, func(t *testing.T) {
			var got []models.StatusUpdateParams
			repo := &MockTaskRepository{
				GetByKeyFunc: func(context.Context, string) (*models.Task, error) {
					return &models.Task{BaseEntity: models.BaseEntity{ID: 8, Key: "T-E07-F01-008"},
						Status: "development", FeatureID: 10}, nil
				},
				StatusUpdateRawFunc: func(_ context.Context, p models.StatusUpdateParams) ([]string, error) {
					got = append(got, p)
					return nil, nil
				},
			}
			wf := workflow.NewServiceFromMultiLevel(&config.MultiLevelWorkflow{})
			entitySvc := NewEntityService(wf)
			if opts.GuardAdvance {
				entitySvc.SetAdvanceGuard(config.AdvanceGuardConfig{Enabled: true, Mode: config.AdvanceGuardModeSessionFromStatus}, b110Ledger{})
			}
			svc := NewTaskService(repo, entitySvc, nil)

			res, err := svc.TransitionStatus(context.Background(), "T-E07-F01-008", "draft", opts)

			require.NoError(t, err)
			assert.Equal(t, "release outcome: fail", res.Reason)
			require.Len(t, got, 1)
			require.NotNil(t, got[0].RejectionReason)
			assert.Equal(t, "release outcome: fail", *got[0].RejectionReason)
			assert.True(t, got[0].Guarded, "source CAS applies independently of replay-guard configuration")
		})
	}
}

// b110Ledger is a replay ledger that has consumed nothing.
type b110Ledger struct{}

func (b110Ledger) WasConsumed(context.Context, string, int64, string, string, string) (bool, error) {
	return false, nil
}
func (b110Ledger) RecordConsumed(context.Context, string, int64, string, string, string) error {
	return nil
}
func (b110Ledger) DeleteConsumed(context.Context, string, int64, string, string, string) error {
	return nil
}
