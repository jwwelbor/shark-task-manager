package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/models"
)

func fullFreshCapturePreview(ctx context.Context, stage spawnStage, capture parentCaptureResult) (*ReviewPreview, error) {
	var scope bugCandidateScope
	if err := json.Unmarshal(capture.Scope, &scope); err != nil {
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
	result := &ReviewPreview{RunID: receipt.RunID, CandidateCommit: scope.CandidateCommit, CandidateTree: scope.CandidateTree, ScopeDigest: receipt.ScopeDigest, Units: []ReviewPreviewUnit{}, Reviewers: []string{}, CarryUnits: map[string][]bugCarriedUnit{}}
	result.SourceDrift = verifyBugCandidate(ctx, filepath.Join(receipt.SourceRoot, scope.RuntimeProject), capture.Scope) != nil
	for _, angle := range []string{"a", "b", "c", "d", "e", "f"} {
		result.Reviewers = append(result.Reviewers, angle)
		for _, path := range scope.ChangedFiles {
			result.Units = append(result.Units, ReviewPreviewUnit{Path: path, Angle: angle, Disposition: "fresh", Reason: "parent preview unavailable"})
		}
	}
	result.FreshCount = len(scope.ChangedFiles)
	return result, nil
}
