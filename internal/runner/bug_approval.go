package runner

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/workercontrol"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

// PrepareBugApprovalSnapshot retains the hash-verified plan under the bound
// plan-review run. Downstream consumers use these bytes as the approved plan.
func PrepareBugApprovalSnapshot(ctx context.Context, req gatepersist.Request) error {
	if req.EntityType != models.EntityTypeBug || req.Gate != "plan_review" || req.Role != gateresult.RoleSuccess {
		return nil
	}
	_, plan, _, err := committedBugPlan(ctx, req)
	if err != nil {
		return fmt.Errorf("read approved plan: %w", err)
	}
	_, _, blob, err := bugPlanProvenance(ctx, req)
	if err != nil || blob != req.PlanBlob {
		return fmt.Errorf("approved plan commit binding changed before transition")
	}
	if err := retainBugPlanCommit(ctx, req); err != nil {
		return err
	}
	_, err = gaterun.CreateApprovedPlan(req.RunDir, plan)
	return err
}

// BugDocumentReader resolves documents linked to the bug in the parent store.
type BugDocumentReader interface {
	ListRelatedDocumentsByKey(context.Context, string) ([]*models.Document, error)
}

// PrepareBugPlanApproval requires a linked, digest-bound independent review
// report before retaining the reviewed plan revision.
func PrepareBugPlanApproval(ctx context.Context, req gatepersist.Request, documents BugDocumentReader) error {
	if err := ValidateBugPlanReviewReport(ctx, req, documents); err != nil {
		return err
	}
	return PrepareBugApprovalSnapshot(ctx, req)
}

// ValidateBugPlanReviewReport checks the registered report before persistence.
func ValidateBugPlanReviewReport(ctx context.Context, req gatepersist.Request, documents BugDocumentReader) error {
	if req.EntityType != models.EntityTypeBug || req.Gate != "plan_review" || req.Role != gateresult.RoleSuccess {
		return nil
	}
	if documents == nil {
		return fmt.Errorf("plan review document reader is required")
	}
	ref, report, err := readBugEvidence(req, "plan_review_report")
	if err != nil {
		return fmt.Errorf("plan review report: %w", err)
	}
	if len(report) == 0 {
		return fmt.Errorf("plan review report is empty")
	}
	planRef, err := findBugEvidence(req, "bug_repair_plan")
	if err != nil {
		return err
	}
	if err := validatePlanReviewFields(report, planRef); err != nil {
		return err
	}
	return verifyLinkedPlanReview(ctx, documents, req.EntityKey, ref.Pointer)
}

func verifyLinkedPlanReview(ctx context.Context, documents BugDocumentReader, key, pointer string) error {
	linked, err := documents.ListRelatedDocumentsByKey(ctx, key)
	if err != nil {
		return fmt.Errorf("list plan review documents: %w", err)
	}
	for _, doc := range linked {
		if doc != nil && filepath.Clean(doc.FilePath) == filepath.Clean(pointer) {
			return nil
		}
	}
	return fmt.Errorf("plan review report %q is not linked to bug %s", pointer, key)
}

func verifyApprovedBugPlan(dir string, envelope []byte) ([]byte, error) {
	req := gatepersist.Request{EnvelopeJSON: envelope}
	ref, err := findBugEvidence(req, "bug_repair_plan")
	if err != nil {
		return nil, err
	}
	expected, err := validateBugEvidenceRef(ref)
	if err != nil {
		return nil, err
	}
	plan, exists, err := gaterun.ReadApprovedPlan(dir)
	if err != nil || !exists {
		return nil, fmt.Errorf("approved plan snapshot unavailable")
	}
	hash := sha256.Sum256(plan)
	if !strings.EqualFold(hex.EncodeToString(expected), hex.EncodeToString(hash[:])) {
		return nil, fmt.Errorf("approved plan snapshot digest mismatch")
	}
	return plan, nil
}

func validatePlanReviewFields(report []byte, planRef workercontrol.EvidenceRef) error {
	fields := map[string][]string{}
	for _, line := range strings.Split(string(report), "\n") {
		key, value, ok := strings.Cut(strings.TrimSpace(line), ":")
		if ok && (strings.EqualFold(key, "plan_path") || strings.EqualFold(key, "plan_sha256")) {
			fields[strings.ToLower(key)] = append(fields[strings.ToLower(key)], strings.TrimSpace(value))
		}
	}
	if len(fields["plan_path"]) != 1 || len(fields["plan_sha256"]) != 1 || fields["plan_path"][0] != planRef.Pointer || !strings.EqualFold(fields["plan_sha256"][0], planRef.Summary) {
		return fmt.Errorf("plan review report must identify exactly the approved plan path and sha256 digest")
	}
	return nil
}

// ApprovedBugPlan resolves the latest applied, uninvalidated plan approval and
// returns the digest-verified snapshot for dispatch to downstream workers.
type ApprovedPlan struct {
	Pointer string
	Bytes   []byte
	// Evidence holds the approval envelope's own plan and baseline entries.
	// Downstream admission compares them exactly, so workers copy them.
	Evidence []workercontrol.EvidenceRef
}

func ApprovedBugPlan(ctx context.Context, projectRoot, workingDir, key string, notes gatepersist.NoteReader, history gatepersist.HistoryReader, normalize func(string) string, resolve bugSuccessTarget) (ApprovedPlan, error) {
	if notes == nil || history == nil {
		return ApprovedPlan{}, fmt.Errorf("plan approval readers are required")
	}
	if normalize == nil {
		normalize = func(value string) string { return value }
	}
	req := gatepersist.Request{EntityType: models.EntityTypeBug, EntityKey: key, RunDir: filepath.Join(projectRoot, ".shark", "runs", "dispatch")}
	spec := bugPriorSpec{"plan_review", "bug_repair_plan"}
	entry, err := latestRelevantBugHistory(ctx, req, history, spec, normalize)
	if err != nil {
		return ApprovedPlan{}, err
	}
	meta, err := latestBugApproval(ctx, req, notes, spec.gate, entry)
	if err != nil {
		return ApprovedPlan{}, err
	}
	if !matchesBugApprovalHistory(entry, spec, meta, normalize, resolve) {
		return ApprovedPlan{}, fmt.Errorf("prior gate approval invalidated or not applied in history")
	}
	data, _, err := readBugApprovalResult(ctx, req, meta, spec.gate)
	if err != nil {
		return ApprovedPlan{}, err
	}
	return resolveApprovedPlanSnapshot(ctx, projectRoot, workingDir, data, meta.RunID)
}

func resolveApprovedPlanSnapshot(ctx context.Context, projectRoot, workingDir string, data []byte, runID string) (ApprovedPlan, error) {
	ref, err := findBugEvidence(gatepersist.Request{EnvelopeJSON: data}, "bug_repair_plan")
	if err != nil {
		return ApprovedPlan{}, err
	}
	dir, err := gaterun.ExistingRunDir(projectRoot, runID)
	if err != nil {
		return ApprovedPlan{}, err
	}
	current := projectRoot
	if workingDir != "" {
		current, err = BugWorktreeProjectRoot(ctx, projectRoot, workingDir)
		if err != nil {
			return ApprovedPlan{}, err
		}
	}
	if err := verifyCurrentBugPlan(ctx, current, dir, data); err != nil {
		return ApprovedPlan{}, err
	}
	plan, err := verifyApprovedBugPlan(dir, data)
	if err != nil {
		return ApprovedPlan{}, err
	}
	baseline, err := findBugEvidence(gatepersist.Request{EnvelopeJSON: data}, "bug_review_baseline")
	if err != nil {
		return ApprovedPlan{}, err
	}
	return ApprovedPlan{Pointer: ref.Pointer, Bytes: plan, Evidence: []workercontrol.EvidenceRef{ref, baseline}}, nil
}

// AppendApprovedBugPlan supplies the retained plan bytes to a downstream worker.
func AppendApprovedBugPlan(prompt string, plan ApprovedPlan) string {
	hash := sha256.Sum256(plan.Bytes)
	return fmt.Sprintf("%s\n%s\nThe following is the authoritative approved repair plan at %s (sha256:%x). Use these exact bytes for the approved approach and carry that path and digest in your evidence; a material change requires a new plan review.\n\n%s\n", prompt, approvedEvidenceInstruction(plan.Evidence), plan.Pointer, hash, plan.Bytes)
}

func approvedEvidenceInstruction(refs []workercontrol.EvidenceRef) string {
	if len(refs) == 0 {
		return ""
	}
	entries := make([]string, 0, len(refs))
	for _, ref := range refs {
		// EvidenceRef holds only strings and an optional int; Marshal cannot fail.
		encoded, _ := json.Marshal(ref)
		entries = append(entries, "  "+string(encoded))
	}
	return fmt.Sprintf("\nOn a success outcome, copy these approved entries exactly into the envelope's outer `evidence` array, alongside any other entries this step requires:\n\n```json\n%s\n```\n", strings.Join(entries, ",\n"))
}

// BugNeedsApprovedPlan identifies worker stages downstream of plan approval.
func BugNeedsApprovedPlan(status string) bool {
	switch strings.ToLower(status) {
	case "development", "code_review", "qa":
		return true
	default:
		return false
	}
}

type bugSuccessTarget func(gate, outcome string) (string, bool)
type bugOutcomeTarget func(gate, outcome string) (string, gateresult.OutcomeRole, bool)

func bugOutcomeResolver(wf *workflow.Service) bugOutcomeTarget {
	return func(gate, outcome string) (string, gateresult.OutcomeRole, bool) {
		if wf == nil {
			return "", "", false
		}
		target, ok := wf.GetOutcomes(gate)[outcome]
		role, known := wf.GetOutcomeRoles(gate)[outcome]
		return target, role, ok && known && target != ""
	}
}

func firstBugOutcomeTarget(routes []bugOutcomeTarget) bugOutcomeTarget {
	if len(routes) == 0 {
		return nil
	}
	return routes[0]
}

// BugApprovalTargetResolver resolves a success receipt against the live bug
// workflow, including configured outcome names and intermediate destinations.
func BugApprovalTargetResolver(wf *workflow.Service) bugSuccessTarget {
	return func(gate, outcome string) (string, bool) {
		if wf == nil {
			return "", false
		}
		target, ok := wf.GetOutcomes(gate)[outcome]
		return target, ok && target != "" && wf.GetOutcomeRoles(gate)[outcome] == gateresult.RoleSuccess
	}
}

func defaultBugSuccessTarget(gate, outcome string) (string, bool) {
	if outcome == "" {
		return "", false
	}
	switch gate {
	case "plan_review":
		return "development", true
	case "code_review":
		return "qa", true
	default:
		return "", false
	}
}

// NewBugGateAdmission binds downstream evidence using canonical status names.
func NewBugGateAdmission(notes gatepersist.NoteReader, history gatepersist.HistoryReader, normalize ...func(string) string) func(context.Context, gatepersist.Request) error {
	status := func(value string) string { return value }
	if len(normalize) > 0 && normalize[0] != nil {
		status = normalize[0]
	}
	return newBugGateAdmission(notes, history, status, defaultBugSuccessTarget, nil)
}

// NewBugGateAdmissionForWorkflow uses the configured success routes rather
// than assuming canonical status names for prior approvals.
func NewBugGateAdmissionForWorkflow(notes gatepersist.NoteReader, history gatepersist.HistoryReader, wf *workflow.Service, items BugWorkItemResolver) func(context.Context, gatepersist.Request) error {
	if wf == nil {
		return newBugGateAdmission(notes, history, func(value string) string { return value }, BugApprovalTargetResolver(nil), items)
	}
	return newBugGateAdmission(notes, history, wf.NormalizeStatus, BugApprovalTargetResolver(wf), items, bugOutcomeResolver(wf))
}

func newBugGateAdmission(notes gatepersist.NoteReader, history gatepersist.HistoryReader, status func(string) string, resolve bugSuccessTarget, items BugWorkItemResolver, routes ...bugOutcomeTarget) func(context.Context, gatepersist.Request) error {
	return func(ctx context.Context, req gatepersist.Request) error {
		if err := BugGateAdmission(ctx, req); err != nil {
			return err
		}
		if req.EntityType != models.EntityTypeBug {
			return nil
		}
		ctx = newReviewEvaluation(ctx)
		if err := verifyBugSweepGuards(ctx, req, items); err != nil {
			return err
		}
		if err := verifyBugRecurrence(ctx, req, history); err != nil {
			return err
		}
		if req.Role != gateresult.RoleSuccess {
			if req.Gate == "qa" {
				return verifyOptionalQAObservation(ctx, req, notes, history, status, resolve, routes...)
			}
			return nil
		}
		return admitBugDownstream(ctx, req, notes, history, status, resolve, routes...)
	}
}

// An unsuccessful QA result may still cite the original host observation.
// Verify that citation without requiring the candidate itself to pass QA.
func verifyOptionalQAObservation(ctx context.Context, req gatepersist.Request, notes gatepersist.NoteReader, history gatepersist.HistoryReader, normalize func(string) string, resolve bugSuccessTarget, routes ...bugOutcomeTarget) error {
	if len(req.EnvelopeJSON) == 0 {
		return nil
	}
	envelope, err := workercontrol.Decode(req.EnvelopeJSON)
	if err != nil || !hasBugEvidence(envelope.Evidence, "bug_parent_triage_observation") {
		return err
	}
	if notes == nil || history == nil {
		return fmt.Errorf("review approval readers are required for bug_parent_triage_observation")
	}
	return verifyBugPriorGate(ctx, req, notes, history, bugPriorSpec{"code_review", "bug_review_scope"}, normalize, resolve, routes...)
}

func admitBugDownstream(ctx context.Context, req gatepersist.Request, notes gatepersist.NoteReader, history gatepersist.HistoryReader, normalize func(string) string, resolve bugSuccessTarget, routes ...bugOutcomeTarget) error {
	switch req.Gate {
	case "development", "code_review", "qa":
	default:
		return nil
	}
	if notes == nil || history == nil {
		return fmt.Errorf("plan approval readers are required")
	}
	if err := verifyBugPriorGate(ctx, req, notes, history, bugPriorSpec{"plan_review", "bug_repair_plan"}, normalize, resolve, routes...); err != nil {
		return err
	}
	if req.Gate == "development" {
		return nil
	}
	if req.Gate == "code_review" {
		if _, err := readBugReviewScope(ctx, req); err != nil {
			return err
		}
		return verifyBugReviewEvidence(ctx, req, &bugCredit{notes: notes, history: history, normalize: normalize, resolve: resolve, route: firstBugOutcomeTarget(routes)})
	}
	return admitCapturedQA(ctx, req, notes, history, normalize, resolve, routes...)
}

type bugApprovalNote struct {
	Gate    string `json:"gate"`
	Role    string `json:"role"`
	Outcome string `json:"outcome_key"`
	RunID   string `json:"run_id"`
	Digest  string `json:"operation_digest"`
}
type bugPriorSpec struct{ gate, evidenceKind string }

func verifyBugPriorGate(ctx context.Context, req gatepersist.Request, notes gatepersist.NoteReader, history gatepersist.HistoryReader, spec bugPriorSpec, normalize func(string) string, resolve bugSuccessTarget, routes ...bugOutcomeTarget) error {
	entry, err := latestRelevantBugHistory(ctx, req, history, spec, normalize)
	if err != nil {
		return err
	}
	meta, err := latestBugApproval(ctx, req, notes, spec.gate, entry)
	if err != nil {
		return err
	}
	if !matchesBugApprovalHistory(entry, spec, meta, normalize, resolve) {
		return fmt.Errorf("prior gate approval invalidated or not applied in history")
	}
	data, evidenceRoot, err := readBugApprovalResult(ctx, req, meta, spec.gate)
	if err != nil {
		return err
	}
	parent := filepath.Dir(filepath.Dir(filepath.Dir(req.RunDir)))
	dir, err := gaterun.ExistingRunDir(parent, meta.RunID)
	if err != nil {
		return err
	}
	if spec.gate == "plan_review" {
		if err := verifyCurrentBugPlan(ctx, bugEvidenceProject(req), dir, data); err != nil {
			return err
		}
	}
	ctx = context.WithValue(ctx, reviewWorkPhaseKey{}, req.Gate)
	return compareBugApprovalEvidence(ctx, req, data, evidenceRoot, dir, spec, &bugCredit{notes: notes, history: history, normalize: normalize, resolve: resolve, route: firstBugOutcomeTarget(routes), endID: entry.ID})
}

func latestBugApproval(ctx context.Context, req gatepersist.Request, notes gatepersist.NoteReader, gate string, entry *models.EntityHistory) (bugApprovalNote, error) {
	if entry == nil || entry.Notes == nil {
		return bugApprovalNote{}, fmt.Errorf("prior gate transition is missing")
	}
	items, err := notes.ListNotes(ctx, req.EntityType, req.EntityKey, []string{"review"})
	if err != nil {
		return bugApprovalNote{}, fmt.Errorf("read approval notes: %w", err)
	}
	var selected *models.EntityNote
	var meta bugApprovalNote
	for _, note := range items {
		candidate, ok := matchingApprovalNote(note, gate, *entry.Notes)
		if !ok {
			continue
		}
		if selected == nil || note.ID > selected.ID {
			selected, meta = note, candidate
		}
	}
	if selected == nil {
		return meta, fmt.Errorf("required prior gate approval is missing")
	}
	return meta, nil
}

func matchingApprovalNote(note *models.EntityNote, gate, reason string) (bugApprovalNote, bool) {
	var candidate bugApprovalNote
	if note == nil || note.Metadata == nil {
		return candidate, false
	}
	if json.Unmarshal([]byte(*note.Metadata), &candidate) != nil {
		return candidate, false
	}
	return candidate, candidate.matches(gate) && candidate.matchesTransition(reason)
}
func (n bugApprovalNote) matches(gate string) bool {
	return n.Gate == gate && n.Role == "success" && n.Outcome != ""
}
func (n bugApprovalNote) matchesTransition(reason string) bool {
	return reason == gatepersist.BoundTransitionReason(n.Gate, n.Outcome, n.RunID, n.Digest)
}
