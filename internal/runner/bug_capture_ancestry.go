package runner

import (
	"context"
	"fmt"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/gitutil"
)

// The caller first validates both parent receipts and their exact scopes.
func verifySnapshotSourceAncestry(ctx context.Context, root string, previous, current bugCandidateScope) error {
	if previous.Source == nil || current.Source == nil {
		return fmt.Errorf("mixed snapshot and ordinary candidates cannot carry")
	}
	run := func(args ...string) ([]byte, error) {
		return gitutil.Command(ctx, append([]string{"-c", "core.fsmonitor=false", "-C", root}, args...)...).Output()
	}
	if err := verifyCaptureParent(previous, run); err != nil {
		return err
	}
	if err := verifyCaptureParent(current, run); err != nil {
		return err
	}
	if _, err := run("merge-base", "--is-ancestor", previous.Source.SourceCommit, current.Source.SourceCommit); err != nil {
		return fmt.Errorf("captured source anchors are not ancestral")
	}
	return nil
}

func requireSnapshotCarryAncestry(ctx context.Context, req gatepersist.Request, previous *bugPredecessor, current bugCandidateScope) error {
	if !previous.captureBound || previous.scope.Source == nil || current.Source == nil {
		return fmt.Errorf("snapshot carry requires both capture receipts")
	}
	data, err := currentCaptureScope(req)
	if err != nil {
		return err
	}
	digest, err := boundCaptureDigest(req, current, data)
	if err != nil || digest == "" {
		return fmt.Errorf("current capture receipt unavailable")
	}
	return verifySnapshotSourceAncestry(ctx, current.ProjectRoot, previous.scope, current)
}

func requireLegacyCandidateAncestry(ctx context.Context, root, previous, current string) error {
	if err := gitutil.Command(ctx, "-c", "core.fsmonitor=false", "-C", root, "merge-base", "--is-ancestor", previous, current).Run(); err != nil {
		return fmt.Errorf("legacy predecessor is not a candidate ancestor")
	}
	return nil
}

func currentCaptureScope(req gatepersist.Request) ([]byte, error) {
	_, data, err := readBugEvidence(req, "bug_review_scope")
	if err != nil && len(req.EnvelopeJSON) == 0 {
		var exists bool
		data, exists, err = gaterun.ReadCaptureScope(req.RunDir)
		if err == nil && !exists {
			return nil, fmt.Errorf("capture scope unavailable")
		}
	}
	if err != nil {
		return nil, err
	}
	return data, nil
}
