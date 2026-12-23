package services

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TC-F02-012 / X-16 (service layer): change_card completion event reduces burndown actual_remaining.
func TestGetBurndown_ChangeCardCompletionReducesActualRemaining(t *testing.T) {
	startDate := testBase
	endDate := testBase.AddDate(0, 0, 2)
	sz5, sz8 := 5, 8
	completedAt := startDate.AddDate(0, 0, 1).Add(2 * time.Hour)

	sprintRepo := &MockSprintRepository{
		GetByKeyFunc: func(context.Context, string) (*models.Sprint, error) {
			return &models.Sprint{ID: 44, Key: "S044", Name: "Sprint 44", Status: "completed", StartDate: startDate, EndDate: endDate}, nil
		},
	}
	analyticsRepo := &MockSprintAnalyticsRepository{
		GetSprintAssignedEntitiesFunc: func(context.Context, int64) ([]AnalyticsAssignedEntity, error) {
			return []AnalyticsAssignedEntity{
				{EntityType: "change_card", EntityID: 1, AssignedAt: startDate, Size: &sz5},
				{EntityType: "task", EntityID: 1, AssignedAt: startDate, Size: &sz8},
			}, nil
		},
		GetCompletionEventsFunc: func(context.Context, int64, time.Time, time.Time) ([]AnalyticsCompletionEvent, error) {
			return []AnalyticsCompletionEvent{
				{EntityID: 1, EntityType: "change_card", NewStatus: "completed", Timestamp: completedAt},
			}, nil
		},
	}

	svc := newSprintAnalyticsServiceWithClock(analyticsRepo, sprintRepo, func() time.Time { return endDate.Add(24 * time.Hour) })
	res, err := svc.GetBurndown(context.Background(), "S044")
	require.NoError(t, err)
	require.Len(t, res.DataPoints, 3)
	assert.InDelta(t, 13.0, *res.DataPoints[0].ActualRemaining, 0.001)
	assert.InDelta(t, 8.0, *res.DataPoints[1].ActualRemaining, 0.001)
}

func newCycleTimeContractService(phases []AnalyticsPhaseTimeRow) *SprintAnalyticsService {
	startDate := time.Date(2026, 3, 18, 0, 0, 0, 0, time.UTC)
	endDate := time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC)
	return NewSprintAnalyticsService(&MockSprintAnalyticsRepository{
		GetSprintAssignedEntitiesFunc: func(context.Context, int64) ([]AnalyticsAssignedEntity, error) {
			return []AnalyticsAssignedEntity{}, nil
		},
		GetCompletionEventsFunc: func(context.Context, int64, time.Time, time.Time) ([]AnalyticsCompletionEvent, error) {
			return []AnalyticsCompletionEvent{}, nil
		},
		GetVelocityDataFunc: func(context.Context, int) ([]AnalyticsVelocityRow, error) {
			return []AnalyticsVelocityRow{}, nil
		},
		GetCycleTimeByPhaseFunc: func(context.Context, int64) ([]AnalyticsPhaseTimeRow, error) {
			return phases, nil
		},
	}, &MockSprintRepository{
		GetByKeyFunc: func(context.Context, string) (*models.Sprint, error) {
			return sprintHelper("S045", "completed", startDate, endDate), nil
		},
	})
}

func marshalSummaryJSON(t *testing.T, phases []AnalyticsPhaseTimeRow, detailed bool) map[string]any {
	t.Helper()
	res, err := newCycleTimeContractService(phases).GetSummary(context.Background(), "S045", detailed)
	require.NoError(t, err)
	raw, err := json.Marshal(res)
	require.NoError(t, err)
	var m map[string]any
	require.NoError(t, json.Unmarshal(raw, &m))
	return m
}

// TC-F02-016 (service DTO JSON contract): cycle_time_by_phase objects contain strictly
// "phase" and "average_days" (no "entity_type"), and Case 3b emits explicit JSON null.
func TestSprintSummaryResult_CycleTimeByPhaseJSONContract(t *testing.T) {
	t.Run("Case 3a populated phase-only objects", func(t *testing.T) {
		m := marshalSummaryJSON(t, []AnalyticsPhaseTimeRow{{Phase: "development", AverageDays: 4.0}}, true)
		arr, ok := m["cycle_time_by_phase"].([]any)
		require.True(t, ok, "cycle_time_by_phase must be JSON array")
		require.Len(t, arr, 1)
		obj := arr[0].(map[string]any)
		assert.Len(t, obj, 2)
		assert.Contains(t, obj, "phase")
		assert.Contains(t, obj, "average_days")
		assert.NotContains(t, obj, "entity_type")
	})

	t.Run("Case 3b empty slice marshals as explicit null", func(t *testing.T) {
		m := marshalSummaryJSON(t, []AnalyticsPhaseTimeRow{}, true)
		val, exists := m["cycle_time_by_phase"]
		assert.True(t, exists, "cycle_time_by_phase must be present, not omitted")
		assert.Nil(t, val, "cycle_time_by_phase must be JSON null when empty")
	})

	t.Run("detailed false marshals as explicit null", func(t *testing.T) {
		m := marshalSummaryJSON(t, []AnalyticsPhaseTimeRow{{Phase: "development", AverageDays: 4.0}}, false)
		val, exists := m["cycle_time_by_phase"]
		assert.True(t, exists, "cycle_time_by_phase must be present when detailed=false")
		assert.Nil(t, val, "cycle_time_by_phase must be JSON null when detailed=false")
	})
}
