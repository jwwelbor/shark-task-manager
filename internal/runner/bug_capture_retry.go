package runner

import (
	"context"
	"fmt"
	"path/filepath"
	"reflect"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/models"
)

// reuseParentCapture never creates another candidate for an established run.
func reuseParentCapture(ctx context.Context, req parentCaptureRequest, dir, sourceRoot, relativeProject string) (parentCaptureResult, bool, error) {
	var result parentCaptureResult
	receipt, exists, err := gaterun.ReadCaptureReceipt(dir)
	if err != nil || !exists {
		return result, exists, err
	}
	if !retryCaptureIdentityMatches(receipt, req, sourceRoot) {
		return result, true, fmt.Errorf("capture retry conflicts with parent identity")
	}
	data, scope, err := loadRetryCaptureArtifacts(dir)
	if err != nil {
		return result, true, err
	}
	project := normalizedRuntimeProject(filepath.ToSlash(relativeProject))
	if normalizedRuntimeProject(scope.RuntimeProject) != project || normalizedRuntimeProject(scope.Source.RuntimeProject) != project {
		return result, true, fmt.Errorf("capture retry runtime project differs")
	}
	binding := gatepersist.Request{RunDir: dir, RunID: req.RunID, EntityKey: req.EntityKey, EntityType: models.EntityTypeBug, Gate: "code_review", SourceStatus: "code_review", Session: gatepersist.Session{ID: req.SessionID}}
	if err := verifyCapturedCandidate(ctx, binding, scope, data); err != nil {
		return result, true, err
	}
	result = parentCaptureResult{WorkingDir: filepath.Join(receipt.CandidateRoot, scope.RuntimeProject), RunDir: dir, MetadataPath: filepath.Join(dir, "capture-source.json"), Scope: data}
	return result, true, nil
}

func retryPredecessorMatches(r *gaterun.CaptureReceipt, req parentCaptureRequest) bool {
	if req.Predecessor == nil {
		if r.PredecessorRun != "" {
			return false
		}
	} else if !matchesCaptureSeed(r, req.Predecessor) {
		return false
	}
	return retryComparisonMatches(r, effectiveCaptureComparison(req))
}

func retryComparisonMatches(r *gaterun.CaptureReceipt, comp *reviewPredecessorSeed) bool {
	if comp == nil {
		return r.ComparisonRun == "" && r.PredecessorRun == ""
	}
	if r.ComparisonRun != "" {
		return r.ComparisonRun == comp.RunID && r.ComparisonOperation == comp.OperationDigest && r.ComparisonCommit == comp.Commit && r.ComparisonTree == comp.Tree && r.ComparisonSource == comp.SourceCommit
	}
	return matchesCaptureSeed(r, comp)
}

func retryCaptureIdentityMatches(r *gaterun.CaptureReceipt, req parentCaptureRequest, sourceRoot string) bool {
	return r.SourceRoot == sourceRoot && r.RunID == req.RunID && r.EntityKey == req.EntityKey && r.SessionID == req.SessionID && r.Baseline == req.Baseline && r.PlanDigest == req.PlanDigest && r.SelectionExplicit == (req.PathsFile != "") && retryPredecessorMatches(r, req)
}

func loadRetryCaptureArtifacts(dir string) ([]byte, bugCandidateScope, error) {
	var scope bugCandidateScope
	data, exists, err := gaterun.ReadCaptureScope(dir)
	if err != nil || !exists {
		return nil, scope, fmt.Errorf("capture retry scope unavailable")
	}
	if err := decodeReviewJSON(data, &scope); err != nil || scope.Source == nil {
		return nil, scope, fmt.Errorf("capture retry scope invalid")
	}
	source, exists, err := gaterun.ReadCaptureSource(dir)
	if err != nil || !exists {
		return nil, scope, fmt.Errorf("capture retry source metadata unavailable")
	}
	var metadata bugSourceSnapshot
	if err := decodeReviewJSON(source, &metadata); err != nil || !reflect.DeepEqual(metadata, *scope.Source) {
		return nil, scope, fmt.Errorf("capture retry source metadata differs")
	}
	return data, scope, nil
}
