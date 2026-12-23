package services

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os/exec"
	"strings"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

// gitRunner runs `git args...` in dir and returns trimmed stdout. It is the
// injection seam that keeps base-commit logic testable without a repository.
type gitRunner func(ctx context.Context, dir string, args ...string) (string, error)

func execGit(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	return strings.TrimSpace(string(out)), err
}

// EpicHistoryLister reads an entity's status history (satisfied by
// *entityhistory.EntityHistoryRepository).
type EpicHistoryLister interface {
	ListByEntity(ctx context.Context, entityType models.EntityType, entityID int64) ([]*models.EntityHistory, error)
}

// epicBaseCommit captures and recovers the epic's integration base commit, the
// start of the `git diff <base_commit>..HEAD` that integration_review reads.
type epicBaseCommit struct {
	history EpicHistoryLister
	git     gitRunner
	dir     string
	epicWf  *workflow.Service
}

// resolveEpicActiveStatus returns the epic workflow's primary aggregation status,
// falling back to "active" when the workflow is nil or defines no candidate.
func resolveEpicActiveStatus(epicWf *workflow.Service) string {
	if epicWf == nil {
		return "active"
	}
	status, err := epicWf.ForLevel(workflow.LevelEpic).PrimaryAggregationStatus()
	if err == nil && strings.TrimSpace(status) != "" {
		return status
	}
	var noCandidate *config.NoCandidateError
	if err != nil && !errors.As(err, &noCandidate) {
		slog.Warn("failed to resolve primary epic aggregation status", "error", err)
		return ""
	}
	return "active"
}

// SetBaseCommitSupport enables write-once base_commit stamping on the first
// transition to active and the entity_history fallback for epics that predate
// it. projectRoot is the git working directory. Optional: nil disables both.
func (s *EpicService) SetBaseCommitSupport(history EpicHistoryLister, projectRoot string) {
	var epicWf *workflow.Service
	if s.entitySvc != nil {
		epicWf = s.entitySvc.GetWorkflowService().ForLevel(workflow.LevelEpic)
	}
	s.baseCommit = &epicBaseCommit{history: history, git: execGit, dir: projectRoot, epicWf: epicWf}
}

func matchesEpicActiveStatus(epicWf *workflow.Service, status models.EpicStatus, activeStatus string) bool {
	if activeStatus == "" {
		return false
	}
	if epicWf != nil {
		return strings.EqualFold(epicWf.NormalizeStatus(string(status)), epicWf.NormalizeStatus(activeStatus))
	}
	return strings.EqualFold(string(status), activeStatus)
}

// stampBaseCommitIfActive stamps base_commit when result is a real transition
// to active. Never fails the transition: stamping problems are only logged.
func (s *EpicService) stampBaseCommitIfActive(ctx context.Context, result *TransitionResult) {
	if s.baseCommit == nil || result == nil || !result.Transitioned {
		return
	}
	epicWf := s.baseCommit.epicWf
	if epicWf == nil && s.entitySvc != nil {
		epicWf = s.entitySvc.GetWorkflowService().ForLevel(workflow.LevelEpic)
	}
	if !matchesEpicActiveStatus(epicWf, models.EpicStatus(result.ToStatus), resolveEpicActiveStatus(epicWf)) {
		return
	}
	if err := s.stampBaseCommit(ctx, result.EntityID); err != nil {
		slog.Warn("failed to stamp epic base_commit", "epic", result.EntityKey, "error", err)
	}
}

// stampBaseCommit is write-once: a stored base_commit is never overwritten.
func (s *EpicService) stampBaseCommit(ctx context.Context, epicID int64) error {
	raw, err := s.entityRepo.GetContextData(ctx, epicID)
	if err != nil {
		return err
	}
	if models.BaseCommitFromContextJSON(raw) != "" {
		return nil
	}
	sha := s.baseCommit.capture(ctx)
	if sha == "" {
		return nil
	}
	existing := &models.ContextData{}
	if raw != nil && *raw != "" {
		if existing, err = models.FromJSON(*raw); err != nil {
			return fmt.Errorf("parse existing context data: %w", err)
		}
	}
	existing.BaseCommit = sha
	merged, err := mergeGenericContextData(raw, existing)
	if err != nil {
		return err
	}
	return s.entityRepo.UpdateContextData(ctx, epicID, &merged)
}

// ApplyBaseCommitPlaceholder fills the {{.base_commit}} placeholder when the
// stored value did not (epics that were activated before stamping existed).
func (s *EpicService) ApplyBaseCommitPlaceholder(ctx context.Context, epic *models.Epic, placeholders map[string]string) {
	if s.baseCommit == nil {
		return
	}
	s.baseCommit.applyPlaceholder(ctx, epic, placeholders)
}

func (b *epicBaseCommit) applyPlaceholder(ctx context.Context, epic *models.Epic, placeholders map[string]string) {
	if b == nil || epic == nil || placeholders["base_commit"] != "" {
		return
	}
	if sha := b.fromHistory(ctx, epic.ID); sha != "" {
		placeholders["base_commit"] = sha
	}
}

// capture returns `git merge-base HEAD <default-branch>`, falling back to
// `git rev-parse HEAD`; "" (with a warning) when not in a git repository.
func (b *epicBaseCommit) capture(ctx context.Context) string {
	for _, branch := range b.defaultBranches(ctx) {
		if sha, err := b.git(ctx, b.dir, "merge-base", "HEAD", branch); err == nil && sha != "" {
			return sha
		}
	}
	sha, err := b.git(ctx, b.dir, "rev-parse", "HEAD")
	if err != nil || sha == "" {
		slog.Warn("epic base_commit not captured: not a git repository or no commits", "error", err)
		return ""
	}
	return sha
}

func (b *epicBaseCommit) defaultBranches(ctx context.Context) []string {
	var branches []string
	if ref, err := b.git(ctx, b.dir, "symbolic-ref", "--quiet", "--short", "refs/remotes/origin/HEAD"); err == nil && ref != "" {
		branches = append(branches, ref)
	}
	return append(branches, "main", "master")
}

// fromHistory resolves the commit just before the epic first became active:
// `git rev-list -1 --before=<utc> HEAD`. Never `merge-base HEAD main`, which
// is empty after child feature PRs squash-merge into main.
func (b *epicBaseCommit) fromHistory(ctx context.Context, epicID int64) string {
	if b.history == nil {
		return ""
	}
	rows, err := b.history.ListByEntity(ctx, models.EntityTypeEpic, epicID)
	if err != nil {
		slog.Warn("epic base_commit fallback: history unavailable", "error", err)
		return ""
	}
	activeStatus := resolveEpicActiveStatus(b.epicWf)
	first, ok := earliestActive(rows, b.epicWf, activeStatus)
	if !ok {
		return ""
	}
	sha, err := b.git(ctx, b.dir, "rev-list", "-1", "--before="+first.Format(time.RFC3339), "HEAD")
	if err != nil {
		slog.Warn("epic base_commit fallback: git rev-list failed", "error", err)
		return ""
	}
	return sha
}

// earliestActive returns the UTC-normalized earliest transition timestamp
// matching activeStatus; times are compared as instants, not as stored strings.
func earliestActive(rows []*models.EntityHistory, epicWf *workflow.Service, activeStatus string) (time.Time, bool) {
	if activeStatus == "" {
		return time.Time{}, false
	}
	var earliest time.Time
	found := false
	for _, row := range rows {
		if !matchesEpicActiveStatus(epicWf, models.EpicStatus(row.ToStatus), activeStatus) {
			continue
		}
		if t := row.ChangedAt.UTC(); !found || t.Before(earliest) {
			earliest, found = t, true
		}
	}
	return earliest, found
}
