package services

import (
	"context"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/stretchr/testify/assert"
)

func makeSizedTaskEntities(count, size int, status string, assignedAt time.Time) []AnalyticsAssignedEntity {
	sz := size
	entities := make([]AnalyticsAssignedEntity, count)
	for i := range entities {
		entities[i] = AnalyticsAssignedEntity{
			EntityType: "task",
			EntityID:   int64(i + 1),
			Status:     status,
			AssignedAt: assignedAt,
			Size:       &sz,
		}
	}
	return entities
}

func makeTaskCompletionEvents(count int, status string, ts time.Time) []AnalyticsCompletionEvent {
	events := make([]AnalyticsCompletionEvent, count)
	for i := range events {
		events[i] = AnalyticsCompletionEvent{
			EntityID:   int64(i + 1),
			EntityType: "task",
			NewStatus:  status,
			Timestamp:  ts,
		}
	}
	return events
}

func standardPriorVelocityRows() []AnalyticsVelocityRow {
	return []AnalyticsVelocityRow{
		{SprintKey: "S019", CompletedSize: 36},
		{SprintKey: "S020", CompletedSize: 38},
		{SprintKey: "S021", CompletedSize: 40},
		{SprintKey: "S022", CompletedSize: 38},
		{SprintKey: "S023", CompletedSize: 38},
	}
}

func newSummaryTestService(
	t *testing.T,
	sprintKey string,
	startDate, endDate time.Time,
	entities []AnalyticsAssignedEntity,
	events []AnalyticsCompletionEvent,
	velocityRows []AnalyticsVelocityRow,
	phaseRows []AnalyticsPhaseTimeRow,
	assertPhaseSprintID int64,
) *SprintAnalyticsService {
	t.Helper()
	sprintRepo := &MockSprintRepository{
		GetByKeyFunc: func(ctx context.Context, key string) (*models.Sprint, error) {
			return sprintHelper(sprintKey, "completed", startDate, endDate), nil
		},
	}
	analyticsRepo := &MockSprintAnalyticsRepository{
		GetSprintAssignedEntitiesFunc: func(ctx context.Context, sprintID int64) ([]AnalyticsAssignedEntity, error) {
			return entities, nil
		},
		GetCompletionEventsFunc: func(ctx context.Context, sprintID int64, start, end time.Time) ([]AnalyticsCompletionEvent, error) {
			return events, nil
		},
		GetVelocityDataFunc: func(ctx context.Context, limit int) ([]AnalyticsVelocityRow, error) {
			return velocityRows, nil
		},
	}
	if phaseRows != nil {
		analyticsRepo.GetCycleTimeByPhaseFunc = func(ctx context.Context, sprintID int64) ([]AnalyticsPhaseTimeRow, error) {
			if assertPhaseSprintID != 0 {
				assert.Equal(t, assertPhaseSprintID, sprintID)
			}
			return phaseRows, nil
		}
	}
	return NewSprintAnalyticsService(analyticsRepo, sprintRepo)
}
