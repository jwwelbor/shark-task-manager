package runner

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/gitutil"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/workercontrol"
)

func verifyAppliedComparisonCandidate(ctx context.Context, prior gatepersist.Request, summary bugIntervalSummary, event activeReviewEvent, hasFloor bool) (comparisonCandidate, error) {
	receipt, hasCapture, capErr := gaterun.ReadCaptureReceipt(prior.RunDir)
	if capErr != nil {
		return comparisonCandidate{}, capErr
	}
	if hasCapture {
		return verifyCapturedComparisonCandidate(ctx, prior, summary, receipt, event, hasFloor)
	}
	return verifyUncapturedComparisonCandidate(ctx, prior, summary, event)
}

func verifyCapturedComparisonCandidate(ctx context.Context, prior gatepersist.Request, summary bugIntervalSummary, receipt *gaterun.CaptureReceipt, event activeReviewEvent, _ bool) (comparisonCandidate, error) {
	seed, scope, err := verifyParentCaptureSeed(prior, summary, receipt)
	if err != nil {
		return comparisonCandidate{}, err
	}
	paid := capturedReviewPaidCoverage(ctx, prior, event)
	return comparisonCandidate{seed: seed, scope: scope, paid: paid}, nil
}

func capturedReviewPaidCoverage(ctx context.Context, prior gatepersist.Request, event activeReviewEvent) bool {
	if event.seed != nil {
		return true
	}
	_, hasCoverage, covErr := gaterun.ReadReviewCoverage(prior.RunDir)
	if covErr != nil || !hasCoverage {
		return false
	}
	if !event.rootVerified {
		if verifyBugEvidenceRoot(ctx, prior) != nil {
			return false
		}
	}
	return verifyCoverageReceipt(ctx, prior, prior.Role == gateresult.RoleSuccess) == nil
}

func verifyUncapturedComparisonCandidate(ctx context.Context, prior gatepersist.Request, summary bugIntervalSummary, event activeReviewEvent) (comparisonCandidate, error) {
	if event.seed != nil {
		scope, ok := eventReviewScope(event)
		if !ok {
			return comparisonCandidate{}, fmt.Errorf("retained coverage scope unavailable")
		}
		return comparisonCandidate{seed: event.seed, scope: scope, paid: true}, nil
	}
	_, hasCoverage, covErr := gaterun.ReadReviewCoverage(prior.RunDir)
	if covErr != nil {
		recovered, recErr := verifyUncapturedEnvelopeCandidate(ctx, prior, summary, event)
		if recErr == nil && recovered.seed != nil {
			recovered.paid = false
			return recovered, nil
		}
		return comparisonCandidate{}, covErr
	}
	if hasCoverage {
		return verifyCoverageComparisonCandidate(ctx, prior, summary, event.rootVerified)
	}
	return verifyUncapturedEnvelopeCandidate(ctx, prior, summary, event)
}

func resolveComparisonPrior(req gatepersist.Request, summary bugIntervalSummary, match *models.EntityHistory, state *gaterun.OperationState, event activeReviewEvent) (gatepersist.Request, error) {
	if event.prior != nil {
		return *event.prior, nil
	}
	return comparisonPriorRequest(req, summary, match, state)
}

func verifyCoverageComparisonCandidate(ctx context.Context, prior gatepersist.Request, summary bugIntervalSummary, rootVerified bool) (comparisonCandidate, error) {
	if !rootVerified {
		if err := verifyBugEvidenceRoot(ctx, prior); err != nil {
			return comparisonCandidate{}, err
		}
	}
	if err := verifyCoverageReceipt(ctx, prior, prior.Role == gateresult.RoleSuccess); err != nil {
		return comparisonCandidate{}, err
	}
	seed := capturePredecessorSeed(prior, summary)
	scope, ok := eventReviewScope(activeReviewEvent{prior: &prior})
	if seed == nil || !ok {
		return comparisonCandidate{}, fmt.Errorf("retained coverage scope unavailable")
	}
	return comparisonCandidate{seed: seed, scope: scope, paid: true}, nil
}

func verifyUncapturedEnvelopeCandidate(ctx context.Context, prior gatepersist.Request, summary bugIntervalSummary, event activeReviewEvent) (comparisonCandidate, error) {
	envelope, err := workercontrol.Decode(prior.EnvelopeJSON)
	if err != nil {
		return comparisonCandidate{}, err
	}
	if !hasBugEvidence(envelope.Evidence, "bug_review_scope") {
		if prior.Role == gateresult.RoleSuccess {
			return comparisonCandidate{}, fmt.Errorf("bug_review_scope evidence is required")
		}
		return comparisonCandidate{}, nil
	}
	seed, scope, err := verifyUncapturedScopeSeed(ctx, prior, summary, envelope.Evidence, event.rootVerified)
	if err != nil {
		return comparisonCandidate{}, err
	}
	paid := prior.Role == gateresult.RoleSuccess && !event.unknown
	if !paid && prior.Role == gateresult.RoleSuccess && !errors.Is(event.unknownCause, errReviewUnverifiedEvidence) {
		paid = verifyBugReviewEvidence(ctx, prior, nil) == nil
	}
	return comparisonCandidate{seed: seed, scope: scope, paid: paid}, nil
}

func verifyUncapturedScopeSeed(ctx context.Context, prior gatepersist.Request, summary bugIntervalSummary, refs []workercontrol.EvidenceRef, rootVerified bool) (*reviewPredecessorSeed, bugCandidateScope, error) {
	var scope bugCandidateScope
	if !rootVerified {
		if err := verifyBugEvidenceRoot(ctx, prior); err != nil {
			return nil, scope, err
		}
	}
	_, scopeData, err := readBugEvidence(prior, "bug_review_scope")
	if err != nil {
		return nil, scope, err
	}
	if err := decodeReviewJSON(scopeData, &scope); err != nil {
		return nil, scope, err
	}
	if scope.Source != nil {
		return nil, scope, fmt.Errorf("uncaptured review cannot claim isolated snapshot")
	}
	if err := verifyUncapturedScopePlan(prior, refs, scope); err != nil {
		return nil, scope, err
	}
	if err := verifyUncapturedScopeGit(ctx, prior, scope); err != nil {
		return nil, scope, err
	}
	return &reviewPredecessorSeed{
		RunID:           summary.RunID,
		OperationDigest: summary.Digest,
		Commit:          scope.CandidateCommit,
		Tree:            scope.CandidateTree,
		SourceCommit:    scope.CandidateCommit,
		PlanDigest:      scope.RepairPlanSHA256,
		Baseline:        scope.BaseCommit,
	}, scope, nil
}

func verifyUncapturedScopePlan(prior gatepersist.Request, refs []workercontrol.EvidenceRef, scope bugCandidateScope) error {
	if !hasBugEvidence(refs, "bug_repair_plan") {
		return nil
	}
	baseline, err := readBugBaseline(prior)
	if err != nil {
		return err
	}
	if scope.BaseCommit != baseline {
		return fmt.Errorf("review scope baseline differs from approved baseline")
	}
	planRef, err := findBugEvidence(prior, "bug_repair_plan")
	if err != nil {
		return err
	}
	if !strings.EqualFold("sha256:"+scope.RepairPlanSHA256, planRef.Summary) {
		return fmt.Errorf("review scope plan revision differs from approved plan")
	}
	return nil
}

func verifyUncapturedScopeGit(ctx context.Context, prior gatepersist.Request, scope bugCandidateScope) error {
	repo, _, err := candidateRepository(ctx, bugEvidenceProject(prior))
	if err != nil {
		return err
	}
	run := func(args ...string) ([]byte, error) {
		return gitutil.Command(ctx, append([]string{"-c", "core.fsmonitor=false", "-C", repo}, args...)...).Output()
	}
	return validateBugGitIdentity(scope, run)
}

func comparisonPriorRequest(req gatepersist.Request, summary bugIntervalSummary, match *models.EntityHistory, state *gaterun.OperationState) (gatepersist.Request, error) {
	var source string
	if match != nil {
		var err error
		source, err = activeHistorySource(req, summary)
		if err != nil {
			return gatepersist.Request{}, err
		}
	} else {
		source = state.SourceStatus
	}
	dir, data, err := intervalEventArtifacts(req, summary, source)
	if err != nil {
		return gatepersist.Request{}, err
	}
	return reviewPriorRequest(req, summary, dir, data)
}
