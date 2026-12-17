package gatepersist

import (
	"context"
	"database/sql"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/stretchr/testify/require"
)

type nonTxStatusTransitioner struct{}

func (nonTxStatusTransitioner) TransitionStatus(context.Context, string, string, services.TransitionOptions) (*services.TransitionResult, error) {
	return nil, nil
}

type nonTxQuestionBlocker struct{}

func (nonTxQuestionBlocker) Check(context.Context, models.EntityType, string) (*services.QuestionBlock, error) {
	return nil, nil
}

type nonTxStatusReader struct{}

func (nonTxStatusReader) CurrentStatus(context.Context, models.EntityType, string) (string, error) {
	return "todo", nil
}

func TestTxFailClosed_NonTxCollaboratorsReturnExplicitErrors(t *testing.T) {
	ctx := context.Background()
	tx := new(sql.Tx)
	wf := testWorkflowService(t)
	registry := services.NewEntityRegistry()
	registry.Register(models.EntityTypeTask, &fakeTaskRepo{task: &models.Task{BaseEntity: models.BaseEntity{ID: 1, Key: "T-E01-F01-001"}, Status: "todo"}})
	entitySvc := services.NewEntityService(wf)

	transitioner := NewEntityServiceTransitioner(entitySvc, registry, wf)

	_, err := transitioner.CurrentStatusWithTx(ctx, tx, models.EntityTypeTask, "T-E01-F01-001")
	require.Error(t, err)
	require.Contains(t, err.Error(), "does not support transactions")

	_, err = transitioner.ResolveEntityIDWithTx(ctx, tx, models.EntityTypeTask, "T-E01-F01-001")
	require.Error(t, err)
	require.Contains(t, err.Error(), "does not support transactions")

	transitioner.SetTypedTransitioners(func(models.EntityType) StatusTransitioner {
		return nonTxStatusTransitioner{}
	})
	_, _, err = transitioner.applyTransitionWithTx(ctx, tx, models.EntityTypeTask, "T-E01-F01-001", "completed", services.TransitionOptions{})
	require.Error(t, err)
	require.Contains(t, err.Error(), "does not support transactions")

	coord := &Coordinator{
		Status:          nonTxStatusReader{},
		QuestionBlocker: nonTxQuestionBlocker{},
		Identity:        transitioner,
	}

	err = coord.checkKickbackQuestionWithTx(ctx, tx, models.EntityTypeTask, "T-E01-F01-001")
	require.Error(t, err)
	require.Contains(t, err.Error(), "does not support transactions")

	_, err = coord.currentStatus(ctx, tx, models.EntityTypeTask, "T-E01-F01-001")
	require.Error(t, err)
	require.Contains(t, err.Error(), "does not support transactions")
}
