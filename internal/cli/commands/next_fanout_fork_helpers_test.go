package commands

import (
	"context"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/stretchr/testify/require"
)

// stubTwoTaskFork installs a child lookup: feature E01-F01 has
// two tasks tied at the same execution order.
func stubTwoTaskFork(t *testing.T) {
	t.Helper()
	original := planDescribeDispatchableChildren
	t.Cleanup(func() { planDescribeDispatchableChildren = original })
	planDescribeDispatchableChildren = func(_ context.Context, entityType, key string) (services.PlanHierarchyChildrenState, error) {
		if entityType == "feature" && key == "E01-F01" {
			return services.PlanHierarchyChildrenState{
				Children: []services.PlanHierarchyChild{
					fanoutChild("T-E01-F01-001", models.EntityTypeTask, 1),
					fanoutChild("T-E01-F01-002", models.EntityTypeTask, 1),
				},
				TotalChildren:       2,
				NonTerminalChildren: 2,
			}, nil
		}
		return services.PlanHierarchyChildrenState{}, nil
	}
}

// forkEdgeRequest records what the fork path asked the edge loader for.
type forkEdgeRequest struct {
	entityType string
	keys       []string
}

// stubForkCandidateEdges installs an edge loader returning edges for the first
// fork candidate only, and returns the record of what it was asked for.
func stubForkCandidateEdges(t *testing.T) *forkEdgeRequest {
	t.Helper()
	original := fanoutDescribeCandidateEdges
	t.Cleanup(func() { fanoutDescribeCandidateEdges = original })
	requested := &forkEdgeRequest{}
	fanoutDescribeCandidateEdges = func(_ context.Context, entityType string, keys []string) (map[string]services.PlanHierarchyEdges, error) {
		requested.entityType, requested.keys = entityType, keys
		return map[string]services.PlanHierarchyEdges{
			"T-E01-F01-001": {
				DependsOn: []services.PlanHierarchyEdge{{Key: "T-E01-F01-000", Status: "completed", Type: "depends_on"}},
				Blocks:    []services.PlanHierarchyEdge{{Key: "T-E01-F01-009", Status: "todo", Type: "blocks"}},
				Warnings: []services.PlanHierarchyEdgeWarning{{
					Code:             services.PlanHierarchyWarningDanglingRelationship,
					Direction:        "incoming",
					RelationshipID:   77,
					EndpointType:     models.EntityTypeTask,
					EndpointID:       404,
					RelationshipType: models.EntityRelRelatedTo,
				}},
			},
		}, nil
	}
	return requested
}

// assertForkSelectionCarriesEdges checks the parallel-tie selection shape and
// that the first candidate carries its edges while the second stays edge-less.
func assertForkSelectionCarriesEdges(t *testing.T, sel *HierarchyPlanSelectionResponse) {
	t.Helper()
	require.Equal(t,
		[]CandidateEdge{{Key: "T-E01-F01-000", Status: "completed", Type: "depends_on"}},
		sel.Entities[0].DependsOn)
	require.Equal(t,
		[]CandidateEdge{{Key: "T-E01-F01-009", Status: "todo", Type: "blocks"}},
		sel.Entities[0].Blocks)
	require.Equal(t, []CandidateEdgeWarning{{
		Code:             services.PlanHierarchyWarningDanglingRelationship,
		Direction:        "incoming",
		RelationshipID:   77,
		EndpointType:     "task",
		EndpointID:       404,
		RelationshipType: "related_to",
	}}, sel.Entities[0].Warnings)
	require.Nil(t, sel.Entities[1].DependsOn,
		"a candidate with no edges stays edge-less rather than being zeroed")

	require.Equal(t, "hierarchy_selection", sel.Mode)
	require.Equal(t, "parallel_candidates", sel.Action)
	require.Equal(t, "parallel_tie", sel.SelectionReason)
	require.Equal(t, "available", sel.ParallelExecution)
	require.Equal(t, "E01-F01", sel.RootKey)
	require.Equal(t, []string{"E01-F01"}, sel.ResolvedVia)
	require.Len(t, sel.Entities, 2)
	require.Equal(t, "T-E01-F01-001", sel.Entities[0].EntityKey)
	require.Equal(t, "T-E01-F01-002", sel.Entities[1].EntityKey)
}
