package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gitutil"
)

// verifyCapturedCandidate trusts only the parent receipt and immutable snapshot;
// source drift does not alter the already frozen review.
func verifyCapturedCandidate(ctx context.Context, req gatepersist.Request, scope bugCandidateScope, data []byte) error {
	digest, err := boundCaptureDigest(req, scope, data)
	if err != nil || digest == "" || scope.Source == nil {
		return fmt.Errorf("parent capture binding unavailable")
	}
	if err := validateRetainedSnapshot(ctx, scope.Source.SourceRoot, scope); err != nil {
		return err
	}
	run := func(args ...string) ([]byte, error) {
		return gitutil.Command(ctx, append([]string{"-c", "core.fsmonitor=false", "-C", scope.ProjectRoot}, args...)...).Output()
	}
	if err := verifyCaptureParent(scope, run); err != nil {
		return err
	}
	if err := validateBugCandidateManifest(scope, run); err != nil {
		return err
	}
	if scope.SuccessorDelta != nil {
		if err := validateSuccessorDelta(ctx, scope.ProjectRoot, scope, run); err != nil {
			return err
		}
	}
	return nil
}

func verifyCaptureParent(scope bugCandidateScope, run bugGitRunner) error {
	parents, err := run("rev-list", "--parents", "-n", "1", scope.CandidateCommit)
	fields := strings.Fields(string(parents))
	if err != nil || len(fields) != 2 || fields[0] != scope.CandidateCommit || fields[1] != scope.Source.SourceCommit {
		return fmt.Errorf("snapshot parent does not match captured source")
	}
	return nil
}

// verifyPreReceiptSnapshot validates the parent-created Git candidate without
// re-reading mutable source contents after the snapshot has been frozen.
func verifyPreReceiptSnapshot(ctx context.Context, sourceRoot string, data []byte, selected []string) error {
	var scope bugCandidateScope
	if err := json.Unmarshal(data, &scope); err != nil || scope.Source == nil {
		return fmt.Errorf("captured snapshot scope unavailable")
	}
	if scope.Source.SourceRoot != sourceRoot || !slices.Equal(selected, []string(scope.Source.SelectedPaths)) {
		return fmt.Errorf("captured source or selected paths differ")
	}
	if err := validateRetainedSnapshot(ctx, sourceRoot, scope); err != nil {
		return err
	}
	run := func(args ...string) ([]byte, error) {
		return gitutil.Command(ctx, append([]string{"-c", "core.fsmonitor=false", "-C", scope.ProjectRoot}, args...)...).Output()
	}
	if err := verifyCaptureParent(scope, run); err != nil {
		return err
	}
	if err := validateBugCandidateManifest(scope, run); err != nil {
		return err
	}
	if scope.SuccessorDelta != nil {
		return validateSuccessorDelta(ctx, scope.ProjectRoot, scope, run)
	}
	return nil
}
