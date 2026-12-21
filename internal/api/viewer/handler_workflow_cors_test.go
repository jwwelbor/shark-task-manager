package viewer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"
)

// ----- TC-H-060 through TC-H-061: GET /workflow-meta -----

func TestHandler_WorkflowMeta_TC_H_060_happy_path_6_levels(t *testing.T) {
	levels := map[string]*services.WorkflowLevelMeta{
		"epic":        {Level: "epic", Statuses: []services.WorkflowStatusMeta{{Name: "active", Color: "green"}}, Transitions: []services.WorkflowTransitionMeta{}},
		"feature":     {Level: "feature", Statuses: []services.WorkflowStatusMeta{{Name: "active", Color: "green"}}, Transitions: []services.WorkflowTransitionMeta{}},
		"task":        {Level: "task", Statuses: []services.WorkflowStatusMeta{{Name: "todo", Color: "gray"}}, Transitions: []services.WorkflowTransitionMeta{}},
		"bug":         {Level: "bug", Statuses: []services.WorkflowStatusMeta{{Name: "reported", Color: "red"}}, Transitions: []services.WorkflowTransitionMeta{}},
		"change_card": {Level: "change_card", Statuses: []services.WorkflowStatusMeta{{Name: "proposed", Color: "blue"}}, Transitions: []services.WorkflowTransitionMeta{}},
		"tech_debt":   {Level: "tech_debt", Statuses: []services.WorkflowStatusMeta{{Name: "open", Color: "orange"}}, Transitions: []services.WorkflowTransitionMeta{}},
	}
	mock := &MockViewerServicer{
		WorkflowMetaFunc: func(_ context.Context) (*services.WorkflowMetaResponse, error) {
			return &services.WorkflowMetaResponse{Levels: levels}, nil
		},
	}
	rec := makeRequest(http.MethodGet, "/api/v1/viewer/workflow-meta", newTestMux(mock))
	if rec.Code != http.StatusOK {
		t.Fatalf("TC-H-060: expected 200, got %d", rec.Code)
	}
	assertContentTypeJSON(t, rec)

	var body struct {
		Levels map[string]struct {
			Statuses    []interface{} `json:"statuses"`
			Transitions []interface{} `json:"transitions"`
		} `json:"levels"`
	}
	assertJSON(t, rec, &body)
	for _, levelName := range []string{"epic", "feature", "task", "bug", "change_card", "tech_debt"} {
		if _, ok := body.Levels[levelName]; !ok {
			t.Errorf("TC-H-060: missing level %q in response", levelName)
		}
	}
}

func TestHandler_WorkflowMeta_TC_H_061_missing_level_as_empty_object(t *testing.T) {
	levels := map[string]*services.WorkflowLevelMeta{
		"bug": {Level: "bug", Statuses: []services.WorkflowStatusMeta{}, Transitions: []services.WorkflowTransitionMeta{}},
	}
	mock := &MockViewerServicer{
		WorkflowMetaFunc: func(_ context.Context) (*services.WorkflowMetaResponse, error) {
			return &services.WorkflowMetaResponse{Levels: levels}, nil
		},
	}
	rec := makeRequest(http.MethodGet, "/api/v1/viewer/workflow-meta", newTestMux(mock))
	if rec.Code != http.StatusOK {
		t.Fatalf("TC-H-061: expected 200, got %d", rec.Code)
	}
	assertContentTypeJSON(t, rec)

	var body struct {
		Levels map[string]json.RawMessage `json:"levels"`
	}
	assertJSON(t, rec, &body)
	if _, ok := body.Levels["bug"]; !ok {
		t.Error("TC-H-061: expected levels.bug to be present even with empty statuses/transitions")
	}
}

func TestHandler_WorkflowMeta_TC_H_062_service_error_500(t *testing.T) {
	mock := &MockViewerServicer{
		WorkflowMetaFunc: func(_ context.Context) (*services.WorkflowMetaResponse, error) {
			return nil, fmt.Errorf("db error")
		},
	}
	rec := makeRequest(http.MethodGet, "/api/v1/viewer/workflow-meta", newTestMux(mock))

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("TC-H-062: expected 500, got %d", rec.Code)
	}
	assertContentTypeJSON(t, rec)

	var errResp map[string]string
	assertJSON(t, rec, &errResp)
	if errResp["error"] == "" {
		t.Error("TC-H-062: expected non-empty error field in response")
	}
}

// ----- TC-031 and TC-033: GET /nav-folders -----

func TestHandler_NavFolders_TC_031_route_returns_ordered_navigation_folders(t *testing.T) {
	mock := &MockViewerServicer{
		NavFoldersFunc: func(_ context.Context) (*services.NavFoldersResponse, error) {
			return &services.NavFoldersResponse{Folders: []services.NavFolder{
				{ID: "architecture", Label: "Architecture", Path: "docs/architecture", Source: "builtin", Exists: true},
				{ID: "product", Label: "Product", Path: "docs/product", Source: "builtin", Exists: true},
				{ID: "docs/runbooks", Label: "Runbooks", Path: "docs/runbooks", Source: "config", Exists: false},
			}}, nil
		},
	}

	rec := makeRequest(http.MethodGet, "/api/v1/viewer/nav-folders", newTestMux(mock))
	if rec.Code != http.StatusOK {
		t.Fatalf("TC-031: expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	assertContentTypeJSON(t, rec)

	var body services.NavFoldersResponse
	assertJSON(t, rec, &body)
	if got, want := body.Folders, []services.NavFolder{
		{ID: "architecture", Label: "Architecture", Path: "docs/architecture", Source: "builtin", Exists: true},
		{ID: "product", Label: "Product", Path: "docs/product", Source: "builtin", Exists: true},
		{ID: "docs/runbooks", Label: "Runbooks", Path: "docs/runbooks", Source: "config", Exists: false},
	}; !reflect.DeepEqual(got, want) {
		t.Errorf("TC-031: folders = %#v, want %#v", got, want)
	}
}

func TestHandler_NavFolders_TC_033_service_error_returns_existing_error_shape(t *testing.T) {
	mock := &MockViewerServicer{
		NavFoldersFunc: func(_ context.Context) (*services.NavFoldersResponse, error) {
			return nil, errors.New("load failure")
		},
	}

	rec := makeRequest(http.MethodGet, "/api/v1/viewer/nav-folders", newTestMux(mock))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("TC-033: expected 500, got %d: %s", rec.Code, rec.Body.String())
	}
	assertContentTypeJSON(t, rec)

	var body struct {
		Error   string `json:"error"`
		Message string `json:"message"`
	}
	assertJSON(t, rec, &body)
	if got, want := body.Error, http.StatusText(http.StatusInternalServerError); got != want {
		t.Errorf("TC-033: error = %q, want %q", got, want)
	}
	if got, want := body.Message, "failed to load nav folders"; got != want {
		t.Errorf("TC-033: message = %q, want %q", got, want)
	}
}

// ----- TC-H-070 through TC-H-074: CORS middleware -----

func TestCORSMiddleware_TC_H_070_localhost_cors_echoed(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "http://localhost:5173/", nil)
	req.Header.Set("Origin", "http://localhost:5173")
	rec := httptest.NewRecorder()

	WithLocalCORS(okMarkerHandler()).ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("TC-H-070: expected 200, got %d", rec.Code)
	}
	acao := rec.Header().Get("Access-Control-Allow-Origin")
	if acao != "http://localhost:5173" {
		t.Errorf("TC-H-070: expected ACAO=http://localhost:5173, got %q", acao)
	}
	vary := rec.Header().Get("Vary")
	if vary == "" {
		t.Error("TC-H-070: expected Vary header to be set")
	}
}

func TestCORSMiddleware_TC_H_071_127001_cors_echoed(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:3000/", nil)
	req.Header.Set("Origin", "http://127.0.0.1:3000")
	rec := httptest.NewRecorder()

	WithLocalCORS(okMarkerHandler()).ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("TC-H-071: expected 200, got %d", rec.Code)
	}
	acao := rec.Header().Get("Access-Control-Allow-Origin")
	if acao != "http://127.0.0.1:3000" {
		t.Errorf("TC-H-071: expected ACAO=http://127.0.0.1:3000, got %q", acao)
	}
}

func TestCORSMiddleware_TC_H_072_external_origin_no_cors(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/", nil)
	req.Header.Set("Origin", "http://evil.example.com")
	rec := httptest.NewRecorder()

	WithLocalCORS(okMarkerHandler()).ServeHTTP(rec, req)

	acao := rec.Header().Get("Access-Control-Allow-Origin")
	if acao != "" {
		t.Errorf("TC-H-072: expected no ACAO header for external origin, got %q", acao)
	}
	if rec.Code != http.StatusForbidden {
		t.Errorf("TC-H-072: expected 403 Forbidden for external origin, got %d", rec.Code)
	}
}

func TestCORSMiddleware_TC_H_073_options_preflight_204(t *testing.T) {
	innerCalled := false
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		innerCalled = true
		w.WriteHeader(http.StatusOK)
	})

	req := httptest.NewRequest(http.MethodOptions, "http://localhost:5173/api/v1/viewer/summary", nil)
	req.Header.Set("Origin", "http://localhost:5173")
	rec := httptest.NewRecorder()

	WithLocalCORS(inner).ServeHTTP(rec, req)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("TC-H-073: expected 204, got %d", rec.Code)
	}
	if innerCalled {
		t.Error("TC-H-073: inner handler should NOT have been called for OPTIONS preflight")
	}
	methods := rec.Header().Get("Access-Control-Allow-Methods")
	if methods == "" {
		t.Error("TC-H-073: expected Access-Control-Allow-Methods header")
	}
	if rec.Body.Len() != 0 {
		t.Errorf("TC-H-073: expected empty body, got %q", rec.Body.String())
	}
}

func TestCORSMiddleware_TC_H_074_no_origin_no_cors(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	// No Origin header set
	rec := httptest.NewRecorder()

	WithLocalCORS(okMarkerHandler()).ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("TC-H-074: expected 200, got %d", rec.Code)
	}
	acao := rec.Header().Get("Access-Control-Allow-Origin")
	if acao != "" {
		t.Errorf("TC-H-074: expected no ACAO header when no Origin, got %q", acao)
	}
}

// ----- Notes handler tests (TC-F020-*) -----

// TC-F020-3: Only the five specified NoteDTO fields are serialised (AC-020.3).
// Verifies that metadata and updated_at are not present in the JSON output.
func TestViewerHandler_Notes_DTOFieldsOnly(t *testing.T) {
	mock := &MockViewerServicer{
		NotesFunc: func(ctx context.Context, key string) (*services.NotesResponse, error) {
			return &services.NotesResponse{
				EntityType: "epic",
				EntityKey:  "E27",
				Notes: []services.NoteDTO{
					{
						ID:        42,
						NoteType:  "decision",
						Content:   "Use DESC ordering",
						CreatedBy: "agent",
						CreatedAt: "2026-01-15T10:00:00Z",
					},
				},
			}, nil
		},
	}
	mux := newTestMux(mock)

	rec := makeRequest(http.MethodGet, "/api/v1/viewer/notes/E27", mux)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d; body: %s", rec.Code, rec.Body.String())
	}

	body := rec.Body.String()

	// Required fields must be present.
	requiredFields := []string{`"id"`, `"note_type"`, `"content"`, `"created_by"`, `"created_at"`}
	for _, field := range requiredFields {
		if !strings.Contains(body, field) {
			t.Errorf("NoteDTO JSON missing required field %s; body: %s", field, body)
		}
	}

	// Forbidden fields must be absent (AC-020.3).
	forbiddenFields := []string{`"metadata"`, `"updated_at"`}
	for _, field := range forbiddenFields {
		if strings.Contains(body, field) {
			t.Errorf("NoteDTO JSON contains forbidden field %s (AC-020.3); body: %s", field, body)
		}
	}
}

// TC-F020-1: Response JSON shape matches contract (empty notes = [])
func TestViewerHandler_Notes_ResponseShape(t *testing.T) {
	mock := &MockViewerServicer{
		NotesFunc: func(ctx context.Context, key string) (*services.NotesResponse, error) {
			return &services.NotesResponse{
				EntityType: "feature",
				EntityKey:  "E27-F09",
				Notes:      []services.NoteDTO{},
			}, nil
		},
	}
	mux := newTestMux(mock)

	rec := makeRequest(http.MethodGet, "/api/v1/viewer/notes/E27-F09", mux)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d; body: %s", rec.Code, rec.Body.String())
	}
	var resp services.NotesResponse
	assertJSON(t, rec, &resp)
	if resp.Notes == nil {
		t.Error("notes should be [] not null")
	}
	if len(resp.Notes) != 0 {
		t.Errorf("expected empty notes, got %d", len(resp.Notes))
	}
	if resp.EntityKey != "E27-F09" {
		t.Errorf("expected entity_key=E27-F09, got %q", resp.EntityKey)
	}
}

// TC-F020-1 (with notes): response includes note data
func TestViewerHandler_Notes_WithNotes(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	mock := &MockViewerServicer{
		NotesFunc: func(ctx context.Context, key string) (*services.NotesResponse, error) {
			return &services.NotesResponse{
				EntityType: "feature",
				EntityKey:  key,
				Notes: []services.NoteDTO{
					{ID: 1, NoteType: "comment", Content: "hello", CreatedAt: now.Format(time.RFC3339)},
					{ID: 2, NoteType: "decision", Content: "world", CreatedAt: now.Format(time.RFC3339)},
				},
			}, nil
		},
	}
	mux := newTestMux(mock)

	rec := makeRequest(http.MethodGet, "/api/v1/viewer/notes/E27-F09", mux)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	var resp services.NotesResponse
	assertJSON(t, rec, &resp)
	if len(resp.Notes) != 2 {
		t.Errorf("expected 2 notes, got %d", len(resp.Notes))
	}
}

// TC-F020-5: 404 returned for unknown entity
func TestViewerHandler_Notes_NotFound(t *testing.T) {
	mock := &MockViewerServicer{
		NotesFunc: func(ctx context.Context, key string) (*services.NotesResponse, error) {
			return nil, fmt.Errorf("entity not found: %s", key)
		},
	}
	mux := newTestMux(mock)

	rec := makeRequest(http.MethodGet, "/api/v1/viewer/notes/E27-F09", mux)

	if rec.Code != http.StatusNotFound {
		t.Errorf("expected 404, got %d", rec.Code)
	}
}

// TC-F020-6: 400 returned for malformed key
func TestViewerHandler_Notes_BadKey(t *testing.T) {
	mock := &MockViewerServicer{}
	mux := newTestMux(mock)

	// Path traversal attempt
	rec := makeRequest(http.MethodGet, "/api/v1/viewer/notes/..%2F..%2Fetc%2Fpasswd", mux)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("expected 400 for path traversal, got %d", rec.Code)
	}
}

// TC-F020-4: Handler accepts key shapes (short task, long task, feature, epic, lower/upper)
func TestViewerHandler_Notes_KeyShapes(t *testing.T) {
	cases := []struct {
		path string
		want int
	}{
		{"/api/v1/viewer/notes/E27-F09-002", http.StatusOK},
		{"/api/v1/viewer/notes/T-E27-F09-002", http.StatusOK},
		{"/api/v1/viewer/notes/E27-F09", http.StatusOK},
		{"/api/v1/viewer/notes/E27", http.StatusOK},
		{"/api/v1/viewer/notes/e27-f09", http.StatusOK},
	}

	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			mock := &MockViewerServicer{
				NotesFunc: func(ctx context.Context, key string) (*services.NotesResponse, error) {
					return &services.NotesResponse{Notes: []services.NoteDTO{}}, nil
				},
			}
			mux := newTestMux(mock)
			rec := makeRequest(http.MethodGet, tc.path, mux)
			if rec.Code != tc.want {
				t.Errorf("path=%q: expected %d, got %d; body: %s", tc.path, tc.want, rec.Code, rec.Body.String())
			}
		})
	}
}

// TC-F020-7: CORS behaviour identical to existing endpoints (localhost allowed)
func TestViewerHandler_Notes_CORSBehavior(t *testing.T) {
	mock := &MockViewerServicer{
		NotesFunc: func(ctx context.Context, key string) (*services.NotesResponse, error) {
			return &services.NotesResponse{Notes: []services.NoteDTO{}}, nil
		},
	}
	mux := newTestMux(mock)

	// Matching localhost origin should be echoed.
	req := httptest.NewRequest(http.MethodGet, "http://localhost:5173/api/v1/viewer/notes/E27-F09", nil)
	req.Header.Set("Origin", "http://localhost:5173")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "http://localhost:5173" {
		t.Errorf("expected ACAO=http://localhost:5173, got %q", got)
	}

	// Non-local origin should be rejected with 403 and receive no CORS header.
	req2 := httptest.NewRequest(http.MethodGet, "http://localhost:5173/api/v1/viewer/notes/E27-F09", nil)
	req2.Header.Set("Origin", "https://evil.example.com")
	rec2 := httptest.NewRecorder()
	mux.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusForbidden {
		t.Errorf("expected 403 for evil origin, got %d", rec2.Code)
	}
	if got := rec2.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Errorf("expected no ACAO for evil origin, got %q", got)
	}
}

func okMarkerHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
}
