package commands

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

func resolveApplyGate(ctx context.Context, deps applyResultDeps, workingDir *string) (*services.NextStatusInfo, string, error) {
	dir, err := gaterun.RunDir(deps.ProjectRoot, deps.RunID)
	if err != nil {
		return nil, "", err
	}
	state, found, err := gaterun.LoadOperationState(dir)
	if err != nil {
		return nil, "", err
	}
	if found && state.PersistenceState == gaterun.PersistenceStateTransitioned {
		next := &services.NextStatusInfo{}
		gate, err := useCompletedApplyIdentity(deps, next, workingDir)
		return next, gate, err
	}
	next, err := deps.Transitioner.GetNextStatus(ctx, deps.EntityKey)
	if err != nil {
		return nil, "", fmt.Errorf("get status for %s before --apply-result: %w", deps.EntityKey, err)
	}
	return next, next.CurrentStatus, nil
}

// A completed replay may name the original, now-absent path, but may not
// explicitly select a different project from its durable identity.
func verifyCompletedApplySelection(dir, parent, requested string) error {
	identity, found, err := gaterun.ReadIdentity(dir)
	if err != nil || !found {
		return fmt.Errorf("completed run has uncertain identity")
	}
	expected := parent
	if identity.EvidenceRoot != "" {
		expected = identity.EvidenceRoot
	}
	requested, err = replaySelectionPath(requested)
	if err != nil {
		return err
	}
	expected, err = replaySelectionPath(expected)
	if err != nil {
		return err
	}
	if requested != expected {
		return fmt.Errorf("selected checkout conflicts with completed run identity")
	}
	return nil
}

func replaySelectionPath(path string) (string, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(path)
	if os.IsNotExist(err) {
		return path, nil
	}
	return resolved, err
}

func authorizeResume(ctx context.Context, entityType, entityKey string) error {
	if runWorkDir != "" && entityType != "bug" {
		return fmt.Errorf("--workdir cannot be combined with --resume-run: the run identity records the checkout the result was accepted from; drop --workdir")
	}
	if runSession == "" {
		return fmt.Errorf("--resume-run requires --session=<authorized-session-id>")
	}
	if err := verifyClaimSession(ctx, entityType, entityKey, runSession); err != nil {
		return fmt.Errorf("resume-run authorization failed: %w", err)
	}
	return nil
}
