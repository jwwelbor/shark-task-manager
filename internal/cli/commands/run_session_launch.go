package commands

import (
	"context"
	"fmt"
	"path/filepath"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/checkout"
	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/runner"
)

type ownedRunWorktreeCreator interface {
	runner.WorktreeCreator
	CreateOwnedWorktree(context.Context, string, string, string) (checkout.Binding, error)
	RemoveBoundWorktree(context.Context, string, string, checkout.Binding) error
}

var newRunWorktreeCreator = func() ownedRunWorktreeCreator { return runner.NewGitWorktreeCreator() }

// launch resolves the working directory, builds the controller and runs it.
func (s *runInvocation) launch(ctx context.Context) error {
	projectRoot := s.project
	if projectRoot == "" {
		return fmt.Errorf("project root was not resolved before run launch")
	}
	ctx = s.activeContext(ctx)
	workingDir, err := s.selectWorkingDir(ctx, projectRoot)
	if err != nil {
		return err
	}
	w := &s.wiring
	controller, err := runner.NewRunController(s.controllerDeps(s.entityType, w.transitioner, w.placeholders, w.actionSvc))
	if err != nil {
		return fmt.Errorf("failed to create run controller: %w", err)
	}
	opts, runCtx := s.runOptions(ctx, projectRoot, workingDir)
	result, err := controller.Run(runCtx, s.key, opts)
	if err != nil {
		return fmt.Errorf("run failed for %s: %w", s.key, err)
	}
	s.result = result
	return outputRunResult(result)
}

// runOptions builds the top-level run options and the context the controller
// runs under (the lease's, so a lost heartbeat cancels the run).
func (s *runInvocation) runOptions(ctx context.Context, projectRoot, workingDir string) (runner.RunOptions, context.Context) {
	maxDispatches := 0
	if runOnce {
		maxDispatches = 1
	}
	opts := runner.RunOptions{
		DryRun: runDryRun, Verbose: runVerbose, WorkingDir: workingDir, RunID: s.runID,
		ProjectRoot: projectRoot, EntityType: s.entityType, Observability: s.obs,
		HarnessOverride: s.harness, Progress: s.rec.Observe,
		MaxDispatches: maxDispatches,
	}
	if s.checkout != nil && s.entityType != "bug" {
		opts.CreatedWorktree = &s.checkout.binding
	}
	runCtx := ctx
	if s.lease != nil {
		opts.SessionID = s.lease.sessionID
		if s.lease.ctx != nil {
			runCtx = s.lease.ctx
		}
	}
	return opts, runCtx
}

// selectWorkingDir applies --workdir / --worktree and, for bugs, validates
// the directory against the project.
func (s *runInvocation) selectWorkingDir(ctx context.Context, projectRoot string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if s.entityType == "bug" && runWorktree && runWorkDir != "" {
		return "", fmt.Errorf("--worktree and --workdir cannot be combined; select one worker working directory")
	}
	workingDir := runWorkDir
	if runWorktree {
		var err error
		if workingDir, err = s.createWorktree(ctx, projectRoot); err != nil {
			return "", err
		}
	}
	if err := s.validateSelectedBugDir(ctx, projectRoot, workingDir); err != nil {
		return "", err
	}
	return workingDir, nil
}

func (s *runInvocation) validateSelectedBugDir(ctx context.Context, projectRoot, workingDir string) error {
	if s.entityType == "bug" && (workingDir != "" || s.wiring.workflowSvc.ForLevel("bug").GetWorkflow().GetResultContract("development") == config.ResultContractGateResultV1) {
		return runner.ValidateBugWorkingDir(ctx, projectRoot, workingDir)
	}
	return nil
}

// createWorktree makes (or, for bugs, reuses) the run's worktree and records
// it for teardown. It returns the directory the worker should run in.
func (s *runInvocation) createWorktree(ctx context.Context, projectRoot string) (string, error) {
	creator := newRunWorktreeCreator()
	if s.entityType != "bug" {
		path, branch := runner.WorktreePaths(runner.DefaultWorktreeBaseDir, s.key, time.Now())
		path, err := filepath.Abs(path)
		if err != nil {
			return "", fmt.Errorf("resolve worktree path: %w", err)
		}
		binding, err := creator.CreateOwnedWorktree(ctx, projectRoot, path, branch)
		if err != nil {
			return "", fmt.Errorf("failed to create worktree for %s: %w", s.key, err)
		}
		s.checkout = &runCheckout{creator: creator, path: path, entityType: s.entityType, branch: branch, binding: binding}
		if err := s.checkout.publishOwner(ctx, projectRoot); err != nil {
			return "", fmt.Errorf("record created checkout %s: %w", path, err)
		}
		s.checkout.path = binding.Root
		return path, nil
	}
	path, _, _, err := s.worktreePaths(ctx, creator, projectRoot)
	if err != nil {
		return "", fmt.Errorf("failed to create worktree for %s: %w", s.key, err)
	}
	s.checkout = &runCheckout{creator: creator, path: path, entityType: s.entityType}
	workingDir, err := runner.BugWorktreeProjectRoot(ctx, projectRoot, path)
	if err != nil {
		return "", fmt.Errorf("locate bug project in retained worktree %s: %w", path, err)
	}
	return workingDir, nil
}

func (s *runInvocation) worktreePaths(ctx context.Context, creator runner.WorktreeCreator, projectRoot string) (path, workingDir, branch string, err error) {
	if s.entityType != "bug" {
		workingDir, path, branch, err = setupWorktreeWithBranch(ctx, s.key, creator)
		return
	}
	if path, err = runner.RetainedBugWorktree(ctx, projectRoot, s.key); err != nil || path != "" {
		return path, path, "", err
	}
	path, branch = runner.WorktreePaths(filepath.Join(projectRoot, runner.DefaultWorktreeBaseDir), s.key, time.Now())
	return path, path, branch, creator.CreateWorktree(ctx, projectRoot, path, branch)
}

func (s *runInvocation) activeContext(ctx context.Context) context.Context {
	if s.lease != nil && s.lease.ctx != nil {
		return s.lease.ctx
	}
	return ctx
}
