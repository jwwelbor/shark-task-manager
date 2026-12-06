package commands

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"
)

func TestFeatureCompleteReturnsDependencyHoldError(t *testing.T) {
	for _, force := range []bool{false, true} {
		t.Run(fmt.Sprintf("force=%v", force), func(t *testing.T) {
			previous := featureCompletionCall
			t.Cleanup(func() { featureCompletionCall = previous })
			calls := 0
			original := &models.DependencyHoldSelectionError{Cause: errors.New("task workflow blocked: set primary: true")}
			featureCompletionCall = func(_ context.Context, _ string, gotForce bool) (*services.FeatureCompleteResult, error) {
				calls++
				require.False(t, gotForce)
				return nil, fmt.Errorf("outer context: %w", original)
			}
			cmd := &cobra.Command{}
			cmd.Flags().Bool("force", force, "")
			err := runFeatureComplete(cmd, []string{"E01-F01"})
			require.ErrorIs(t, err, original)
			require.Equal(t, 1, calls)
			require.Equal(t, original.Error(), err.Error())
		})
	}
}

func TestForceFeatureCompletionSkipsLocalBackupForCloudDatabase(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	require.NoError(t, os.WriteFile(filepath.Join(root, ".sharkconfig.json"), []byte(`{"database":{"backend":"turso","url":"libsql://example.invalid"}}`), 0o600))
	previous := featureCompletionCall
	t.Cleanup(func() { featureCompletionCall = previous })
	calls := 0
	featureCompletionCall = func(_ context.Context, key string, force bool) (*services.FeatureCompleteResult, error) {
		calls++
		require.Equal(t, "E01-F01", key)
		require.False(t, force)
		return &services.FeatureCompleteResult{RequiresForce: true}, nil
	}
	require.NoError(t, prepareFeatureCompletionBackup(context.Background(), "E01-F01"))
	require.Equal(t, 1, calls)
}
