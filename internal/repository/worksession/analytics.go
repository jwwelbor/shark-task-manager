package worksession

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/models"
)

// SessionStats represents session statistics for a task.
type SessionStats struct {
	TotalSessions   int
	TotalDuration   time.Duration
	AverageDuration time.Duration
	MedianDuration  time.Duration
	ActiveSession   bool
}

// SessionAnalytics represents analytics for sessions across multiple tasks.
type SessionAnalytics struct {
	TotalSessions          int
	TotalDuration          time.Duration
	AverageDuration        time.Duration
	MedianDuration         time.Duration
	TasksWithSessions      int
	TasksWithPauses        int
	AverageSessionsPerTask float64
	PauseRate              float64 // Percentage of sessions that were paused
}

// computeMedianDuration returns the statistical median of durations without mutating the input slice.
func computeMedianDuration(durations []time.Duration) time.Duration {
	if len(durations) == 0 {
		return 0
	}

	sorted := slices.Clone(durations)
	slices.Sort(sorted)

	mid := len(sorted) / 2
	if len(sorted)%2 == 1 {
		return sorted[mid]
	}
	return (sorted[mid-1] + sorted[mid]) / 2
}

// GetSessionStatsByTaskID returns session statistics for a task.
func (r *WorkSessionRepository) GetSessionStatsByTaskID(ctx context.Context, taskID int64) (*SessionStats, error) {
	sessions, err := r.GetByTaskID(ctx, taskID)
	if err != nil {
		return nil, err
	}

	if len(sessions) == 0 {
		return &SessionStats{}, nil
	}

	stats := &SessionStats{
		TotalSessions: len(sessions),
	}

	var durations []time.Duration
	var totalDuration time.Duration

	for _, session := range sessions {
		if session.IsActive() {
			stats.ActiveSession = true
		} else if session.EndedAt.Valid {
			duration := session.Duration()
			durations = append(durations, duration)
			totalDuration += duration
		}
	}

	stats.TotalDuration = totalDuration

	if len(durations) > 0 {
		stats.AverageDuration = totalDuration / time.Duration(len(durations))
		stats.MedianDuration = computeMedianDuration(durations)
	}

	return stats, nil
}

// GetSessionAnalyticsByEpic returns session analytics for all tasks in an epic.
func (r *WorkSessionRepository) GetSessionAnalyticsByEpic(ctx context.Context, epicID int64, agentType *string) (*SessionAnalytics, error) {
	query := `
		SELECT ws.id, ws.task_id, ws.agent_id, ws.started_at, ws.ended_at, ws.outcome, ws.session_notes, ws.context_snapshot, ws.created_at
		FROM work_sessions ws
		JOIN tasks t ON ws.task_id = t.id
		JOIN features f ON t.feature_id = f.id
		WHERE f.epic_id = ?
	`
	return r.queryAndAggregateAnalytics(ctx, query, epicID, agentType)
}

// GetSessionAnalyticsByFeature returns session analytics for all tasks in a feature.
func (r *WorkSessionRepository) GetSessionAnalyticsByFeature(ctx context.Context, featureID int64, agentType *string) (*SessionAnalytics, error) {
	query := `
		SELECT ws.id, ws.task_id, ws.agent_id, ws.started_at, ws.ended_at, ws.outcome, ws.session_notes, ws.context_snapshot, ws.created_at
		FROM work_sessions ws
		JOIN tasks t ON ws.task_id = t.id
		WHERE t.feature_id = ?
	`
	return r.queryAndAggregateAnalytics(ctx, query, featureID, agentType)
}

func (r *WorkSessionRepository) queryAndAggregateAnalytics(ctx context.Context, baseQuery string, entityID int64, agentType *string) (*SessionAnalytics, error) {
	query := baseQuery
	args := []interface{}{entityID}

	if agentType != nil {
		query += ` AND t.agent_type = ?`
		args = append(args, *agentType)
	}

	query += ` ORDER BY ws.started_at DESC`

	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to query work sessions: %w", err)
	}
	defer rows.Close()

	sessions, err := scanAnalyticsSessions(rows)
	if err != nil {
		return nil, err
	}

	return aggregateSessionAnalytics(sessions), nil
}

func scanAnalyticsSessions(rows *sql.Rows) ([]*models.WorkSession, error) {
	var sessions []*models.WorkSession

	for rows.Next() {
		session := &models.WorkSession{}
		err := rows.Scan(
			&session.ID,
			&session.TaskID,
			&session.AgentID,
			&session.StartedAt,
			&session.EndedAt,
			&session.Outcome,
			&session.SessionNotes,
			&session.ContextSnapshot,
			&session.CreatedAt,
		)
		if err != nil {
			return nil, fmt.Errorf("failed to scan work session: %w", err)
		}
		sessions = append(sessions, session)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating work sessions: %w", err)
	}

	return sessions, nil
}

func aggregateSessionAnalytics(sessions []*models.WorkSession) *SessionAnalytics {
	if len(sessions) == 0 {
		return &SessionAnalytics{}
	}

	taskIDs := make(map[int64]bool)
	pausedTaskIDs := make(map[int64]bool)
	var durations []time.Duration
	var totalDuration time.Duration
	pausedCount := 0

	for _, session := range sessions {
		taskIDs[session.TaskID] = true
		if isSessionPaused(session) {
			pausedTaskIDs[session.TaskID] = true
			pausedCount++
		}
		if session.EndedAt.Valid {
			duration := session.Duration()
			durations = append(durations, duration)
			totalDuration += duration
		}
	}

	analytics := &SessionAnalytics{
		TotalSessions:     len(sessions),
		TotalDuration:     totalDuration,
		TasksWithSessions: len(taskIDs),
		TasksWithPauses:   len(pausedTaskIDs),
		PauseRate:         float64(pausedCount) / float64(len(sessions)) * 100.0,
	}

	if len(durations) > 0 {
		analytics.AverageDuration = totalDuration / time.Duration(len(durations))
		analytics.MedianDuration = computeMedianDuration(durations)
	}

	if analytics.TasksWithSessions > 0 {
		analytics.AverageSessionsPerTask = float64(len(sessions)) / float64(analytics.TasksWithSessions)
	}

	return analytics
}

func isSessionPaused(session *models.WorkSession) bool {
	return session.Outcome != nil && *session.Outcome == models.SessionOutcomePaused
}
