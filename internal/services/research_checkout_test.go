package services

// B119 O1: a non-bug research gate reads the report only from the bound,
// registered checkout.

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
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

func TestB119O1_UncommittedWorkerReportPassesWithoutParentReport(t *testing.T) {
	f := newB119Fixture(t)
	f.write(t, f.wt, b119ValidReport)
	rig, err := f.transition(t)
	require.NoError(t, err)
	require.Equal(t, []string{"set:specification"}, rig.updates)
	require.Len(t, rig.history.rows, 1)
}

func TestB119O1_InvalidWorkerReportFailsDespiteValidParent(t *testing.T) {
	f := newB119Fixture(t)
	f.write(t, f.parent, b119ValidReport)
	f.write(t, f.wt, "invalid report")
	rig, err := f.transition(t)
	require.ErrorContains(t, err, "missing YAML front matter")
	rig.requireNoWrite(t)
}

func TestB119O1_MissingWorkerReportFailsDespiteValidParent(t *testing.T) {
	f := newB119Fixture(t)
	f.write(t, f.parent, b119ValidReport)
	rig, err := f.transition(t)
	require.Error(t, err)
	rig.requireNoWrite(t)
}

func TestB119O1_ReportFileLinkToValidParentReportIsRejected(t *testing.T) {
	f := newB119Fixture(t)
	target := f.write(t, f.parent, b119ValidReport)
	link, err := research.ArtifactPaths(f.wt, f.feature)
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Dir(link.Report), 0o755))
	require.NoError(t, os.Symlink(target, link.Report))
	rig, err := f.transition(t)
	require.Error(t, err)
	rig.requireNoWrite(t)
}

func TestB119O1_ContainingDirectoryLinkToValidParentReportIsRejected(t *testing.T) {
	f := newB119Fixture(t)
	f.write(t, f.parent, b119ValidReport)
	require.NoError(t, os.MkdirAll(filepath.Join(f.wt, "docs/plan/E01"), 0o755))
	require.NoError(t, os.Symlink(filepath.Join(f.parent, "docs/plan/E01/F01"), filepath.Join(f.wt, "docs/plan/E01/F01")))
	rig, err := f.transition(t)
	require.Error(t, err)
	rig.requireNoWrite(t)
}

func TestB119O1_ReplacedCheckoutIsRejectedBeforeAnyRead(t *testing.T) {
	f := newB119Fixture(t)
	f.write(t, f.wt, b119ValidReport)
	b119Git(t, f.parent, "worktree", "remove", "--force", f.wt)
	b119Git(t, f.parent, "branch", "-D", "w")
	b119Git(t, f.parent, "worktree", "add", "-q", "-b", "w", f.wt)
	f.write(t, f.wt, b119ValidReport)
	rig, err := f.transition(t)
	require.ErrorIs(t, err, checkout.ErrMismatch)
	rig.requireNoWrite(t)
}

func TestB119O1_UnreadableWorkerReportFailsDespiteValidParent(t *testing.T) {
	f := newB119Fixture(t)
	f.write(t, f.parent, b119ValidReport)
	paths, err := research.ArtifactPaths(f.wt, f.feature)
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(paths.Report, 0o755)) // a directory cannot be read as a report
	rig, err := f.transition(t)
	require.Error(t, err)
	rig.requireNoWrite(t)
}

func TestB119O1_RecipeCatalogComesFromTheParentNotTheCheckout(t *testing.T) {
	f := newB119Fixture(t)
	report := strings.Replace(b119ValidReport, "rigor: standard", "recipe: parent-only\nrigor: standard", 1)
	f.write(t, f.wt, report)
	require.ErrorContains(t, research.ValidateEntityAt(t.TempDir(), f.wt, f.feature), "unknown research recipe")
	writeB119Catalog(t, f.wt, "worker-only")
	require.ErrorContains(t, research.ValidateEntityAt(f.wt, f.wt, f.feature), "unknown research recipe")
	writeB119Catalog(t, f.parent, "parent-only")
	rig, err := f.transition(t)
	require.NoError(t, err)
	require.Equal(t, []string{"set:specification"}, rig.updates)
	require.Len(t, rig.history.rows, 1)
	require.Equal(t, "specification", rig.history.rows[0].ToStatus)
}

func writeB119Catalog(t *testing.T, root, name string) {
	t.Helper()
	override := filepath.Join(root, "shark-data", "overrides", research.CatalogResourcePath)
	require.NoError(t, os.MkdirAll(filepath.Dir(override), 0o755))
	catalog := "version: \"1\"\nrecipes:\n  " + name + ":\n    entity_types: [feature]\n    categories: [backend]\n    rigor: {standard: {description: fixture}}\n"
	require.NoError(t, os.WriteFile(override, []byte(catalog), 0o600))
}

func TestB119R02LookupCannotAuthenticateAnOpenedReplacement(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a POSIX recording Git executable")
	}
	f := newB119Fixture(t)
	original := f.wt + "-original"
	b119Git(t, f.parent, "worktree", "move", f.wt, original)
	b119Git(t, f.parent, "worktree", "add", "--detach", f.wt, "HEAD")
	f.write(t, f.wt, b119ValidReport)
	f.write(t, f.parent, b119ValidReport)

	// Model a pathname-based Git observation of the original registration
	// while both the opened project and its current path name the substitute.
	dir := t.TempDir()
	t.Setenv("B119_ORIGINAL_ADMIN", f.binding.GitDir)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	git := "#!/bin/sh\nprintf '%s\\n' \"$B119_ORIGINAL_ADMIN\"\n"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "git"), []byte(git), 0o700))

	rig, err := f.transition(t)
	require.ErrorIs(t, err, checkout.ErrMismatch)
	rig.requireNoWrite(t)
}

func TestB119O1_NoSelectionUsesParentOutsideGit(t *testing.T) {
	parent := t.TempDir()
	f := &b119Fixture{parent: parent, feature: newB119Fixture(t).feature}
	f.write(t, parent, b119ValidReport)
	rig := newPreservationRig("research")
	svc := rig.wire(NewEntityService(workflow.NewService(parent)).ForLevel(workflow.LevelFeature))
	_, err := svc.TransitionStatus(context.Background(), &b119FeatureRepo{preservationRig: rig, feature: f.feature},
		models.EntityTypeFeature, f.feature.Key, "specification", TransitionOptions{}, DefaultTransitionFeatures(), nil)
	require.NoError(t, err)
}
