package services

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var decomposedSprintFiles = []string{
	"sprint_service.go",
	"sprint_crud.go",
	"sprint_assignment.go",
	"sprint_workflow.go",
	"sprint_backlog.go",
	"sprint_selection.go",
	"sprint_reorder.go",
	"sprint_bulk_add.go",
	"sprint_goal_review.go",
	"sprint_capacity.go",
	"sprint_readiness.go",
}

var decomposedViewerFiles = []string{
	"viewer_service.go",
	"viewer_types.go",
	"viewer_core.go",
	"viewer_sprint.go",
	"viewer_summary.go",
	"viewer_hierarchy.go",
	"viewer_hierarchy_filter.go",
	"viewer_entity_reads.go",
	"viewer_browse.go",
}

// TestViewerAndSprintDecompositionInvariants verifies CONTRACT-F02-002 and
// AC-01/AC-03 using the explicit 11-file SprintService and 9-file ViewerService
// lists (excluding pre-existing sprint_atomic_tx.go outside the split).
func TestViewerAndSprintDecompositionInvariants(t *testing.T) {
	allFiles := append(append([]string(nil), decomposedSprintFiles...), decomposedViewerFiles...)
	for _, name := range allFiles {
		raw, err := os.ReadFile(name)
		require.NoError(t, err, "expected decomposed file %s to exist", name)
		lineCount := bytes.Count(raw, []byte{'\n'})
		if len(raw) > 0 && raw[len(raw)-1] != '\n' {
			lineCount++
		}
		assert.LessOrEqual(t, lineCount, 450, "%s must stay <= 450 LOC (got %d)", name, lineCount)
		assert.NotContains(t, string(raw), "//nolint", "%s must contain zero //nolint directives", name)
	}

	standardsPath := filepath.Join("..", "..", "docs", "architecture", "coding-standards.md")
	standardsRaw, err := os.ReadFile(standardsPath)
	require.NoError(t, err)
	standards := string(standardsRaw)
	assert.NotContains(t, standards, "TD-286", "superseded TD-286 limit exceptions must be removed")
	assert.NotContains(t, standards, "TD-287", "superseded TD-287 limit exceptions must be removed")
}

func TestViewerDecompositionHelpers_TagsAndPrune(t *testing.T) {
	resp := &HierarchyResponse{
		Epics: []*HierarchyEpic{
			{Epic: &models.Epic{BaseEntity: models.BaseEntity{ID: 10}}, Features: []*HierarchyFeature{{Feature: &models.Feature{BaseEntity: models.BaseEntity{ID: 20}}}}},
		},
		Questions:   []*FlatEntity{{Key: "Q001", dbID: 11}, {Key: "Q002", dbID: 12}},
		Bugs:        []*FlatEntity{{Key: "B001", dbID: 1}, {Key: "B002", dbID: 2}},
		ChangeCards: []*FlatEntity{{Key: "CC-001", dbID: 21}, {Key: "CC-002", dbID: 22}},
		TechDebts:   []*FlatEntity{{Key: "TD-001", dbID: 31}, {Key: "TD-002", dbID: 32}},
		Ideas:       []*FlatEntity{{Key: "I-2026-01-01-01", dbID: 41}, {Key: "I-2026-01-01-02", dbID: 42}},
	}

	applyTagsToHierarchy(resp, map[models.EntityType]map[int64][]string{
		models.EntityTypeQuestion: {11: {"q-tag"}},
		models.EntityTypeBug:      {1: {"backend"}},
		models.EntityTypeChange:   {21: {"cc-tag"}},
		models.EntityTypeTechDebt: {31: {"td-tag"}},
		models.EntityTypeIdea:     {41: {"idea-tag"}},
	})
	assert.Equal(t, []string{}, resp.Epics[0].Tags)
	assert.Equal(t, []string{}, resp.Epics[0].Features[0].Tags)
	assert.Equal(t, []string{"q-tag"}, resp.Questions[0].Tags)
	assert.Equal(t, []string{}, resp.Questions[1].Tags)
	assert.Equal(t, []string{"backend"}, resp.Bugs[0].Tags)
	assert.Equal(t, []string{}, resp.Bugs[1].Tags)
	assert.Equal(t, []string{"cc-tag"}, resp.ChangeCards[0].Tags)
	assert.Equal(t, []string{}, resp.ChangeCards[1].Tags)
	assert.Equal(t, []string{"td-tag"}, resp.TechDebts[0].Tags)
	assert.Equal(t, []string{}, resp.TechDebts[1].Tags)
	assert.Equal(t, []string{"idea-tag"}, resp.Ideas[0].Tags)
	assert.Equal(t, []string{}, resp.Ideas[1].Tags)

	pruneHierarchy(resp, map[models.EntityType]map[int64]struct{}{
		models.EntityTypeQuestion: {11: {}},
		models.EntityTypeBug:      {1: {}},
		models.EntityTypeChange:   {21: {}},
		models.EntityTypeTechDebt: {31: {}},
		models.EntityTypeIdea:     {41: {}},
	}, map[int64]struct{}{20: {}})
	require.Len(t, resp.Epics, 1)
	require.Len(t, resp.Epics[0].Features, 1)
	assert.Equal(t, []string{"Q001"}, flatKeys(resp.Questions))
	assert.Equal(t, []string{"B001"}, flatKeys(resp.Bugs))
	assert.Equal(t, []string{"CC-001"}, flatKeys(resp.ChangeCards))
	assert.Equal(t, []string{"TD-001"}, flatKeys(resp.TechDebts))
	assert.Equal(t, []string{"I-2026-01-01-01"}, flatKeys(resp.Ideas))
}

func flatKeys(items []*FlatEntity) []string {
	keys := make([]string, 0, len(items))
	for _, it := range items {
		keys = append(keys, it.Key)
	}
	return keys
}

func newViewerLookupMockSvc(t *testing.T) *ViewerService {
	t.Helper()
	p := func(s string) *string { return &s }
	svc := NewViewerService(
		&mockViewerEpicRepo{ListFunc: func(context.Context, *models.EpicStatus) ([]*models.Epic, error) {
			return []*models.Epic{{BaseEntity: models.BaseEntity{ID: 1, Key: "E01", FilePath: p("docs/e01.md")}}}, nil
		}},
		&mockViewerFeatureRepo{GetByKeyFunc: func(context.Context, string) (*models.Feature, error) {
			return &models.Feature{BaseEntity: models.BaseEntity{ID: 2, Key: "E01-F01", FilePath: p("docs/f01.md")}}, nil
		}},
		&mockViewerTaskRepo{GetByKeyFunc: func(context.Context, string) (*models.Task, error) {
			return &models.Task{BaseEntity: models.BaseEntity{ID: 3, Key: "T-E01-F01-001", FilePath: p("docs/t01.md")}}, nil
		}},
		&mockViewerBugRepo{}, &mockViewerChangeCardRepo{}, &mockViewerHistoryRepo{},
		testWorkflowSvc(t), nil, t.TempDir(), nil, nil,
	)
	svc.WithBugListRepo(&mockViewerBugListRepo{GetByKeyFunc: func(context.Context, string) (*models.Bug, error) {
		return &models.Bug{BaseEntity: models.BaseEntity{ID: 4, Key: "B001", FilePath: p("docs/b01.md")}}, nil
	}})
	svc.WithChangeCardListRepo(&mockViewerChangeCardListRepo{GetByKeyFunc: func(context.Context, string) (*models.ChangeCard, error) {
		return &models.ChangeCard{BaseEntity: models.BaseEntity{ID: 5, Key: "CC-001", FilePath: p("docs/cc01.md")}}, nil
	}})
	svc.WithTechDebtRepo(&mockViewerTechDebtRepo{GetByKeyFunc: func(context.Context, string) (*models.TechDebt, error) {
		return &models.TechDebt{BaseEntity: models.BaseEntity{ID: 6, Key: "TD-001", FilePath: p("docs/td01.md")}}, nil
	}})
	svc.WithQuestionRepo(&mockViewerQuestionRepo{GetByKeyFunc: func(context.Context, string) (*models.Question, error) {
		return &models.Question{BaseEntity: models.BaseEntity{ID: 7, Key: "Q001", FilePath: p("docs/q01.md")}}, nil
	}})
	return svc
}

func TestViewerDecompositionHelpers_ResolveIDAndFilePath(t *testing.T) {
	ctx := context.Background()
	svc := newViewerLookupMockSvc(t)
	cases := []struct {
		entityType models.EntityType
		key        string
		wantID     int64
		wantPath   string
	}{
		{models.EntityTypeEpic, "E01", 1, "docs/e01.md"},
		{models.EntityTypeFeature, "E01-F01", 2, "docs/f01.md"},
		{models.EntityTypeTask, "T-E01-F01-001", 3, "docs/t01.md"},
		{models.EntityTypeBug, "B001", 4, "docs/b01.md"},
		{models.EntityTypeChange, "CC-001", 5, "docs/cc01.md"},
		{models.EntityTypeTechDebt, "TD-001", 6, "docs/td01.md"},
		{models.EntityTypeQuestion, "Q001", 7, "docs/q01.md"},
	}
	for _, tc := range cases {
		t.Run(string(tc.entityType), func(t *testing.T) {
			id, err := svc.resolveEntityID(ctx, tc.entityType, tc.key)
			require.NoError(t, err)
			assert.Equal(t, tc.wantID, id)
			fp, err := svc.resolveFilePath(ctx, tc.entityType, tc.key)
			require.NoError(t, err)
			assert.Equal(t, tc.wantPath, fp)
		})
	}
}

func TestViewerDecompositionHelpers_FeatureTasksOrdering(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	ord1, ord2 := 1, 2
	tasks := []*models.ViewerTaskWithRelationships{
		{Task: &models.Task{BaseEntity: models.BaseEntity{ID: 4, Key: "T4", CreatedAt: t0}, ExecutionOrder: nil, Priority: 5}},
		{Task: &models.Task{BaseEntity: models.BaseEntity{ID: 3, Key: "T3", CreatedAt: t0.Add(time.Hour)}, ExecutionOrder: &ord2, Priority: 5}},
		{Task: &models.Task{BaseEntity: models.BaseEntity{ID: 2, Key: "T2", CreatedAt: t0}, ExecutionOrder: &ord2, Priority: 8}},
		{Task: &models.Task{BaseEntity: models.BaseEntity{ID: 1, Key: "T1", CreatedAt: t0}, ExecutionOrder: &ord1, Priority: 1}},
	}
	svc := NewViewerService(
		&mockViewerEpicRepo{},
		&mockViewerFeatureRepo{GetByKeyFunc: func(context.Context, string) (*models.Feature, error) {
			return &models.Feature{BaseEntity: models.BaseEntity{ID: 10, Key: "E01-F01"}}, nil
		}},
		&mockViewerTaskRepo{ListByFeatureWithViewerRelationshipsFunc: func(context.Context, int64) ([]*models.ViewerTaskWithRelationships, error) {
			return tasks, nil
		}},
		&mockViewerBugRepo{}, &mockViewerChangeCardRepo{}, &mockViewerHistoryRepo{},
		testWorkflowSvc(t), nil, t.TempDir(), nil, nil,
	)
	resp, err := svc.FeatureTasks(context.Background(), "E01-F01", FeatureTaskOptions{})
	require.NoError(t, err)
	require.Len(t, resp.Tasks, 4)
	assert.Equal(t, []string{"T1", "T2", "T3", "T4"}, []string{resp.Tasks[0].Key, resp.Tasks[1].Key, resp.Tasks[2].Key, resp.Tasks[3].Key})
	for _, vt := range resp.Tasks {
		assert.NotNil(t, vt.Tags)
	}
}
