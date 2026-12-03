package services

// B119 O6: bug research keeps its own rules: the worker report wins only when
// committed, a missing worker report falls back to the committed parent report,
// and an invalid or uncommitted worker report fails despite a valid parent.

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/research"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"github.com/stretchr/testify/require"
)

const b119BugPath = "docs/plan/bugs/B001.md"

type b119BugRepo struct {
	*preservationRig
	bug *models.Bug
}

func (r *b119BugRepo) GetByKey(context.Context, string) (models.Entity, error) { return r.bug, nil }

type b119BugFixture struct {
	parent, wt string
	bug        *models.Bug
}

func newB119BugFixture(t *testing.T) *b119BugFixture {
	t.Helper()
	f := newB119Fixture(t) // parent repo + linked worktree
	path := b119BugPath
	bug := &models.Bug{BaseEntity: models.BaseEntity{ID: 9, Key: "B001", FilePath: &path}, Status: "research"}
	return &b119BugFixture{parent: f.parent, wt: f.wt, bug: bug}
}

// put writes the report in root and commits it when commit is set.
func (f *b119BugFixture) put(t *testing.T, root, body string, commit bool) {
	t.Helper()
	paths, err := research.ArtifactPaths(root, f.bug)
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Dir(paths.Report), 0o755))
	require.NoError(t, os.WriteFile(paths.Report, []byte(body), 0o600))
	if commit {
		b119Git(t, root, "add", ".")
		b119Git(t, root, "commit", "-q", "-m", "report")
	}
}

func (f *b119BugFixture) advance(t *testing.T) (*preservationRig, error) {
	t.Helper()
	rig := newPreservationRig("research")
	svc := rig.wire(NewEntityService(workflow.NewService(f.parent)).ForLevel(workflow.LevelBug))
	_, err := svc.TransitionStatus(context.Background(), &b119BugRepo{preservationRig: rig, bug: f.bug}, models.EntityTypeBug, "B001", "repair_plan",
		TransitionOptions{ResearchArtifactRoot: f.wt}, DefaultTransitionFeatures(), nil)
	return rig, err
}

func TestB119O6BugResearchRoots(t *testing.T) {
	cases := []struct {
		name         string
		worker       string // "" = absent
		workerCommit bool
		parent       string // "" = absent
		wantOK       bool
	}{
		{"committed_valid_worker_wins_over_invalid_parent", b119ValidReport, true, "invalid", true},
		{"missing_worker_falls_back_to_committed_parent", "", false, b119ValidReport, true},
		{"invalid_worker_fails_despite_valid_parent", "invalid", true, b119ValidReport, false},
		{"uncommitted_worker_fails_despite_valid_parent", b119ValidReport, false, b119ValidReport, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newB119BugFixture(t)
			if c.parent != "" {
				f.put(t, f.parent, c.parent, true)
			}
			if c.worker != "" {
				f.put(t, f.wt, c.worker, c.workerCommit)
			}
			rig, err := f.advance(t)
			if c.wantOK {
				require.NoError(t, err)
				require.Equal(t, []string{"cas:research>repair_plan"}, rig.updates)
				return
			}
			require.Error(t, err)
			rig.requireNoWrite(t)
		})
	}
}
