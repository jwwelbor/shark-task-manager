package commands

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	"time"

	cli "github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/runner"
)

// runCheckout is a worktree this invocation created. A nil value means none.
type runCheckout struct {
	creator    runner.WorktreeCreator
	path       string
	entityType string
}

// cleanup retains a bug worktree for evidence and review and removes any
// other automatically created one. Warnings go to the supplied writer, which
// production passes as stderr so `--json` stdout stays machine-readable.
func (c *runCheckout) cleanup(warn io.Writer) {
	if c == nil {
		return
	}
	if c.entityType == "bug" {
		fmt.Fprintf(warn, "bug worktree retained for evidence and review: %s\n", c.path)
		return
	}
	if err := c.creator.RemoveWorktree(context.Background(), c.path); err != nil {
		fmt.Fprintf(warn, "warning: failed to remove worktree %s: %v\n", c.path, err)
	}
}

// launch resolves the working directory, builds the controller and runs it.
func (s *runInvocation) launch() error {
	projectRoot, err := cli.FindProjectRoot()
	if err != nil {
		return fmt.Errorf("failed to locate project root: %w", err)
	}
	workingDir, err := s.selectWorkingDir(projectRoot)
	if err != nil {
		return err
	}
	w := &s.wiring
	controller, err := runner.NewRunController(s.controllerDeps(s.entityType, w.transitioner, w.placeholders, w.actionSvc))
	if err != nil {
		return fmt.Errorf("failed to create run controller: %w", err)
	}
	opts, runCtx := s.runOptions(projectRoot, workingDir)
	result, err := controller.Run(runCtx, s.key, opts)
	if err != nil {
		return fmt.Errorf("run failed for %s: %w", s.key, err)
	}
	s.result = result
	return outputRunResult(result)
}

// runOptions builds the top-level run options and the context the controller
// runs under (the lease's, so a lost heartbeat cancels the run).
func (s *runInvocation) runOptions(projectRoot, workingDir string) (runner.RunOptions, context.Context) {
	opts := runner.RunOptions{
		DryRun: runDryRun, Verbose: runVerbose, WorkingDir: workingDir, RunID: s.runID,
		ProjectRoot: projectRoot, EntityType: s.entityType, Observability: s.obs,
		HarnessOverride: s.harness, Progress: s.rec.Observe,
	}
	runCtx := s.ctx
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
func (s *runInvocation) selectWorkingDir(projectRoot string) (string, error) {
	if s.entityType == "bug" && runWorktree && runWorkDir != "" {
		return "", fmt.Errorf("--worktree and --workdir cannot be combined; select one worker working directory")
	}
	workingDir := runWorkDir
	if runWorktree {
		var err error
		if workingDir, err = s.createWorktree(projectRoot); err != nil {
			return "", err
		}
	}
	if s.entityType == "bug" && (workingDir != "" || s.wiring.workflowSvc.ForLevel("bug").GetWorkflow().GetResultContract("plan_review") == config.ResultContractGateResultV1) {
		if err := runner.ValidateBugWorkingDir(s.ctx, projectRoot, workingDir); err != nil {
			return "", err
		}
	}
	return workingDir, nil
}

// createWorktree makes (or, for bugs, reuses) the run's worktree and records
// it for teardown. It returns the directory the worker should run in.
func (s *runInvocation) createWorktree(projectRoot string) (string, error) {
	creator := runner.NewGitWorktreeCreator()
	path, workingDir, err := s.worktreePaths(creator, projectRoot)
	if err != nil {
		return "", fmt.Errorf("failed to create worktree for %s: %w", s.key, err)
	}
	s.checkout = &runCheckout{creator: creator, path: path, entityType: s.entityType}
	if s.entityType != "bug" {
		return workingDir, nil
	}
	if workingDir, err = runner.BugWorktreeProjectRoot(s.ctx, projectRoot, path); err != nil {
		return "", fmt.Errorf("locate bug project in retained worktree %s: %w", path, err)
	}
	return workingDir, nil
}

func (s *runInvocation) worktreePaths(creator runner.WorktreeCreator, projectRoot string) (path, workingDir string, err error) {
	if s.entityType != "bug" {
		workingDir, path, err = setupWorktree(s.ctx, s.key, creator)
		return path, workingDir, err
	}
	if path, err = runner.RetainedBugWorktree(s.ctx, projectRoot, s.key); err != nil || path != "" {
		return path, path, err
	}
	var branch string
	path, branch = runner.WorktreePaths(filepath.Join(projectRoot, runner.DefaultWorktreeBaseDir), s.key, time.Now())
	return path, path, creator.CreateWorktree(s.ctx, projectRoot, path, branch)
}
