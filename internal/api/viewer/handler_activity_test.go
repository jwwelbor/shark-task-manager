package viewer

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"net/http"
	"testing"
	"time"
)

// ----- T-E28-F06-005: tag filter on GET /features/{key}/tasks -----
//
// These tests cover the UAT-rejected gap on T-E28-F06-005: the handler-side
// tag-parsing, unregistered-tag error path, and 400-vs-404 ordering on
// /api/v1/viewer/features/{key}/tasks.
//
// Spec: REQ-F-009, REQ-F-012, REQ-NF-005, AC-09, AC-10
// Test plan: TC-AC10-1, TC-AC10-2, TC-AC10-3, TC-AC10-4
// Task ACs: AC-T1, AC-T4
//
// The mock captures opts via a closure variable so each test can assert
// exactly what the handler forwarded.
func TestHandler_FeatureTasks_Tags_TC_AC10_4_single_tag_forwarded(t *testing.T) {
	var got services.FeatureTaskOptions
	mock := &MockViewerServicer{
		FeatureTasksFunc: func(_ context.Context, featureKey string, opts services.FeatureTaskOptions) (*services.FeatureTasksResponse, error) {
			got = opts
			return &services.FeatureTasksResponse{
				FeatureKey: featureKey,
				Total:      0,
				Tasks:      []*services.ViewerTask{},
			}, nil
		},
	}
	rec := makeRequest(http.MethodGet, "/api/v1/viewer/features/E01-F01/tasks?tag=voice", newTestMux(mock))

	if rec.Code != http.StatusOK {
		t.Fatalf("TC-AC10-4: expected 200, got %d; body: %s", rec.Code, rec.Body.String())
	}
	if len(got.Tags) != 1 || got.Tags[0] != "voice" {
		t.Errorf("TC-AC10-4: expected opts.Tags=[\"voice\"], got %#v", got.Tags)
	}
}

func TestHandler_FeatureTasks_Tags_TC_AC10_4b_multi_tag_blanks_dropped(t *testing.T) {
	var got services.FeatureTaskOptions
	mock := &MockViewerServicer{
		FeatureTasksFunc: func(_ context.Context, featureKey string, opts services.FeatureTaskOptions) (*services.FeatureTasksResponse, error) {
			got = opts
			return &services.FeatureTasksResponse{
				FeatureKey: featureKey,
				Total:      0,
				Tasks:      []*services.ViewerTask{},
			}, nil
		},
	}
	rec := makeRequest(
		http.MethodGet,
		"/api/v1/viewer/features/E01-F01/tasks?tag=voice&tag=&tag=auth&tag=%20%20",
		newTestMux(mock),
	)

	if rec.Code != http.StatusOK {
		t.Fatalf("TC-AC10-4b: expected 200, got %d; body: %s", rec.Code, rec.Body.String())
	}
	if len(got.Tags) != 2 || got.Tags[0] != "voice" || got.Tags[1] != "auth" {
		t.Errorf("TC-AC10-4b: expected opts.Tags=[\"voice\",\"auth\"] after blanks dropped, got %#v", got.Tags)
	}
}

func TestHandler_FeatureTasks_Tags_TC_AC10_1_feature_found_unregistered_tag_returns_400(t *testing.T) {
	mock := &MockViewerServicer{
		FeatureTasksFunc: func(_ context.Context, _ string, opts services.FeatureTaskOptions) (*services.FeatureTasksResponse, error) {
			if len(opts.Tags) != 1 || opts.Tags[0] != "does-not-exist" {
				t.Errorf("TC-AC10-1: expected opts.Tags=[\"does-not-exist\"], got %#v", opts.Tags)
			}
			return nil, &services.UnregisteredTagError{Name: "does-not-exist"}
		},
	}
	rec := makeRequest(
		http.MethodGet,
		"/api/v1/viewer/features/E01-F01/tasks?tag=does-not-exist",
		newTestMux(mock),
	)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("TC-AC10-1: expected 400, got %d; body: %s", rec.Code, rec.Body.String())
	}
	assertContentTypeJSON(t, rec)

	var body struct {
		Error            string   `json:"error"`
		Message          string   `json:"message"`
		UnregisteredTags []string `json:"unregistered_tags"`
	}
	assertJSON(t, rec, &body)
	if body.Error == "" {
		t.Error("TC-AC10-1: expected non-empty error field")
	}
	if len(body.UnregisteredTags) != 1 || body.UnregisteredTags[0] != "does-not-exist" {
		t.Errorf("TC-AC10-1: expected unregistered_tags=[\"does-not-exist\"], got %#v", body.UnregisteredTags)
	}
}

func TestHandler_FeatureTasks_Tags_TC_AC10_2_feature_missing_returns_404_with_tag(t *testing.T) {
	mock := &MockViewerServicer{
		FeatureTasksFunc: func(_ context.Context, featureKey string, _ services.FeatureTaskOptions) (*services.FeatureTasksResponse, error) {
			return nil, fmt.Errorf("feature not found: %s", featureKey)
		},
	}
	rec := makeRequest(
		http.MethodGet,
		"/api/v1/viewer/features/E99-F99/tasks?tag=voice",
		newTestMux(mock),
	)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("TC-AC10-2: expected 404 even when ?tag= present, got %d; body: %s",
			rec.Code, rec.Body.String())
	}
}

func TestHandler_FeatureTasks_Tags_TC_AC10_3_feature_not_found_precedence_over_tag(t *testing.T) {
	mock := &MockViewerServicer{
		FeatureTasksFunc: func(_ context.Context, featureKey string, _ services.FeatureTaskOptions) (*services.FeatureTasksResponse, error) {
			// Service decided feature lookup failed first. The
			// UnregisteredTagError path is NOT triggered here, mirroring
			// REQ-F-012's "feature lookup first" ordering.
			return nil, fmt.Errorf("feature not found: %s", featureKey)
		},
	}
	rec := makeRequest(
		http.MethodGet,
		"/api/v1/viewer/features/E99-F99/tasks?tag=does-not-exist",
		newTestMux(mock),
	)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("TC-AC10-3: expected 404 (not 400), got %d; body: %s", rec.Code, rec.Body.String())
	}
	// Confirm the 404 body does NOT carry tag-error fields.
	var body struct {
		UnregisteredTags []string `json:"unregistered_tags"`
	}
	// Use a tolerant decode — the 404 body has no unregistered_tags key,
	// so the slice must remain nil/empty.
	_ = json.NewDecoder(rec.Body).Decode(&body)
	if len(body.UnregisteredTags) != 0 {
		t.Errorf("TC-AC10-3: 404 response must not include unregistered_tags, got %#v",
			body.UnregisteredTags)
	}
}

func TestHandler_FeatureTasks_Tags_TC_AC10_1b_wrapped_unregistered_tag_still_400(t *testing.T) {
	mock := &MockViewerServicer{
		FeatureTasksFunc: func(_ context.Context, _ string, _ services.FeatureTaskOptions) (*services.FeatureTasksResponse, error) {
			return nil, fmt.Errorf("feature tasks failed: %w",
				&services.UnregisteredTagError{Name: "ghost"})
		},
	}
	rec := makeRequest(
		http.MethodGet,
		"/api/v1/viewer/features/E01-F01/tasks?tag=ghost",
		newTestMux(mock),
	)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("TC-AC10-1b: expected 400 from wrapped UnregisteredTagError, got %d; body: %s",
			rec.Code, rec.Body.String())
	}
	var body struct {
		UnregisteredTags []string `json:"unregistered_tags"`
	}
	assertJSON(t, rec, &body)
	if len(body.UnregisteredTags) != 1 || body.UnregisteredTags[0] != "ghost" {
		t.Errorf("TC-AC10-1b: expected unregistered_tags=[\"ghost\"], got %#v", body.UnregisteredTags)
	}
}

// ----- TC-H-050 through TC-H-055: GET /recent-activity -----

func TestHandler_RecentActivity_TC_H_050_no_filters(t *testing.T) {
	mock := &MockViewerServicer{
		RecentActivityFunc: func(_ context.Context, opts services.RecentActivityOptions) (*services.RecentActivityResponse, error) {
			return makeTestActivityResponse(10), nil
		},
	}
	rec := makeRequest(http.MethodGet, "/api/v1/viewer/recent-activity", newTestMux(mock))
	if rec.Code != http.StatusOK {
		t.Fatalf("TC-H-050: expected 200, got %d", rec.Code)
	}
	assertContentTypeJSON(t, rec)

	var body struct {
		Records []struct {
			EntityType string    `json:"entity_type"`
			Key        string    `json:"key"`
			Title      string    `json:"title"`
			ToStatus   string    `json:"to_status"`
			ChangedAt  time.Time `json:"changed_at"`
		} `json:"records"`
	}
	assertJSON(t, rec, &body)
	if len(body.Records) != 10 {
		t.Errorf("TC-H-050: expected 10 records, got %d", len(body.Records))
	}
}

func TestHandler_RecentActivity_TC_H_051_entity_type_filter(t *testing.T) {
	var capturedEntityType string
	mock := &MockViewerServicer{
		RecentActivityFunc: func(_ context.Context, opts services.RecentActivityOptions) (*services.RecentActivityResponse, error) {
			capturedEntityType = opts.EntityType
			return &services.RecentActivityResponse{Records: []*services.ActivityRecord{}}, nil
		},
	}
	rec := makeRequest(http.MethodGet, "/api/v1/viewer/recent-activity?entity_type=task", newTestMux(mock))
	if rec.Code != http.StatusOK {
		t.Fatalf("TC-H-051: expected 200, got %d", rec.Code)
	}
	if capturedEntityType != "task" {
		t.Errorf("TC-H-051: expected EntityType=task, got %q", capturedEntityType)
	}
}

func TestHandler_RecentActivity_TC_H_052_since_filter_valid(t *testing.T) {
	var capturedSince *time.Time
	mock := &MockViewerServicer{
		RecentActivityFunc: func(_ context.Context, opts services.RecentActivityOptions) (*services.RecentActivityResponse, error) {
			capturedSince = opts.Since
			return &services.RecentActivityResponse{Records: []*services.ActivityRecord{}}, nil
		},
	}
	rec := makeRequest(http.MethodGet, "/api/v1/viewer/recent-activity?since=2026-01-01T00:00:00Z", newTestMux(mock))
	if rec.Code != http.StatusOK {
		t.Fatalf("TC-H-052: expected 200, got %d", rec.Code)
	}
	if capturedSince == nil {
		t.Error("TC-H-052: expected non-nil opts.Since")
	}
}

func TestHandler_RecentActivity_TC_H_053_invalid_entity_type_400(t *testing.T) {
	called := false
	mock := &MockViewerServicer{
		RecentActivityFunc: func(_ context.Context, _ services.RecentActivityOptions) (*services.RecentActivityResponse, error) {
			called = true
			return nil, nil
		},
	}
	rec := makeRequest(http.MethodGet, "/api/v1/viewer/recent-activity?entity_type=blorp", newTestMux(mock))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("TC-H-053: expected 400, got %d", rec.Code)
	}
	if called {
		t.Error("TC-H-053: RecentActivityFunc should NOT have been called")
	}
}

func TestHandler_RecentActivity_TC_H_053b_tech_debt_entity_type_accepted(t *testing.T) {
	called := false
	mock := &MockViewerServicer{
		RecentActivityFunc: func(_ context.Context, opts services.RecentActivityOptions) (*services.RecentActivityResponse, error) {
			called = true
			if opts.EntityType != "tech_debt" {
				t.Fatalf("TC-H-053b: expected opts.EntityType=tech_debt, got %q", opts.EntityType)
			}
			return &services.RecentActivityResponse{Records: []*services.ActivityRecord{}}, nil
		},
	}
	rec := makeRequest(http.MethodGet, "/api/v1/viewer/recent-activity?entity_type=tech_debt", newTestMux(mock))
	if rec.Code != http.StatusOK {
		t.Fatalf("TC-H-053b: expected 200, got %d", rec.Code)
	}
	if !called {
		t.Error("TC-H-053b: RecentActivityFunc should have been called")
	}
}

func TestHandler_RecentActivity_TC_H_054_malformed_since_400(t *testing.T) {
	called := false
	mock := &MockViewerServicer{
		RecentActivityFunc: func(_ context.Context, _ services.RecentActivityOptions) (*services.RecentActivityResponse, error) {
			called = true
			return nil, nil
		},
	}
	rec := makeRequest(http.MethodGet, "/api/v1/viewer/recent-activity?since=not-a-date", newTestMux(mock))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("TC-H-054: expected 400, got %d", rec.Code)
	}
	if called {
		t.Error("TC-H-054: RecentActivityFunc should NOT have been called")
	}
}

func TestHandler_RecentActivity_TC_H_055_limit_clamped_to_200(t *testing.T) {
	var capturedLimit int
	mock := &MockViewerServicer{
		RecentActivityFunc: func(_ context.Context, opts services.RecentActivityOptions) (*services.RecentActivityResponse, error) {
			capturedLimit = opts.Limit
			return &services.RecentActivityResponse{Records: []*services.ActivityRecord{}}, nil
		},
	}
	rec := makeRequest(http.MethodGet, "/api/v1/viewer/recent-activity?limit=9999", newTestMux(mock))
	if rec.Code != http.StatusOK {
		t.Fatalf("TC-H-055: expected 200, got %d", rec.Code)
	}
	if capturedLimit != 200 {
		t.Errorf("TC-H-055: expected opts.Limit=200 (clamped), got %d", capturedLimit)
	}
}

func makeTestActivityResponse(n int) *services.RecentActivityResponse {
	records := make([]*services.ActivityRecord, n)
	for i := range records {
		records[i] = &services.ActivityRecord{
			EntityType: "task",
			Key:        fmt.Sprintf("E01-F01-%03d", i+1),
			Title:      fmt.Sprintf("Task %d", i+1),
			ToStatus:   "in_progress",
			ChangedAt:  time.Now().UTC(),
		}
	}
	return &services.RecentActivityResponse{Records: records}
}
