package services

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeGit records every invocation and answers by subcommand, so the
// base_commit logic is exercised without a repository.
type fakeGit struct {
	mu        sync.Mutex
	calls     [][]string
	mergeBase string // answer for `merge-base`; "" means the command fails
	head      string // answer for `rev-parse HEAD`; "" means the command fails
	revList   string // answer for `rev-list`
}

func (f *fakeGit) run(_ context.Context, _ string, args ...string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, args)
	switch args[0] {
	case "symbolic-ref":
		return "", errors.New("no origin/HEAD")
	case "merge-base":
		if f.mergeBase == "" {
			return "", errors.New("unknown branch")
		}
		return f.mergeBase, nil
	case "rev-parse":
		if f.head == "" {
			return "", errors.New("not a git repository")
		}
		return f.head, nil
	case "rev-list":
		return f.revList, nil
	}
	return "", errors.New("unexpected git command " + args[0])
}

func (f *fakeGit) ran(sub string) bool {
	for _, c := range f.calls {
		if c[0] == sub {
			return true
		}
	}
	return false
}

type fakeEpicHistory struct{ rows []*models.EntityHistory }

func (h fakeEpicHistory) ListByEntity(context.Context, models.EntityType, int64) ([]*models.EntityHistory, error) {
	return h.rows, nil
}

// newBaseCommitEpicService wires a real EpicService (draft epic E16) over an
// in-memory context_data column, returning accessors for the stored JSON.
func newBaseCommitEpicService(t *testing.T, git *fakeGit, history EpicHistoryLister) (*EpicService, func() string, func(status string)) {
	t.Helper()
	status := models.EpicStatusDraft
	repo := &mockEpicRepo{
		getByKeyFn: func(context.Context, string) (*models.Epic, error) {
			return &models.Epic{BaseEntity: models.BaseEntity{ID: 1, Key: "E16"}, Status: status}, nil
		},
		updateFn: func(_ context.Context, epic *models.Epic) error { status = epic.Status; return nil },
	}
	var stored *string
	entityRepo := epicRepoAsEntityRepo(repo).(*mockEntityRepo)
	entityRepo.getContextFn = func(context.Context, int64) (*string, error) { return stored, nil }
	entityRepo.setContextFn = func(_ context.Context, _ int64, data *string) error { stored = data; return nil }

	svc := NewEpicService(repo, NewEntityService(newTestEpicWorkflowService()), entityRepo, nil, nil)
	svc.SetBaseCommitSupport(history, "/project")
	svc.baseCommit.git = git.run
	read := func() string { return models.BaseCommitFromContextJSON(stored) }
	reset := func(s string) { status = models.EpicStatus(s) }
	return svc, read, reset
}

func TestEpicService_StampsBaseCommitOnFirstActiveTransition_AndNeverOverwrites(t *testing.T) {
	git := &fakeGit{mergeBase: "aaaa1111"}
	svc, stored, resetStatus := newBaseCommitEpicService(t, git, nil)
	ctx := context.Background()

	_, err := svc.TransitionStatus(ctx, "E16", "active", TransitionOptions{})
	require.NoError(t, err)
	assert.Equal(t, "aaaa1111", stored(), "first -> active must stamp git merge-base")

	// Reopen later with a different HEAD: write-once means the value survives.
	git.mergeBase = "bbbb2222"
	resetStatus("draft")
	_, err = svc.TransitionStatus(ctx, "E16", "active", TransitionOptions{})
	require.NoError(t, err)
	assert.Equal(t, "aaaa1111", stored(), "a stored base_commit must never be overwritten")
}

func TestEpicService_BaseCommitFallsBackToRevParseHead_ThenToNothingOutsideGit(t *testing.T) {
	git := &fakeGit{head: "cccc3333"} // merge-base fails (no default branch)
	svc, stored, _ := newBaseCommitEpicService(t, git, nil)
	_, err := svc.TransitionStatus(context.Background(), "E16", "active", TransitionOptions{})
	require.NoError(t, err)
	assert.Equal(t, "cccc3333", stored())

	notGit := &fakeGit{} // every git command fails
	svc, stored, _ = newBaseCommitEpicService(t, notGit, nil)
	_, err = svc.TransitionStatus(context.Background(), "E16", "active", TransitionOptions{})
	require.NoError(t, err, "outside a git repo the transition must still succeed")
	assert.Empty(t, stored())
}

func TestEpicService_BaseCommitNotStampedForOtherTargets(t *testing.T) {
	git := &fakeGit{mergeBase: "aaaa1111"}
	svc, stored, _ := newBaseCommitEpicService(t, git, nil)
	_, err := svc.TransitionStatus(context.Background(), "E16", "assessment", TransitionOptions{})
	require.NoError(t, err)
	assert.Empty(t, stored())
	assert.False(t, git.ran("merge-base"))
}

func TestEpicService_ApplyBaseCommitPlaceholder_UsesEarliestActiveInUTC(t *testing.T) {
	// Same instant order but different zone offsets; the earliest active row is
	// 2026-12-15T10:00:00Z (= 15:30 +05:30), not the lexically smallest string.
	plus530 := time.FixedZone("IST", 5*3600+1800)
	rows := []*models.EntityHistory{
		{ToStatus: "active", ChangedAt: time.Date(2026, 12, 16, 1, 0, 0, 0, time.UTC)},
		{ToStatus: "draft", ChangedAt: time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)},
		{ToStatus: "active", ChangedAt: time.Date(2026, 12, 15, 15, 30, 0, 0, plus530)},
	}
	git := &fakeGit{revList: "dddd4444"}
	svc, _, _ := newBaseCommitEpicService(t, git, fakeEpicHistory{rows: rows})

	placeholders := map[string]string{"base_commit": ""}
	svc.ApplyBaseCommitPlaceholder(context.Background(), &models.Epic{BaseEntity: models.BaseEntity{ID: 1}}, placeholders)

	assert.Equal(t, "dddd4444", placeholders["base_commit"])
	var revList []string
	for _, c := range git.calls {
		if c[0] == "rev-list" {
			revList = c
		}
	}
	require.NotNil(t, revList)
	assert.Equal(t, "--before=2026-12-15T10:00:00Z", revList[2])
	assert.False(t, git.ran("merge-base"),
		"review-time resolution must never use merge-base (empty diff after squash merges)")
}

func TestEpicService_ApplyBaseCommitPlaceholder_KeepsStoredValue(t *testing.T) {
	git := &fakeGit{revList: "dddd4444"}
	svc, _, _ := newBaseCommitEpicService(t, git, fakeEpicHistory{rows: []*models.EntityHistory{
		{ToStatus: "active", ChangedAt: time.Now()},
	}})
	placeholders := map[string]string{"base_commit": "stored0"}
	svc.ApplyBaseCommitPlaceholder(context.Background(), &models.Epic{}, placeholders)
	assert.Equal(t, "stored0", placeholders["base_commit"])
	assert.Empty(t, git.calls, "a stored base_commit needs no git or history lookup")
}

func TestEpicService_ApplyBaseCommitPlaceholder_NoActiveHistoryStaysBlank(t *testing.T) {
	git := &fakeGit{revList: "dddd4444"}
	svc, _, _ := newBaseCommitEpicService(t, git, fakeEpicHistory{rows: []*models.EntityHistory{
		{ToStatus: "draft", ChangedAt: time.Now()},
	}})
	placeholders := map[string]string{"base_commit": ""}
	svc.ApplyBaseCommitPlaceholder(context.Background(), &models.Epic{}, placeholders)
	assert.Empty(t, strings.TrimSpace(placeholders["base_commit"]))
}

func initTestGitRepo(t *testing.T) (string, string) {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) string {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "git %v failed: %s", args, string(out))
		return strings.TrimSpace(string(out))
	}
	run("init")
	run("config", "user.email", "test@example.com")
	run("config", "user.name", "Test User")
	run("commit", "--allow-empty", "-m", "initial")
	return dir, run("rev-parse", "HEAD")
}

func TestDisplayService_ResolveEpicAction_PopulatesBaseCommitFromHistory(t *testing.T) {
	gitDir, headSHA := initTestGitRepo(t)
	wf := workflow.NewServiceFromMultiLevel(&config.MultiLevelWorkflow{
		Epic: &config.WorkflowConfig{
			Version: "1.0",
			StatusMetadata: map[string]config.StatusMetadata{
				"integration_review": {
					Phase: "review",
					OrchestratorAction: &config.OrchestratorAction{
						Action:              config.ActionSpawnAgent,
						AgentType:           "reviewer",
						InstructionTemplate: "Inspect git diff {base_commit}..HEAD for {id}",
					},
				},
			},
		},
	})
	svc := NewDisplayService(DisplayServiceDeps{
		HistoryRepo: fakeEpicHistory{rows: []*models.EntityHistory{
			{ToStatus: "active", ChangedAt: time.Now().Add(time.Minute)},
		}},
		ProjectRoot: gitDir,
	}, wf)

	action := svc.ResolveEpicAction(context.Background(), &models.Epic{
		BaseEntity: models.BaseEntity{ID: 1, Key: "E16", Title: "Legacy Epic"},
		Status:     "integration_review",
	})
	require.NotNil(t, action)
	assert.Contains(t, action.Instruction, headSHA)
}

func TestEpicService_ApplyBaseCommitPlaceholder_MatchesAliasedActiveHistory(t *testing.T) {
	epicWf := parseCustomTestWorkflow(t, `
version: "1.0"
start: intake
steps:
  intake: {phase: planning, outcomes: {pass: running}}
  running: {phase: execution, primary: true, action: cascade, aliases: [legacy_running], outcomes: {pass: done_epic}}
  done_epic: {phase: done, terminal: true, primary: true, action: archive}
`)
	root := workflow.NewServiceFromMultiLevel(&config.MultiLevelWorkflow{Epic: epicWf})
	git := &fakeGit{revList: "beef9999"}
	rows := []*models.EntityHistory{
		{ToStatus: "legacy_running", ChangedAt: time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)},
	}
	repo := &mockEpicRepo{}
	svc := NewEpicService(repo, NewEntityService(root), epicRepoAsEntityRepo(repo), nil, nil)
	svc.SetBaseCommitSupport(fakeEpicHistory{rows: rows}, "/project")
	svc.baseCommit.git = git.run

	placeholders := map[string]string{"base_commit": ""}
	svc.ApplyBaseCommitPlaceholder(context.Background(), &models.Epic{BaseEntity: models.BaseEntity{ID: 1}}, placeholders)
	assert.Equal(t, "beef9999", placeholders["base_commit"])
	require.Len(t, git.calls, 1)
	assert.Equal(t, "--before=2026-12-12T09:00:00Z", git.calls[0][2])
}
