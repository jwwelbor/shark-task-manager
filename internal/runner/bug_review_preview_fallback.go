package runner

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/models"
)

func fullFreshCapturePreview(ctx context.Context, stage spawnStage, capture parentCaptureResult) (*ReviewPreview, error) {
	var scope bugCandidateScope
	if err := decodeReviewJSON(capture.Scope, &scope); err != nil {
		return nil, err
	}
	receipt, exists, err := gaterun.ReadCaptureReceipt(capture.RunDir)
	if err != nil || !exists {
		return nil, fmt.Errorf("parent capture unavailable")
	}
	req := gatepersist.Request{RunDir: capture.RunDir, RunID: receipt.RunID, EntityKey: stage.key, EntityType: models.EntityTypeBug, Gate: "code_review", SourceStatus: receipt.SourceStatus}
	if err := verifyCapturedCandidate(ctx, req, scope, capture.Scope); err != nil {
		return nil, err
	}
	ob, err := resolveSuccessorObligations(ctx, req, scope)
	if err != nil {
		return nil, err
	}
	extra := ob.extra
	result := &ReviewPreview{RunID: receipt.RunID, CandidateCommit: scope.CandidateCommit, CandidateTree: scope.CandidateTree, ScopeDigest: receipt.ScopeDigest, Units: []ReviewPreviewUnit{}, SuccessorOnlyPaths: extra, SuccessorOnlyCount: len(extra), Reviewers: []string{}, CarryUnits: map[string][]bugCarriedUnit{}}
	result.SourceDrift = verifyBugCandidate(ctx, filepath.Join(receipt.SourceRoot, scope.RuntimeProject), capture.Scope) != nil
	for _, angle := range reviewAngleNames {
		result.Reviewers = append(result.Reviewers, angle)
		for _, path := range scope.ChangedFiles {
			result.Units = append(result.Units, ReviewPreviewUnit{Path: path, Angle: angle, Disposition: "fresh", Reason: "parent preview unavailable"})
		}
	}
	result.FreshCount = len(scope.ChangedFiles)
	return result, nil
}
