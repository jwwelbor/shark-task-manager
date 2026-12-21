package viewer

import (
	"context"
	"fmt"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"net/http"
	"testing"
)

// ----- TC-H-030 through TC-H-036: GET /file/{key} -----

func TestHandler_File_TC_H_030_file_exists(t *testing.T) {
	mock := &MockViewerServicer{
		FileFunc: func(_ context.Context, key string) (*services.FileResponse, error) {
			return &services.FileResponse{
				Exists:  true,
				Content: "# E01 Epic",
				Path:    "docs/plan/E01/epic.md",
			}, nil
		},
	}
	rec := makeRequest(http.MethodGet, "/api/v1/viewer/file/E01", newTestMux(mock))
	if rec.Code != http.StatusOK {
		t.Fatalf("TC-H-030: expected 200, got %d", rec.Code)
	}
	assertContentTypeJSON(t, rec)

	var body struct {
		Exists  bool   `json:"exists"`
		Content string `json:"content"`
		Path    string `json:"path"`
	}
	assertJSON(t, rec, &body)
	if !body.Exists {
		t.Error("TC-H-030: expected exists=true")
	}
	if body.Content == "" {
		t.Error("TC-H-030: expected non-empty content")
	}
	if body.Path == "" {
		t.Error("TC-H-030: expected non-empty path")
	}
}

func TestHandler_File_TC_H_031_file_missing_200(t *testing.T) {
	mock := &MockViewerServicer{
		FileFunc: func(_ context.Context, key string) (*services.FileResponse, error) {
			return &services.FileResponse{Exists: false}, nil
		},
	}
	rec := makeRequest(http.MethodGet, "/api/v1/viewer/file/E01", newTestMux(mock))
	if rec.Code != http.StatusOK {
		t.Fatalf("TC-H-031: expected 200, got %d", rec.Code)
	}
	assertContentTypeJSON(t, rec)

	var body struct {
		Exists bool `json:"exists"`
	}
	assertJSON(t, rec, &body)
	if body.Exists {
		t.Error("TC-H-031: expected exists=false")
	}
}

func TestHandler_File_TC_H_032_security_error_403(t *testing.T) {
	mock := &MockViewerServicer{
		FileFunc: func(_ context.Context, key string) (*services.FileResponse, error) {
			return nil, &services.SecurityError{Path: "../../etc/passwd"}
		},
	}
	rec := makeRequest(http.MethodGet, "/api/v1/viewer/file/E01", newTestMux(mock))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("TC-H-032: expected 403, got %d", rec.Code)
	}
	assertContentTypeJSON(t, rec)
}

func TestHandler_File_TC_H_033_file_too_large_413(t *testing.T) {
	mock := &MockViewerServicer{
		FileFunc: func(_ context.Context, key string) (*services.FileResponse, error) {
			return nil, &services.FileTooLargeError{Path: "docs/plan/E01/epic.md", LimitMiB: 2}
		},
	}
	rec := makeRequest(http.MethodGet, "/api/v1/viewer/file/E01", newTestMux(mock))
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("TC-H-033: expected 413, got %d", rec.Code)
	}
	assertContentTypeJSON(t, rec)
}

func TestHandler_File_TC_H_034_invalid_key_400(t *testing.T) {
	called := false
	mock := &MockViewerServicer{
		FileFunc: func(_ context.Context, _ string) (*services.FileResponse, error) {
			called = true
			return nil, nil
		},
	}
	rec := makeRequest(http.MethodGet, "/api/v1/viewer/file/bad-key!!", newTestMux(mock))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("TC-H-034: expected 400, got %d", rec.Code)
	}
	if called {
		t.Error("TC-H-034: FileFunc should NOT have been called")
	}
}

func TestHandler_File_TC_H_035_not_found_404(t *testing.T) {
	mock := &MockViewerServicer{
		FileFunc: func(_ context.Context, key string) (*services.FileResponse, error) {
			return nil, fmt.Errorf("entity not found: %s", key)
		},
	}
	rec := makeRequest(http.MethodGet, "/api/v1/viewer/file/E99", newTestMux(mock))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("TC-H-035: expected 404, got %d", rec.Code)
	}
}

func TestHandler_File_TC_H_036_t_prefix_task_key_accepted(t *testing.T) {
	mock := &MockViewerServicer{
		FileFunc: func(_ context.Context, key string) (*services.FileResponse, error) {
			return &services.FileResponse{Exists: true, Content: "# task", Path: "docs/task.md"}, nil
		},
	}
	rec := makeRequest(http.MethodGet, "/api/v1/viewer/file/T-E01-F01-001", newTestMux(mock))
	if rec.Code != http.StatusOK {
		t.Fatalf("TC-H-036: expected 200, got %d", rec.Code)
	}
}

func TestHandler_File_TC_H_037_bug_key_accepted(t *testing.T) {
	var receivedKey string
	mock := &MockViewerServicer{
		FileFunc: func(_ context.Context, key string) (*services.FileResponse, error) {
			receivedKey = key
			return &services.FileResponse{Exists: true, Content: "# bug", Path: "docs/bug.md"}, nil
		},
	}
	rec := makeRequest(http.MethodGet, "/api/v1/viewer/file/B001", newTestMux(mock))
	if rec.Code != http.StatusOK {
		t.Fatalf("TC-H-037: expected 200, got %d", rec.Code)
	}
	if receivedKey != "B001" {
		t.Errorf("TC-H-037: expected normalized key B001, got %q", receivedKey)
	}
}

func TestHandler_File_TC_H_038_tech_debt_key_accepted(t *testing.T) {
	var receivedKey string
	mock := &MockViewerServicer{
		FileFunc: func(_ context.Context, key string) (*services.FileResponse, error) {
			receivedKey = key
			return &services.FileResponse{Exists: true, Content: "# tech debt", Path: "docs/tech-debt.md"}, nil
		},
	}
	rec := makeRequest(http.MethodGet, "/api/v1/viewer/file/td-001", newTestMux(mock))
	if rec.Code != http.StatusOK {
		t.Fatalf("TC-H-038: expected 200, got %d", rec.Code)
	}
	if receivedKey != "TD-001" {
		t.Errorf("TC-H-038: expected normalized key TD-001, got %q", receivedKey)
	}
}

// ----- TC-H-040 through TC-H-044: GET /features/{key}/tasks -----

func TestHandler_FeatureTasks_TC_H_040_happy_path(t *testing.T) {
	mock := &MockViewerServicer{
		FeatureTasksFunc: func(_ context.Context, featureKey string, opts services.FeatureTaskOptions) (*services.FeatureTasksResponse, error) {
			tasks := make([]*services.ViewerTask, 5)
			for i := range tasks {
				tasks[i] = testTaskWithColor(fmt.Sprintf("E01-F01-%03d", i+1))
			}
			return &services.FeatureTasksResponse{
				FeatureKey: featureKey,
				Total:      5,
				Tasks:      tasks,
			}, nil
		},
	}
	rec := makeRequest(http.MethodGet, "/api/v1/viewer/features/E01-F01/tasks", newTestMux(mock))
	if rec.Code != http.StatusOK {
		t.Fatalf("TC-H-040: expected 200, got %d", rec.Code)
	}
	assertContentTypeJSON(t, rec)

	var body struct {
		FeatureKey string        `json:"feature_key"`
		Total      int           `json:"total"`
		Tasks      []interface{} `json:"tasks"`
	}
	assertJSON(t, rec, &body)
	if body.FeatureKey == "" {
		t.Error("TC-H-040: expected non-empty feature_key")
	}
	if body.Total != 5 {
		t.Errorf("TC-H-040: expected total=5, got %d", body.Total)
	}
	if len(body.Tasks) != 5 {
		t.Errorf("TC-H-040: expected 5 tasks, got %d", len(body.Tasks))
	}
}

func TestHandler_FeatureTasks_TC_H_041_limit_clamped_to_500(t *testing.T) {
	var capturedLimit int
	mock := &MockViewerServicer{
		FeatureTasksFunc: func(_ context.Context, featureKey string, opts services.FeatureTaskOptions) (*services.FeatureTasksResponse, error) {
			capturedLimit = opts.Limit
			return &services.FeatureTasksResponse{FeatureKey: featureKey, Total: 0, Tasks: []*services.ViewerTask{}}, nil
		},
	}
	rec := makeRequest(http.MethodGet, "/api/v1/viewer/features/E01-F01/tasks?limit=9999", newTestMux(mock))
	if rec.Code != http.StatusOK {
		t.Fatalf("TC-H-041: expected 200, got %d", rec.Code)
	}
	if capturedLimit != 500 {
		t.Errorf("TC-H-041: expected opts.Limit=500 (clamped), got %d", capturedLimit)
	}
}

func TestHandler_FeatureTasks_TC_H_042_invalid_feature_key_400(t *testing.T) {
	called := false
	mock := &MockViewerServicer{
		FeatureTasksFunc: func(_ context.Context, _ string, _ services.FeatureTaskOptions) (*services.FeatureTasksResponse, error) {
			called = true
			return nil, nil
		},
	}
	rec := makeRequest(http.MethodGet, "/api/v1/viewer/features/NOTAFEATURE/tasks", newTestMux(mock))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("TC-H-042: expected 400, got %d", rec.Code)
	}
	if called {
		t.Error("TC-H-042: FeatureTasksFunc should NOT have been called")
	}
}

func TestHandler_FeatureTasks_TC_H_043_not_found_404(t *testing.T) {
	mock := &MockViewerServicer{
		FeatureTasksFunc: func(_ context.Context, featureKey string, opts services.FeatureTaskOptions) (*services.FeatureTasksResponse, error) {
			return nil, fmt.Errorf("feature not found: %s", featureKey)
		},
	}
	rec := makeRequest(http.MethodGet, "/api/v1/viewer/features/E99-F99/tasks", newTestMux(mock))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("TC-H-043: expected 404, got %d", rec.Code)
	}
}

func TestHandler_FeatureTasks_TC_H_044_blocked_invalid_400(t *testing.T) {
	called := false
	mock := &MockViewerServicer{
		FeatureTasksFunc: func(_ context.Context, _ string, _ services.FeatureTaskOptions) (*services.FeatureTasksResponse, error) {
			called = true
			return nil, nil
		},
	}
	rec := makeRequest(http.MethodGet, "/api/v1/viewer/features/E01-F01/tasks?blocked=maybe", newTestMux(mock))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("TC-H-044: expected 400, got %d", rec.Code)
	}
	if called {
		t.Error("TC-H-044: FeatureTasksFunc should NOT have been called")
	}
}

func TestHandler_FeatureTasks_TC_H_045_service_error_500(t *testing.T) {
	mock := &MockViewerServicer{
		FeatureTasksFunc: func(_ context.Context, _ string, _ services.FeatureTaskOptions) (*services.FeatureTasksResponse, error) {
			return nil, fmt.Errorf("db error")
		},
	}
	rec := makeRequest(http.MethodGet, "/api/v1/viewer/features/E01-F01/tasks", newTestMux(mock))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("TC-H-045: expected 500, got %d", rec.Code)
	}
	assertContentTypeJSON(t, rec)

	var errResp map[string]string
	assertJSON(t, rec, &errResp)
	if errResp["error"] == "" {
		t.Error("TC-H-045: expected non-empty error field in response")
	}
}

func TestHandler_FeatureTasks_TC_H_046_default_limit_when_no_param(t *testing.T) {
	var capturedLimit int
	mock := &MockViewerServicer{
		FeatureTasksFunc: func(_ context.Context, featureKey string, opts services.FeatureTaskOptions) (*services.FeatureTasksResponse, error) {
			capturedLimit = opts.Limit
			return &services.FeatureTasksResponse{FeatureKey: featureKey, Total: 0, Tasks: []*services.ViewerTask{}}, nil
		},
	}
	rec := makeRequest(http.MethodGet, "/api/v1/viewer/features/E01-F01/tasks", newTestMux(mock))
	if rec.Code != http.StatusOK {
		t.Fatalf("TC-H-046: expected 200, got %d", rec.Code)
	}
	// Default limit for FeatureTasks is 200 (parseIntClamp default)
	if capturedLimit != 200 {
		t.Errorf("TC-H-046: expected default opts.Limit=200, got %d", capturedLimit)
	}
}

func testTaskWithColor(key string) *services.ViewerTask {
	task := &models.Task{}
	task.Key = key
	task.Status = "todo"
	return &services.ViewerTask{Task: task, StatusColor: "gray", StatusPhase: "planning"}
}
