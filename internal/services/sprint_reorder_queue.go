package services

import (
	"context"
	"log/slog"

	"github.com/jwwelbor/shark-task-manager/internal/models"
)

// nameAssignments fills in the entity key and title of each queue row. The
// reorder is already saved, so a failed lookup leaves the rows unnamed instead
// of failing the command.
func (s *SprintService) nameAssignments(ctx context.Context, sprintID int64, queue []*models.SprintAssignment) []*models.SprintAssignment {
	if len(queue) == 0 {
		return queue
	}
	items, err := s.repo.ListBacklog(ctx, sprintID, nil, false)
	if err != nil {
		slog.Warn("could not look up entity keys for the reorder queue", "sprint_id", sprintID, "error", err)
		return queue
	}
	type entity struct {
		kind string
		id   int64
	}
	rows := make(map[entity]*models.SprintAssignment, len(queue))
	for _, row := range queue {
		rows[entity{row.EntityType, row.EntityID}] = row
	}
	for _, item := range items {
		if row := rows[entity{item.EntityType, item.EntityID}]; row != nil {
			row.Key, row.Title = item.EntityKey, item.Title
		}
	}
	return queue
}
