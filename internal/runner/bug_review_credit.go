package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/models"
)

// Credit contract v1. A six-angle packet may omit a changed path from its
// fresh reviewed_files list only by declaring a carried unit for it. A carried
// unit is a file-local obligation with a closed input list. It is eligible
// only when the parent can independently verify the predecessor receipt, the
// predecessor angle's own direct inspection, unchanged Git tree entries for the
// path and every input, and an uninterrupted review history.
const bugCreditVersion = 1

var bugCreditOperationDigest = regexp.MustCompile(`^[0-9a-f]{64}$`)
var bugGateTransitionNote = regexp.MustCompile(`^gate (\S+) outcome (\S+) run \S+ operation [0-9a-f]{64}$`)

type bugCarriedUnit struct {
	Version              int            `json:"version"`
	Path                 reviewGitPath  `json:"path"`
	Obligation           string         `json:"obligation"`
	Inputs               reviewGitPaths `json:"inputs"`
	DynamicLookup        *bool          `json:"dynamic_lookup"`
	PredecessorCommit    string         `json:"predecessor_commit"`
	PredecessorRun       string         `json:"predecessor_run_id"`
	PredecessorOperation string         `json:"predecessor_operation_digest"`
}

// bugUnitVerifier performs the parent-side checks for one carried unit.
type bugUnitVerifier func(angle string, unit bugCarriedUnit) error

// bugCredit carries the parent-held readers needed to verify predecessor
// receipts. A nil value means no credit is available and every angle must list
// the full manifest.
type bugCredit struct {
	notes     gatepersist.NoteReader
	history   gatepersist.HistoryReader
	normalize func(string) string
	resolve   bugSuccessTarget
	route     bugOutcomeTarget
	// endID is the accepted successor's own code-review transition at
	// historical QA replay; only earlier evidence is replayed. Zero means the
	// interval runs to the latest history entry.
	endID                   int64
	scoped                  bool
	historyIndex            *reviewHistoryIndex
	historyIndexErr         error
	activeHistory           *activeReviewFindings
	activeHistoryErr        error
	activeHistoryLoaded     bool
	comparisonState         *comparisonFoldState
	comparisonErr           error
	historicalComparisonErr map[int64]error
}

func decodeBugSuccessorDelta(scope bugCandidateScope) (*bugSuccessorDelta, error) {
	if len(scope.SuccessorDelta) == 0 {
		return nil, nil
	}
	var delta bugSuccessorDelta
	if err := decodeStrict(scope.SuccessorDelta, &delta); err != nil {
		return nil, fmt.Errorf("decode predecessor comparison: %w", err)
	}
	return &delta, nil
}

func pathSet(paths []string) map[string]bool {
	set := make(map[string]bool, len(paths))
	for _, path := range paths {
		set[path] = true
	}
	return set
}

// checkBugAngleCoverage keeps the legacy full-manifest rule for packets without
// carried units and otherwise reconciles fresh and verified carried paths.
func checkBugAngleCoverage(name string, angle bugAngle, scope bugCandidateScope, verify bugUnitVerifier) error {
	return checkBugAngleCoverageWithContext(context.Background(), gatepersist.Request{}, name, angle, scope, verify)
}

func checkBugAngleCoverageWithContext(ctx context.Context, req gatepersist.Request, name string, angle bugAngle, scope bugCandidateScope, verify bugUnitVerifier) error {
	ob, err := resolveSuccessorObligations(ctx, req, scope)
	return checkBugAngleCoverageWithObligations(name, angle, scope, ob, err, verify)
}

func checkBugAngleCoverageWithObligations(name string, angle bugAngle, scope bugCandidateScope, ob successorObligations, obErr error, verify bugUnitVerifier) error {
	if len(angle.CarriedUnits) == 0 {
		return errors.Join(obErr, verifyDeclaredReviewPaths(angle.ReviewedFiles, ob.required))
	}
	if ob.delta == nil {
		// Absent or unreadable: no unit can be credited.
		return errors.Join(obErr, missingCoverageDelta(angle, scope))
	}
	var issues []error
	if obErr != nil {
		issues = append(issues, obErr)
	}
	if !angle.CrossFileFresh {
		issues = append(issues, fmt.Errorf("carried units require a fresh cross-file inspection declaration"))
	}
	if err := verifyDeclaredReviewPaths(angle.ReviewedFiles, nil); err != nil {
		issues = append(issues, err)
	}
	manifest, changed := pathSet(scope.ChangedFiles), pathSet(ob.effectiveChanged)
	fresh, carried := pathSet(angle.ReviewedFiles), make(map[string]bool, len(angle.CarriedUnits))
	issues = append(issues, carriedCoverageIssues(name, angle.CarriedUnits, ob.delta, manifest, changed, fresh, carried, verify)...)
	issues = append(issues, missingAnglePathGaps(scope.ChangedFiles, fresh, carried)...)
	issues = append(issues, missingAnglePathGaps(ob.extra, fresh, nil)...)
	return errors.Join(issues...)
}

func missingAnglePathGaps(paths []string, fresh, carried map[string]bool) []error {
	var issues []error
	for _, path := range paths {
		if !fresh[path] && !carried[path] {
			issues = append(issues, reviewGap(path, fmt.Errorf("coverage incomplete: missing %s", quoteReviewGitPath(path))))
		}
	}
	return issues
}

func carriedCoverageIssues(name string, units []bugCarriedUnit, delta *bugSuccessorDelta, manifest, changed, fresh, carried map[string]bool, verify bugUnitVerifier) []error {
	var issues []error
	for _, unit := range units {
		path := string(unit.Path)
		for _, issue := range checkCoverageUnit(name, unit, delta, manifest, changed, fresh, carried, verify) {
			issues = append(issues, reviewGap(path, issue))
		}
		carried[path] = true
	}
	return issues
}

func missingCoverageDelta(angle bugAngle, scope bugCandidateScope) error {
	issues := []error{verifyDeclaredReviewPaths(angle.ReviewedFiles, scope.ChangedFiles)}
	for _, unit := range angle.CarriedUnits {
		issues = append(issues, reviewGap(string(unit.Path), fmt.Errorf("carried unit %q: carried units require a captured successor delta", string(unit.Path))))
	}
	return errors.Join(issues...)
}

func checkCoverageUnit(name string, unit bugCarriedUnit, delta *bugSuccessorDelta, manifest, changed, fresh, carried map[string]bool, verify bugUnitVerifier) []error {
	path := string(unit.Path)
	if carried[path] {
		return []error{fmt.Errorf("carried unit %q is duplicated", path)}
	}
	var issues []error
	if fresh[path] {
		issues = append(issues, fmt.Errorf("path %q is both fresh and carried", path))
	}
	if err := checkCarriedShape(unit, delta, manifest, changed); err != nil {
		issues = append(issues, fmt.Errorf("carried unit %q: %w", path, err))
	} else if verify == nil {
		issues = append(issues, fmt.Errorf("carried unit %q: carried credit is unavailable without parent review history", path))
	} else if err := verify(name, unit); err != nil {
		issues = append(issues, fmt.Errorf("carried unit %q: %w", path, err))
	}
	return issues
}

func checkCarriedShape(unit bugCarriedUnit, delta *bugSuccessorDelta, manifest, changed map[string]bool) error {
	if (unit.Version != bugCreditVersion && unit.Version != 2) || unit.Obligation != "file_local" {
		return fmt.Errorf("unsupported credit version or obligation")
	}
	if unit.DynamicLookup == nil || *unit.DynamicLookup || unit.Inputs == nil {
		return fmt.Errorf("a closed input list without dynamic lookup is required")
	}
	if !unit.bindsPredecessor(delta) {
		return fmt.Errorf("predecessor identity does not match the captured successor delta")
	}
	return checkCarriedUnchanged(unit, manifest, changed)
}

func (u bugCarriedUnit) bindsPredecessor(delta *bugSuccessorDelta) bool {
	return u.PredecessorCommit == delta.PredecessorCommit && u.PredecessorRun != "" && bugCreditOperationDigest.MatchString(u.PredecessorOperation)
}

func checkCarriedUnchanged(unit bugCarriedUnit, manifest, changed map[string]bool) error {
	if !manifest[string(unit.Path)] || changed[string(unit.Path)] {
		return fmt.Errorf("path is outside the manifest or changed since the predecessor")
	}
	for _, input := range unit.Inputs {
		if changed[input] {
			return fmt.Errorf("declared input %q changed since the predecessor", input)
		}
	}
	return nil
}

func (c *bugCredit) hasParentReaders() bool {
	return c != nil && c.notes != nil && c.history != nil && c.resolve != nil
}

// verifier returns the parent-side unit verifier for one scope, or nil when no
// parent readers are available.
func (c *bugCredit) verifier(ctx context.Context, req gatepersist.Request, scope bugCandidateScope, units []bugCarriedUnit, preloaded ...previewCapture) bugUnitVerifier {
	if !c.hasParentReaders() {
		return nil
	}
	c = c.evaluationCredit(len(preloaded) != 0)
	delta, err := decodeBugSuccessorDelta(scope)
	if err != nil || delta == nil {
		return nil
	}
	memo := make(map[string]*bugPredecessor)
	failed := make(map[string]error)
	inspections := make(map[*bugPredecessor]map[string]reviewInspectionIndex)
	comparison := newReviewComparison(ctx, req, scope, units)
	comparison.usePreview(preloaded)
	return func(angle string, unit bugCarriedUnit) error {
		if err := comparison.declared(angle, unit); err != nil {
			return err
		}
		pred, err := c.memoizedPredecessor(ctx, req, unit, memo, failed)
		if err != nil {
			return err
		}
		if err := pred.matchesDelta(scope, delta); err != nil {
			return err
		}
		if err := comparison.verifyAncestry(pred, unit.Version); err != nil {
			return err
		}
		if err := pred.checkV2FindingImpact(unit, scope); err != nil {
			return err
		}
		if err := indexedDirectInspection(inspections, pred, angle, unit); err != nil {
			return err
		}
		return comparison.sameCarried(delta.PredecessorTree, scope.CandidateTree, unit)
	}
}

func (c *bugCredit) memoizedPredecessor(ctx context.Context, req gatepersist.Request, unit bugCarriedUnit, memo map[string]*bugPredecessor, failed map[string]error) (*bugPredecessor, error) {
	key := fmt.Sprintf("%d/%s/%s", unit.Version, unit.PredecessorRun, unit.PredecessorOperation)
	if err, found := failed[key]; found {
		return nil, err
	}
	if !hasReviewPredecessor(memo, unit) {
		observeReviewWork(ctx, reviewWorkEvent{kind: "predecessor-load", run: req.RunID, phase: req.Gate, operation: unit.PredecessorOperation, cutoff: c.endID})
	}
	pred, err := c.predecessorForVersion(ctx, req, unit, memo)
	if err != nil {
		failed[key] = err
	}
	return pred, err
}

func (p *bugPredecessor) checkV2FindingImpact(unit bugCarriedUnit, scope bugCandidateScope) error {
	if unit.Version != 2 {
		return nil
	}
	if p.scope.RepairPlanSHA256 != scope.RepairPlanSHA256 {
		return fmt.Errorf("predecessor plan differs from the current plan")
	}
	return p.requireUnaffectedUnit(unit)
}

func (c *bugCredit) predecessorFor(ctx context.Context, req gatepersist.Request, unit bugCarriedUnit, memo map[string]*bugPredecessor) (*bugPredecessor, error) {
	key := unit.PredecessorRun + "/" + unit.PredecessorOperation
	if pred, ok := memo[key]; ok {
		return pred, nil
	}
	pred, err := c.loadPredecessor(ctx, req, unit)
	if err != nil {
		return nil, err
	}
	memo[key] = pred
	return pred, nil
}

type bugPredecessor struct {
	findingImpacts []reviewGitPaths
	activeFindings *activeReviewFindings
	captureBound   bool
	scope          bugCandidateScope
	angles         map[string]bugAngle
}

func (p *bugPredecessor) matchesDelta(scope bugCandidateScope, delta *bugSuccessorDelta) error {
	if p.scope.CandidateCommit != delta.PredecessorCommit || p.scope.CandidateTree != delta.PredecessorTree || p.scope.BaseCommit != scope.BaseCommit {
		return fmt.Errorf("predecessor receipt does not bind the captured predecessor commit and baseline")
	}
	return nil
}

func (c *bugCredit) loadPredecessor(ctx context.Context, req gatepersist.Request, unit bugCarriedUnit) (*bugPredecessor, error) {
	meta, entry, err := c.findPredecessorReceipt(ctx, req, unit)
	if err != nil {
		return nil, err
	}
	if err := c.requireUninterrupted(ctx, req, entry); err != nil {
		return nil, err
	}
	data, evidenceRoot, err := readBugApprovalResult(ctx, req, meta, "code_review")
	if err != nil {
		return nil, fmt.Errorf("predecessor receipt: %w", err)
	}
	parent := filepath.Dir(filepath.Dir(filepath.Dir(req.RunDir)))
	return readBugPredecessorEvidence(ctx, req, parent, meta.RunID, evidenceRoot, data)
}

func readBugPredecessorEvidence(_ context.Context, req gatepersist.Request, parent, run, evidenceRoot string, data []byte) (*bugPredecessor, error) {
	prior := gatepersist.Request{
		EntityKey: req.EntityKey, EntityType: req.EntityType, Gate: "code_review", SourceStatus: "code_review",
		RunDir: filepath.Join(parent, ".shark", "runs", run), RunID: run, EvidenceRoot: evidenceRoot, EnvelopeJSON: data,
	}
	_, scopeData, err := readBugEvidence(prior, "bug_review_scope")
	if err != nil {
		return nil, fmt.Errorf("predecessor scope: %w", err)
	}
	var scope bugCandidateScope
	if err := decodeReviewJSON(scopeData, &scope); err != nil {
		return nil, err
	}
	_, angleData, err := readBugEvidence(prior, "bug_review_angles")
	if err != nil {
		return nil, fmt.Errorf("predecessor angles: %w", err)
	}
	var angles map[string]bugAngle
	if err := decodeReviewAngles(angleData, &angles); err != nil {
		return nil, fmt.Errorf("predecessor angle packet is invalid: %w", err)
	}
	if len(angles) != len(reviewAngleNames) {
		return nil, fmt.Errorf("predecessor angle packet is invalid")
	}
	return &bugPredecessor{scope: scope, angles: angles}, nil
}

// findPredecessorReceipt resolves the unit's run and operation digest against
// parent-held approval notes and applied history, never by filename order.
func (c *bugCredit) findPredecessorReceipt(ctx context.Context, req gatepersist.Request, unit bugCarriedUnit) (bugApprovalNote, *models.EntityHistory, error) {
	index, err := c.reviewHistory(ctx, req)
	if err != nil {
		return bugApprovalNote{}, nil, fmt.Errorf("predecessor history unavailable: %w", err)
	}
	spec := bugPriorSpec{"code_review", "bug_review_scope"}
	for _, note := range index.reviews {
		meta, ok := approvalNoteFor(note, unit)
		if !ok {
			continue
		}
		reason := gatepersist.BoundTransitionReason(spec.gate, meta.Outcome, meta.RunID, meta.Digest)
		for _, entry := range index.byReason[reason] {
			if matchesBugApprovalHistory(entry, spec, meta, c.normalize, c.resolve) {
				return meta, entry, nil
			}
		}
	}
	return bugApprovalNote{}, nil, fmt.Errorf("predecessor receipt is not a parent-applied code review pass for this entity")
}

func approvalNoteFor(note *models.EntityNote, unit bugCarriedUnit) (bugApprovalNote, bool) {
	var meta bugApprovalNote
	if note == nil || note.Metadata == nil || json.Unmarshal([]byte(*note.Metadata), &meta) != nil {
		return meta, false
	}
	return meta, meta.matches("code_review") && meta.RunID == unit.PredecessorRun && meta.Digest == unit.PredecessorOperation
}

// requireUninterrupted rejects a predecessor when a later gate result with a
// non-success outcome role, or a forced transition, occurred before the end of
// the review interval. Roles come from workflow configuration.
func (c *bugCredit) requireUninterrupted(ctx context.Context, req gatepersist.Request, pred *models.EntityHistory) error {
	index, err := c.reviewHistory(ctx, req)
	if err != nil {
		return fmt.Errorf("review interval is unverifiable: %w", err)
	}
	for _, entry := range index.history {
		if entry == nil || entry.ID <= pred.ID {
			continue
		}
		if c.interrupts(entry) {
			return fmt.Errorf("a rejection or forced transition occurred after the predecessor receipt")
		}
		if appliedCodeReview(entry) {
			return fmt.Errorf("a later review was applied after the predecessor receipt")
		}
	}
	return nil
}

// appliedCodeReview reports a bound code_review gate transition of any role.
func appliedCodeReview(entry *models.EntityHistory) bool {
	if entry.Notes == nil {
		return false
	}
	match := bugGateTransitionNote.FindStringSubmatch(*entry.Notes)
	return match != nil && strings.EqualFold(match[1], "code_review")
}

func (c *bugCredit) interrupts(entry *models.EntityHistory) bool {
	if entry.Forced {
		return true
	}
	if entry.Notes == nil {
		return false
	}
	match := bugGateTransitionNote.FindStringSubmatch(*entry.Notes)
	if match == nil {
		return false
	}
	_, success := c.resolve(strings.ToLower(match[1]), match[2])
	return !success
}

func (c *bugCredit) predecessorForVersion(ctx context.Context, req gatepersist.Request, unit bugCarriedUnit, memo map[string]*bugPredecessor) (*bugPredecessor, error) {
	if unit.Version == 2 {
		return c.failedCoveragePredecessor(ctx, req, unit, memo)
	}
	return c.predecessorFor(ctx, req, unit, memo)
}

func verifyCarryAncestry(ctx context.Context, req gatepersist.Request, pred *bugPredecessor, scope bugCandidateScope, version int) error {
	if pred.scope.Source == nil && scope.Source == nil {
		return nil
	}
	if version != 2 {
		return requireLegacyCandidateAncestry(ctx, scope.ProjectRoot, pred.scope.CandidateCommit, scope.CandidateCommit)
	}
	return requireSnapshotCarryAncestry(ctx, req, pred, scope)
}
