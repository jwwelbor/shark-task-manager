package viewer

import (
	"context"
	"fmt"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// ----- RelatedDocs handler tests (TC-F021-*) -----

// TC-F021-1: Empty list returns {"docs":[]} not null
func TestViewerHandler_RelatedDocs_EmptyResponse(t *testing.T) {
	mock := &MockViewerServicer{
		RelatedDocsFunc: func(ctx context.Context, key string) (*services.RelatedDocsResponse, error) {
			return &services.RelatedDocsResponse{
				EntityType: "feature",
				EntityKey:  "E27-F09",
				Docs:       []services.RelatedDocDTO{},
			}, nil
		},
	}
	mux := newTestMux(mock)

	rec := makeRequest(http.MethodGet, "/api/v1/viewer/related-docs/E27-F09", mux)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d; body: %s", rec.Code, rec.Body.String())
	}
	var resp services.RelatedDocsResponse
	assertJSON(t, rec, &resp)
	if resp.Docs == nil {
		t.Error("docs should be [] not null")
	}
	if len(resp.Docs) != 0 {
		t.Errorf("expected empty docs, got %d", len(resp.Docs))
	}
}

// TC-F021-2/3: Documents with paths returned as stored
func TestViewerHandler_RelatedDocs_WithDocs(t *testing.T) {
	mock := &MockViewerServicer{
		RelatedDocsFunc: func(ctx context.Context, key string) (*services.RelatedDocsResponse, error) {
			return &services.RelatedDocsResponse{
				EntityType: "feature",
				EntityKey:  key,
				Docs: []services.RelatedDocDTO{
					{ID: 10, Title: "Spec", FilePath: "docs/plan/E27-F09/spec.md"},
					{ID: 5, Title: "Design", FilePath: "docs/plan/E27-F09/design.md"},
				},
			}, nil
		},
	}
	mux := newTestMux(mock)

	rec := makeRequest(http.MethodGet, "/api/v1/viewer/related-docs/E27-F09", mux)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	var resp services.RelatedDocsResponse
	assertJSON(t, rec, &resp)
	if len(resp.Docs) != 2 {
		t.Fatalf("expected 2 docs, got %d", len(resp.Docs))
	}
	if resp.Docs[0].ID != 10 {
		t.Errorf("expected first doc id=10, got %d", resp.Docs[0].ID)
	}
	if resp.Docs[0].FilePath != "docs/plan/E27-F09/spec.md" {
		t.Errorf("expected path stored verbatim, got %q", resp.Docs[0].FilePath)
	}
}

// TC-F021-4: Key normalisation matches REQ-F-020 (table-driven)
func TestViewerHandler_RelatedDocs_KeyShapes(t *testing.T) {
	cases := []string{
		"/api/v1/viewer/related-docs/E27-F09-002",
		"/api/v1/viewer/related-docs/T-E27-F09-002",
		"/api/v1/viewer/related-docs/E27-F09",
		"/api/v1/viewer/related-docs/E27",
		"/api/v1/viewer/related-docs/e27-f09",
	}

	for _, path := range cases {
		t.Run(path, func(t *testing.T) {
			mock := &MockViewerServicer{
				RelatedDocsFunc: func(ctx context.Context, key string) (*services.RelatedDocsResponse, error) {
					return &services.RelatedDocsResponse{Docs: []services.RelatedDocDTO{}}, nil
				},
			}
			mux := newTestMux(mock)
			rec := makeRequest(http.MethodGet, path, mux)
			if rec.Code != http.StatusOK {
				t.Errorf("path=%q: expected 200, got %d; body: %s", path, rec.Code, rec.Body.String())
			}
		})
	}
}

// TC-F021-4 (CORS): Related-docs endpoint CORS matches notes endpoint
func TestViewerHandler_RelatedDocs_CORSBehavior(t *testing.T) {
	mock := &MockViewerServicer{
		RelatedDocsFunc: func(ctx context.Context, key string) (*services.RelatedDocsResponse, error) {
			return &services.RelatedDocsResponse{Docs: []services.RelatedDocDTO{}}, nil
		},
	}
	mux := newTestMux(mock)

	req := httptest.NewRequest(http.MethodGet, "http://localhost:3000/api/v1/viewer/related-docs/E27-F09", nil)
	req.Header.Set("Origin", "http://localhost:3000")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "http://localhost:3000" {
		t.Errorf("expected ACAO=http://localhost:3000, got %q", got)
	}
}

// RelatedDocs: 404 for unknown entity
func TestViewerHandler_RelatedDocs_NotFound(t *testing.T) {
	mock := &MockViewerServicer{
		RelatedDocsFunc: func(ctx context.Context, key string) (*services.RelatedDocsResponse, error) {
			return nil, fmt.Errorf("entity not found: %s", key)
		},
	}
	mux := newTestMux(mock)

	rec := makeRequest(http.MethodGet, "/api/v1/viewer/related-docs/E27-F09", mux)
	if rec.Code != http.StatusNotFound {
		t.Errorf("expected 404, got %d", rec.Code)
	}
}

// ----- T-E28-F06-004: GET /api/v1/viewer/tags -----
// Covers AC-T1 (happy path GET), AC-T2 (non-GET methods are rejected and the
// service is never called), AC-T3 (service error → 500), and the test-plan
// cases TC-AC01-2, TC-AC02-2, TC-AC03-1..5, TC-AC14-6.
//
// These tests are the regression tripwire for REQ-F-013 (the viewer API MUST
// NOT expose any tag write endpoint) and AC-03 / REQ-NF-012 from the F06
// spec. They were missing in the original implementation; UAT 2026-04-25
// rejected the task because no test invoked the /tags route at all.

func TestHandler_Tags_TC_AC01_2_happy_path_empty_vocabulary(t *testing.T) {
	mock := &MockViewerServicer{
		TagsFunc: func(_ context.Context) (*services.TagsResponse, error) {
			return &services.TagsResponse{Tags: []services.TagDTO{}}, nil
		},
	}
	rec := makeRequest(http.MethodGet, "/api/v1/viewer/tags", newTestMux(mock))

	if rec.Code != http.StatusOK {
		t.Fatalf("TC-AC01-2: expected 200, got %d; body: %s", rec.Code, rec.Body.String())
	}
	assertContentTypeJSON(t, rec)

	// Raw-string check guards against the `null` regression: if Tags were
	// serialized as nil instead of [] the body would be {"tags":null}.
	body := strings.TrimSpace(rec.Body.String())
	if body != `{"tags":[]}` {
		t.Errorf("TC-AC01-2: expected body %q, got %q", `{"tags":[]}`, body)
	}

	// Belt-and-suspenders: also decode and check structurally.
	var decoded struct {
		Tags []services.TagDTO `json:"tags"`
	}
	assertJSON(t, rec, &decoded)
	if decoded.Tags == nil {
		t.Error("TC-AC01-2: tags field decoded as nil; expected non-nil empty slice")
	}
	if len(decoded.Tags) != 0 {
		t.Errorf("TC-AC01-2: expected 0 tags, got %d", len(decoded.Tags))
	}
}

func TestHandler_Tags_TC_AC02_2_happy_path_populated_vocabulary(t *testing.T) {
	mock := &MockViewerServicer{
		TagsFunc: func(_ context.Context) (*services.TagsResponse, error) {
			return &services.TagsResponse{
				Tags: []services.TagDTO{
					{Name: "auth"},
					{Name: "voice"},
				},
			}, nil
		},
	}
	rec := makeRequest(http.MethodGet, "/api/v1/viewer/tags", newTestMux(mock))

	if rec.Code != http.StatusOK {
		t.Fatalf("TC-AC02-2: expected 200, got %d; body: %s", rec.Code, rec.Body.String())
	}
	assertContentTypeJSON(t, rec)

	var decoded struct {
		Tags []services.TagDTO `json:"tags"`
	}
	assertJSON(t, rec, &decoded)
	if len(decoded.Tags) != 2 {
		t.Fatalf("TC-AC02-2: expected 2 tags, got %d", len(decoded.Tags))
	}
	if decoded.Tags[0].Name != "auth" || decoded.Tags[1].Name != "voice" {
		t.Errorf("TC-AC02-2: unexpected tag order/values: %+v", decoded.Tags)
	}
}

func TestHandler_Tags_AC_T3_service_error_500(t *testing.T) {
	mock := &MockViewerServicer{
		TagsFunc: func(_ context.Context) (*services.TagsResponse, error) {
			return nil, fmt.Errorf("tag repository unavailable")
		},
	}

	// Defer-recover sanity check: handler must not panic on service error.
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("AC-T3: handler panicked on service error: %v", r)
		}
	}()

	rec := makeRequest(http.MethodGet, "/api/v1/viewer/tags", newTestMux(mock))

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("AC-T3: expected 500, got %d; body: %s", rec.Code, rec.Body.String())
	}
	assertContentTypeJSON(t, rec)

	var errResp map[string]string
	assertJSON(t, rec, &errResp)
	if errResp["error"] == "" {
		t.Error("AC-T3: expected non-empty error field in response")
	}
}

// TestHandler_Tags_NonGetMethods is the AC-03 / REQ-NF-012 / AC-T2 / REQ-F-013
// regression tripwire. POST/PUT/PATCH/DELETE to /api/v1/viewer/tags must
// produce 404 or 405, AND the underlying service Tags() call counter must
// stay at 0 — i.e. the route must not be wired up to a non-GET handler.
func TestHandler_Tags_NonGetMethods(t *testing.T) {
	mutationMethods := []string{
		http.MethodPost,
		http.MethodPut,
		http.MethodPatch,
		http.MethodDelete,
	}

	mock := &MockViewerServicer{
		// If Tags() is unexpectedly invoked, return a sentinel so the assertion
		// failure points cleanly at the regression. The TagsCallCount is the
		// real assertion; this is just defense-in-depth.
		TagsFunc: func(_ context.Context) (*services.TagsResponse, error) {
			return &services.TagsResponse{Tags: []services.TagDTO{}}, nil
		},
	}
	mux := newTestMux(mock)

	for _, method := range mutationMethods {
		t.Run("TC-AC03_"+method+"_rejected", func(t *testing.T) {
			req := httptest.NewRequest(method, "/api/v1/viewer/tags", nil)
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)

			// TC-AC03-1..4: status must be 404 or 405 (Go 1.22 ServeMux returns
			// 405 when other methods are registered for the same path; either
			// is valid per the test plan).
			if rec.Code != http.StatusNotFound && rec.Code != http.StatusMethodNotAllowed {
				t.Errorf("%s /api/v1/viewer/tags: expected 404 or 405, got %d; body: %s",
					method, rec.Code, rec.Body.String())
			}
		})
	}

	// TC-AC03-5 / AC-T2: After all mutation attempts, Tags() must NEVER have
	// been called. This is the strongest guarantee that no write handler is
	// wired up.
	if mock.TagsCallCount != 0 {
		t.Errorf("TC-AC03-5: TagsFunc call counter expected 0 after %d non-GET requests, got %d",
			len(mutationMethods), mock.TagsCallCount)
	}
}

// TestHandler_Tags_PathParam_NonGetMethods extends the regression tripwire to
// cover the /api/v1/viewer/tags/<name> sub-path referenced by the spec
// (REQ-F-013) and test-plan section 1 note 95 ("Test both
// /api/v1/viewer/tags and /api/v1/viewer/tags/somename paths"). No write
// handler exists at this path either; all methods (including GET) should
// fall through to 404.
func TestHandler_Tags_PathParam_NonGetMethods(t *testing.T) {
	methods := []string{
		http.MethodGet, // GET /tags/<name> is also unwired — should be 404.
		http.MethodPost,
		http.MethodPut,
		http.MethodPatch,
		http.MethodDelete,
	}

	mock := &MockViewerServicer{
		TagsFunc: func(_ context.Context) (*services.TagsResponse, error) {
			return &services.TagsResponse{Tags: []services.TagDTO{}}, nil
		},
	}
	mux := newTestMux(mock)

	for _, method := range methods {
		t.Run("path_param_"+method+"_rejected", func(t *testing.T) {
			req := httptest.NewRequest(method, "/api/v1/viewer/tags/somename", nil)
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)

			if rec.Code != http.StatusNotFound && rec.Code != http.StatusMethodNotAllowed {
				t.Errorf("%s /api/v1/viewer/tags/somename: expected 404 or 405, got %d; body: %s",
					method, rec.Code, rec.Body.String())
			}
		})
	}

	// Same tripwire: no method on the path-param form must reach the service.
	if mock.TagsCallCount != 0 {
		t.Errorf("path-param: TagsFunc call counter expected 0 after %d requests, got %d",
			len(methods), mock.TagsCallCount)
	}
}
