// `shark plan <epic|feature>`: one-level hierarchy selection.

package commands

import (
	"context"
	"encoding/json"
	"fmt"

	cli "github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

// CandidateEdge is one dependency, blocker, or link endpoint of a hierarchy
// plan candidate. Status is reported raw so a consumer can tell a satisfied
// prerequisite from an outstanding one.
type CandidateEdge struct {
	Key    string `json:"key"`
	Status string `json:"status"`
	Type   string `json:"type"`
}

// CandidateEdgeWarning reports a relationship row whose far endpoint could
// not be resolved. Consumers must treat this as an integration-evidence gap,
// not as proof that the omitted edge never existed.
type CandidateEdgeWarning struct {
	Code             string `json:"code"`
	Direction        string `json:"direction"`
	RelationshipID   int64  `json:"relationship_id"`
	EndpointType     string `json:"endpoint_type"`
	EndpointID       int64  `json:"endpoint_id"`
	RelationshipType string `json:"relationship_type"`
}

// HierarchyPlanCandidate is one direct feature or task selected beneath a
// keyed planning parent.
//
// DependsOn/Blocks/Links carry the candidate's relationship neighbourhood so a
// consumer stopping at a fork can decide which candidates are safe to run in
// parallel. They are omitempty and are left unpopulated by `shark plan`, whose
// selection output is deliberately edge-less; callers that want edges attach
// them with applyCandidateEdges after buildHierarchyPlanSelection returns.
type HierarchyPlanCandidate struct {
	EntityKey      string                 `json:"entity_key"`
	EntityType     string                 `json:"entity_type"`
	Title          string                 `json:"title"`
	Status         string                 `json:"status"`
	ExecutionOrder *int                   `json:"execution_order,omitempty"`
	Priority       *int                   `json:"priority,omitempty"`
	DependsOn      []CandidateEdge        `json:"depends_on,omitempty"`
	Blocks         []CandidateEdge        `json:"blocks,omitempty"`
	Links          []CandidateEdge        `json:"links,omitempty"`
	Warnings       []CandidateEdgeWarning `json:"warnings,omitempty"`
}

// HierarchyPlanSelectionResponse is the one-level selection contract returned
// when a keyed epic or feature is currently at a cascade workflow step.
type HierarchyPlanSelectionResponse struct {
	Mode              string                   `json:"mode"`
	Action            string                   `json:"action"`
	RootKey           string                   `json:"root_key"`
	RootType          string                   `json:"root_type"`
	SelectionReason   string                   `json:"selection_reason"`
	ResolvedVia       []string                 `json:"resolved_via,omitempty"`
	Entity            *HierarchyPlanCandidate  `json:"entity,omitempty"`
	ParallelExecution string                   `json:"parallel_execution,omitempty"`
	Entities          []HierarchyPlanCandidate `json:"entities,omitempty"`
}

func hierarchyPlanSelectionCandidateCount(response HierarchyPlanSelectionResponse) int {
	if response.Entity != nil {
		return 1
	}
	return len(response.Entities)
}

// tryPlanHierarchy owns one-level hierarchy selection for the "cascade" verb.
// It returns direct features beneath an epic or direct tasks beneath a
// feature as a selection envelope — it never resolves a selected child's own
// dispatch response or recurses into it.
//
// When all children are non-dispatchable, the parent normally pauses. The one
// exception is when the service can prove there were children and every one of
// them is terminal; in that case the parent is auto-advanced one configured
// step and the shared resolver recurses on the same entity so feature/epic
// workflows move into code_review/completed instead of stalling at 100% child
// completion.
func tryPlanHierarchy(
	ctx context.Context,
	cache *planAdapterCache,
	strategy entityResolutionStrategy,
	entityType, normalizedKey string,
	depth int,
	resp NextResponse,
	nextInfo *services.NextStatusInfo,
	transitioner runner.EntityTransitioner,
) (NextResponse, error) {
	childrenState, err := planDescribeDispatchableChildren(ctx, entityType, normalizedKey)
	if err != nil {
		return NextResponse{}, fmt.Errorf("plan hierarchy lookup failed for %s: %w", normalizedKey, err)
	}
	selected, reason := selectPlanChildTier(planFilterSelectableChildren(entityType, childrenState.Children))
	if len(selected) > 0 {
		selection := buildHierarchyPlanSelection(
			normalizedKey,
			entityType,
			selected,
			reason,
			cache.maxParallelItems,
		)
		resp.selection = &selection
		return resp, nil
	}
	if childrenState.TotalChildren > 0 && childrenState.NonTerminalChildren == 0 {
		return autoAdvanceCascadeParent(
			ctx,
			cache.nextAdapterCache,
			strategy,
			entityType,
			normalizedKey,
			depth,
			resp,
			nextInfo,
			transitioner,
		)
	}
	// All children either non-dispatchable or absent — pause the parent.
	resp.Action = "pause"
	return resp, nil
}

type planChildTierIdentity struct {
	dimension string
	value     int
}

func planChildTier(
	child services.PlanHierarchyChild,
) (planChildTierIdentity, string) {
	if child.ExecutionOrder != nil {
		return planChildTierIdentity{
			dimension: "execution_order",
			value:     *child.ExecutionOrder,
		}, "execution_order"
	}
	if child.EntityType == models.EntityTypeTask && child.Priority != nil {
		return planChildTierIdentity{
			dimension: "priority",
			value:     *child.Priority,
		}, "priority"
	}
	return planChildTierIdentity{dimension: "repository_order"}, "repository_order"
}

func selectPlanChildTier(children []services.PlanHierarchyChild) ([]services.PlanHierarchyChild, string) {
	if len(children) == 0 {
		return []services.PlanHierarchyChild{}, ""
	}
	firstTier, reason := planChildTier(children[0])
	end := 1
	for end < len(children) {
		tier, _ := planChildTier(children[end])
		if tier != firstTier {
			break
		}
		end++
	}
	selected := children[:end]
	if len(selected) > 1 {
		reason = "parallel_tie"
	}
	return selected, reason
}

func buildHierarchyPlanSelection(
	rootKey, rootType string,
	children []services.PlanHierarchyChild,
	reason string,
	maxParallelItems int,
) HierarchyPlanSelectionResponse {
	response := HierarchyPlanSelectionResponse{
		Mode:            "hierarchy_selection",
		RootKey:         rootKey,
		RootType:        rootType,
		SelectionReason: reason,
	}
	children = children[:boundedParallelItemCount(len(children), maxParallelItems)]
	candidates := make([]HierarchyPlanCandidate, 0, len(children))
	for _, child := range children {
		candidates = append(candidates, HierarchyPlanCandidate{
			EntityKey:      child.Key,
			EntityType:     string(child.EntityType),
			Title:          child.Title,
			Status:         child.Status,
			ExecutionOrder: child.ExecutionOrder,
			Priority:       child.Priority,
		})
	}
	if len(candidates) == 1 {
		response.Action = "select_" + candidates[0].EntityType
		response.Entity = &candidates[0]
		return response
	}
	response.Action = "parallel_candidates"
	response.ParallelExecution = "available"
	response.Entities = candidates
	return response
}

func describePlanDispatchableChildren(ctx context.Context, entityType, key string) (services.PlanHierarchyChildrenState, error) {
	return cli.GetPlanHierarchyService().DescribeChildren(ctx, entityType, key)
}

// describePlanCandidateEdges loads dependency/blocker/link edges for already
// selected candidates of one entity type. `shark plan` never calls this — its
// selection output stays edge-less; keyed fork callers do.
func describePlanCandidateEdges(
	ctx context.Context,
	entityType string,
	keys []string,
) (map[string]services.PlanHierarchyEdges, error) {
	return cli.GetPlanHierarchyService().DescribeChildEdges(ctx, entityType, keys)
}

// applyCandidateEdges attaches loaded edges to an existing hierarchy selection,
// covering both envelope shapes: the singleton Entity pointer and the
// parallel_candidates Entities slice.
//
// edges must be keyed by canonical entity key, which is what
// PlanHierarchyService.DescribeChildEdges returns. Candidates with no entry are
// left edge-less rather than zeroed, so a partial edge load never silently
// rewrites a candidate that already carries edges.
func applyCandidateEdges(
	response *HierarchyPlanSelectionResponse,
	edges map[string]services.PlanHierarchyEdges,
) {
	if response == nil || len(edges) == 0 {
		return
	}
	if response.Entity != nil {
		applyCandidateEdgesTo(response.Entity, edges)
	}
	for index := range response.Entities {
		applyCandidateEdgesTo(&response.Entities[index], edges)
	}
}

func applyCandidateEdgesTo(
	candidate *HierarchyPlanCandidate,
	edges map[string]services.PlanHierarchyEdges,
) {
	found, ok := edges[candidate.EntityKey]
	if !ok {
		return
	}
	candidate.DependsOn = toCandidateEdges(found.DependsOn)
	candidate.Blocks = toCandidateEdges(found.Blocks)
	candidate.Links = toCandidateEdges(found.Links)
	candidate.Warnings = toCandidateEdgeWarnings(found.Warnings)
}

// toCandidateEdges returns nil for an empty input so the omitempty json tags
// keep an edge-free candidate byte-identical to its pre-edges shape.
func toCandidateEdges(edges []services.PlanHierarchyEdge) []CandidateEdge {
	if len(edges) == 0 {
		return nil
	}
	converted := make([]CandidateEdge, 0, len(edges))
	for _, edge := range edges {
		converted = append(converted, CandidateEdge{
			Key:    edge.Key,
			Status: edge.Status,
			Type:   edge.Type,
		})
	}
	return converted
}

func toCandidateEdgeWarnings(warnings []services.PlanHierarchyEdgeWarning) []CandidateEdgeWarning {
	if len(warnings) == 0 {
		return nil
	}
	converted := make([]CandidateEdgeWarning, 0, len(warnings))
	for _, warning := range warnings {
		converted = append(converted, CandidateEdgeWarning{
			Code:             warning.Code,
			Direction:        warning.Direction,
			RelationshipID:   warning.RelationshipID,
			EndpointType:     string(warning.EndpointType),
			EndpointID:       warning.EndpointID,
			RelationshipType: string(warning.RelationshipType),
		})
	}
	return converted
}

func outputHierarchyPlanSelectionJSON(response HierarchyPlanSelectionResponse) error {
	out, err := json.MarshalIndent(response, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal hierarchy plan selection: %w", err)
	}
	fmt.Println(string(out))
	return nil
}
