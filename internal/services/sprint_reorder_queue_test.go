package services

import (
	"context"
	"errors"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/sprint"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"github.com/stretchr/testify/require"
)

// B107: the reorder queue must say which entity is on each row. IDs are only
// unique within an entity type, so a task and a bug can share one.
func TestB107_ReorderQueueNamesEachEntity(t *testing.T) {
	reorder := func(items []*sprint.BacklogItem, lookupErr error) []*models.SprintAssignment {
		rows := []*models.SprintAssignment{
			makeAssignment(1, 10, "task", 102, intPtr(1)),
			makeAssignment(2, 10, "bug", 102, intPtr(2)),
		}
		repo := &MockSprintRepository{
			GetByKeyFunc:       func(context.Context, string) (*models.Sprint, error) { return makeActiveSprint(10, "S001"), nil },
			GetTaskIDByKeyFunc: func(context.Context, string) (int64, error) { return 102, nil },
			GetActiveAssignmentFunc: func(context.Context, string, int64) (*models.SprintAssignment, error) {
				return rows[0], nil
			},
			ListOrderedAssignmentsFunc: func(context.Context, int64) ([]*models.SprintAssignment, error) { return rows, nil },
			ListBacklogFunc: func(context.Context, int64, *string, bool, ...string) ([]*sprint.BacklogItem, error) {
				return items, lookupErr
			},
		}
		svc := NewSprintService(repo, workflow.NewService(""), nil, nil, nil)
		_, queue, err := svc.ReorderAssignment(context.Background(), "S001", "E07-F01-001", ReorderTarget{Position: intPtr(1)})
		require.NoError(t, err)
		require.Len(t, queue, 2)
		return queue
	}

	queue := reorder([]*sprint.BacklogItem{
		{EntityType: "bug", EntityID: 102, EntityKey: "B102", Title: "Crash on save"},
		{EntityType: "task", EntityID: 102, EntityKey: "T-E07-F01-001", Title: "Add login"},
	}, nil)
	require.Equal(t, []string{"T-E07-F01-001", "Add login", "B102", "Crash on save"},
		[]string{queue[0].Key, queue[0].Title, queue[1].Key, queue[1].Title})

	unnamed := reorder(nil, errors.New("database is locked"))
	require.Empty(t, unnamed[0].Key, "the saved move must survive a failed lookup")
}
