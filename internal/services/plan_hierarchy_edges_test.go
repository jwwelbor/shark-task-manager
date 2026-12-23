package services_test

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	planhierarchyrepo "github.com/jwwelbor/shark-task-manager/internal/repository/planhierarchy"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	testutil "github.com/jwwelbor/shark-task-manager/internal/test"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

// planEdgeWorkflowConfig is a self-contained workflow for the edge tests so
// they do not depend on fixtures owned by other test files.
const planEdgeWorkflowConfig = `{
  "task_workflow": {
    "statuses": ["todo", "in_progress", "shipped"],
    "status_flow": {"todo": ["in_progress"], "in_progress": ["shipped"], "shipped": []},
    "special_statuses": {"_start_": ["todo"], "_complete_": ["shipped"]},
    "status_metadata": {
      "todo": {"color": "gray", "phase": "planning"},
      "in_progress": {"color": "blue", "phase": "development"},
      "shipped": {"color": "green", "phase": "done"}
    }
  },
  "feature_workflow": {
    "statuses": ["draft", "active", "shipped"],
    "status_flow": {"draft": ["active"], "active": ["shipped"], "shipped": []},
    "special_statuses": {"_start_": ["draft"], "_complete_": ["shipped"]},
    "status_metadata": {
      "draft": {"color": "gray", "phase": "planning"},
      "active": {"color": "blue", "phase": "development"},
      "shipped": {"color": "green", "phase": "done"}
    }
  },
  "epic_workflow": {
    "statuses": ["draft", "active", "shipped"],
    "status_flow": {"draft": ["active"], "active": ["shipped"], "shipped": []},
    "special_statuses": {"_start_": ["draft"], "_complete_": ["shipped"]},
    "status_metadata": {
      "draft": {"color": "gray", "phase": "planning"},
      "active": {"color": "blue", "phase": "development"},
      "shipped": {"color": "green", "phase": "done"}
    }
  }
}`

// planEdgeFixture is a real-database harness: real repositories, real
// entity_relationships rows, real registry wiring. Nothing about the edges
// under test is stubbed, so a tier that cannot actually resolve edges fails
// here instead of silently returning an empty map.
type planEdgeFixture struct {
	db      *sql.DB
	service *services.PlanHierarchyService
}

func newPlanEdgeFixture(t *testing.T) *planEdgeFixture {
	t.Helper()
	database := testutil.NewIsolatedTestDB(t)
	repoDB := repository.NewDB(database)

	registry := services.NewEntityRegistry()
	registry.Register(models.EntityTypeEpic,
		services.NewEpicRepositoryAdapter(repository.NewEpicRepository(repoDB)))
	registry.Register(models.EntityTypeFeature,
		services.NewFeatureRepositoryAdapter(repository.NewFeatureRepository(repoDB)))
	taskRepo := repository.NewTaskRepository(repoDB)
	registry.Register(models.EntityTypeTask,
		services.NewTaskRepositoryAdapter(taskRepo))

	relationships := services.NewEntityRelationshipService(
		repository.NewEntityRelationshipRepository(repoDB),
		taskRepo,
	)

	tmp := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(tmp, ".sharkconfig.json"), []byte(planEdgeWorkflowConfig), 0o644,
	); err != nil {
		t.Fatalf("write workflow config: %v", err)
	}

	service := services.NewPlanHierarchyService(
		planhierarchyrepo.NewRepository(repoDB),
		workflow.NewService(tmp),
		mockPlanHierarchyClaimPolicy{},
		services.PlanHierarchyEdgeReaders{
			Relationships:    relationships,
			Registry:         registry,
			TaskDependencies: taskRepo,
		},
	)
	return &planEdgeFixture{db: database, service: service}
}

func (f *planEdgeFixture) insertEpic(t *testing.T, key string) int64 {
	t.Helper()
	result, err := f.db.Exec(
		`INSERT INTO epics (key, title, description, status, priority)
		 VALUES (?, ?, 'fixture', 'active', 'medium')`,
		key, "Epic "+key,
	)
	if err != nil {
		t.Fatalf("insert epic %s: %v", key, err)
	}
	return planEdgeLastID(t, result)
}

func (f *planEdgeFixture) insertFeature(
	t *testing.T, epicID int64, key, status string, executionOrder *int,
) int64 {
	t.Helper()
	result, err := f.db.Exec(
		`INSERT INTO features
		 (epic_id, key, title, description, status, progress_pct, execution_order)
		 VALUES (?, ?, ?, 'fixture', ?, 0, ?)`,
		epicID, key, "Feature "+key, status, executionOrder,
	)
	if err != nil {
		t.Fatalf("insert feature %s: %v", key, err)
	}
	return planEdgeLastID(t, result)
}

func (f *planEdgeFixture) insertTask(
	t *testing.T, featureID int64, key, status string, executionOrder *int, dependsOn *string,
) int64 {
	t.Helper()
	result, err := f.db.Exec(
		`INSERT INTO tasks
		 (feature_id, key, title, description, status, priority, execution_order, depends_on)
		 VALUES (?, ?, ?, 'fixture', ?, 5, ?, ?)`,
		featureID, key, "Task "+key, status, executionOrder, dependsOn,
	)
	if err != nil {
		t.Fatalf("insert task %s: %v", key, err)
	}
	return planEdgeLastID(t, result)
}

func (f *planEdgeFixture) link(
	t *testing.T,
	fromType models.EntityType, fromID int64,
	toType models.EntityType, toID int64,
	relType models.EntityRelationshipType,
) int64 {
	t.Helper()
	result, err := f.db.Exec(
		`INSERT INTO entity_relationships
		 (from_entity_type, from_entity_id, to_entity_type, to_entity_id, relationship_type)
		 VALUES (?, ?, ?, ?, ?)`,
		fromType, fromID, toType, toID, relType,
	)
	if err != nil {
		t.Fatalf("insert %s relationship: %v", relType, err)
	}
	return planEdgeLastID(t, result)
}

func planEdgeLastID(t *testing.T, result sql.Result) int64 {
	t.Helper()
	id, err := result.LastInsertId()
	if err != nil {
		t.Fatalf("last insert id: %v", err)
	}
	return id
}

// planEdgeSummaries renders edges for comparison. It sorts because edge order
// is not part of the contract: the underlying relationship queries order by
// created_at, which is not distinguishable within a single test run, and
// consumers treat each bucket as a set.
func planEdgeSummaries(edges []services.PlanHierarchyEdge) []string {
	summaries := make([]string, 0, len(edges))
	for _, edge := range edges {
		summaries = append(summaries, edge.Key+"|"+edge.Status+"|"+edge.Type)
	}
	sort.Strings(summaries)
	return summaries
}

func planEdgeWarningSummaries(warnings []services.PlanHierarchyEdgeWarning) []string {
	summaries := make([]string, 0, len(warnings))
	for _, warning := range warnings {
		summaries = append(summaries, fmt.Sprintf(
			"%s|%s|%d|%s|%d|%s",
			warning.Code,
			warning.Direction,
			warning.RelationshipID,
			warning.EndpointType,
			warning.EndpointID,
			warning.RelationshipType,
		))
	}
	sort.Strings(summaries)
	return summaries
}

func TestDescribeChildEdgesDropsDanglingRowsWithBoundedWarnings(t *testing.T) {
	fixture := newPlanEdgeFixture(t)
	epicID := fixture.insertEpic(t, "E07")
	featureID := fixture.insertFeature(t, epicID, "E07-F01", "active", nil)
	order := 1
	candidateID := fixture.insertTask(t, featureID, "T-E07-F01-001", "todo", &order, nil)

	const missingEpicID int64 = 999001
	const missingTaskID int64 = 999002
	outgoingID := fixture.link(
		t,
		models.EntityTypeTask, candidateID,
		models.EntityTypeEpic, missingEpicID,
		models.EntityRelDependsOn,
	)
	incomingID := fixture.link(
		t,
		models.EntityTypeTask, missingTaskID,
		models.EntityTypeTask, candidateID,
		models.EntityRelRelatedTo,
	)
	fixture.link(
		t,
		models.EntityTypeTask, candidateID,
		models.EntityTypeFeature, featureID,
		models.EntityRelRelatedTo,
	)

	found, err := fixture.service.DescribeChildEdges(
		context.Background(),
		string(models.EntityTypeTask),
		[]string{"T-E07-F01-001"},
	)
	if err != nil {
		t.Fatalf("DescribeChildEdges() error = %v", err)
	}
	candidate := found["T-E07-F01-001"]
	assertDanglingPlanEdges(t, candidate, incomingID, missingTaskID, outgoingID, missingEpicID)
}

func newPlanEdgeWorkflow(t *testing.T) *workflow.Service {
	t.Helper()
	tmp := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(tmp, ".sharkconfig.json"), []byte(planEdgeWorkflowConfig), 0o644,
	); err != nil {
		t.Fatalf("write workflow config: %v", err)
	}
	return workflow.NewService(tmp)
}

func assertDanglingPlanEdges(t *testing.T, candidate services.PlanHierarchyEdges, incomingID, missingTaskID, outgoingID, missingEpicID int64) {
	t.Helper()
	if got := planEdgeSummaries(candidate.DependsOn); len(got) != 0 {
		t.Fatalf("DependsOn = %#v, want dangling hard edge omitted", got)
	}
	if got := planEdgeSummaries(candidate.Links); !reflect.DeepEqual(got, []string{
		"E07-F01|active|related_to",
	}) {
		t.Fatalf("Links = %#v, want resolvable edge preserved", got)
	}
	if got := planEdgeWarningSummaries(candidate.Warnings); !reflect.DeepEqual(got, []string{
		fmt.Sprintf(
			"DANGLING_RELATIONSHIP|incoming|%d|task|%d|related_to",
			incomingID, missingTaskID,
		),
		fmt.Sprintf(
			"DANGLING_RELATIONSHIP|outgoing|%d|epic|%d|depends_on",
			outgoingID, missingEpicID,
		),
	}) {
		t.Fatalf("Warnings = %#v", got)
	}
}
