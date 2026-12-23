package api

// B103 A3: the transition routes send a marked rejection as 422 with its client
// message and keep every unmarked error generic.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type transitionFn func(context.Context, string, string, services.TransitionOptions) (*services.TransitionResult, error)

// transitionRoutes serves each transition route with a service that fails with err.
func transitionRoutes(err error) map[string]http.Handler {
	fail := transitionFn(func(context.Context, string, string, services.TransitionOptions) (*services.TransitionResult, error) {
		return nil, err
	})
	mux := http.NewServeMux()
	NewTaskHandler(&mockTaskService{transitionStatusFn: fail}).RegisterRoutes(mux)
	NewFeatureHandler(&mockFeatureService{transitionStatusFn: fail}).RegisterRoutes(mux)
	NewEpicHandler(&mockEpicService{transitionStatusFn: fail}).RegisterRoutes(mux)
	NewQuestionHandler(&mockQuestionService{transitionErr: err}).RegisterRoutes(mux)
	return map[string]http.Handler{
		"/api/v1/tasks/E07-F01-001/transition": mux,
		"/api/v1/features/E07-F01/transition":  mux,
		"/api/v1/epics/E07/transition":         mux,
		"/api/v1/questions/Q001/transition":    mux,
	}
}

func requireTransitionResponse(t *testing.T, err error, status int, message string) {
	t.Helper()
	for path, handler := range transitionRoutes(err) {
		w := httptest.NewRecorder()
		body := strings.NewReader(`{"target_status":"completed"}`)
		handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, path, body))
		var response ErrorResponse
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response), path)
		assert.Equal(t, status, w.Code, path)
		assert.Equal(t, message, response.Message, path)
		assert.Empty(t, response.Details, path)
	}
}

func TestB103_A3_MarkedRejectionIs422(t *testing.T) {
	messages := map[string]string{
		"remedy":             "invalid transition from 'a' to 'b'. Fix: use --force",
		"not_found_in_text":  "history record 3 not found",
		"differs_from_error": "report docs/plan/report.md is missing",
	}
	for name, message := range messages {
		t.Run(name, func(t *testing.T) {
			rejected := &services.TransitionRejectedError{ClientMessage: message,
				Err: errors.New("/srv/secret: " + message)}
			err := fmt.Errorf("outer prefix: %w", rejected)
			requireTransitionResponse(t, err, http.StatusUnprocessableEntity, message)
		})
	}
}

func TestB103_A3_UnmarkedErrorStaysGeneric(t *testing.T) {
	cases := map[string]error{
		"plain_rejection_text": errors.New("invalid transition from 'a' to 'b'. Fix: use --force"),
		"secret_chain": fmt.Errorf("%w: read history: %w", services.ErrParkingResumeUnresolved,
			errors.New("SQL secret at /srv/secret")),
	}
	for name, err := range cases {
		t.Run(name, func(t *testing.T) {
			requireTransitionResponse(t, err, http.StatusInternalServerError, "internal server error")
		})
	}
}

// B118: rejections the caller can correct are 422 with their fixed text, never
// the wrapped internal detail.
func TestB118_CorrectableRejectionIs422(t *testing.T) {
	for _, known := range []error{
		services.ErrReasonRequired, services.ErrForceReasonRequired, services.ErrAdvanceGuardSessionRequired,
		services.ErrAdvanceGuardFromStatusRequired, services.ErrAdvanceGuardRepeatRejected, services.ErrAdvanceGuardStaleFromStatus,
	} {
		err := fmt.Errorf("SQL secret at /srv/secret: %w", known)
		requireTransitionResponse(t, err, http.StatusUnprocessableEntity, known.Error())
	}
}
