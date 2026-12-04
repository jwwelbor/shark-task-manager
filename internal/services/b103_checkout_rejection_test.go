package services

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/checkout"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/research"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"github.com/stretchr/testify/require"
)

func TestB103_SelectedCheckoutReportRejections(t *testing.T) {
	for _, tc := range []struct {
		name, report string
		missing      bool
	}{
		{name: "missing", missing: true},
		{name: "invalid", report: "invalid report"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newB119Fixture(t)
			if !tc.missing {
				f.write(t, f.wt, tc.report)
			}
			rig, err := f.transition(t)
			var rejected *TransitionRejectedError
			require.ErrorAs(t, err, &rejected)
			require.Equal(t, researchMessage, rejected.ClientMessage)
			if tc.missing {
				require.ErrorIs(t, err, os.ErrNotExist)
			}
			rig.requireNoWrite(t)
		})
	}
}

func TestB103_SelectedCheckoutInfrastructureErrorsRemainUnmarked(t *testing.T) {
	t.Run("catalog", func(t *testing.T) {
		f := newB119Fixture(t)
		f.write(t, f.wt, b119ValidReport)
		catalog := filepath.Join(f.parent, "shark-data", "overrides", research.CatalogResourcePath)
		require.NoError(t, os.MkdirAll(filepath.Dir(catalog), 0o755))
		require.NoError(t, os.WriteFile(catalog, []byte("invalid: ["), 0o600))
		rig, err := f.transition(t)
		require.ErrorContains(t, err, "catalog")
		var rejected *TransitionRejectedError
		require.False(t, errors.As(err, &rejected))
		rig.requireNoWrite(t)
	})
	t.Run("canceled", func(t *testing.T) {
		f := newB119Fixture(t)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		svc := NewEntityService(workflow.NewService(f.parent)).ForLevel(workflow.LevelFeature)
		err := svc.validateCheckoutResearch(ctx, models.EntityTypeFeature, f.feature.Key, f.feature, f.parent, f.binding)
		require.ErrorIs(t, err, context.Canceled)
		var rejected *TransitionRejectedError
		require.False(t, errors.As(err, &rejected))
	})
	t.Run("unreadable", func(t *testing.T) {
		f := newB119Fixture(t)
		paths, err := research.ArtifactPaths(f.wt, f.feature)
		require.NoError(t, err)
		require.NoError(t, os.MkdirAll(paths.Report, 0o755))
		rig, err := f.transition(t)
		require.Error(t, err)
		var rejected *TransitionRejectedError
		require.False(t, errors.As(err, &rejected))
		rig.requireNoWrite(t)
	})
	t.Run("replaced checkout", func(t *testing.T) {
		f := newB119Fixture(t)
		b119Git(t, f.parent, "worktree", "remove", "--force", f.wt)
		b119Git(t, f.parent, "branch", "-D", "w")
		b119Git(t, f.parent, "worktree", "add", "-q", "-b", "w", f.wt)
		rig, err := f.transition(t)
		require.ErrorIs(t, err, checkout.ErrMismatch)
		var rejected *TransitionRejectedError
		require.False(t, errors.As(err, &rejected))
		rig.requireNoWrite(t)
	})
}
