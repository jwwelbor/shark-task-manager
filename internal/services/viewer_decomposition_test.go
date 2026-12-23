package services

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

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

	entries, err := os.ReadDir(".")
	require.NoError(t, err)
	for _, e := range entries {
		name := e.Name()
		if !strings.HasPrefix(name, "sprint_") || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		raw, readErr := os.ReadFile(name)
		require.NoError(t, readErr)
		assert.NotContains(t, string(raw), "TaskRepository", "non-test file %s must not reference TaskRepository", name)
		assert.NotContains(t, string(raw), "NewTaskRepository", "non-test file %s must not construct TaskRepository", name)
	}

	standardsPath := filepath.Join("..", "..", "docs", "architecture", "coding-standards.md")
	standardsRaw, err := os.ReadFile(standardsPath)
	require.NoError(t, err)
	standards := string(standardsRaw)
	assert.NotContains(t, standards, "TD-286", "superseded TD-286 limit exceptions must be removed")
	assert.NotContains(t, standards, "TD-287", "superseded TD-287 limit exceptions must be removed")
	assert.Contains(t, standards, "TD-279", "active TD-279 limit exceptions must be preserved")
}

func TestViewerDecompositionHelpers_TagsAndPrune(t *testing.T) {
	resp := &HierarchyResponse{
		Epics: []*HierarchyEpic{
			{Epic: &models.Epic{}, Features: []*HierarchyFeature{{Feature: &models.Feature{}}}},
		},
		Bugs: []*FlatEntity{{Key: "B001", dbID: 1}, {Key: "B002", dbID: 2}},
	}
	resp.Epics[0].Epic.ID = 10
	resp.Epics[0].Features[0].Feature.ID = 20

	applyTagsToHierarchy(resp, map[models.EntityType]map[int64][]string{
		models.EntityTypeBug: {1: {"backend"}},
	})
	assert.Equal(t, []string{}, resp.Epics[0].Tags)
	assert.Equal(t, []string{}, resp.Epics[0].Features[0].Tags)
	assert.Equal(t, []string{"backend"}, resp.Bugs[0].Tags)
	assert.Equal(t, []string{}, resp.Bugs[1].Tags)

	pruneHierarchy(resp, map[models.EntityType]map[int64]struct{}{
		models.EntityTypeBug: {1: {}},
	}, map[int64]struct{}{20: {}})
	require.Len(t, resp.Epics, 1)
	require.Len(t, resp.Epics[0].Features, 1)
	require.Len(t, resp.Bugs, 1)
	assert.Equal(t, "B001", resp.Bugs[0].Key)
}
