package viewer

// B103 A4: the viewer transition routes send a marked rejection as 422 with its
// client message and keep every unmarked error generic.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func requireViewerTransitionResponse(t *testing.T, err error, status int, message string) {
	t.Helper()
	fail := func(context.Context, string, string, services.TransitionOptions) (*services.TransitionResult, error) {
		return nil, err
	}
	mux := newMutationHandlerMux(&mockMutationServicer{
		transitionEpicFn: fail, transitionFeatureFn: fail, transitionTaskFn: fail,
	})
	for _, entity := range []string{"epics/E07", "features/E07-F01", "tasks/E07-F01-001"} {
		path := "/api/v1/viewer/" + entity + "/transition"
		w := httptest.NewRecorder()
		body := bytes.NewBufferString(`{"target_status":"completed"}`)
		mux.ServeHTTP(w, httptest.NewRequest(http.MethodPost, path, body))
		var response struct {
			Message string `json:"message"`
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response), path)
		assert.Equal(t, status, w.Code, path)
		assert.Equal(t, message, response.Message, path)
		assert.NotContains(t, w.Body.String(), "secret", path)
	}
}

func TestB103_A4_MarkedRejectionIs422(t *testing.T) {
	messages := map[string]string{
		"remedy":             "invalid transition from 'a' to 'b'. Fix: use --force",
		"not_found_in_text":  "history record 3 not found",
		"conflict_substring": "self conflict duplicate cycle",
	}
	for name, message := range messages {
		t.Run(name, func(t *testing.T) {
			rejected := &services.TransitionRejectedError{ClientMessage: message,
				Err: errors.New("/srv/secret: " + message)}
			err := fmt.Errorf("outer prefix: %w", rejected)
			requireViewerTransitionResponse(t, err, http.StatusUnprocessableEntity, message)
		})
	}
}

func TestB103_A4_UnmarkedErrorStaysGeneric(t *testing.T) {
	cases := map[string]error{
		"plain_rejection_text": errors.New("invalid transition from 'a' to 'b'. Fix: use --force"),
		"secret_chain": fmt.Errorf("%w: read history: %w", services.ErrParkingResumeUnresolved,
			errors.New("SQL secret at /srv/secret")),
	}
	for name, err := range cases {
		t.Run(name, func(t *testing.T) {
			requireViewerTransitionResponse(t, err, http.StatusInternalServerError, "mutation failed")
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
		requireViewerTransitionResponse(t, err, http.StatusUnprocessableEntity, known.Error())
	}
}
