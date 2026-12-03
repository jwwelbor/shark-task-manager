// Package researchrig is a test-only fixture that wires the real
// EntityService, workflow and gatepersist coordinator over an in-memory
// feature repository and real Git checkouts, so callers above the service can
// observe which copy of a research report decided a transition.
package researchrig

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/research"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

// ValidReport passes the research validator for the feature the rig creates.
const ValidReport = `---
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

// InvalidReport fails the research validator.
const InvalidReport = "invalid report"

// Key is the rig feature's key.
const Key = "E01-F01"

// Rig is one feature in `research` backed by the real transition service.
type Rig struct {
	Repo, Base      string
	Parent, Linked  string // project roots: the parent project and its linked checkout copy
	Feature         *models.Feature
	Coordinator     *gatepersist.Coordinator
	Transitioner    *gatepersist.EntityServiceTransitioner
	History         []*models.EntityHistory
	Updates         []string
	status          string
	releasedLeases  int
	workflowService *workflow.Service
}

// Git runs git in dir and fails the test on error.
func Git(t *testing.T, dir string, args ...string) {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.email=t@example.com", "-c", "user.name=t"}, args...)...).CombinedOutput()
	require.NoError(t, err, string(out))
}

// New builds the rig: a Git repository whose nested project sub/proj is the
// parent project, plus a linked checkout of it.
func New(t *testing.T) *Rig {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	repo := filepath.Join(base, "repo")
	parent := filepath.Join(repo, "sub", "proj")
	require.NoError(t, os.MkdirAll(parent, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(parent, "f"), []byte("x"), 0o600))
	Git(t, repo, "init", "-q", "-b", "main")
	Git(t, repo, "add", ".")
	Git(t, repo, "commit", "-q", "-m", "init")
	wt := filepath.Join(base, "wt")
	Git(t, repo, "worktree", "add", "-q", "-b", "w", wt)

	path := "docs/plan/E01/F01/feature.md"
	r := &Rig{Repo: repo, Base: base, Parent: parent, Linked: filepath.Join(wt, "sub", "proj"), status: "research",
		Feature: &models.Feature{BaseEntity: models.BaseEntity{ID: 7, Key: Key, FilePath: &path}, Status: "research"}}
	r.workflowService = workflow.NewService(parent)
	entitySvc := services.NewEntityService(r.workflowService)
	entitySvc.SetHistoryRepo(historyRecorder{r})
	registry := services.NewEntityRegistry()
	registry.Register(models.EntityTypeFeature, featureRepo{r})
	r.Transitioner = gatepersist.NewEntityServiceTransitioner(entitySvc, registry, r.workflowService)
	r.Coordinator = gatepersist.NewCoordinator(noteWriter{}, noteReader{}, historyReader{}, gatepersist.NewWorkflowStatusValidator(r.workflowService),
		r.Transitioner, r.Transitioner, lease{r}, r.Transitioner)
	return r
}

// Workflow is the real workflow service of the parent project.
func (r *Rig) Workflow() *workflow.Service { return r.workflowService }

// Status is the feature's current stored status.
func (r *Rig) Status() string { return r.status }

// SetStatus sets the stored status directly.
func (r *Rig) SetStatus(status string) {
	r.status = status
	r.Feature.Status = models.FeatureStatus(status)
}

// Writes counts status and history writes.
func (r *Rig) Writes() (updates, history int) { return len(r.Updates), len(r.History) }

// RequireNoWrites asserts nothing was written.
func (r *Rig) RequireNoWrites(t *testing.T) {
	t.Helper()
	u, h := r.Writes()
	require.Zero(t, u, "status writes")
	require.Zero(t, h, "history writes")
}

// ReportPath is the report location for root.
func (r *Rig) ReportPath(t *testing.T, root string) string {
	t.Helper()
	paths, err := research.ArtifactPaths(root, r.Feature)
	require.NoError(t, err)
	return paths.Report
}

// WriteReport writes body as the feature's research report under root.
func (r *Rig) WriteReport(t *testing.T, root, body string) {
	t.Helper()
	path := r.ReportPath(t, root)
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
}

type featureRepo struct{ r *Rig }

func (f featureRepo) GetByKey(context.Context, string) (models.Entity, error) {
	return f.r.Feature, nil
}
func (f featureRepo) GetByID(context.Context, int64) (models.Entity, error) { return f.r.Feature, nil }
func (f featureRepo) UpdateStatus(_ context.Context, _ int64, status string) error {
	f.r.Updates = append(f.r.Updates, "set:"+status)
	f.r.SetStatus(status)
	return nil
}
func (f featureRepo) UpdateStatusIfCurrent(_ context.Context, _ int64, from, status string) (bool, error) {
	f.r.Updates = append(f.r.Updates, "cas:"+from+">"+status)
	f.r.SetStatus(status)
	return true, nil
}
func (f featureRepo) Update(context.Context, models.Entity) error             { return nil }
func (f featureRepo) GetContextData(context.Context, int64) (*string, error)  { return nil, nil }
func (f featureRepo) UpdateContextData(context.Context, int64, *string) error { return nil }

type historyRecorder struct{ r *Rig }

func (h historyRecorder) Create(_ context.Context, row *models.EntityHistory) error {
	h.r.History = append(h.r.History, row)
	return nil
}

type noteWriter struct{}

func (noteWriter) AddNoteWithMetadata(context.Context, models.EntityType, string, string, string, string, string) (*models.EntityNote, error) {
	return &models.EntityNote{}, nil
}

type noteReader struct{}

func (noteReader) ListNotes(context.Context, models.EntityType, string, []string) ([]*models.EntityNote, error) {
	return nil, nil
}

type historyReader struct{}

func (historyReader) GetHistory(context.Context, models.EntityType, string) ([]*models.EntityHistory, error) {
	return nil, nil
}

type lease struct{ r *Rig }

func (l lease) Release(context.Context, string, string, string, string, bool) (bool, error) {
	l.r.releasedLeases++
	return true, nil
}

// Released is the number of lease releases the coordinator performed.
func (r *Rig) Released() int { return r.releasedLeases }
