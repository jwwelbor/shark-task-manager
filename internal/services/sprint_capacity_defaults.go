package services

import (
	"context"
	"log/slog"

	"github.com/jwwelbor/shark-task-manager/internal/models"
)

func (s *SprintService) applyDefaultSprintCapacity(ctx context.Context, sprintID int64) {
	if s.cfg == nil || s.cfg.SprintDefaults == nil || len(s.cfg.SprintDefaults.Capacity) == 0 || s.capacityRepo == nil {
		return
	}
	for agentType, points := range s.cfg.SprintDefaults.Capacity {
		// Capacity seeding is non-fatal so sprint creation still succeeds if a default row fails.
		if err := s.capacityRepo.SetCapacity(ctx, &models.SprintCapacity{
			SprintID:       sprintID,
			AgentType:      agentType,
			CapacityPoints: points,
		}); err != nil {
			slog.Warn("failed to seed default sprint capacity", "sprint_id", sprintID, "agent_type", agentType, "error", err)
		}
	}
}
