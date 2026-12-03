package runner

import (
	"context"
	"fmt"

	"github.com/jwwelbor/shark-task-manager/internal/checkout"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

// researchGatedLevels lists the levels whose research gate a run of the entity
// type can reach: its own level and, through cascades, the levels below it.
func researchGatedLevels(entityType string) []string {
	switch entityType {
	case workflow.LevelEpic:
		return []string{workflow.LevelEpic, workflow.LevelFeature, workflow.LevelTask}
	case workflow.LevelFeature:
		return []string{workflow.LevelFeature, workflow.LevelTask}
	default:
		return []string{entityType}
	}
}

// bindResearchCheckout binds a selected working directory for a non-bug run
// whose workflow can consume a research report. The worker's cwd becomes the
// selected checkout's corresponding project root so report paths agree, and
// the registration is recorded for the shared transition reader. A run that
// cannot consume research evidence keeps its directory unchanged.
func (c *RunController) bindResearchCheckout(ctx context.Context, opts RunOptions) (RunOptions, error) {
	if opts.EntityType == "bug" || opts.WorkingDir == "" || opts.ResearchCheckout != nil || !c.canConsumeResearch(opts.EntityType) {
		return opts, nil
	}
	project, err := researchLaunchProject(ctx, opts)
	if err != nil {
		return opts, fmt.Errorf("research working directory: %w", err)
	}
	parent, err := canonicalBugProject(opts.ProjectRoot)
	if err != nil {
		return opts, fmt.Errorf("resolve parent project: %w", err)
	}
	opts.WorkingDir = project
	if project == parent {
		return opts, nil // The parent itself: nothing separate to bind.
	}
	binding, err := checkout.Bind(ctx, project)
	if err != nil {
		return opts, fmt.Errorf("bind research checkout %q: %w", project, err)
	}
	opts.ResearchCheckout = &binding
	return opts, nil
}

func (c *RunController) canConsumeResearch(entityType string) bool {
	for _, level := range researchGatedLevels(entityType) {
		if services.HasResearchGate(c.workflowSvc.ForLevel(level)) {
			return true
		}
	}
	return false
}

// researchLaunchProject requires a supplied directory to name the project
// itself. Shark-created worktrees start at the repository root.
func researchLaunchProject(ctx context.Context, opts RunOptions) (string, error) {
	if !opts.CreatedWorktree {
		if err := ValidateBugWorkingDir(ctx, opts.ProjectRoot, opts.WorkingDir); err != nil {
			return "", err
		}
	}
	return BugWorktreeProjectRoot(ctx, opts.ProjectRoot, opts.WorkingDir)
}
