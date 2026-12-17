package research

import (
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/stretchr/testify/require"
)

func TestB119_ArtifactPathsRejectsNilEntity(t *testing.T) {
	var task *models.Task
	for name, entity := range map[string]models.Entity{"nil interface": nil, "typed nil task": task} {
		t.Run(name, func(t *testing.T) {
			_, err := ArtifactPaths(t.TempDir(), entity)
			require.Error(t, err)
			rootPath := t.TempDir()
			require.Error(t, ValidateEntityAt(rootPath, rootPath, entity))
		})
	}
}
