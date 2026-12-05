package commands

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/checkout"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/runner"
)

// createdCheckoutFile is the legacy per-stage ownership record. New
// invocations publish their owner in the registration journal before launch.
const createdCheckoutFile = "created-checkout.json"

type createdCheckout struct {
	Path string `json:"path"`
}

// runCheckout is a worktree this invocation created. A nil value means none.
type runCheckout struct {
	creator    runner.WorktreeCreator
	path       string
	entityType string
	binding    checkout.Binding
	branch     string
	active     *os.File
}

// cleanup retains a bug worktree for evidence and review, retains a checkout
// whose accepted result still has a transition to apply, and removes any other
// automatically created one. Warnings go to the supplied writer, which
// production passes as stderr so `--json` stdout stays machine-readable.
func (c *runCheckout) cleanup(warn io.Writer, projectRoot string, result *runner.RunResult) {
	if c == nil {
		return
	}
	if c.entityType == "bug" {
		fmt.Fprintf(warn, "bug worktree retained for evidence and review: %s\n", c.path)
		return
	}
	if c.active != nil {
		if err := c.active.Close(); err != nil {
			// Discard the advisory write error so cleanup can continue after close fails.
			_, _ = fmt.Fprintf(warn, "warning: release checkout creator lock for %s: %v\n", c.path, err)
		}
	}
	if result != nil && result.Outstanding != nil {
		c.retainForResume(warn, result.Outstanding)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := c.cleanupOwned(ctx, projectRoot); err != nil {
		// Discard the advisory write error so the completed run result remains intact.
		_, _ = fmt.Fprintf(warn, "warning: %v\n", err)
	}
}

// retainForResume keeps the checkout and tells the operator how to finish.
func (c *runCheckout) retainForResume(warn io.Writer, o *runner.OutstandingTransition) {
	if o.RecoveryUncertain {
		// Discard the write error because checkout retention already took effect.
		_, _ = fmt.Fprintf(warn, "worktree retained: recovery state for %s (run %s) is uncertain; inspect parent run records before resuming; checkout %s\n", o.EntityKey, o.RunID, o.CheckoutPath)
		return
	}
	// Discard the write error because checkout retention already took effect.
	_, _ = fmt.Fprintf(warn, "worktree retained: accepted result for %s (run %s) has an outstanding research transition; checkout %s\n", o.EntityKey, o.RunID, o.CheckoutPath)
	// Discard the write error because resume guidance does not change the saved result.
	_, _ = fmt.Fprintf(warn, "claim %s for a new active session, then resume: shark run %s --resume-run=%s --session=<active-session-id>\n", o.EntityKey, o.EntityKey, o.RunID)
}

func (c *runCheckout) publishOwner(ctx context.Context, projectRoot string) error {
	journal, err := gaterun.LockCheckoutRuns(ctx, projectRoot, c.binding)
	if err != nil {
		return err
	}
	defer func() { _ = journal.Close() }()
	if err := c.binding.VerifyCreatedWorktree(ctx, c.path); err != nil {
		return err
	}
	if c.branch != "" {
		if err := c.binding.VerifyCreatedProvenance(ctx, projectRoot, c.branch); err != nil {
			return err
		}
	}
	c.active, err = journal.HoldCreator()
	if err != nil {
		return err
	}
	return journal.RecordOwner(gaterun.CheckoutOwner{Path: c.binding.Root})
}

func createdCheckoutPath(projectRoot, runID string) (string, error) {
	dir, err := gaterun.RunDir(projectRoot, runID)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, createdCheckoutFile), nil
}

func verifyCheckoutRegistration(ctx context.Context, binding checkout.Binding) error {
	handle, err := binding.Open(ctx)
	if err != nil {
		return err
	}
	return handle.Close()
}

// authorizeResume rejects a --workdir override and verifies the session
// before --resume-run has any effect. The run identity, not this invocation,
// owns the checkout a resumed non-bug research result is read from.
func authorizeResume(ctx context.Context, entityType, entityKey string) error {
	if runWorkDir != "" && entityType != "bug" {
		return fmt.Errorf("--workdir cannot be combined with --resume-run: the run identity records the checkout the result was accepted from; drop --workdir")
	}
	if runSession == "" {
		return fmt.Errorf("--resume-run requires --session=<authorized-session-id>")
	}
	// REQ-F-002 authorization gate: --session must name the ACTIVE claim/lease
	// session on this entity, verified before any coordinator call or write.
	if err := verifyClaimSession(ctx, entityType, entityKey, runSession); err != nil {
		return fmt.Errorf("resume-run authorization failed: %w", err)
	}
	return nil
}

// reapAfterResume removes the checkout Shark created for a run once the
// resumed transition applied. A failure only warns: the transition is done.
func reapAfterResume(ctx context.Context, projectRoot, runID string, out *resumeRunOutput) {
	if !out.transitionApplied {
		return
	}
	if err := reapCreatedCheckout(ctx, runner.NewGitWorktreeCreator(), projectRoot, runID); err != nil {
		// Discard the write error because the resumed transition already took effect.
		_, _ = fmt.Fprintf(os.Stderr, "warning: %v\n", err)
	}
}
