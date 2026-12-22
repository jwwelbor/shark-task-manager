package services_test

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

// TestDescribeChildEdgesTaskTierReturnsRealDependencyAndLinkEdges pins the
// task-tier contract against a real database: outgoing depends_on and incoming
// blocks land in DependsOn, incoming depends_on and outgoing blocks land in
// Blocks, everything else lands in Links, and the legacy tasks.depends_on JSON
// column is unioned in so the edge graph agrees with the dispatch filter that
// produced the candidates.
func TestDescribeChildEdgesTaskTierReturnsRealDependencyAndLinkEdges(t *testing.T) {
	fixture := newPlanEdgeFixture(t)
	epicID := fixture.insertEpic(t, "E07")
	featureID := fixture.insertFeature(t, epicID, "E07-F01", "active", nil)

	legacyJSON, err := json.Marshal([]string{"T-E07-F01-006"})
	if err != nil {
		t.Fatalf("marshal legacy dependencies: %v", err)
	}
	legacy := string(legacyJSON)

	order := 1
	candidateID := fixture.insertTask(t, featureID, "T-E07-F01-001", "todo", &order, &legacy)
	prerequisiteID := fixture.insertTask(t, featureID, "T-E07-F01-002", "shipped", &order, nil)
	blockerID := fixture.insertTask(t, featureID, "T-E07-F01-003", "in_progress", &order, nil)
	blockedID := fixture.insertTask(t, featureID, "T-E07-F01-004", "todo", &order, nil)
	dependentID := fixture.insertTask(t, featureID, "T-E07-F01-005", "todo", &order, nil)
	fixture.insertTask(t, featureID, "T-E07-F01-006", "shipped", &order, nil)

	fixture.link(t, models.EntityTypeTask, candidateID,
		models.EntityTypeTask, prerequisiteID, models.EntityRelDependsOn)
	fixture.link(t, models.EntityTypeTask, blockerID,
		models.EntityTypeTask, candidateID, models.EntityRelBlocks)
	fixture.link(t, models.EntityTypeTask, candidateID,
		models.EntityTypeTask, blockedID, models.EntityRelBlocks)
	fixture.link(t, models.EntityTypeTask, dependentID,
		models.EntityTypeTask, candidateID, models.EntityRelDependsOn)
	fixture.link(t, models.EntityTypeTask, candidateID,
		models.EntityTypeFeature, featureID, models.EntityRelRelatedTo)

	edges, err := fixture.service.DescribeChildEdges(
		context.Background(), string(models.EntityTypeTask), []string{"T-E07-F01-001"},
	)
	if err != nil {
		t.Fatalf("DescribeChildEdges() error = %v", err)
	}
	candidate, ok := edges["T-E07-F01-001"]
	if !ok {
		t.Fatalf("edges missing candidate, got keys %#v", edges)
	}

	assertTaskTierPlanEdges(t, candidate)
}

// TestDescribeChildEdgesDanglingLegacyDependencyPinsCurrentBehavior documents an
// asymmetry between the two service methods for one and the same row.
//
// A missing prerequisite must not make its dependent dispatchable. The edge
// reader also reports the missing endpoint to callers that request details.
func TestDescribeChildEdgesDanglingLegacyDependencyPinsCurrentBehavior(t *testing.T) {
	fixture := newPlanEdgeFixture(t)
	epicID := fixture.insertEpic(t, "E07")
	featureID := fixture.insertFeature(t, epicID, "E07-F01", "active", nil)
	legacyJSON, err := json.Marshal([]string{"T-E07-F01-404"})
	if err != nil {
		t.Fatalf("marshal legacy dependencies: %v", err)
	}
	legacy := string(legacyJSON)
	order := 1
	fixture.insertTask(t, featureID, "T-E07-F01-001", "todo", &order, &legacy)

	ctx := context.Background()
	state, err := fixture.service.DescribeChildren(ctx, string(models.EntityTypeFeature), "E07-F01")
	if err != nil {
		t.Fatalf("DescribeChildren() error = %v", err)
	}
	if len(state.Children) != 0 {
		t.Fatalf("selection children = %#v, want missing prerequisite to block selection", state.Children)
	}

	if _, err := fixture.service.DescribeChildEdges(
		ctx, string(models.EntityTypeTask), []string{"T-E07-F01-001"},
	); err == nil {
		t.Fatal("DescribeChildEdges() error = nil; dangling legacy dependency is now tolerated — " +
			"update this test and the hand-off note if that is the intended policy")
	}
}

// TestDescribeChildEdgesFeatureTierReturnsRealFeatureEdges is the guard against
// the specific regression "task-tier edges work, feature-tier candidates come
// back edge-less". Feature-to-feature relationships are real rows in
// entity_relationships, so an epic-tier fork must report them.
func TestDescribeChildEdgesFeatureTierReturnsRealFeatureEdges(t *testing.T) {
	fixture := newPlanEdgeFixture(t)
	epicID := fixture.insertEpic(t, "E07")
	orderOne, orderTwo, orderThree := 1, 2, 3
	candidateID := fixture.insertFeature(t, epicID, "E07-F01", "active", &orderOne)
	prerequisiteID := fixture.insertFeature(t, epicID, "E07-F02", "shipped", &orderTwo)
	dependentID := fixture.insertFeature(t, epicID, "E07-F03", "draft", &orderThree)

	fixture.link(t, models.EntityTypeFeature, candidateID,
		models.EntityTypeFeature, prerequisiteID, models.EntityRelDependsOn)
	fixture.link(t, models.EntityTypeFeature, dependentID,
		models.EntityTypeFeature, candidateID, models.EntityRelDependsOn)
	fixture.link(t, models.EntityTypeFeature, candidateID,
		models.EntityTypeEpic, epicID, models.EntityRelRelatedTo)

	edges, err := fixture.service.DescribeChildEdges(
		context.Background(), string(models.EntityTypeFeature),
		[]string{"E07-F01", "E07-F02", "E07-F03"},
	)
	if err != nil {
		t.Fatalf("DescribeChildEdges() error = %v", err)
	}
	if len(edges) != 3 {
		t.Fatalf("edge entries = %d, want one per candidate: %#v", len(edges), edges)
	}
	candidate := edges["E07-F01"]
	if got := planEdgeSummaries(candidate.DependsOn); !reflect.DeepEqual(got, []string{
		"E07-F02|shipped|depends_on",
	}) {
		t.Fatalf("feature DependsOn = %#v, want real feature-tier dependency", got)
	}
	if got := planEdgeSummaries(candidate.Blocks); !reflect.DeepEqual(got, []string{
		"E07-F03|draft|depends_on",
	}) {
		t.Fatalf("feature Blocks = %#v", got)
	}
	if got := planEdgeSummaries(candidate.Links); !reflect.DeepEqual(got, []string{
		"E07|active|related_to",
	}) {
		t.Fatalf("feature Links = %#v", got)
	}
	// A candidate with no edges is still present, with empty buckets.
	if isolated := edges["E07-F03"]; len(isolated.DependsOn) != 1 || len(isolated.Blocks) != 0 {
		t.Fatalf("E07-F03 edges = %#v", isolated)
	}
}

// TestDescribeChildEdgesKeysResultsByCanonicalEntityKey guards the lookup
// contract between the two service methods: callers index edges with the key
// DescribeChildren reported. If DescribeChildEdges echoed the caller's input
// spelling instead, every lookup would miss and every candidate would appear
// edge-less.
func TestDescribeChildEdgesKeysResultsByCanonicalEntityKey(t *testing.T) {
	fixture := newPlanEdgeFixture(t)
	epicID := fixture.insertEpic(t, "E07")
	featureID := fixture.insertFeature(t, epicID, "E07-F01", "active", nil)
	order := 1
	candidateID := fixture.insertTask(t, featureID, "T-E07-F01-001", "todo", &order, nil)
	prerequisiteID := fixture.insertTask(t, featureID, "T-E07-F01-002", "shipped", &order, nil)
	fixture.link(t, models.EntityTypeTask, candidateID,
		models.EntityTypeTask, prerequisiteID, models.EntityRelDependsOn)

	ctx := context.Background()
	state, err := fixture.service.DescribeChildren(ctx, string(models.EntityTypeFeature), "E07-F01")
	if err != nil {
		t.Fatalf("DescribeChildren() error = %v", err)
	}
	if len(state.Children) == 0 {
		t.Fatal("DescribeChildren returned no claimable children")
	}
	child := state.Children[0]

	edges, err := fixture.service.DescribeChildEdges(
		ctx, string(models.EntityTypeTask), []string{child.Key},
	)
	if err != nil {
		t.Fatalf("DescribeChildEdges() error = %v", err)
	}
	found, ok := edges[child.Key]
	if !ok {
		t.Fatalf("edges not keyed by DescribeChildren key %q, got %#v", child.Key, edges)
	}
	if len(found.DependsOn) != 1 || found.DependsOn[0].Key != "T-E07-F01-002" {
		t.Fatalf("edges for %s = %#v", child.Key, found)
	}

	// A key the entity repository cannot resolve is an error, never a silently
	// edge-less entry: candidate keys must be the stored keys DescribeChildren
	// reports, not arbitrary user spellings (resolution happens upstream).
	if _, err := fixture.service.DescribeChildEdges(
		ctx, string(models.EntityTypeTask), []string{"t-e07-f01-001"},
	); err == nil {
		t.Fatal("DescribeChildEdges(unresolvable key) error = nil, want failure")
	}
}

// TestDescribeChildEdgesWithoutEdgeReadersFailsLoudly pins that a service
// constructed without edge readers errors instead of returning an empty map,
// which would be indistinguishable from "this candidate has no edges".
func TestDescribeChildEdgesWithoutEdgeReadersFailsLoudly(t *testing.T) {
	service := services.NewPlanHierarchyService(
		&mockPlanHierarchySnapshotReader{},
		newPlanEdgeWorkflow(t),
		mockPlanHierarchyClaimPolicy{},
		services.PlanHierarchyEdgeReaders{},
	)
	if _, err := service.DescribeChildEdges(
		context.Background(), string(models.EntityTypeTask), []string{"T-E07-F01-001"},
	); err == nil {
		t.Fatal("DescribeChildEdges() error = nil, want unwired-dependency error")
	}
	// No keys requested is not an error — there is nothing to under-report.
	edges, err := service.DescribeChildEdges(context.Background(), string(models.EntityTypeTask), nil)
	if err != nil {
		t.Fatalf("DescribeChildEdges(no keys) error = %v", err)
	}
	if len(edges) != 0 {
		t.Fatalf("DescribeChildEdges(no keys) = %#v, want empty", edges)
	}
}

func assertTaskTierPlanEdges(t *testing.T, candidate services.PlanHierarchyEdges) {
	t.Helper()
	// Statuses are reported raw — a shipped prerequisite must still appear, or
	// a consumer cannot tell a satisfied dependency from a missing one.
	if got := planEdgeSummaries(candidate.DependsOn); !reflect.DeepEqual(got, []string{
		"T-E07-F01-002|shipped|depends_on",
		"T-E07-F01-003|in_progress|blocks",
		"T-E07-F01-006|shipped|depends_on",
	}) {
		t.Fatalf("DependsOn = %#v", got)
	}
	if got := planEdgeSummaries(candidate.Blocks); !reflect.DeepEqual(got, []string{
		"T-E07-F01-004|todo|blocks",
		"T-E07-F01-005|todo|depends_on",
	}) {
		t.Fatalf("Blocks = %#v", got)
	}
	if got := planEdgeSummaries(candidate.Links); !reflect.DeepEqual(got, []string{
		"E07-F01|active|related_to",
	}) {
		t.Fatalf("Links = %#v", got)
	}
}
