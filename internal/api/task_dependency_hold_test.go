package api

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	workflowconfig "github.com/jwwelbor/shark-task-manager/internal/config/workflow"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/stretchr/testify/require"
)

func TestTaskTransitionDependencyHoldErrorProjection(t *testing.T) {
	for _, tc := range []struct {
		name    string
		cause   error
		status  int
		message string
	}{
		{"typed", fmt.Errorf("internal sentinel: %w", &models.DependencyHoldSelectionError{Cause: errors.New("task workflow blocked: set primary: true")}), http.StatusConflict, "task workflow blocked: set primary: true"},
		{"lookalike", errors.New("internal sentinel: task workflow blocked: set primary: true"), http.StatusInternalServerError, "internal server error"},
		{"feature selector", fmt.Errorf("internal sentinel: %w", &workflowconfig.AmbiguousSelectionError{Selection: "feature reopen", Candidates: []string{"secret_a", "secret_b"}}), http.StatusInternalServerError, "internal server error"},
		{"task selector no primary", fmt.Errorf("internal sentinel: %w", &models.DependencyHoldSelectionError{Cause: &workflowconfig.AmbiguousSelectionError{Selection: "task blocked", Candidates: []string{"hold_a", "hold_b"}}}), http.StatusConflict, "hold_a"},
		{"task selector multiple primaries", fmt.Errorf("internal sentinel: %w", &models.DependencyHoldSelectionError{Cause: &workflowconfig.AmbiguousSelectionError{Selection: "task blocked", Candidates: []string{"hold_a", "hold_b"}, Primaries: []string{"hold_a", "hold_b"}}}), http.StatusConflict, "hold_b"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := &mockTaskService{transitionStatusFn: func(context.Context, string, string, services.TransitionOptions) (*services.TransitionResult, error) {
				return nil, tc.cause
			}}
			req := httptest.NewRequest(http.MethodPost, "/api/v1/tasks/E07-F01-001/transition", bytes.NewBufferString(`{"target_status":"active"}`))
			rec := httptest.NewRecorder()
			newTaskHandlerMux(svc).ServeHTTP(rec, req)
			require.Equal(t, tc.status, rec.Code)
			require.Contains(t, rec.Header().Get("Content-Type"), "application/json")
			require.Contains(t, rec.Body.String(), tc.message)
			require.NotContains(t, rec.Body.String(), "internal sentinel")
			require.NotContains(t, rec.Body.String(), "secret_a")
		})
	}
}
