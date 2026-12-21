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

func assertOversized413(t *testing.T, handler http.HandlerFunc, target string, called *bool) {
	t.Helper()
	rec := httptest.NewRecorder()
	handler(rec, httptest.NewRequest(http.MethodPost, target, bytes.NewReader(oversizedJSONPayload())))
	if rec.Code != http.StatusRequestEntityTooLarge || *called {
		t.Fatalf("status=%d called=%v, want 413 and called=false", rec.Code, *called)
	}
}

func TestCoreHandlers_RejectOversizedBodyWith413(t *testing.T) {
	t.Run("epic create", func(t *testing.T) {
		called := false
		h := NewEpicHandler(&mockEpicService{createEpicFn: func(context.Context, services.CreateEpicInput) (*models.Epic, error) {
			called = true
			return &models.Epic{}, nil
		}})
		assertOversized413(t, h.CreateEpic, "/api/v1/epics", &called)
	})
	t.Run("feature create", func(t *testing.T) {
		called := false
		h := NewFeatureHandler(&mockFeatureService{createFeatureFn: func(context.Context, services.CreateFeatureInput) (*models.Feature, error) {
			called = true
			return &models.Feature{}, nil
		}})
		assertOversized413(t, h.CreateFeature, "/api/v1/features", &called)
	})
	t.Run("task create", func(t *testing.T) {
		called := false
		h := NewTaskHandler(&mockTaskService{createTaskFn: func(context.Context, services.CreateTaskInput) (*models.Task, bool, error) {
			called = true
			return &models.Task{}, false, nil
		}})
		assertOversized413(t, h.CreateTask, "/api/v1/tasks", &called)
	})
	t.Run("question create", func(t *testing.T) {
		mockSvc := &mockQuestionService{}
		h := NewQuestionHandler(mockSvc)
		rec := httptest.NewRecorder()
		h.CreateQuestion(rec, httptest.NewRequest(http.MethodPost, "/api/v1/questions", bytes.NewReader(oversizedJSONPayload())))
		if rec.Code != http.StatusRequestEntityTooLarge || mockSvc.createCalls != 0 {
			t.Fatalf("status=%d createCalls=%d, want 413 and 0", rec.Code, mockSvc.createCalls)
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
		called := false
		h := NewEpicHandler(&mockEpicService{
			createEpicFn: func(context.Context, services.CreateEpicInput) (*models.Epic, error) {
				called = true
				return &models.Epic{BaseEntity: models.BaseEntity{Key: "E01"}}, nil
			},
		})
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/v1/epics", bytes.NewReader(exactLimitJSONPayload()))
		h.CreateEpic(rec, req)
		if rec.Code != http.StatusCreated || !called {
			t.Fatalf("exact %d-byte body: status=%d called=%v, want 201 and called=true", MaxRequestBodyBytes, rec.Code, called)
		}
	})
}
