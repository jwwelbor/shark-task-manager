package services

import (
	"context"
	"database/sql"
	"log/slog"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/test"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"github.com/stretchr/testify/require"
)

type reviewReworkRejectionCase struct {
	name       string
	target     string
	leaseErr   error
	wantErr    error
	wantVerify bool
	question   *QuestionBlock
}

func assertReviewReworkRejectionCase(t *testing.T, tc reviewReworkRejectionCase) {
	t.Helper()
	db := test.NewIsolatedTestDB(t)
	tx, err := db.Begin()
	require.NoError(t, err)
	defer tx.Rollback()

	currentStatus := "completed"
	updated := false
	repo := &mockEntityRepo{
		getByKeyFn: func(context.Context, string) (models.Entity, error) {
			return &models.Task{BaseEntity: models.BaseEntity{ID: 42, Key: "T-E01-F01-001"}, Status: models.TaskStatus(currentStatus)}, nil
		},
		updateStatusIfCurrentFn: func(_ context.Context, _ int64, expected, target string) (bool, error) {
			updated = true
			if currentStatus != expected {
				return false, nil
			}
			currentStatus = target
			return true, nil
		},
	}
	verified := false
	verifier := parentLeaseTxVerifierFunc(func(context.Context, *sql.Tx, models.EntityType, string, string) error {
		verified = true
		return tc.leaseErr
	})
	parent := ParentLeaseAuthority{EntityType: models.EntityTypeFeature, EntityKey: "E01-F01", SessionID: "parent-session"}
	svc := NewEntityService(workflow.NewService("")).ForLevel(workflow.LevelTask)
	svc.SetReviewReworkQuestionBlocker(reviewReworkQuestionBlockerFunc(func(_ context.Context, gotTx *sql.Tx, _ models.EntityType, _ string, _ int64) (*QuestionBlock, error) {
		require.Same(t, tx, gotTx)
		return tc.question, nil
	}))
	_, err = svc.TransitionReviewReworkWithTx(context.Background(), tx, repo, models.EntityTypeTask,
		"T-E01-F01-001", "fail", tc.target, TransitionOptions{Reason: "review found rework"},
		SimpleTransitionFeatures(), nil, parent, verifier)
	require.ErrorIs(t, err, tc.wantErr)
	require.Equal(t, tc.wantVerify, verified)
	require.False(t, updated, "rejected review rework must not write the child")
	require.Equal(t, "completed", currentStatus)
}

const backwardTestEpicConfigJSON = `{
	"epic_workflow": {
		"status_flow_version": "1.0",
		"require_rejection_reason": true,
		"status_flow": {
			"draft": ["active"],
			"active": ["draft", "completed", "archived"],
			"completed": ["archived"],
			"archived": []
		},
		"status_metadata": {
			"draft": {"color": "gray", "description": "Epic created", "phase": "planning"},
			"active": {"color": "blue", "description": "Epic in progress", "phase": "development"},
			"completed": {"color": "green", "description": "All features complete", "phase": "done"},
			"archived": {"color": "gray", "description": "Epic archived", "phase": "done"}
		},
		"special_statuses": {
			"_start_": ["draft"],
			"_complete_": ["completed", "archived"]
		}
	}
}`

func assertTransitionHistoryRecord(t *testing.T, h *models.EntityHistory) {
	t.Helper()
	if h.EntityType != models.EntityTypeFeature {
		t.Errorf("expected entity_type 'feature', got %q", h.EntityType)
	}
	if h.EntityID != 42 {
		t.Errorf("expected entity_id 42, got %d", h.EntityID)
	}
	if h.FromStatus == nil || *h.FromStatus != "draft" {
		t.Errorf("expected from_status 'draft', got %v", h.FromStatus)
	}
	if h.ToStatus == "" {
		t.Error("expected non-empty to_status")
	}
	if h.ChangedBy == nil || *h.ChangedBy != "agent-ba" {
		t.Errorf("expected changed_by 'agent-ba', got %v", h.ChangedBy)
	}
	if h.Forced {
		t.Error("expected forced=false")
	}
	if h.ChangedAt.IsZero() {
		t.Error("expected non-zero changed_at")
	}
}

func assertSlogWarnHasErrorAttr(t *testing.T, handler *capturingSlogHandler) {
	t.Helper()
	var found bool
	handler.mu.Lock()
	for _, r := range handler.records {
		if r.Level == slog.LevelWarn {
			r.Attrs(func(a slog.Attr) bool {
				if a.Key == "error" {
					found = true
					return false
				}
				return true
			})
		}
	}
	handler.mu.Unlock()
	if !found {
		t.Error("B006 regression: rejection note error was silently discarded (not logged via slog.Warn with 'error' attribute)")
	}
}

func (m *mockEntityRepo) GetByKeyTx(ctx context.Context, _ *sql.Tx, key string) (models.Entity, error) {
	return m.GetByKey(ctx, key)
}

func (m *mockEntityRepo) GetByIDTx(ctx context.Context, _ *sql.Tx, id int64) (models.Entity, error) {
	return m.GetByID(ctx, id)
}

func (m *mockEntityRepo) UpdateStatusTx(ctx context.Context, _ *sql.Tx, id int64, status string) error {
	return m.UpdateStatus(ctx, id, status)
}

func (m *mockEntityRepo) UpdateStatusIfCurrentTx(ctx context.Context, _ *sql.Tx, id int64, expected, next string) (bool, error) {
	return m.UpdateStatusIfCurrent(ctx, id, expected, next)
}
