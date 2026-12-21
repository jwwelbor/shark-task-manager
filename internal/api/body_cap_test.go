package api

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

func oversizedJSONPayload() []byte {
	return append(append([]byte(`{"title":"`), bytes.Repeat([]byte("a"), MaxRequestBodyBytes+1)...), []byte(`"}`)...)
}

func exactLimitJSONPayload() []byte {
	const prefix = `{"title":"`
	const suffix = `"}`
	pad := MaxRequestBodyBytes - len(prefix) - len(suffix)
	return append(append([]byte(prefix), bytes.Repeat([]byte("a"), pad)...), []byte(suffix)...)
}

func TestCoreHandlers_RejectOversizedBodyWith413(t *testing.T) {
	payload := oversizedJSONPayload()

	t.Run("epic create", func(t *testing.T) {
		called := false
		h := NewEpicHandler(&mockEpicService{
			createEpicFn: func(context.Context, services.CreateEpicInput) (*models.Epic, error) {
				called = true
				return &models.Epic{}, nil
			},
		})
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/v1/epics", bytes.NewReader(payload))
		h.CreateEpic(rec, req)
		if rec.Code != http.StatusRequestEntityTooLarge || called {
			t.Fatalf("status=%d called=%v, want 413 and called=false", rec.Code, called)
		}
	})

	t.Run("feature create", func(t *testing.T) {
		h := NewFeatureHandler(&mockFeatureService{})
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/v1/features", bytes.NewReader(payload))
		h.CreateFeature(rec, req)
		if rec.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("status = %d, want 413", rec.Code)
		}
	})

	t.Run("task create", func(t *testing.T) {
		h := NewTaskHandler(&mockTaskService{})
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/v1/tasks", bytes.NewReader(payload))
		h.CreateTask(rec, req)
		if rec.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("status = %d, want 413", rec.Code)
		}
	})

	t.Run("question create", func(t *testing.T) {
		h := NewQuestionHandler(&mockQuestionService{})
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/v1/questions", bytes.NewReader(payload))
		h.CreateQuestion(rec, req)
		if rec.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("status = %d, want 413", rec.Code)
		}
	})
}

func TestEpicHandler_BodyCapBoundaryAndUpdate(t *testing.T) {
	t.Run("epic update rejected with 413 before service", func(t *testing.T) {
		called := false
		h := NewEpicHandler(&mockEpicService{
			updateEpicFn: func(context.Context, string, services.EpicUpdates) (*models.Epic, error) {
				called = true
				return &models.Epic{}, nil
			},
		})
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPatch, "/api/v1/epics/E01", bytes.NewReader(oversizedJSONPayload()))
		req.SetPathValue("key", "E01")
		h.UpdateEpic(rec, req)
		if rec.Code != http.StatusRequestEntityTooLarge || called {
			t.Fatalf("status=%d called=%v, want 413 and called=false", rec.Code, called)
		}
	})

	t.Run("epic exact 2MiB accepted", func(t *testing.T) {
		h := NewEpicHandler(&mockEpicService{
			createEpicFn: func(context.Context, services.CreateEpicInput) (*models.Epic, error) {
				return &models.Epic{BaseEntity: models.BaseEntity{Key: "E01"}}, nil
			},
		})
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/v1/epics", bytes.NewReader(exactLimitJSONPayload()))
		h.CreateEpic(rec, req)
		if rec.Code == http.StatusRequestEntityTooLarge {
			t.Fatalf("exact %d-byte body unexpectedly returned 413", MaxRequestBodyBytes)
		}
	})
}
