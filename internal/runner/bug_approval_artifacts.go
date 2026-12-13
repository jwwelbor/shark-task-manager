package runner

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/workercontrol"
)

func readBugApprovalResult(ctx context.Context, req gatepersist.Request, meta bugApprovalNote, gate string) ([]byte, string, error) {
	root := filepath.Dir(filepath.Dir(filepath.Dir(req.RunDir)))
	dir, err := gaterun.ExistingRunDir(root, meta.RunID)
	if err != nil {
		return nil, "", fmt.Errorf("resolve approval run: %w", err)
	}
	state, exists, err := gaterun.LoadOperationState(dir)
	if err != nil || !exists {
		return nil, "", fmt.Errorf("approval operation state unavailable")
	}
	if !matchesBugApprovalState(state, req, meta, gate) {
		return nil, "", fmt.Errorf("approval operation is not a committed matching review")
	}
	evidenceRoot, err := verifyBugApprovalIdentity(ctx, dir, req, meta, gate)
	if err != nil {
		return nil, "", err
	}
	data, err := decodeBugApprovalResult(dir, req, meta, gate)
	if err == nil && gate == "plan_review" {
		_, err = verifyApprovedBugPlan(dir, data)
		if err == nil {
			err = verifyBugPlanProvenance(ctx, filepath.Dir(filepath.Dir(filepath.Dir(req.RunDir))), dir, data)
		}
	}
	return data, evidenceRoot, err
}

func matchesBugApprovalState(state *gaterun.OperationState, req gatepersist.Request, meta bugApprovalNote, gate string) bool {
	return gatepersist.IsBoundAdmission(state.AdmissionVersion) && state.PersistenceState == gaterun.PersistenceStateTransitioned && state.EntityType == string(req.EntityType) && strings.EqualFold(state.EntityKey, req.EntityKey) && state.Gate == gate && state.SourceStatus == gate && state.OperationDigest == meta.Digest
}
func verifyBugApprovalIdentity(ctx context.Context, dir string, req gatepersist.Request, meta bugApprovalNote, gate string) (string, error) {
	identity, exists, err := gaterun.ReadIdentity(dir)
	if err != nil || !exists {
		return "", fmt.Errorf("approval run identity unavailable")
	}
	want := gaterun.RunIdentity{RunID: meta.RunID, EntityKey: req.EntityKey, EntityType: string(req.EntityType), SourceStatus: gate, Gate: gate, OperationDigest: meta.Digest, EvidenceRoot: identity.EvidenceRoot, PlanRoot: identity.PlanRoot, PlanCommit: identity.PlanCommit, PlanBlob: identity.PlanBlob}
	if identity.RunID != meta.RunID || gaterun.VerifyRunIdentity(identity, want) != nil {
		return "", fmt.Errorf("approval run identity mismatch")
	}
	if identity.EvidenceRoot == "" {
		return "", nil
	}
	if gate == "plan_review" {
		return identity.EvidenceRoot, nil
	}
	parent := filepath.Dir(filepath.Dir(filepath.Dir(req.RunDir)))
	verified, err := resolveBugEvidenceRoot(ctx, parent, identity.EvidenceRoot)
	if err != nil || verified != identity.EvidenceRoot {
		return "", fmt.Errorf("approval evidence root is unavailable or invalid")
	}
	return verified, nil
}

func decodeBugApprovalResult(dir string, req gatepersist.Request, meta bugApprovalNote, gate string) ([]byte, error) {
	data, exists, err := gaterun.ReadResult(dir)
	if err != nil || !exists {
		return nil, fmt.Errorf("approval result unavailable")
	}
	identity, exists, err := gaterun.ReadIdentity(dir)
	if err != nil || !exists {
		return nil, fmt.Errorf("approval run identity unavailable")
	}
	digest, err := gaterun.ComputeBoundOperationDigest(req.EntityKey, string(req.EntityType), gate, gate, data, identity.PlanRoot, identity.PlanCommit, identity.PlanBlob)
	if err != nil || digest != meta.Digest {
		return nil, fmt.Errorf("approval result identity mismatch")
	}
	if err := validateApprovalEnvelope(data, req.EntityKey, meta.Outcome); err != nil {
		return nil, err
	}
	return data, nil
}

func validateApprovalEnvelope(data []byte, entityKey, outcome string) error {
	envelope, err := workercontrol.Decode(data)
	if err != nil || envelope.Kind != workercontrol.KindFinal || envelope.RecommendedOutcome != outcome {
		return fmt.Errorf("approval result is invalid")
	}
	result, err := gateresult.Decode(envelope.GateResult)
	if err != nil || gateresult.ValidateRole(gateresult.RoleSuccess, result, entityKey) != nil {
		return fmt.Errorf("approval gate result is invalid")
	}
	return nil
}

func compareBugApprovalEvidence(ctx context.Context, req gatepersist.Request, data []byte, evidenceRoot, priorRunDir string, spec bugPriorSpec, credit *bugCredit) error {
	current, err := workercontrol.Decode(req.EnvelopeJSON)
	if err != nil {
		return err
	}
	prior, err := workercontrol.Decode(data)
	if err != nil {
		return err
	}
	priorRequest := gatepersist.Request{
		EntityKey: req.EntityKey, EntityType: req.EntityType, Gate: spec.gate, SourceStatus: spec.gate,
		RunDir: priorRunDir, RunID: filepath.Base(priorRunDir), EvidenceRoot: evidenceRoot,
		EnvelopeJSON: data, Role: gateresult.RoleSuccess,
	}
	if spec.gate == "code_review" {
		return replayReviewForQA(ctx, priorRequest, req.Role, current.Evidence, prior.Evidence, credit)
	}
	if err := matchingBugEvidence(current.Evidence, prior.Evidence, spec.evidenceKind); err != nil {
		return err
	}
	return compareBugBaselines(req, priorRequest)
}

func replayReviewForQA(ctx context.Context, review gatepersist.Request, qaRole gateresult.OutcomeRole, current, prior []workercontrol.EvidenceRef, credit *bugCredit) error {
	if err := compareTriageObservation(current, prior); err != nil {
		return err
	}
	if qaRole != gateresult.RoleSuccess {
		_, _, err := readBugEvidence(review, "bug_parent_triage_observation")
		return err
	}
	if err := matchingBugEvidence(current, prior, "bug_review_scope"); err != nil {
		return err
	}
	review.ParentObservationInjected = hasBugEvidence(prior, "bug_parent_triage_observation")
	ctx = withReviewEvaluationRun(ctx, review.RunID)
	if err := verifyBugReviewEvidence(ctx, review, credit); err != nil {
		return fmt.Errorf("prior code review evidence: %w", err)
	}
	for _, kind := range []string{"bug_review_material_impacts", "bug_review_material_dispositions"} {
		if !hasBugEvidence(current, kind) && !hasBugEvidence(prior, kind) {
			continue
		}
		if err := matchingBugEvidence(current, prior, kind); err != nil {
			return err
		}
	}
	return nil
}

func compareTriageObservation(current, prior []workercontrol.EvidenceRef) error {
	const kind = "bug_parent_triage_observation"
	if !hasBugEvidence(current, kind) && !hasBugEvidence(prior, kind) {
		return nil
	}
	got, want, err := bugEvidencePair(current, prior, kind)
	if err != nil {
		return err
	}
	if got.Pointer != want.Pointer || got.Summary != want.Summary {
		return fmt.Errorf("%s must exactly match the accepted code review reference", kind)
	}
	return nil
}

func hasBugEvidence(evidence []workercontrol.EvidenceRef, kind string) bool {
	for _, ref := range evidence {
		if ref.Kind == kind {
			return true
		}
	}
	return false
}

// bugEvidencePair requires one reference of the kind on each side, so that
// neither envelope can name a second artifact beside the compared one.
func bugEvidencePair(current, prior []workercontrol.EvidenceRef, kind string) (got, want workercontrol.EvidenceRef, err error) {
	if want, err = selectBugEvidence(prior, kind); err != nil {
		return got, want, fmt.Errorf("accepted prior gate: %w", err)
	}
	got, err = selectBugEvidence(current, kind)
	return got, want, err
}

func matchingBugEvidence(current, prior []workercontrol.EvidenceRef, kind string) error {
	got, want, err := bugEvidencePair(current, prior, kind)
	if err != nil {
		return err
	}
	if got.Pointer != want.Pointer || !strings.EqualFold(got.Summary, want.Summary) {
		return fmt.Errorf("current %s evidence was not approved at prior gate", kind)
	}
	return nil
}
func compareBugBaselines(current, prior gatepersist.Request) error {
	a, err := readBugBaseline(current)
	if err != nil {
		return err
	}
	b, err := readBugBaseline(prior)
	if err != nil {
		return err
	}
	if a != b {
		return fmt.Errorf("current baseline was not approved")
	}
	return nil
}

func latestRelevantBugHistory(ctx context.Context, req gatepersist.Request, history gatepersist.HistoryReader, spec bugPriorSpec, normalize func(string) string) (*models.EntityHistory, error) {
	entries, err := history.GetHistory(ctx, req.EntityType, req.EntityKey)
	if err != nil {
		return nil, fmt.Errorf("read bug rework history: %w", err)
	}
	var latest *models.EntityHistory
	for _, entry := range entries {
		if relevantBugHistory(entry, spec, normalize) && (latest == nil || entry.ID > latest.ID) {
			latest = entry
		}
	}
	return latest, nil
}
func relevantBugHistory(entry *models.EntityHistory, spec bugPriorSpec, normalize func(string) string) bool {
	if entry == nil {
		return false
	}
	target := strings.ToLower(normalize(entry.ToStatus))
	switch target {
	case "research", "repair_plan", "plan_review":
		return true
	}
	if spec.gate == "code_review" && (target == "development" || target == "code_review") {
		return true
	}
	return entry.FromStatus != nil && strings.EqualFold(normalize(*entry.FromStatus), spec.gate)
}
func matchesBugApprovalHistory(entry *models.EntityHistory, spec bugPriorSpec, meta bugApprovalNote, normalize func(string) string, resolve bugSuccessTarget) bool {
	if entry == nil || entry.Forced || entry.FromStatus == nil || entry.Notes == nil {
		return false
	}
	if resolve == nil {
		return false
	}
	target, ok := resolve(spec.gate, meta.Outcome)
	return ok && strings.EqualFold(normalize(*entry.FromStatus), spec.gate) && strings.EqualFold(normalize(entry.ToStatus), normalize(target)) && *entry.Notes == gatepersist.BoundTransitionReason(spec.gate, meta.Outcome, meta.RunID, meta.Digest)
}
