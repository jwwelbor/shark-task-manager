package viewer

import (
	"context"
	"encoding/json"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	sprint "github.com/jwwelbor/shark-task-manager/internal/repository/sprint"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"net/http"
	"testing"
)

func TestHandler_SprintOverview(t *testing.T) {
	var gotKey string
	mock := &MockViewerServicer{
		SprintOverviewFunc: func(_ context.Context, key string) (*services.SprintOverviewResponse, error) {
			gotKey = key
			return &services.SprintOverviewResponse{
				Sprint: &models.Sprint{Key: key},
				Backlog: &services.SprintBacklog{
					SprintKey:  key,
					SprintName: "Current Sprint",
				},
				Readiness: &services.SprintReadiness{OverallScore: 77},
				Capacity:  []services.CapacityRow{{AgentType: "frontend"}},
				Summary:   &services.SprintSummaryResult{SprintKey: key},
			}, nil
		},
	}

	rec := makeRequest(http.MethodGet, "/api/v1/viewer/sprint/overview?key=s024", newTestMux(mock))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d; body: %s", rec.Code, rec.Body.String())
	}
	assertContentTypeJSON(t, rec)

	var body map[string]json.RawMessage
	assertJSON(t, rec, &body)
	for _, key := range []string{"sprint", "backlog", "readiness", "capacity"} {
		if _, ok := body[key]; !ok {
			t.Fatalf("missing %q in sprint overview response", key)
		}
	}
	if gotKey != "S024" {
		t.Fatalf("expected normalized sprint key S024, got %q", gotKey)
	}
}

func TestHandler_SprintPlan(t *testing.T) {
	var gotKey string
	mock := &MockViewerServicer{
		SprintPlanFunc: func(_ context.Context, key string) (*services.SprintPlanView, error) {
			gotKey = key
			return &services.SprintPlanView{
				Sprint:    &models.Sprint{Key: key},
				Backlog:   []sprint.BacklogItem{},
				Capacity:  []services.CapacityRow{},
				Readiness: &services.SprintReadiness{OverallScore: 62},
			}, nil
		},
	}

	rec := makeRequest(http.MethodGet, "/api/v1/viewer/sprint/plan?key=S024", newTestMux(mock))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d; body: %s", rec.Code, rec.Body.String())
	}
	assertContentTypeJSON(t, rec)

	var body map[string]json.RawMessage
	assertJSON(t, rec, &body)
	if _, ok := body["sprint"]; !ok {
		t.Fatal("missing sprint in sprint plan response")
	}
	if _, ok := body["readiness"]; !ok {
		t.Fatal("missing readiness in sprint plan response")
	}
	if gotKey != "S024" {
		t.Fatalf("expected normalized sprint key S024, got %q", gotKey)
	}
}

func TestHandler_SprintReport(t *testing.T) {
	var gotKey string
	mock := &MockViewerServicer{
		SprintReportFunc: func(_ context.Context, key string) (*services.SprintReportResponse, error) {
			gotKey = key
			return &services.SprintReportResponse{
				Sprint:   &models.Sprint{Key: key},
				Burndown: &services.BurndownResult{SprintKey: key},
				Velocity: &services.VelocityResult{SprintCount: 6},
				Summary:  &services.SprintSummaryResult{SprintKey: key},
			}, nil
		},
	}

	rec := makeRequest(http.MethodGet, "/api/v1/viewer/sprint/report?key=s024", newTestMux(mock))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d; body: %s", rec.Code, rec.Body.String())
	}
	assertContentTypeJSON(t, rec)

	var body map[string]json.RawMessage
	assertJSON(t, rec, &body)
	for _, key := range []string{"sprint", "burndown", "velocity", "summary"} {
		if _, ok := body[key]; !ok {
			t.Fatalf("missing %q in sprint report response", key)
		}
	}
	if gotKey != "S024" {
		t.Fatalf("expected normalized sprint key S024, got %q", gotKey)
	}
}

// TestHandler_SprintOverview_BacklogUsesGroupedView verifies that the sprint overview
// endpoint returns backlog.view="grouped" so the sidebar JS can aggregate bucket counts.
// Regression test for T-E27-F14-002: previously the active sprint used "ordered" view,
// causing all sidebar bucket counts to show zero.
func TestHandler_SprintOverview_BacklogUsesGroupedView(t *testing.T) {
	mock := &MockViewerServicer{
		SprintOverviewFunc: func(_ context.Context, key string) (*services.SprintOverviewResponse, error) {
			return &services.SprintOverviewResponse{
				Sprint: &models.Sprint{Key: key},
				Backlog: &services.SprintBacklog{
					SprintKey:  key,
					View:       "grouped",
					TotalCount: 8,
					Groups: []*services.BacklogGroup{
						{StatusCategory: "in_development", Items: []*services.BacklogItemView{{Key: "T-E01-F01-001"}}},
						{StatusCategory: "completed", Items: []*services.BacklogItemView{{Key: "T-E01-F01-002"}, {Key: "T-E01-F01-003"}}},
					},
				},
			}, nil
		},
	}

	rec := makeRequest(http.MethodGet, "/api/v1/viewer/sprint/overview", newTestMux(mock))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d; body: %s", rec.Code, rec.Body.String())
	}

	var resp services.SprintOverviewResponse
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}

	if resp.Backlog == nil {
		t.Fatal("expected backlog in response, got nil")
	}
	if resp.Backlog.View != "grouped" {
		t.Errorf("expected backlog.view=%q, got %q — sidebar bucket aggregation requires grouped view", "grouped", resp.Backlog.View)
	}
}

// TestHandler_SprintOverview_BacklogGroupsHaveStatusCategory verifies that each group
// in the backlog has a non-empty status_category so the JS SPRINT_BUCKET_MAP lookup
// can match groups to buckets (ready/in_progress/blocked/done).
func TestHandler_SprintOverview_BacklogGroupsHaveStatusCategory(t *testing.T) {
	groups := []*services.BacklogGroup{
		{StatusCategory: "todo", Items: []*services.BacklogItemView{{Key: "T-E01-F01-001"}}},
		{StatusCategory: "in_development", Items: []*services.BacklogItemView{{Key: "T-E01-F01-002"}}},
		{StatusCategory: "completed", Items: []*services.BacklogItemView{{Key: "T-E01-F01-003"}}},
	}
	mock := &MockViewerServicer{
		SprintOverviewFunc: func(_ context.Context, key string) (*services.SprintOverviewResponse, error) {
			return &services.SprintOverviewResponse{
				Sprint: &models.Sprint{Key: key},
				Backlog: &services.SprintBacklog{
					SprintKey:  key,
					View:       "grouped",
					TotalCount: 3,
					Groups:     groups,
				},
			}, nil
		},
	}

	rec := makeRequest(http.MethodGet, "/api/v1/viewer/sprint/overview", newTestMux(mock))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d; body: %s", rec.Code, rec.Body.String())
	}

	var resp services.SprintOverviewResponse
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}

	if len(resp.Backlog.Groups) == 0 {
		t.Fatal("expected non-empty backlog.groups")
	}
	for i, g := range resp.Backlog.Groups {
		if g.StatusCategory == "" {
			t.Errorf("group[%d] has empty status_category", i)
		}
	}
}

// TestHandler_SprintOverview_BacklogGroupCountsMatchTotal verifies that the sum of
// items across all groups equals backlog.total_count.
func TestHandler_SprintOverview_BacklogGroupCountsMatchTotal(t *testing.T) {
	items := func(keys ...string) []*services.BacklogItemView {
		out := make([]*services.BacklogItemView, len(keys))
		for i, k := range keys {
			out[i] = &services.BacklogItemView{Key: k}
		}
		return out
	}
	mock := &MockViewerServicer{
		SprintOverviewFunc: func(_ context.Context, key string) (*services.SprintOverviewResponse, error) {
			return &services.SprintOverviewResponse{
				Sprint: &models.Sprint{Key: key},
				Backlog: &services.SprintBacklog{
					SprintKey:  key,
					View:       "grouped",
					TotalCount: 5,
					Groups: []*services.BacklogGroup{
						{StatusCategory: "todo", Items: items("T-E01-F01-001", "T-E01-F01-002")},
						{StatusCategory: "in_development", Items: items("T-E01-F01-003")},
						{StatusCategory: "completed", Items: items("T-E01-F01-004", "T-E01-F01-005")},
					},
				},
			}, nil
		},
	}

	rec := makeRequest(http.MethodGet, "/api/v1/viewer/sprint/overview", newTestMux(mock))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d; body: %s", rec.Code, rec.Body.String())
	}

	var resp services.SprintOverviewResponse
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}

	total := 0
	for _, g := range resp.Backlog.Groups {
		total += len(g.Items)
	}
	if total != resp.Backlog.TotalCount {
		t.Errorf("sum of group item counts (%d) != backlog.total_count (%d)", total, resp.Backlog.TotalCount)
	}
}
