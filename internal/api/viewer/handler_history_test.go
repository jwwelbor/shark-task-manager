package viewer

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"net/http"
	"testing"
	"time"
)

// ----- TC-H-020 through TC-H-027: GET /history/{key} -----

func TestHandler_History_TC_H_020_epic_key(t *testing.T) {
	mock := &MockViewerServicer{HistoryFunc: happyHistoryMockFunc("E01")}
	rec := makeRequest(http.MethodGet, "/api/v1/viewer/history/E01", newTestMux(mock))

	if rec.Code != http.StatusOK {
		t.Fatalf("TC-H-020: expected 200, got %d", rec.Code)
	}
	assertContentTypeJSON(t, rec)

	var body struct {
		EntityKey string `json:"entity_key"`
		Records   []struct {
			ChangedAt time.Time `json:"changed_at"`
		} `json:"records"`
	}
	assertJSON(t, rec, &body)
	if body.EntityKey != "E01" {
		t.Errorf("TC-H-020: expected entity_key=E01, got %q", body.EntityKey)
	}
	if len(body.Records) != 2 {
		t.Errorf("TC-H-020: expected 2 records, got %d", len(body.Records))
	}
	if len(body.Records) == 2 && !body.Records[0].ChangedAt.After(body.Records[1].ChangedAt) {
		t.Error("TC-H-020: first record should be newer than second")
	}
}

func TestHandler_History_TC_H_021_feature_key(t *testing.T) {
	mock := &MockViewerServicer{
		HistoryFunc: func(_ context.Context, key string) (*services.HistoryResponse, error) {
			return &services.HistoryResponse{EntityKey: key, Records: []*models.EntityHistory{}}, nil
		},
	}
	rec := makeRequest(http.MethodGet, "/api/v1/viewer/history/E01-F01", newTestMux(mock))
	if rec.Code != http.StatusOK {
		t.Fatalf("TC-H-021: expected 200, got %d", rec.Code)
	}
}

func TestHandler_History_TC_H_022_task_key(t *testing.T) {
	mock := &MockViewerServicer{
		HistoryFunc: func(_ context.Context, key string) (*services.HistoryResponse, error) {
			return &services.HistoryResponse{EntityKey: key, Records: []*models.EntityHistory{}}, nil
		},
	}
	rec := makeRequest(http.MethodGet, "/api/v1/viewer/history/E01-F01-001", newTestMux(mock))
	if rec.Code != http.StatusOK {
		t.Fatalf("TC-H-022: expected 200, got %d", rec.Code)
	}
}

func TestHandler_History_TC_H_023_bug_key(t *testing.T) {
	mock := &MockViewerServicer{
		HistoryFunc: func(_ context.Context, key string) (*services.HistoryResponse, error) {
			return &services.HistoryResponse{EntityKey: key, Records: []*models.EntityHistory{}}, nil
		},
	}
	rec := makeRequest(http.MethodGet, "/api/v1/viewer/history/B001", newTestMux(mock))
	if rec.Code != http.StatusOK {
		t.Fatalf("TC-H-023: expected 200, got %d", rec.Code)
	}
}

func TestHandler_History_TC_H_024_change_card_key(t *testing.T) {
	mock := &MockViewerServicer{
		HistoryFunc: func(_ context.Context, key string) (*services.HistoryResponse, error) {
			return &services.HistoryResponse{EntityKey: key, Records: []*models.EntityHistory{}}, nil
		},
	}
	rec := makeRequest(http.MethodGet, "/api/v1/viewer/history/CC-001", newTestMux(mock))
	if rec.Code != http.StatusOK {
		t.Fatalf("TC-H-024: expected 200, got %d", rec.Code)
	}
}

func TestHandler_History_TC_H_025_invalid_key_400(t *testing.T) {
	called := false
	mock := &MockViewerServicer{
		HistoryFunc: func(_ context.Context, _ string) (*services.HistoryResponse, error) {
			called = true
			return nil, nil
		},
	}
	rec := makeRequest(http.MethodGet, "/api/v1/viewer/history/NOT-A-KEY", newTestMux(mock))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("TC-H-025: expected 400, got %d", rec.Code)
	}
	if called {
		t.Error("TC-H-025: HistoryFunc should NOT have been called")
	}
	assertContentTypeJSON(t, rec)
	var errResp map[string]string
	assertJSON(t, rec, &errResp)
	if errResp["error"] == "" {
		t.Error("TC-H-025: expected non-empty error field")
	}
}

func TestHandler_History_TC_H_026_not_found_404(t *testing.T) {
	mock := &MockViewerServicer{
		HistoryFunc: func(_ context.Context, key string) (*services.HistoryResponse, error) {
			return nil, fmt.Errorf("entity not found: %s", key)
		},
	}
	rec := makeRequest(http.MethodGet, "/api/v1/viewer/history/E99", newTestMux(mock))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("TC-H-026: expected 404, got %d", rec.Code)
	}
	assertContentTypeJSON(t, rec)
}

func TestHandler_History_TC_H_027_lowercase_normalized(t *testing.T) {
	var receivedKey string
	mock := &MockViewerServicer{
		HistoryFunc: func(_ context.Context, key string) (*services.HistoryResponse, error) {
			receivedKey = key
			return &services.HistoryResponse{EntityKey: key, Records: []*models.EntityHistory{}}, nil
		},
	}
	rec := makeRequest(http.MethodGet, "/api/v1/viewer/history/e01-f01-001", newTestMux(mock))
	if rec.Code != http.StatusOK {
		t.Fatalf("TC-H-027: expected 200, got %d; received key=%q", rec.Code, receivedKey)
	}
	if receivedKey != "E01-F01-001" {
		t.Errorf("TC-H-027: expected normalized key E01-F01-001, got %q", receivedKey)
	}
}

func TestHandler_History_TC_H_028_generic_error_500(t *testing.T) {
	mock := &MockViewerServicer{
		HistoryFunc: func(_ context.Context, key string) (*services.HistoryResponse, error) {
			return nil, fmt.Errorf("generic error")
		},
	}
	rec := makeRequest(http.MethodGet, "/api/v1/viewer/history/T-E27-F01-001", newTestMux(mock))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("TC-H-028: expected 500, got %d", rec.Code)
	}
	assertContentTypeJSON(t, rec)

	var errResp map[string]string
	assertJSON(t, rec, &errResp)
	if errResp["error"] == "" {
		t.Error("TC-H-028: expected non-empty error field in response")
	}
}

// ----- TC-H-039: GET /folder-files/{path...} -----

func TestHandler_FolderFiles_TC_H_039_docs_root(t *testing.T) {
	var receivedPath string
	fileSize := int64(10)
	mock := &MockViewerServicer{
		FolderFilesFunc: func(_ context.Context, dirPath string) (*services.FolderFilesResponse, error) {
			receivedPath = dirPath
			return &services.FolderFilesResponse{
				DirPath: "docs",
				Entries: []*services.FolderFileEntry{
					{Name: "README.md", Path: "docs/README.md", IsDir: false, Size: &fileSize},
					{Name: "architecture", Path: "docs/architecture", IsDir: true},
				},
			}, nil
		},
	}
	rec := makeRequest(http.MethodGet, "/api/v1/viewer/folder-files/docs", newTestMux(mock))
	require.Equalf(t, http.StatusOK, rec.Code, "TC-H-039: body: %s", rec.Body.String())
	assert.Equal(t, "docs", receivedPath, "TC-H-039: expected dirPath")

	var rawBody struct {
		Entries []map[string]any `json:"entries"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &rawBody))
	require.Len(t, rawBody.Entries, 2)
	assert.Equal(t, float64(10), rawBody.Entries[0]["size"], "TC-H-039: available file size")
	assert.NotContains(t, rawBody.Entries[1], "size", "TC-H-039: directory metadata must omit size")

	var body struct {
		DirPath string                      `json:"dir_path"`
		Entries []*services.FolderFileEntry `json:"entries"`
	}
	assertJSON(t, rec, &body)
	if body.DirPath != "docs" {
		t.Errorf("TC-H-039: expected dir_path=docs, got %q", body.DirPath)
	}
	if len(body.Entries) != 2 {
		t.Fatalf("TC-H-039: expected 2 entries, got %d", len(body.Entries))
	}
}

func TestHandler_FolderFiles_TC_H_039_nested_docs_path(t *testing.T) {
	var receivedPath string
	mock := &MockViewerServicer{
		FolderFilesFunc: func(_ context.Context, dirPath string) (*services.FolderFilesResponse, error) {
			receivedPath = dirPath
			return &services.FolderFilesResponse{DirPath: dirPath, Entries: []*services.FolderFileEntry{}}, nil
		},
	}
	rec := makeRequest(http.MethodGet, "/api/v1/viewer/folder-files/docs/architecture", newTestMux(mock))
	if rec.Code != http.StatusOK {
		t.Fatalf("TC-H-039 nested: expected 200, got %d", rec.Code)
	}
	if receivedPath != "docs/architecture" {
		t.Errorf("TC-H-039 nested: expected dirPath=docs/architecture, got %q", receivedPath)
	}
}

func happyHistoryMockFunc(key string) func(context.Context, string) (*services.HistoryResponse, error) {
	now := time.Now().UTC()
	return func(_ context.Context, k string) (*services.HistoryResponse, error) {
		if k != key {
			return nil, fmt.Errorf("history not found for %s", k)
		}
		return &services.HistoryResponse{
			EntityType: models.EntityTypeEpic,
			EntityKey:  key,
			Records: []*models.EntityHistory{
				{ToStatus: "active", ChangedAt: now},
				{ToStatus: "todo", ChangedAt: now.Add(-time.Hour)},
			},
		}, nil
	}
}
