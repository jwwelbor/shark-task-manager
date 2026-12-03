package runner

import (
	"context"
	"fmt"

	"github.com/jwwelbor/shark-task-manager/internal/checkout"
	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

// bindResearchCheckout binds a selected working directory for a non-bug run
// whose workflow can consume a research report. The worker's cwd becomes the
// selected checkout's corresponding project root so report paths agree, and
// the registration is recorded for the shared transition reader. A run that
// cannot consume research evidence keeps its directory unchanged.
func (c *RunController) bindResearchCheckout(ctx context.Context, opts RunOptions, status, action string) (RunOptions, error) {
	if !needsResearchBinding(opts) {
		return opts, nil
	}
	if !researchActionCanTransition(action) || !services.CanReadResearchAt(c.workflowSvc.ForLevel(opts.EntityType), status) {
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
	if opts.CreatedWorktree != nil {
		binding := *opts.CreatedWorktree
		binding.Root = project
		handle, err := binding.Open(ctx)
		if err != nil {
			return opts, fmt.Errorf("verify created research checkout %q: %w", project, err)
		}
		_ = handle.Close()
		opts.ResearchCheckout = &binding
		return opts, nil
	}
	if project == parent {
		opts.researchParentSelected = true
		return opts, nil
	}
	binding, err := checkout.Bind(ctx, project)
	if err != nil {
		return opts, fmt.Errorf("bind research checkout %q: %w", project, err)
	}
	opts.ResearchCheckout = &binding
	return opts, nil
}

func needsResearchBinding(opts RunOptions) bool {
	return !opts.DryRun && opts.EntityType != "bug" && opts.WorkingDir != "" &&
		opts.ResearchCheckout == nil && !opts.researchParentSelected
}

func researchActionCanTransition(action string) bool {
	switch action {
	case config.ActionSpawnAgent, config.ActionCheckOrResume, config.ActionAdvanceStatus, config.ActionCascade:
		return true
	default:
		return false
	}
}

// researchLaunchProject requires a supplied directory to name the project
// itself. Shark-created worktrees start at the repository root.
func researchLaunchProject(ctx context.Context, opts RunOptions) (string, error) {
	if opts.CreatedWorktree == nil {
		if err := ValidateBugWorkingDir(ctx, opts.ProjectRoot, opts.WorkingDir); err != nil {
			return "", err
		}
	}
	return BugWorktreeProjectRoot(ctx, opts.ProjectRoot, opts.WorkingDir)
}
