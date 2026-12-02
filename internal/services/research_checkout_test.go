package services

// B119 O1: a non-bug research gate reads the report only from the bound,
// registered checkout.

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/checkout"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/research"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"github.com/stretchr/testify/require"
)

const b119FeaturePath = "docs/plan/E01/F01/feature.md"

const b119ValidReport = `---
rigor: standard
categories: [backend]
source_set: [feature.md]
---
## Scope
Feature scope.
## Capability map
REUSE the service.
## Ubiquitous vocabulary
The feature advances.
## Findings
A report supplies evidence.
## Decisions
Use the selected checkout.
## Sources
- feature.md
`

type b119FeatureRepo struct {
	*preservationRig
	feature *models.Feature
}

func (r *b119FeatureRepo) GetByKey(context.Context, string) (models.Entity, error) {
	return r.feature, nil
}

type b119Fixture struct {
	parent, wt string
	feature    *models.Feature
	binding    checkout.Binding
}

func b119Git(t *testing.T, dir string, args ...string) {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.email=t@example.com", "-c", "user.name=t"}, args...)...).CombinedOutput()
	require.NoError(t, err, string(out))
}

func newB119Fixture(t *testing.T) *b119Fixture {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	repo := filepath.Join(base, "repo")
	require.NoError(t, os.MkdirAll(repo, 0o755))
	b119Git(t, repo, "init", "-q", "-b", "main")
	require.NoError(t, os.WriteFile(filepath.Join(repo, "x"), []byte("x"), 0o600))
	b119Git(t, repo, "add", ".")
	b119Git(t, repo, "commit", "-q", "-m", "init")
	wt := filepath.Join(base, "wt")
	b119Git(t, repo, "worktree", "add", "-q", "-b", "w", wt)
	path := b119FeaturePath
	feature := &models.Feature{BaseEntity: models.BaseEntity{ID: 7, Key: "E01-F01", FilePath: &path}, Status: "research"}
	binding, err := checkout.Bind(context.Background(), wt)
	require.NoError(t, err)
	return &b119Fixture{parent: repo, wt: wt, feature: feature, binding: binding}
}

func (f *b119Fixture) write(t *testing.T, root, body string) string {
	t.Helper()
	paths, err := research.ArtifactPaths(root, f.feature)
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Dir(paths.Report), 0o755))
	require.NoError(t, os.WriteFile(paths.Report, []byte(body), 0o600))
	return paths.Report
}

func (f *b119Fixture) transition(t *testing.T) (*preservationRig, error) {
	t.Helper()
	rig := newPreservationRig("research")
	svc := rig.wire(NewEntityService(workflow.NewService(f.parent)).ForLevel(workflow.LevelFeature))
	repo := &b119FeatureRepo{preservationRig: rig, feature: f.feature}
	_, err := svc.TransitionStatus(context.Background(), repo, models.EntityTypeFeature, f.feature.Key, "specification",
		TransitionOptions{ResearchCheckout: &f.binding}, DefaultTransitionFeatures(), nil)
	return rig, err
}

func TestB119O1SelectedCheckoutReport(t *testing.T) {
	t.Run("uncommitted_worker_report_passes_without_parent_report", func(t *testing.T) {
		f := newB119Fixture(t)
		f.write(t, f.wt, b119ValidReport)
		rig, err := f.transition(t)
		require.NoError(t, err)
		require.Equal(t, []string{"set:specification"}, rig.updates)
		require.Len(t, rig.history.rows, 1)
	})
	t.Run("invalid_worker_report_fails_despite_valid_parent", func(t *testing.T) {
		f := newB119Fixture(t)
		f.write(t, f.parent, b119ValidReport)
		f.write(t, f.wt, "invalid report")
		rig, err := f.transition(t)
		require.ErrorContains(t, err, "missing YAML front matter")
		rig.requireNoWrite(t)
	})
	t.Run("missing_worker_report_fails_despite_valid_parent", func(t *testing.T) {
		f := newB119Fixture(t)
		f.write(t, f.parent, b119ValidReport)
		rig, err := f.transition(t)
		require.Error(t, err)
		rig.requireNoWrite(t)
	})
	t.Run("report_file_link_to_valid_parent_report_is_rejected", func(t *testing.T) {
		f := newB119Fixture(t)
		target := f.write(t, f.parent, b119ValidReport)
		link, err := research.ArtifactPaths(f.wt, f.feature)
		require.NoError(t, err)
		require.NoError(t, os.MkdirAll(filepath.Dir(link.Report), 0o755))
		require.NoError(t, os.Symlink(target, link.Report))
		rig, err := f.transition(t)
		require.Error(t, err)
		rig.requireNoWrite(t)
	})
	t.Run("containing_directory_link_to_valid_parent_report_is_rejected", func(t *testing.T) {
		f := newB119Fixture(t)
		f.write(t, f.parent, b119ValidReport)
		require.NoError(t, os.MkdirAll(filepath.Join(f.wt, "docs/plan/E01"), 0o755))
		require.NoError(t, os.Symlink(filepath.Join(f.parent, "docs/plan/E01/F01"), filepath.Join(f.wt, "docs/plan/E01/F01")))
		rig, err := f.transition(t)
		require.Error(t, err)
		rig.requireNoWrite(t)
	})
	t.Run("replaced_checkout_is_rejected_before_any_read", func(t *testing.T) {
		f := newB119Fixture(t)
		f.write(t, f.wt, b119ValidReport)
		b119Git(t, f.parent, "worktree", "remove", "--force", f.wt)
		b119Git(t, f.parent, "branch", "-D", "w")
		b119Git(t, f.parent, "worktree", "add", "-q", "-b", "w", f.wt)
		f.write(t, f.wt, b119ValidReport)
		rig, err := f.transition(t)
		require.ErrorIs(t, err, checkout.ErrMismatch)
		rig.requireNoWrite(t)
	})
	t.Run("unreadable_worker_report_fails_despite_valid_parent", func(t *testing.T) {
		f := newB119Fixture(t)
		f.write(t, f.parent, b119ValidReport)
		paths, err := research.ArtifactPaths(f.wt, f.feature)
		require.NoError(t, err)
		require.NoError(t, os.MkdirAll(paths.Report, 0o755)) // a directory cannot be read as a report
		rig, err := f.transition(t)
		require.Error(t, err)
		rig.requireNoWrite(t)
	})
	t.Run("recipe_catalog_comes_from_the_parent_not_the_checkout", func(t *testing.T) {
		f := newB119Fixture(t)
		f.write(t, f.wt, b119ValidReport)
		override := filepath.Join(f.wt, "shark-data", "overrides", research.CatalogResourcePath)
		require.NoError(t, os.MkdirAll(filepath.Dir(override), 0o755))
		require.NoError(t, os.WriteFile(override, []byte("version: \"1\"\nrecipes:\n  other:\n    entity_types: [feature]\n"), 0o600))
		rig, err := f.transition(t)
		require.NoError(t, err, "the worker checkout's catalog must not decide validity")
		require.Equal(t, []string{"set:specification"}, rig.updates)
	})
	t.Run("no_selection_uses_parent_outside_git", func(t *testing.T) {
		parent := t.TempDir()
		f := &b119Fixture{parent: parent, feature: newB119Fixture(t).feature}
		f.write(t, parent, b119ValidReport)
		rig := newPreservationRig("research")
		svc := rig.wire(NewEntityService(workflow.NewService(parent)).ForLevel(workflow.LevelFeature))
		_, err := svc.TransitionStatus(context.Background(), &b119FeatureRepo{preservationRig: rig, feature: f.feature},
			models.EntityTypeFeature, f.feature.Key, "specification", TransitionOptions{}, DefaultTransitionFeatures(), nil)
		require.NoError(t, err)
	})
}
