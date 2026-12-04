package services

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/research"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

func TestB119O3SprintStartReadsParentFromWorkerDirectory(t *testing.T) {
	for _, parentValid := range []bool{true, false} {
		name := "invalid_parent_valid_worker"
		if parentValid {
			name = "valid_parent_invalid_worker"
		}
		t.Run(name, func(t *testing.T) { checkB119SprintStart(t, parentValid) })
	}
}

func checkB119SprintStart(t *testing.T, parentValid bool) {
	t.Helper()
	parent, worker := t.TempDir(), t.TempDir()
	wf := filepath.Join(parent, "workflow")
	require.NoError(t, os.Mkdir(wf, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(parent, ".sharkconfig.json"), []byte(`{"workflow_config":"workflow"}`), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(wf, "sprint.yaml"), []byte(b119SprintWorkflow), 0o600))
	sprint := models.Sprint{ID: 1, Key: "S001", Name: "Sprint 1", Status: "research", FilePath: "docs/plan/sprints/S001.md"}
	roots := []string{parent, worker}
	if !parentValid {
		roots[0], roots[1] = roots[1], roots[0]
	}
	writeSprintResearchArtifacts(t, roots[0], &sprint)
	paths, err := research.ArtifactPaths(roots[1], &sprint)
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Dir(paths.Report), 0o755))
	require.NoError(t, os.WriteFile(paths.Report, []byte("invalid report"), 0o600))

	t.Chdir(worker)
	var writes []models.SprintStatus
	repo := &MockSprintRepository{
		GetByKeyFunc: func(context.Context, string) (*models.Sprint, error) { return &sprint, nil },
		UpdateStatusFunc: func(_ context.Context, id int64, target models.SprintStatus) error {
			require.Equal(t, sprint.ID, id)
			writes = append(writes, target)
			sprint.Status = target
			return nil
		},
	}
	got, err := NewSprintService(repo, workflow.NewService(parent), nil, nil, nil).StartSprint(context.Background(), sprint.Key)
	if parentValid {
		require.NoError(t, err)
		require.Equal(t, models.SprintStatus("active"), got.Status)
		require.Equal(t, []models.SprintStatus{"active"}, writes)
		return
	}
	require.ErrorContains(t, err, "cannot start sprint S001 from research")
	require.Nil(t, got)
	require.Equal(t, models.SprintStatus("research"), sprint.Status)
	require.Empty(t, writes)
}

const b119SprintWorkflow = `version: "1.0"
start: research
steps:
  research:
    phase: research
    action: advance_status
    outcomes:
      pass: active
  active:
    phase: execution
    action: pause
    outcomes:
      pass: completed
  completed:
    phase: done
    terminal: true
`
