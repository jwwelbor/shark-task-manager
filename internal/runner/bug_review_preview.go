package runner

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

type ReviewPreviewUnit struct {
	Path        string `json:"path"`
	Angle       string `json:"angle"`
	Disposition string `json:"disposition"`
	Reason      string `json:"reason"`
}
type ReviewPreview struct {
	RunID              string                      `json:"run_id"`
	CandidateCommit    string                      `json:"candidate_commit"`
	CandidateTree      string                      `json:"candidate_tree"`
	ScopeDigest        string                      `json:"scope_digest"`
	SourceDrift        bool                        `json:"source_drift"`
	Units              []ReviewPreviewUnit         `json:"units"`
	FreshCount         int                         `json:"fresh_count"`
	CarriedCount       int                         `json:"carried_count"`
	ReopenedCount      int                         `json:"reopened_count"`
	SuccessorOnlyPaths []string                    `json:"successor_only_paths"`
	SuccessorOnlyCount int                         `json:"successor_only_count"`
	Reviewers          []string                    `json:"reviewers"`
	CarryUnits         map[string][]bugCarriedUnit `json:"carry_units"`
	Assignments        *reviewAssignments          `json:"review_assignments,omitempty"`
}

// PreviewBugReview evaluates only explicit host-supplied obligations. It reads
// immutable evidence and never writes or grants credit.
func PreviewBugReview(ctx context.Context, root, run, key string, notes gatepersist.NoteReader, history gatepersist.HistoryReader, wf *workflow.Service) (*ReviewPreview, error) {
	if notes == nil || history == nil || wf == nil {
		return nil, fmt.Errorf("preview history is unavailable")
	}
	ctx = withReviewEvaluationRun(context.WithValue(newReviewEvaluation(ctx), reviewWorkPhaseKey{}, "preview"), run)
	credit := &bugCredit{notes: notes, history: history, normalize: wf.NormalizeStatus, resolve: BugApprovalTargetResolver(wf), route: bugOutcomeResolver(wf)}
	return previewBugReviewWithCredit(ctx, root, run, key, credit)
}

func previewBugReviewWithCredit(ctx context.Context, root, run, key string, credit *bugCredit) (*ReviewPreview, error) {
	capture, err := loadPreviewCapture(ctx, root, run, key)
	if err != nil {
		return nil, err
	}
	req, scope, data, receipt, units := capture.req, capture.scope, capture.data, capture.receipt, capture.units
	seed, seedErr := credit.latestReviewSeed(ctx, req, scope.BaseCommit, scope.RepairPlanSHA256)
	reason := previewUnavailableReason(seedErr)
	if seedErr == nil && !matchesCaptureSeed(receipt, seed) {
		seed, reason = nil, "captured predecessor differs"
	}
	result := &ReviewPreview{RunID: run, CandidateCommit: scope.CandidateCommit, CandidateTree: scope.CandidateTree, ScopeDigest: receipt.ScopeDigest, Units: []ReviewPreviewUnit{}, SuccessorOnlyPaths: []string{}, Reviewers: []string{}, CarryUnits: map[string][]bugCarriedUnit{}}
	result.SourceDrift = verifyBugCandidate(ctx, filepath.Join(receipt.SourceRoot, scope.RuntimeProject), data) != nil
	if err := evaluatePreview(ctx, req, scope, credit, seed, units, result, capture, reason); err != nil {
		return nil, err
	}
	return result, nil
}

func previewUnavailableReason(err error) string {
	for _, known := range []error{errReviewPredecessorPlan, errReviewForcedHistory, errReviewPredecessorBaseline, errReviewUnknownScope, errReviewUnverifiedEvidence} {
		if errors.Is(err, known) {
			return known.Error()
		}
	}
	return "validated predecessor unavailable"
}

func matchesCaptureSeed(r *gaterun.CaptureReceipt, seed *reviewPredecessorSeed) bool {
	return seed != nil && r.PredecessorRun == seed.RunID && r.PredecessorOperation == seed.OperationDigest && r.PredecessorCommit == seed.Commit && r.PredecessorTree == seed.Tree && r.PredecessorSource == seed.SourceCommit
}

type previewCapture struct {
	req     gatepersist.Request
	scope   bugCandidateScope
	data    []byte
	receipt *gaterun.CaptureReceipt
	units   previewProposals
}

func loadPreviewCapture(ctx context.Context, root, run, key string) (previewCapture, error) {
	var result previewCapture
	dir, err := gaterun.ExistingRunDir(root, run)
	if err != nil {
		return result, err
	}
	receipt, exists, err := gaterun.ReadCaptureReceipt(dir)
	if err != nil || !exists || !previewReceiptMatches(receipt, run, key) {
		return result, fmt.Errorf("parent capture receipt unavailable")
	}
	data, exists, err := gaterun.ReadCaptureScope(dir)
	if err != nil || !exists {
		return result, fmt.Errorf("parent capture scope unavailable")
	}
	var scope bugCandidateScope
	if err := decodeReviewJSON(data, &scope); err != nil {
		return result, err
	}
	req := gatepersist.Request{RunDir: dir, RunID: run, EntityKey: key, EntityType: models.EntityTypeBug, Gate: "code_review", SourceStatus: receipt.SourceStatus, EvidenceRoot: filepath.Join(receipt.CandidateRoot, scope.RuntimeProject)}
	if err := verifyCapturedCandidate(ctx, req, scope, data); err != nil {
		return result, err
	}
	units, err := loadPreviewUnits(dir, receipt)
	if err != nil {
		return result, err
	}
	return previewCapture{req: req, scope: scope, data: data, receipt: receipt, units: units}, nil
}

func loadPreviewUnits(dir string, receipt *gaterun.CaptureReceipt) (previewProposals, error) {
	proposals, exists, err := gaterun.ReadCaptureUnits(dir)
	if err != nil || !exists || receipt.UnitsDigest == "" || coverageDigest(proposals) != receipt.UnitsDigest {
		return nil, fmt.Errorf("parent review unit manifest unavailable")
	}
	return parsePreviewProposals(proposals)
}

func previewReceiptMatches(receipt *gaterun.CaptureReceipt, run, key string) bool {
	return receipt.RunID == run && receipt.EntityKey == key
}
