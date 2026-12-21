package viewer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"net/http"
	"net/http/httptest"
	"testing"
)

// ----- MockViewerServicer -----

// MockViewerServicer is a test double for ViewerServicer.
// Each method delegates to its Func field if non-nil; otherwise it returns a
// descriptive error to prevent accidental nil-pointer panics in tests.
//
// F06 changes (T-E28-F06-002, ADR-F06-5):
//   - HierarchyFunc signature changed from Hierarchy(ctx) to Hierarchy(ctx, opts HierarchyOptions)
//   - TagsFunc added for the new Tags() method
type MockViewerServicer struct {
	SummaryFunc func(ctx context.Context) (*services.SummaryResponse, error)
	// HierarchyFunc accepts opts; existing tests pass HierarchyOptions{} (zero value = no filter).
	HierarchyFunc      func(ctx context.Context, opts services.HierarchyOptions) (*services.HierarchyResponse, error)
	HistoryFunc        func(ctx context.Context, key string) (*services.HistoryResponse, error)
	FileFunc           func(ctx context.Context, key string) (*services.FileResponse, error)
	FileByPathFunc     func(ctx context.Context, filePath string) (*services.FileResponse, error)
	FolderFilesFunc    func(ctx context.Context, dirPath string) (*services.FolderFilesResponse, error)
	FeatureTasksFunc   func(ctx context.Context, featureKey string, opts services.FeatureTaskOptions) (*services.FeatureTasksResponse, error)
	RecentActivityFunc func(ctx context.Context, opts services.RecentActivityOptions) (*services.RecentActivityResponse, error)
	WorkflowMetaFunc   func(ctx context.Context) (*services.WorkflowMetaResponse, error)
	NavFoldersFunc     func(ctx context.Context) (*services.NavFoldersResponse, error)
	NotesFunc          func(ctx context.Context, key string) (*services.NotesResponse, error)
	RelatedDocsFunc    func(ctx context.Context, key string) (*services.RelatedDocsResponse, error)
	TagsFunc           func(ctx context.Context) (*services.TagsResponse, error) // NEW F06
	SprintOverviewFunc func(ctx context.Context, key string) (*services.SprintOverviewResponse, error)
	SprintPlanFunc     func(ctx context.Context, key string) (*services.SprintPlanView, error)
	SprintReportFunc   func(ctx context.Context, key string) (*services.SprintReportResponse, error)

	// TagsCallCount counts invocations of Tags() so security regression tests can
	// assert that non-GET methods on /api/v1/viewer/tags never reach the service
	// (TC-AC03-5, AC-T2). Read directly in tests; the mock is single-goroutine.
	TagsCallCount int
}

func (m *MockViewerServicer) Summary(ctx context.Context) (*services.SummaryResponse, error) {
	if m.SummaryFunc != nil {
		return m.SummaryFunc(ctx)
	}
	return nil, errors.New("SummaryFunc not set in mock")
}

func (m *MockViewerServicer) Hierarchy(ctx context.Context, opts services.HierarchyOptions) (*services.HierarchyResponse, error) {
	if m.HierarchyFunc != nil {
		return m.HierarchyFunc(ctx, opts)
	}
	return nil, errors.New("HierarchyFunc not set in mock")
}

func (m *MockViewerServicer) History(ctx context.Context, key string) (*services.HistoryResponse, error) {
	if m.HistoryFunc != nil {
		return m.HistoryFunc(ctx, key)
	}
	return nil, errors.New("HistoryFunc not set in mock")
}

func (m *MockViewerServicer) File(ctx context.Context, key string) (*services.FileResponse, error) {
	if m.FileFunc != nil {
		return m.FileFunc(ctx, key)
	}
	return nil, errors.New("FileFunc not set in mock")
}

func (m *MockViewerServicer) FileByPath(ctx context.Context, filePath string) (*services.FileResponse, error) {
	if m.FileByPathFunc != nil {
		return m.FileByPathFunc(ctx, filePath)
	}
	return nil, errors.New("FileByPathFunc not set in mock")
}

func (m *MockViewerServicer) FolderFiles(ctx context.Context, dirPath string) (*services.FolderFilesResponse, error) {
	if m.FolderFilesFunc != nil {
		return m.FolderFilesFunc(ctx, dirPath)
	}
	return nil, errors.New("FolderFilesFunc not set in mock")
}

func (m *MockViewerServicer) FeatureTasks(ctx context.Context, featureKey string, opts services.FeatureTaskOptions) (*services.FeatureTasksResponse, error) {
	if m.FeatureTasksFunc != nil {
		return m.FeatureTasksFunc(ctx, featureKey, opts)
	}
	return nil, errors.New("FeatureTasksFunc not set in mock")
}

func (m *MockViewerServicer) RecentActivity(ctx context.Context, opts services.RecentActivityOptions) (*services.RecentActivityResponse, error) {
	if m.RecentActivityFunc != nil {
		return m.RecentActivityFunc(ctx, opts)
	}
	return nil, errors.New("RecentActivityFunc not set in mock")
}

func (m *MockViewerServicer) WorkflowMeta(ctx context.Context) (*services.WorkflowMetaResponse, error) {
	if m.WorkflowMetaFunc != nil {
		return m.WorkflowMetaFunc(ctx)
	}
	return nil, errors.New("WorkflowMetaFunc not set in mock")
}

func (m *MockViewerServicer) NavFolders(ctx context.Context) (*services.NavFoldersResponse, error) {
	if m.NavFoldersFunc != nil {
		return m.NavFoldersFunc(ctx)
	}
	return nil, errors.New("NavFoldersFunc not set in mock")
}

func (m *MockViewerServicer) Notes(ctx context.Context, key string) (*services.NotesResponse, error) {
	if m.NotesFunc != nil {
		return m.NotesFunc(ctx, key)
	}
	return nil, errors.New("NotesFunc not set in mock")
}

func (m *MockViewerServicer) RelatedDocs(ctx context.Context, key string) (*services.RelatedDocsResponse, error) {
	if m.RelatedDocsFunc != nil {
		return m.RelatedDocsFunc(ctx, key)
	}
	return nil, errors.New("RelatedDocsFunc not set in mock")
}

func (m *MockViewerServicer) Tags(ctx context.Context) (*services.TagsResponse, error) {
	m.TagsCallCount++
	if m.TagsFunc != nil {
		return m.TagsFunc(ctx)
	}
	return nil, errors.New("TagsFunc not set in mock")
}

func (m *MockViewerServicer) SprintOverview(ctx context.Context, key string) (*services.SprintOverviewResponse, error) {
	if m.SprintOverviewFunc != nil {
		return m.SprintOverviewFunc(ctx, key)
	}
	return nil, errors.New("SprintOverviewFunc not set in mock")
}

func (m *MockViewerServicer) SprintPlan(ctx context.Context, key string) (*services.SprintPlanView, error) {
	if m.SprintPlanFunc != nil {
		return m.SprintPlanFunc(ctx, key)
	}
	return nil, errors.New("SprintPlanFunc not set in mock")
}

func (m *MockViewerServicer) SprintReport(ctx context.Context, key string) (*services.SprintReportResponse, error) {
	if m.SprintReportFunc != nil {
		return m.SprintReportFunc(ctx, key)
	}
	return nil, errors.New("SprintReportFunc not set in mock")
}

// ----- helpers -----

// newTestMux creates an http.ServeMux with ViewerHandler routes registered.
func newTestMux(mock *MockViewerServicer) *http.ServeMux {
	mux := http.NewServeMux()
	NewViewerHandler(mock).RegisterRoutes(mux, "/api/v1/viewer")
	return mux
}

// makeRequest issues a GET request (no body) to the mux and returns the recorder.
func makeRequest(method, path string, handler http.Handler) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

// assertJSON asserts that rec.Body parses as JSON into dest without error.
func assertJSON(t *testing.T, rec *httptest.ResponseRecorder, dest interface{}) {
	t.Helper()
	if err := json.NewDecoder(rec.Body).Decode(dest); err != nil {
		t.Fatalf("failed to decode JSON response: %v\nbody: %s", err, rec.Body.String())
	}
}

// assertContentTypeJSON asserts Content-Type is application/json.
func assertContentTypeJSON(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	ct := rec.Header().Get("Content-Type")
	if ct == "" || ct[:16] != "application/json" {
		t.Errorf("expected Content-Type application/json, got %q", ct)
	}
}

// ----- TC-H-001 through TC-H-003: GET /summary -----

func TestHandler_Summary_TC_H_001_happy_path_populated(t *testing.T) {
	mock := &MockViewerServicer{
		SummaryFunc: func(_ context.Context) (*services.SummaryResponse, error) {
			return &services.SummaryResponse{
				Epics: services.SummaryEntityCounts{
					Total:    3,
					ByStatus: []services.StatusColorInfo{{Status: "active", Count: 3, Color: "green", Phase: "development"}},
				},
				Features:    services.SummaryEntityCounts{Total: 5},
				Tasks:       services.SummaryTaskCounts{SummaryEntityCounts: services.SummaryEntityCounts{Total: 20}},
				Bugs:        services.SummaryBugCounts{SummaryEntityCounts: services.SummaryEntityCounts{Total: 4}},
				ChangeCards: services.SummaryEntityCounts{Total: 1},
				TechDebts:   &services.SummaryEntityCounts{Total: 2},
			}, nil
		},
	}
	rec := makeRequest(http.MethodGet, "/api/v1/viewer/summary", newTestMux(mock))

	if rec.Code != http.StatusOK {
		t.Fatalf("TC-H-001: expected 200, got %d", rec.Code)
	}
	assertContentTypeJSON(t, rec)

	var body map[string]json.RawMessage
	assertJSON(t, rec, &body)
	for _, key := range []string{"epics", "features", "tasks", "bugs", "change_cards", "tech_debts"} {
		if _, ok := body[key]; !ok {
			t.Errorf("TC-H-001: missing key %q in response", key)
		}
	}
}

func TestHandler_Summary_TC_H_002_happy_path_empty(t *testing.T) {
	mock := &MockViewerServicer{
		SummaryFunc: func(_ context.Context) (*services.SummaryResponse, error) {
			return &services.SummaryResponse{}, nil
		},
	}
	rec := makeRequest(http.MethodGet, "/api/v1/viewer/summary", newTestMux(mock))

	if rec.Code != http.StatusOK {
		t.Fatalf("TC-H-002: expected 200, got %d", rec.Code)
	}
	assertContentTypeJSON(t, rec)

	var body struct {
		Tasks struct {
			Total int `json:"total"`
		} `json:"tasks"`
		Epics struct {
			Total int `json:"total"`
		} `json:"epics"`
	}
	assertJSON(t, rec, &body)
	if body.Tasks.Total != 0 {
		t.Errorf("TC-H-002: expected tasks.total = 0, got %d", body.Tasks.Total)
	}
	if body.Epics.Total != 0 {
		t.Errorf("TC-H-002: expected epics.total = 0, got %d", body.Epics.Total)
	}
}

func TestHandler_Summary_TC_H_003_service_error_500(t *testing.T) {
	mock := &MockViewerServicer{
		SummaryFunc: func(_ context.Context) (*services.SummaryResponse, error) {
			return nil, errors.New("db failure")
		},
	}
	rec := makeRequest(http.MethodGet, "/api/v1/viewer/summary", newTestMux(mock))

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("TC-H-003: expected 500, got %d", rec.Code)
	}
	assertContentTypeJSON(t, rec)

	var errResp map[string]string
	assertJSON(t, rec, &errResp)
	if errResp["error"] == "" {
		t.Error("TC-H-003: expected non-empty error field in response")
	}
}

// ----- TC-H-010 through TC-H-011: GET /hierarchy -----

func TestHandler_Hierarchy_TC_H_010_happy_path_one_epic_two_features(t *testing.T) {
	epic := &models.Epic{}
	epic.Key, epic.Title = "E01", "Test Epic"
	feat1, feat2 := &models.Feature{}, &models.Feature{}
	feat1.Key, feat2.Key = "E01-F01", "E01-F02"
	mock := &MockViewerServicer{
		HierarchyFunc: func(_ context.Context, _ services.HierarchyOptions) (*services.HierarchyResponse, error) {
			return &services.HierarchyResponse{
				Epics: []*services.HierarchyEpic{{
					Epic: epic, StatusColor: "green", StatusPhase: "active",
					Features: []*services.HierarchyFeature{
						{Feature: feat1, TaskCount: 3, BlockedCount: 0, StatusColor: "yellow"},
						{Feature: feat2, TaskCount: 2, BlockedCount: 1, StatusColor: "red"},
					},
				}},
			}, nil
		},
	}
	rec := makeRequest(http.MethodGet, "/api/v1/viewer/hierarchy", newTestMux(mock))
	if rec.Code != http.StatusOK {
		t.Fatalf("TC-H-010: expected 200, got %d", rec.Code)
	}
	assertContentTypeJSON(t, rec)
	var body struct {
		Epics []struct {
			Features []struct {
				TaskCount    int    `json:"task_count"`
				BlockedCount int    `json:"blocked_count"`
				StatusColor  string `json:"status_color"`
			} `json:"features"`
		} `json:"epics"`
	}
	assertJSON(t, rec, &body)
	if len(body.Epics) != 1 || len(body.Epics[0].Features) != 2 {
		t.Fatalf("TC-H-010: unexpected hierarchy shape: %+v", body.Epics)
	}
	for i, f := range body.Epics[0].Features {
		if f.StatusColor == "" {
			t.Errorf("TC-H-010: features[%d].status_color is empty", i)
		}
	}
}

func TestHandler_Hierarchy_TC_H_011_empty_project(t *testing.T) {
	mock := &MockViewerServicer{
		HierarchyFunc: func(_ context.Context, _ services.HierarchyOptions) (*services.HierarchyResponse, error) {
			return &services.HierarchyResponse{Epics: []*services.HierarchyEpic{}}, nil
		},
	}
	rec := makeRequest(http.MethodGet, "/api/v1/viewer/hierarchy", newTestMux(mock))

	if rec.Code != http.StatusOK {
		t.Fatalf("TC-H-011: expected 200, got %d", rec.Code)
	}
	assertContentTypeJSON(t, rec)

	var body struct {
		Epics []interface{} `json:"epics"`
	}
	assertJSON(t, rec, &body)
	if len(body.Epics) != 0 {
		t.Errorf("TC-H-011: expected empty epics array, got %d items", len(body.Epics))
	}
}

func TestHandler_Hierarchy_TC_H_012_service_error_500(t *testing.T) {
	mock := &MockViewerServicer{
		HierarchyFunc: func(_ context.Context, _ services.HierarchyOptions) (*services.HierarchyResponse, error) {
			return nil, fmt.Errorf("db error")
		},
	}
	rec := makeRequest(http.MethodGet, "/api/v1/viewer/hierarchy", newTestMux(mock))

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("TC-H-012: expected 500, got %d", rec.Code)
	}
	assertContentTypeJSON(t, rec)

	var errResp map[string]string
	assertJSON(t, rec, &errResp)
	if errResp["error"] == "" {
		t.Error("TC-H-012: expected non-empty error field in response")
	}
}
