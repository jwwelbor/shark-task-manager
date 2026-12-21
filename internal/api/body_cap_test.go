package api

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"
)

func oversizedJSONPayload() []byte {
	return append(append([]byte(`{"title":"`), bytes.Repeat([]byte("a"), 2*1024*1024+1)...), []byte(`"}`)...)
}

func TestCoreHandlers_RejectOversizedBodyWith413(t *testing.T) {
	payload := oversizedJSONPayload()

	t.Run("epic create", func(t *testing.T) {
		h := NewEpicHandler(&mockEpicService{})
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/v1/epics", bytes.NewReader(payload))
		h.CreateEpic(rec, req)
		if rec.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("status = %d, want 413", rec.Code)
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
