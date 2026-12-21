package viewer

import (
	"context"
	"fmt"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"net/http"
	"testing"
)

// ----- T-E28-F06-005: tag filter on GET /hierarchy -----
//
// These tests cover the UAT-rejected gap on T-E28-F06-005: the handler-side
// tag-parsing and unregistered-tag error path on /api/v1/viewer/hierarchy.
//
// Spec: REQ-F-009, REQ-F-011, REQ-NF-005, AC-08
// Test plan: TC-AC08-1, TC-AC08-2, TC-AC08-3, TC-AC08-4; IS-3
// Task ACs: AC-T1, AC-T2, AC-T3, AC-T5
//
// The mock captures the HierarchyOptions it received via a closure variable so
// each test can assert exactly what the handler forwarded. parseTagsQuery()
// in handler.go is exercised end-to-end via the URL — no direct unit-test
// shortcut, matching the test-plan's "handler layer" requirement.
func TestHandler_Hierarchy_Tags_TC_AC08_1_single_tag_forwarded(t *testing.T) {
	var got services.HierarchyOptions
	mock := makeHierarchyCaptureMock(&got)
	rec := makeRequest(http.MethodGet, "/api/v1/viewer/hierarchy?tag=voice", newTestMux(mock))

	if rec.Code != http.StatusOK {
		t.Fatalf("TC-AC08-1: expected 200, got %d; body: %s", rec.Code, rec.Body.String())
	}
	if len(got.Tags) != 1 || got.Tags[0] != "voice" {
		t.Errorf("TC-AC08-1: expected opts.Tags=[\"voice\"], got %#v", got.Tags)
	}
}

func TestHandler_Hierarchy_Tags_TC_AC08_2_blanks_and_whitespace_dropped(t *testing.T) {
	var got services.HierarchyOptions
	mock := makeHierarchyCaptureMock(&got)
	// %20%20 is two spaces — they must be trimmed away to "" and dropped.
	rec := makeRequest(
		http.MethodGet,
		"/api/v1/viewer/hierarchy?tag=&tag=voice&tag=%20%20",
		newTestMux(mock),
	)

	if rec.Code != http.StatusOK {
		t.Fatalf("TC-AC08-2: expected 200, got %d; body: %s", rec.Code, rec.Body.String())
	}
	if len(got.Tags) != 1 || got.Tags[0] != "voice" {
		t.Errorf("TC-AC08-2: expected opts.Tags=[\"voice\"] after blanks dropped, got %#v", got.Tags)
	}
}

func TestHandler_Hierarchy_Tags_IS_3_tab_and_mixed_whitespace_dropped(t *testing.T) {
	var got services.HierarchyOptions
	mock := makeHierarchyCaptureMock(&got)
	// %09 = tab, %20%20%20 = three spaces. Both must be dropped.
	rec := makeRequest(
		http.MethodGet,
		"/api/v1/viewer/hierarchy?tag=%09&tag=%20%20%20",
		newTestMux(mock),
	)

	if rec.Code != http.StatusOK {
		t.Fatalf("IS-3: expected 200, got %d; body: %s", rec.Code, rec.Body.String())
	}
	if len(got.Tags) != 0 {
		t.Errorf("IS-3: expected opts.Tags=[] after whitespace-only inputs, got %#v", got.Tags)
	}
}

func TestHandler_Hierarchy_Tags_TC_AC08_3_unregistered_tag_returns_400(t *testing.T) {
	mock := &MockViewerServicer{
		HierarchyFunc: func(_ context.Context, opts services.HierarchyOptions) (*services.HierarchyResponse, error) {
			// Sanity: handler did forward the tag.
			if len(opts.Tags) != 1 || opts.Tags[0] != "does-not-exist" {
				t.Errorf("TC-AC08-3: expected opts.Tags=[\"does-not-exist\"], got %#v", opts.Tags)
			}
			return nil, &services.UnregisteredTagError{Name: "does-not-exist"}
		},
	}
	rec := makeRequest(http.MethodGet, "/api/v1/viewer/hierarchy?tag=does-not-exist", newTestMux(mock))

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("TC-AC08-3: expected 400, got %d; body: %s", rec.Code, rec.Body.String())
	}
	assertContentTypeJSON(t, rec)

	// Body must include `unregistered_tags` containing "does-not-exist".
	var body struct {
		Error            string   `json:"error"`
		Message          string   `json:"message"`
		UnregisteredTags []string `json:"unregistered_tags"`
	}
	assertJSON(t, rec, &body)
	if body.Error == "" {
		t.Error("TC-AC08-3: expected non-empty error field")
	}
	if body.Message == "" {
		t.Error("TC-AC08-3: expected non-empty message field")
	}
	if len(body.UnregisteredTags) != 1 || body.UnregisteredTags[0] != "does-not-exist" {
		t.Errorf("TC-AC08-3: expected unregistered_tags=[\"does-not-exist\"], got %#v", body.UnregisteredTags)
	}
}

func TestHandler_Hierarchy_Tags_TC_AC08_3b_wrapped_unregistered_tag_still_400(t *testing.T) {
	mock := &MockViewerServicer{
		HierarchyFunc: func(_ context.Context, _ services.HierarchyOptions) (*services.HierarchyResponse, error) {
			return nil, fmt.Errorf("hierarchy failed: %w", &services.UnregisteredTagError{Name: "ghost"})
		},
	}
	rec := makeRequest(http.MethodGet, "/api/v1/viewer/hierarchy?tag=ghost", newTestMux(mock))

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("TC-AC08-3b: expected 400 from wrapped UnregisteredTagError, got %d; body: %s",
			rec.Code, rec.Body.String())
	}
	var body struct {
		UnregisteredTags []string `json:"unregistered_tags"`
	}
	assertJSON(t, rec, &body)
	if len(body.UnregisteredTags) != 1 || body.UnregisteredTags[0] != "ghost" {
		t.Errorf("TC-AC08-3b: expected unregistered_tags=[\"ghost\"], got %#v", body.UnregisteredTags)
	}
}

func TestHandler_Hierarchy_Tags_TC_AC08_4_generic_error_still_500(t *testing.T) {
	mock := &MockViewerServicer{
		HierarchyFunc: func(_ context.Context, _ services.HierarchyOptions) (*services.HierarchyResponse, error) {
			return nil, fmt.Errorf("db connection lost")
		},
	}
	rec := makeRequest(http.MethodGet, "/api/v1/viewer/hierarchy?tag=voice", newTestMux(mock))

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("TC-AC08-4: expected 500 for generic error, got %d; body: %s", rec.Code, rec.Body.String())
	}
}

func TestHandler_Hierarchy_Tags_AC_T5_zero_options_path_unchanged(t *testing.T) {
	var got services.HierarchyOptions
	mock := makeHierarchyCaptureMock(&got)
	rec := makeRequest(http.MethodGet, "/api/v1/viewer/hierarchy", newTestMux(mock))

	if rec.Code != http.StatusOK {
		t.Fatalf("AC-T5: expected 200, got %d; body: %s", rec.Code, rec.Body.String())
	}
	if len(got.Tags) != 0 {
		t.Errorf("AC-T5: expected opts.Tags to be empty (no ?tag=), got %#v", got.Tags)
	}
}

func makeHierarchyCaptureMock(captured *services.HierarchyOptions) *MockViewerServicer {
	return &MockViewerServicer{
		HierarchyFunc: func(_ context.Context, opts services.HierarchyOptions) (*services.HierarchyResponse, error) {
			*captured = opts
			return &services.HierarchyResponse{Epics: []*services.HierarchyEpic{}}, nil
		},
	}
}
