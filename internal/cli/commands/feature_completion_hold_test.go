package commands

import (
	"context"
	"errors"
	"fmt"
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
