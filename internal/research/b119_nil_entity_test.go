package research

import (
	"context"
	"os"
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
			root, err := os.OpenRoot(rootPath)
			require.NoError(t, err)
			defer root.Close()
			require.Error(t, ValidateEntityAt(rootPath, rootPath, entity))
			require.Error(t, ValidateEntityInRoot(context.Background(), rootPath, rootPath, root, entity))
		})
	}
}
