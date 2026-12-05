package server

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/tests/b117witness"
	"github.com/stretchr/testify/require"
)

const b117ChildKey = "T-E01-F01-001"

type b117RouteAuthority struct {
	t          *testing.T
	taskID     int64
	questionTx *sql.Tx
	leaseTx    *sql.Tx
	question   bool
	leaseStale bool
}

func (a *b117RouteAuthority) CheckWithTx(_ context.Context, tx *sql.Tx, entityType models.EntityType, key string, id int64) (*services.QuestionBlock, error) {
	require.NotNil(a.t, tx)
	require.Equal(a.t, models.EntityTypeTask, entityType)
	require.Equal(a.t, b117ChildKey, key)
	require.Equal(a.t, a.taskID, id)
	a.questionTx = tx
	if a.question {
		return &services.QuestionBlock{QuestionKey: "Q001"}, nil
	}
	return nil, nil
}

func (a *b117RouteAuthority) VerifySessionWithTx(_ context.Context, tx *sql.Tx, entityType models.EntityType, key, sessionID string) error {
	require.Same(a.t, a.questionTx, tx)
	require.Equal(a.t, models.EntityTypeFeature, entityType)
	require.Equal(a.t, "E01-F01", key)
	require.Equal(a.t, "B117-parent-session", sessionID)
	a.leaseTx = tx
	if a.leaseStale {
		return errors.New("B117 stale parent lease")
	}
	return nil
}

func TestB117C08TaskReworkPreservesAuthorityAndTransaction(t *testing.T) {
	for _, tc := range []struct {
		name, target   string
		blocked, stale bool
		expected       error
	}{
		{"configured route", "development", false, false, nil},
		{"stale parent", "development", false, true, services.ErrReviewReworkLeaseUnauthorized},
		{"blocking question", "development", true, false, services.ErrReviewReworkQuestionBlocked},
		{"target mismatch", "draft", false, false, services.ErrReviewReworkTargetMismatch},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := newProgressCoherencyFixture(t, "completed", "completed", 100)
			b117WireTaskRoutes(t, fixture, b117TaskRoutes)
			taskID := insertProgressTask(t, fixture.db, fixture.featureID, "completed")
			authority := &b117RouteAuthority{t: t, taskID: taskID, question: tc.blocked, leaseStale: tc.stale}
			svc := fixture.services.TaskService
			indexCalls := 0
			svc.SetSearchIndexer(b117TaskIndexer(func(models.EntityType, int64) error { indexCalls++; return nil }))
			svc.SetReviewReworkQuestionBlocker(authority)
			parent := services.ParentLeaseAuthority{EntityType: models.EntityTypeFeature, EntityKey: "E01-F01", SessionID: "B117-parent-session"}
			result, err := svc.TransitionReviewRework(context.Background(), b117ChildKey, "fail", tc.target,
				"B117 review rework", "reviewer", parent, authority)
			if tc.expected != nil {
				require.ErrorIs(t, err, tc.expected)
				require.Nil(t, result)
				require.Zero(t, indexCalls)
				b117AssertUnchangedProgress(t, fixture, taskID, "completed", "completed", 100)
				return
			}
			require.NoError(t, err)
			require.NotNil(t, authority.leaseTx)
			b117AssertAppliedChildRework(t, fixture, taskID, result)
		})
	}
	b117witness.Record(t, "C08.TaskReworkPreservesAuthorityAndTransaction")
}

func b117AssertAppliedChildRework(t *testing.T, fixture *progressCoherencyFixture, taskID int64, result *services.TransitionResult) {
	t.Helper()
	require.True(t, result.Transitioned)
	require.Equal(t, "completed", result.FromStatus)
	require.Equal(t, "development", result.ToStatus)
	require.False(t, result.IsForced)
	require.Equal(t, "development", entityStatus(t, fixture.db, "tasks", taskID))
	require.Equal(t, 1, rowCount(t, fixture.db, "task_history", "task_id = ? AND new_status = 'development'", taskID))
	require.Equal(t, 1, rowCount(t, fixture.db, "entity_history", "entity_type='task' AND entity_id=? AND changed_by='reviewer'", taskID))
	require.Equal(t, 1, rowCount(t, fixture.db, "advance_guard_consumptions",
		"entity_type='task' AND entity_id=? AND session_id='B117-parent-session' AND from_status='completed' AND outcome='fail'", taskID))
}
