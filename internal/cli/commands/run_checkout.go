package commands

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/jwwelbor/shark-task-manager/internal/checkout"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/runner"
)

// createdCheckoutFile records, beside a run's sidecars, that Shark itself
// created the checkout the run read from. A resume removes only a checkout
// with this record; a user-selected --workdir never has one.
const createdCheckoutFile = "created-checkout.json"

type createdCheckout struct {
	Path string `json:"path"`
}

// runCheckout is a worktree this invocation created. A nil value means none.
type runCheckout struct {
	creator    runner.WorktreeCreator
	path       string
	entityType string
}

// cleanup retains a bug worktree for evidence and review, retains a checkout
// whose accepted result still has a transition to apply, and removes any other
// automatically created one. Warnings go to the supplied writer, which
// production passes as stderr so `--json` stdout stays machine-readable.
func (c *runCheckout) cleanup(warn io.Writer, projectRoot, session string, result *runner.RunResult) {
	if c == nil {
		return
	}
	if c.entityType == "bug" {
		fmt.Fprintf(warn, "bug worktree retained for evidence and review: %s\n", c.path)
		return
	}
	if result != nil && result.Outstanding != nil {
		c.retainForResume(warn, projectRoot, session, result.Outstanding)
		return
	}
	if err := c.creator.RemoveWorktree(context.Background(), c.path); err != nil {
		fmt.Fprintf(warn, "warning: failed to remove worktree %s: %v\n", c.path, err)
	}
}

// retainForResume keeps the checkout and tells the operator how to finish.
func (c *runCheckout) retainForResume(warn io.Writer, projectRoot, session string, o *runner.OutstandingTransition) {
	if err := writeCreatedCheckout(projectRoot, o.RunID, c.path); err != nil {
		fmt.Fprintf(warn, "warning: could not record created checkout for %s: %v\n", o.RunID, err)
	}
	fmt.Fprintf(warn, "worktree retained: accepted result for %s (run %s) has an outstanding research transition; checkout %s\n", o.EntityKey, o.RunID, c.path)
	fmt.Fprintf(warn, "resume: shark run %s --resume-run=%s --session=%s\n", o.EntityKey, o.RunID, session)
}

func createdCheckoutPath(projectRoot, runID string) (string, error) {
	dir, err := gaterun.RunDir(projectRoot, runID)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, createdCheckoutFile), nil
}

func writeCreatedCheckout(projectRoot, runID, path string) error {
	file, err := createdCheckoutPath(projectRoot, runID)
	if err != nil {
		return err
	}
	if path, err = filepath.Abs(path); err != nil {
		return err
	}
	data, err := json.Marshal(createdCheckout{Path: path})
	if err != nil {
		return err
	}
	return os.WriteFile(file, data, 0o600)
}

// reapCreatedCheckout removes the checkout Shark created for a run once its
// transition has applied. It removes nothing unless a created-checkout record
// exists AND the run identity's bound checkout is that same path and still
// opens as the registered checkout, so a user-selected or replaced checkout
// survives.
func reapCreatedCheckout(ctx context.Context, creator runner.WorktreeCreator, projectRoot, runID string) error {
	file, err := createdCheckoutPath(projectRoot, runID)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(file)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var rec createdCheckout
	if err := json.Unmarshal(data, &rec); err != nil {
		return fmt.Errorf("decode %s: %w", createdCheckoutFile, err)
	}
	if err := verifyCreatedOwnership(ctx, projectRoot, runID, rec.Path); err != nil {
		return fmt.Errorf("keeping checkout %s: %w", rec.Path, err)
	}
	if err := creator.RemoveWorktree(ctx, rec.Path); err != nil {
		return fmt.Errorf("remove created checkout %s: %w", rec.Path, err)
	}
	return os.Remove(file)
}

func verifyCreatedOwnership(ctx context.Context, projectRoot, runID, path string) error {
	dir, err := gaterun.RunDir(projectRoot, runID)
	if err != nil {
		return err
	}
	identity, exists, err := gaterun.ReadIdentity(dir)
	if err != nil || !exists {
		return fmt.Errorf("run identity unavailable: %v", err)
	}
	binding, err := checkout.Decode(identity.EvidenceRoot)
	if err != nil || binding == nil {
		return fmt.Errorf("run identity has no checkout binding")
	}
	if !withinCheckout(path, binding.Root) {
		return fmt.Errorf("run identity is bound to %s, not the created checkout", binding.Root)
	}
	handle, err := binding.Open(ctx)
	if err != nil {
		return err
	}
	return handle.Close()
}

// withinCheckout reports whether root is the created checkout or a project
// directory inside it, comparing resolved paths.
func withinCheckout(created, root string) bool {
	base, err := filepath.EvalSymlinks(created)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(base, root)
	return err == nil && filepath.IsLocal(rel)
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
	if !out.Transitioned {
		return
	}
	if err := reapCreatedCheckout(ctx, runner.NewGitWorktreeCreator(), projectRoot, runID); err != nil {
		fmt.Fprintf(os.Stderr, "warning: %v\n", err)
	}
}
