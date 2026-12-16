package commands

import (
	"context"
	"fmt"
	"time"

	cli "github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

// setupWorktree creates a git worktree for the given entity key and returns
// the working directory (same as worktree path) and the worktree path for later cleanup.
// The creator parameter allows injection in tests.
func setupWorktree(ctx context.Context, entityKey string, creator runner.WorktreeCreator) (workingDir, worktreePath string, err error) {
	workingDir, worktreePath, _, err = setupWorktreeWithBranch(ctx, entityKey, creator)
	return
}

func setupWorktreeWithBranch(ctx context.Context, entityKey string, creator runner.WorktreeCreator) (workingDir, worktreePath, branch string, err error) {
	worktreePath, branch = runner.WorktreePaths(runner.DefaultWorktreeBaseDir, entityKey, time.Now())
	if createErr := creator.CreateWorktree(ctx, "", worktreePath, branch); createErr != nil {
		return "", "", "", fmt.Errorf("git worktree add failed: %w", createErr)
	}
	return worktreePath, worktreePath, branch, nil
}

// buildRunControllerGateIngestDeps wires the runner.GateIngestDeps every
// RunControllerDeps construction site in this file must set (T-E34-F05-004
// rework, F-1): without it, RunController.gateIngest is nil and every
// gate_result_v1 step fails closed inside ingestGateResultForDispatch with
// "requires a configured GateResult persistence coordinator" the moment a
// real operator runs `shark run` in the foreground — only
// --apply-result/--resume-run (run_apply_result.go/run_resume.go) reused
// buildGateCoordinator directly; this file's own controller construction
// never did. Reuses the exact same buildGateCoordinator wiring those two
// surfaces already call, so all three callers share one coordinator
// construction path rather than three independently-verified copies.
func buildRunControllerGateIngestDeps(ctx context.Context) (*runner.GateIngestDeps, error) {
	coordinator, err := buildGateCoordinator(ctx)
	if err != nil {
		return nil, fmt.Errorf("build GateResult persistence coordinator: %w", err)
	}
	notes, err := cli.GetNoteService(ctx)
	if err != nil {
		return nil, fmt.Errorf("build GateResult history reader: %w", err)
	}
	return &runner.GateIngestDeps{Coordinator: coordinator, ReworkHistory: runner.GateResultHistoryReader{Notes: notes}}, nil
}

// buildTransitioner returns an EntityTransitioner for the given entity type.
// TaskService, FeatureService, EpicService, BugService, ChangeCardService,
// TechDebtService, QuestionService, and SprintService directly satisfy
// runner.EntityTransitioner via their TransitionStatus and GetNextStatus
// methods (SprintService only after EnableWorkflowDispatch is called).
func buildTransitioner(_ context.Context, entityType string) (runner.EntityTransitioner, error) {
	switch entityType {
	case "task":
		return cli.GetTaskService(), nil
	case "feature":
		return cli.GetFeatureService(), nil
	case "epic":
		return cli.GetEpicService(), nil
	case "bug":
		return cli.GetBugService(), nil
	case "change", "change_card":
		return cli.GetChangeCardService(), nil
	case "tech_debt":
		return cli.GetTechDebtService(), nil
	case "question":
		return getQuestionService(), nil
	case "sprint":
		return cli.GetSprintService(), nil
	default:
		return nil, fmt.Errorf("unsupported entity type: %q", entityType)
	}
}

// buildPlaceholderGenerator returns a PlaceholderGenerator for the given entity type.
// Returns nil for unsupported types (controller handles nil gracefully).
func buildPlaceholderGenerator(_ context.Context, entityType string) runner.PlaceholderGenerator {
	switch entityType {
	case "task":
		return &taskPlaceholderAdapter{svc: cli.GetTaskService()}
	case "feature":
		return &featurePlaceholderAdapter{svc: cli.GetFeatureService()}
	case "epic":
		return &epicPlaceholderAdapter{svc: cli.GetEpicService()}
	case "bug":
		return &bugPlaceholderAdapter{svc: cli.GetBugService()}
	case "change", "change_card":
		return &changeCardPlaceholderAdapter{svc: cli.GetChangeCardService()}
	case "tech_debt":
		return &techDebtPlaceholderAdapter{svc: cli.GetTechDebtService()}
	case "question":
		return &questionPlaceholderAdapter{svc: getQuestionService()}
	case "sprint":
		return &sprintPlaceholderAdapter{svc: cli.GetSprintService()}
	default:
		return nil
	}
}

// ─── Placeholder adapters ─────────────────────────────────────────────────────
// Placeholder adapters remain entity-specific because each generates different
// placeholder maps (task vs feature vs epic vs bug vs change-card fields).

type taskPlaceholderAdapter struct {
	svc *services.TaskService
}

func (a *taskPlaceholderAdapter) GeneratePlaceholders(ctx context.Context, key string) (map[string]string, error) {
	task, err := a.svc.GetTask(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("failed to get task %s for placeholders: %w", key, err)
	}
	return config.TaskPlaceholders(task), nil
}

type featurePlaceholderAdapter struct {
	svc *services.FeatureService
}

func (a *featurePlaceholderAdapter) GeneratePlaceholders(ctx context.Context, key string) (map[string]string, error) {
	feature, err := a.svc.GetFeature(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("failed to get feature %s for placeholders: %w", key, err)
	}
	return config.FeaturePlaceholders(feature), nil
}

type epicPlaceholderAdapter struct {
	svc *services.EpicService
}

func (a *epicPlaceholderAdapter) GeneratePlaceholders(ctx context.Context, key string) (map[string]string, error) {
	epic, err := a.svc.GetEpic(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("failed to get epic %s for placeholders: %w", key, err)
	}
	placeholders := config.EpicPlaceholders(epic)
	a.svc.ApplyBaseCommitPlaceholder(ctx, epic, placeholders)
	return placeholders, nil
}

type bugPlaceholderAdapter struct {
	svc *services.BugService
}

func (a *bugPlaceholderAdapter) GeneratePlaceholders(ctx context.Context, key string) (map[string]string, error) {
	bug, err := a.svc.GetBug(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("failed to get bug %s for placeholders: %w", key, err)
	}
	return config.BugPlaceholders(bug), nil
}

type changeCardPlaceholderAdapter struct {
	svc *services.ChangeCardService
}

func (a *changeCardPlaceholderAdapter) GeneratePlaceholders(ctx context.Context, key string) (map[string]string, error) {
	card, err := a.svc.GetChangeCard(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("failed to get change card %s for placeholders: %w", key, err)
	}
	return config.ChangeCardPlaceholders(card), nil
}

type techDebtPlaceholderAdapter struct {
	svc *services.TechDebtService
}

type questionPlaceholderAdapter struct{ svc questionServicer }

func (a *questionPlaceholderAdapter) GeneratePlaceholders(ctx context.Context, key string) (map[string]string, error) {
	question, err := a.svc.GetQuestion(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("failed to get question %s for placeholders: %w", key, err)
	}
	state, err := models.DecodeQuestionState(question.ContextData)
	if err != nil {
		return nil, fmt.Errorf("decode Question state for placeholders: %w", err)
	}
	if state == nil || state.CurrentResponder() == "" {
		return nil, fmt.Errorf("Question %s has no current responder", key)
	}
	vars := config.EntityPlaceholders(question)
	vars["summary"] = question.Summary
	vars["requester"] = question.Requester
	vars["current_responder"] = state.CurrentResponder()
	return vars, nil
}

func (a *techDebtPlaceholderAdapter) GeneratePlaceholders(ctx context.Context, key string) (map[string]string, error) {
	td, err := a.svc.GetTechDebt(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("failed to get tech-debt %s for placeholders: %w", key, err)
	}
	return config.TechDebtPlaceholders(td), nil
}

type sprintPlaceholderAdapter struct {
	svc *services.SprintService
}

func (a *sprintPlaceholderAdapter) GeneratePlaceholders(ctx context.Context, key string) (map[string]string, error) {
	sprint, err := a.svc.GetSprint(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("failed to get sprint %s for placeholders: %w", key, err)
	}
	return config.EntityPlaceholders(sprint), nil
}

// ─── compile-time interface assertions ────────────────────────────────────────

var (
	// Services satisfy EntityTransitioner directly (no adapter needed).
	_ runner.EntityTransitioner = (*services.TaskService)(nil)
	_ runner.EntityTransitioner = (*services.FeatureService)(nil)
	_ runner.EntityTransitioner = (*services.EpicService)(nil)
	_ runner.EntityTransitioner = (*services.BugService)(nil)
	_ runner.EntityTransitioner = (*services.ChangeCardService)(nil)
	_ runner.EntityTransitioner = (*services.TechDebtService)(nil)
	_ runner.EntityTransitioner = (*services.QuestionService)(nil)
	_ runner.EntityTransitioner = (*services.SprintService)(nil)

	// Placeholder adapters remain entity-specific.
	_ runner.PlaceholderGenerator = (*taskPlaceholderAdapter)(nil)
	_ runner.PlaceholderGenerator = (*featurePlaceholderAdapter)(nil)
	_ runner.PlaceholderGenerator = (*epicPlaceholderAdapter)(nil)
	_ runner.PlaceholderGenerator = (*bugPlaceholderAdapter)(nil)
	_ runner.PlaceholderGenerator = (*changeCardPlaceholderAdapter)(nil)
	_ runner.PlaceholderGenerator = (*techDebtPlaceholderAdapter)(nil)
	_ runner.PlaceholderGenerator = (*questionPlaceholderAdapter)(nil)
	_ runner.PlaceholderGenerator = (*sprintPlaceholderAdapter)(nil)
)
