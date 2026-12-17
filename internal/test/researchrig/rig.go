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
	entityService   *services.EntityService
	notes           []*models.EntityNote
	past            []*models.EntityHistory
	HistoryReads    int
}

// Git runs git in dir and fails the test on error.
func Git(t *testing.T, dir string, args ...string) {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.email=t@example.com", "-c", "user.name=t"}, args...)...).CombinedOutput()
	require.NoError(t, err, string(out))
}

// Options customize the rig.
type Options struct {
	// FeatureWorkflow, when set, replaces the parent project's feature
	// workflow (the linked checkout never sees it).
	FeatureWorkflow string
	// Status is the feature's initial status; default "research".
	Status string
}

// New builds the rig with the shipped workflow.
func New(t *testing.T) *Rig { t.Helper(); return NewWith(t, Options{}) }

// NewWith builds the rig: a Git repository whose nested project sub/proj is
// the parent project, plus a linked checkout of it.
func NewWith(t *testing.T, opts Options) *Rig {
	t.Helper()
	if opts.Status == "" {
		opts.Status = "research"
	}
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
	if opts.FeatureWorkflow != "" {
		dir := filepath.Join(parent, "shark-data", "workflow")
		require.NoError(t, os.MkdirAll(dir, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "feature.yaml"), []byte(opts.FeatureWorkflow), 0o600))
		require.NoError(t, os.WriteFile(filepath.Join(parent, ".sharkconfig.json"), []byte(`{"workflow_config":"shark-data/workflow"}`), 0o600))
	}

	path := "docs/plan/E01/F01/feature.md"
	r := &Rig{Repo: repo, Base: base, Parent: parent, Linked: filepath.Join(wt, "sub", "proj"), status: opts.Status,
		Feature: &models.Feature{BaseEntity: models.BaseEntity{ID: 7, Key: Key, FilePath: &path}, Status: models.FeatureStatus(opts.Status)}}
	r.workflowService = workflow.NewService(parent)
	entitySvc := services.NewEntityService(r.workflowService)
	r.entityService = entitySvc
	entitySvc.SetHistoryRepo(historyRecorder{r})
	registry := services.NewEntityRegistry()
	registry.Register(models.EntityTypeFeature, featureRepo{r})
	r.Transitioner = gatepersist.NewEntityServiceTransitioner(entitySvc, registry, r.workflowService)
	r.Coordinator = gatepersist.NewCoordinator(noteStore{r}, noteStore{r}, historyReader{}, gatepersist.NewWorkflowStatusValidator(r.workflowService),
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

type noteStore struct{ r *Rig }

func (n noteStore) AddNoteWithMetadata(_ context.Context, entityType models.EntityType, _ string, noteType, content, _ string, metadata string) (*models.EntityNote, error) {
	meta := metadata
	note := &models.EntityNote{EntityType: entityType, EntityID: n.r.Feature.ID, NoteType: models.NoteType(noteType), Content: content, Metadata: &meta}
	n.r.notes = append(n.r.notes, note)
	return note, nil
}

func (n noteStore) ListNotes(_ context.Context, entityType models.EntityType, _ string, _ []string) ([]*models.EntityNote, error) {
	var out []*models.EntityNote
	for _, note := range n.r.notes {
		if note.EntityType == entityType {
			out = append(out, note)
		}
	}
	return out, nil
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

// EntityTransitioner returns the real feature transition service in the shape
// the run controller consumes (runner.EntityTransitioner).
func (r *Rig) EntityTransitioner() *ServiceTransitioner { return &ServiceTransitioner{r: r} }

// ServiceTransitioner drives the real EntityService for the rig's feature.
type ServiceTransitioner struct{ r *Rig }

// GetNextStatus reads the live status and routes.
func (s *ServiceTransitioner) GetNextStatus(ctx context.Context, key string) (*services.NextStatusInfo, error) {
	return s.r.entityService.ForLevel(workflow.LevelFeature).GetNextStatus(ctx, featureRepo{s.r}, models.EntityTypeFeature, key, nil)
}

// TransitionStatus applies a transition through the real service.
func (s *ServiceTransitioner) TransitionStatus(ctx context.Context, key, target string, opts services.TransitionOptions) (*services.TransitionResult, error) {
	return s.r.entityService.ForLevel(workflow.LevelFeature).TransitionStatus(ctx, featureRepo{s.r}, models.EntityTypeFeature, key, target, opts, services.DefaultTransitionFeatures(), nil)
}

// ParkAlong records route as the feature's past statuses (oldest first) and
// leaves the feature at its last status.
func (r *Rig) ParkAlong(route ...string) {
	for i := 1; i < len(route); i++ {
		from := route[i-1]
		r.past = append(r.past, &models.EntityHistory{ID: int64(i), EntityType: models.EntityTypeFeature, EntityID: r.Feature.ID, FromStatus: &from, ToStatus: route[i]})
	}
	r.SetStatus(route[len(route)-1])
}

// ListByEntity serves the parked-origin lookup from seeded and recorded rows.
func (h historyRecorder) ListByEntity(context.Context, models.EntityType, int64) ([]*models.EntityHistory, error) {
	h.r.HistoryReads++
	return append(append([]*models.EntityHistory{}, h.r.past...), h.r.History...), nil
}
