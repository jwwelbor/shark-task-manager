package services

import (
	"context"
	"errors"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/stretchr/testify/require"
)

const b117LookupKey = "T-E01-F01-002"

func TestB117C03DistinguishesConfirmedUnmetPrerequisite(t *testing.T) {
	repo := &MockTaskRepository{
		GetByKeyFunc: func(context.Context, string) (*models.Task, error) {
			return &models.Task{BaseEntity: models.BaseEntity{Key: b117LookupKey}, Status: "draft"}, nil
		},
		GetTaskDependenciesFunc: func(_ context.Context, key string) ([]*models.Task, error) {
			require.Equal(t, b117LookupKey, key)
			return []*models.Task{{BaseEntity: models.BaseEntity{Key: "T-E01-F01-001"}, Status: "draft"}}, nil
		},
	}
	svc := NewTaskService(repo, NewEntityService(newMockWorkflowService()), nil)
	info, err := svc.GetNextStatus(context.Background(), b117LookupKey)
	require.Nil(t, info)
	var unmet *unmetTaskDependencyError
	require.ErrorAs(t, err, &unmet)
	require.Equal(t, "T-E01-F01-001", unmet.prerequisiteKey)
	require.ErrorContains(t, err, "dependency not met")

	forced, err := svc.GetNextStatusIgnoringUnmetDependencies(context.Background(), b117LookupKey)
	require.NoError(t, err)
	require.Equal(t, "draft", forced.CurrentStatus)
	require.Contains(t, forced.TargetStatuses(), "development")
}

func TestB117C03ForcedLookupPreservesReadFailureIdentity(t *testing.T) {
	cause := errors.New("dependency not met text in a read failure")
	for _, failure := range []string{"prerequisite read", "task lookup", "missing task"} {
		t.Run(failure, func(t *testing.T) {
			dependencyReads := 0
			repo := &MockTaskRepository{
				GetByKeyFunc: func(context.Context, string) (*models.Task, error) {
					switch failure {
					case "task lookup":
						return nil, cause
					case "missing task":
						return nil, nil
					default:
						return &models.Task{BaseEntity: models.BaseEntity{Key: b117LookupKey}, Status: "draft"}, nil
					}
				},
				GetTaskDependenciesFunc: func(context.Context, string) ([]*models.Task, error) {
					dependencyReads++
					return nil, cause
				},
			}
			svc := NewTaskService(repo, NewEntityService(newMockWorkflowService()), nil)
			info, err := svc.GetNextStatusIgnoringUnmetDependencies(context.Background(), b117LookupKey)
			require.Nil(t, info)
			switch failure {
			case "prerequisite read":
				require.ErrorIs(t, err, cause)
				require.ErrorContains(t, err, "failed to get dependencies for task "+b117LookupKey)
				require.Equal(t, 1, dependencyReads)
			case "task lookup":
				require.ErrorIs(t, err, cause)
				require.Zero(t, dependencyReads)
			case "missing task":
				require.EqualError(t, err, "task not found: "+b117LookupKey)
				require.Zero(t, dependencyReads)
			}
		})
	}
}
