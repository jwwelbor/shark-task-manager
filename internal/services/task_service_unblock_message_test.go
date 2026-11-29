package services

import (
	"context"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// B101: task next-status parses the auto-unblocked keys out of this message, so
// its exact wording is a contract with the CLI.
func TestTaskService_TransitionStatus_AutoUnblockMessageFormat_B101(t *testing.T) {
	mockRepo := &MockTaskRepository{
		GetByKeyFunc: func(ctx context.Context, key string) (*models.Task, error) {
			return &models.Task{
				BaseEntity: models.BaseEntity{ID: 11, Key: "T-E07-F01-011"},
				Status:     "development",
				FeatureID:  10,
			}, nil
		},
		StatusUpdateRawFunc: func(ctx context.Context, params models.StatusUpdateParams) ([]string, error) {
			return []string{"T-E07-F01-012", "T-E07-F01-013"}, nil
		},
	}
	svc := NewTaskService(mockRepo, NewEntityService(newMockWorkflowService()), nil)

	result, err := svc.TransitionStatus(context.Background(), "T-E07-F01-011", "completed", TransitionOptions{})

	require.NoError(t, err)
	assert.Equal(t,
		"Transitioned: development -> completed (auto-unblocked: T-E07-F01-012, T-E07-F01-013)",
		result.Message)
}
