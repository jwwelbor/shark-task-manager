package runner

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/workercontrol"
)

// requireResumeBoundary joins the F02 decision note to its audit history entry;
// note IDs and history IDs belong to different sequences and cannot be compared.
func (c *bugCredit) requireResumeBoundary(ctx context.Context, req gatepersist.Request, pred *models.EntityHistory) error {
	index, err := c.reviewHistory(ctx, req)
	if err != nil {
		return fmt.Errorf("resume history unavailable: %w", err)
	}
	notes, history := index.notes, index.history
	cutoff, err := c.intervalCutoff(history, notes)
	if err != nil {
		return err
	}
	return c.checkResumeNotes(req, pred, notes, history, cutoff)
}

func (c *bugCredit) checkResumeNotes(req gatepersist.Request, pred *models.EntityHistory, notes []*models.EntityNote, history []*models.EntityHistory, cutoff int64) error {
	for _, note := range notes {
		if cutoff != 0 && noteID(note) > cutoff {
			continue
		}
		marker, ok, err := services.ParseReworkResumeMarker(note, req.EntityType, req.EntityKey)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		audit, err := resumeAudit(note, marker, c.historyForReason(history, note.Content))
		if err != nil {
			return err
		}
		if c.afterCutoff(audit.ID) {
			continue
		}
		if c.hasUnreviewedSummary(notes, marker.AuthorizesThroughNoteID, note.ID) {
			return fmt.Errorf("resume history has unreviewed evidence")
		}
		if audit.ID > pred.ID {
			return fmt.Errorf("predecessor precedes reasoned resume")
		}
	}
	return nil
}

func (c *bugCredit) afterCutoff(id int64) bool { return c.endID != 0 && id > c.endID }

func resumeAudit(note *models.EntityNote, marker services.ReworkResumeMarker, history []*models.EntityHistory) (*models.EntityHistory, error) {
	var match *models.EntityHistory
	for _, entry := range history {
		if !matchesResumeAudit(entry, marker.Status, note.Content) {
			continue
		}
		if match != nil {
			return nil, fmt.Errorf("resume history is ambiguous")
		}
		match = entry
	}
	if match == nil || note.Content != "Human resumed automatic rework: "+marker.Reason {
		return nil, fmt.Errorf("resume history is unbound")
	}
	return match, nil
}

func matchesResumeAudit(entry *models.EntityHistory, status, content string) bool {
	if entry == nil || entry.Notes == nil || entry.FromStatus == nil || entry.Forced {
		return false
	}
	return *entry.FromStatus == status && entry.ToStatus == status && *entry.Notes == content
}

var bugBoundGateEvent = regexp.MustCompile(`^gate (\S+) outcome (\S+) run (\S+) operation ([0-9a-f]{64})$`)

// requireUnaffected examines only applied transitions in the bounded interval.
func (c *bugCredit) requireUnaffected(ctx context.Context, req gatepersist.Request, pred *models.EntityHistory, plan string) error {
	if err := c.requireResumeBoundary(ctx, req, pred); err != nil {
		return err
	}
	index, err := c.reviewHistory(ctx, req)
	if err != nil {
		return fmt.Errorf("review interval unavailable: %w", err)
	}
	entries, notes := index.history, index.reviews
	if err := c.verifyIntervalSummaries(ctx, req, pred, entries, notes, plan); err != nil {
		return err
	}
	return c.checkIntervalEntries(ctx, req, pred, entries, notes, plan)
}

func (c *bugCredit) checkIntervalEntries(ctx context.Context, req gatepersist.Request, pred *models.EntityHistory, entries []*models.EntityHistory, notes []*models.EntityNote, plan string) error {
	for _, entry := range entries {
		if entry == nil || entry.ID <= pred.ID || c.afterCutoff(entry.ID) {
			continue
		}
		if entry.Forced {
			return fmt.Errorf("forced transition after predecessor")
		}
		if entry.Notes == nil {
			continue
		}
		match := bugBoundGateEvent.FindStringSubmatch(*entry.Notes)
		if match == nil {
			if strings.HasPrefix(*entry.Notes, "gate ") {
				return fmt.Errorf("unbound gate transition")
			}
			continue
		}
		if err := c.verifyIntervalEvent(ctx, req, entry, notes, match, plan); err != nil {
			return err
		}
	}
	return nil
}

type bugIntervalSummary struct {
	RecordKind string `json:"record_kind"`
	Gate       string `json:"gate"`
	Role       string `json:"role"`
	Outcome    string `json:"outcome_key"`
	RunID      string `json:"run_id"`
	Digest     string `json:"operation_digest"`
}

func (s bugIntervalSummary) matchesRun(match []string) bool {
	return s.RecordKind == "gate_summary" && s.RunID == match[3] && s.Digest == match[4]
}
func (s bugIntervalSummary) matchesBoundary(match []string) bool {
	return s.Gate == match[1] && s.Outcome == match[2] && s.RunID == match[3] && s.Digest == match[4]
}

func intervalSummary(notes []*models.EntityNote, match []string) (bugIntervalSummary, error) {
	var result bugIntervalSummary
	found := false
	for _, note := range notes {
		if note == nil || note.Metadata == nil {
			continue
		}
		var candidate bugIntervalSummary
		if json.Unmarshal([]byte(*note.Metadata), &candidate) != nil {
			return result, fmt.Errorf("invalid gate summary metadata")
		}
		if !candidate.matchesRun(match) {
			continue
		}
		if found || candidate.Gate != match[1] || candidate.Outcome != match[2] {
			return result, fmt.Errorf("ambiguous gate summary")
		}
		result, found = candidate, true
	}
	if !found {
		return result, fmt.Errorf("gate transition has no matching summary")
	}
	return result, nil
}

func validIntervalIdentity(i *gaterun.RunIdentity, req gatepersist.Request, s bugIntervalSummary, source string) bool {
	return i.RunID == s.RunID && i.EntityKey == req.EntityKey && i.EntityType == string(req.EntityType) && i.SourceStatus == source && i.Gate == s.Gate && i.OperationDigest == s.Digest
}
func validIntervalState(state *gaterun.OperationState, req gatepersist.Request, s bugIntervalSummary, source string) bool {
	return gatepersist.IsBoundAdmission(state.AdmissionVersion) && state.PersistenceState == gaterun.PersistenceStateTransitioned && state.RunID == s.RunID && state.EntityKey == req.EntityKey && state.EntityType == string(req.EntityType) && state.SourceStatus == source && state.Gate == s.Gate && state.OperationDigest == s.Digest
}

func (c *bugCredit) verifyIntervalEvent(ctx context.Context, req gatepersist.Request, entry *models.EntityHistory, notes []*models.EntityNote, match []string, plan string) error {
	summary, err := c.indexedSummary(notes, match, true)
	if err != nil {
		return err
	}
	if entry.FromStatus == nil || c.normalize(*entry.FromStatus) != match[1] {
		return fmt.Errorf("gate source is unbound")
	}
	dir, data, err := intervalEventArtifacts(req, summary, *entry.FromStatus)
	if err != nil {
		return err
	}
	return c.checkIntervalResult(ctx, req, dir, data, summary, plan)
}

func intervalEventArtifacts(req gatepersist.Request, summary bugIntervalSummary, source string) (string, []byte, error) {
	root := filepath.Dir(filepath.Dir(filepath.Dir(req.RunDir)))
	dir, err := gaterun.ExistingRunDir(root, summary.RunID)
	if err != nil {
		return "", nil, err
	}
	identity, exists, err := gaterun.ReadIdentity(dir)
	if err != nil || !exists || !validIntervalIdentity(identity, req, summary, source) {
		return "", nil, fmt.Errorf("gate identity mismatch")
	}
	state, exists, err := gaterun.LoadOperationState(dir)
	if err != nil || !exists || !validIntervalState(state, req, summary, identity.SourceStatus) {
		return "", nil, fmt.Errorf("gate operation is not applied")
	}
	data, err := intervalResultData(dir, req, summary, identity)
	if err != nil {
		return "", nil, err
	}
	return dir, data, nil
}

func intervalResultData(dir string, req gatepersist.Request, summary bugIntervalSummary, identity *gaterun.RunIdentity) ([]byte, error) {
	data, exists, err := gaterun.ReadResult(dir)
	if err != nil || !exists {
		return nil, fmt.Errorf("gate result unavailable")
	}
	digest, err := gaterun.ComputeBoundOperationDigest(req.EntityKey, string(req.EntityType), identity.SourceStatus, identity.Gate, data, identity.PlanRoot, identity.PlanCommit, identity.PlanBlob)
	if err != nil || digest != summary.Digest {
		return nil, fmt.Errorf("gate result digest mismatch")
	}
	return data, nil
}

func (c *bugCredit) checkIntervalResult(ctx context.Context, req gatepersist.Request, dir string, data []byte, summary bugIntervalSummary, plan string) error {
	envelope, err := workercontrol.Decode(data)
	if err != nil || envelope.RecommendedOutcome != summary.Outcome {
		return fmt.Errorf("gate result invalid")
	}
	result, err := gateresult.Decode(envelope.GateResult)
	if err != nil {
		return fmt.Errorf("gate result invalid")
	}
	role := gateresult.OutcomeRole(summary.Role)
	if err := gateresult.ValidateRole(role, result, req.EntityKey); err != nil {
		return fmt.Errorf("gate result role invalid: %w", err)
	}
	if role != gateresult.RoleSuccess && len(result.Findings) > 0 {
		return fmt.Errorf("gate finding scope is unknown")
	}
	if isIntervalReviewFailure(summary, role) {
		if err := checkIntervalReviewFindingScope(ctx, req, dir, data, summary); err != nil {
			return err
		}
	}
	if isIntervalPlanApproval(summary, role) {
		return checkIntervalPlan(ctx, req, dir, data, summary, plan)
	}
	return nil
}

func isIntervalReviewFailure(s bugIntervalSummary, role gateresult.OutcomeRole) bool {
	return s.Gate == "code_review" && role != gateresult.RoleSuccess
}
func isIntervalPlanApproval(s bugIntervalSummary, role gateresult.OutcomeRole) bool {
	return s.Gate == "plan_review" && role == gateresult.RoleSuccess
}

// Every later code-review failure must account for all three finding sources;
// packet v2 has no cross-file reach, and absent or invalid packets fail closed.
func checkIntervalReviewFindingScope(ctx context.Context, current gatepersist.Request, dir string, data []byte, summary bugIntervalSummary) error {
	identity, exists, err := gaterun.ReadIdentity(dir)
	if err != nil || !exists {
		return fmt.Errorf("review finding scope identity unavailable")
	}
	prior := current
	prior.Session = gatepersist.Session{}
	prior.RunDir, prior.EnvelopeJSON, prior.EvidenceRoot = dir, data, identity.EvidenceRoot
	prior.RunID, prior.Gate, prior.SourceStatus = summary.RunID, summary.Gate, identity.SourceStatus
	prior.OutcomeKey, prior.Role = summary.Outcome, gateresult.OutcomeRole(summary.Role)
	prior.PlanRoot, prior.PlanCommit, prior.PlanBlob = identity.PlanRoot, identity.PlanCommit, identity.PlanBlob
	if identity.EvidenceRoot != "" {
		parent := filepath.Dir(filepath.Dir(filepath.Dir(dir)))
		root, err := resolveBugEvidenceRoot(ctx, parent, identity.EvidenceRoot)
		if err != nil || root != identity.EvidenceRoot {
			return fmt.Errorf("review finding scope root unavailable")
		}
	}
	if err := verifyFailedCoverageReceipt(ctx, prior); err != nil {
		return fmt.Errorf("review finding scope unverified: %w", err)
	}
	if _, err := activeReviewEventFromReceipt(ctx, prior); err != nil {
		return fmt.Errorf("review finding scope unknown: %w", err)
	}
	return nil
}

func checkIntervalPlan(ctx context.Context, req gatepersist.Request, dir string, data []byte, summary bugIntervalSummary, plan string) error {
	meta := bugApprovalNote{Gate: summary.Gate, Role: summary.Role, Outcome: summary.Outcome, RunID: summary.RunID, Digest: summary.Digest}
	if _, _, err := readBugApprovalResult(ctx, req, meta, summary.Gate); err != nil {
		return err
	}
	approved, err := verifyApprovedBugPlan(dir, data)
	if err != nil {
		return err
	}
	hash := sha256.Sum256(approved)
	if !strings.EqualFold(fmt.Sprintf("%x", hash), plan) {
		return fmt.Errorf("approved plan changed")
	}
	return nil
}

// verifyIntervalSummaries detects applied operations that have no joinable
// transition. Pending operations are infrastructure retries, not history.
func (c *bugCredit) verifyIntervalSummaries(ctx context.Context, req gatepersist.Request, pred *models.EntityHistory, entries []*models.EntityHistory, notes []*models.EntityNote, plan string) error {
	first, err := c.indexedBoundary(pred, notes, true)
	if err != nil {
		return err
	}
	last, err := c.intervalCutoff(entries, notes, true)
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, note := range notes {
		if !inNoteInterval(note, first, last) {
			continue
		}
		var summary bugIntervalSummary
		if json.Unmarshal([]byte(*note.Metadata), &summary) != nil {
			return fmt.Errorf("invalid interval note")
		}
		if summary.RecordKind != "gate_summary" {
			continue
		}
		key := summary.RunID + "/" + summary.Digest
		if seen[key] {
			return fmt.Errorf("duplicate gate summary")
		}
		seen[key] = true
		if err := c.requireSummaryTransition(ctx, req, summary, note, entries, plan); err != nil {
			return err
		}
	}
	return nil
}

func inNoteInterval(note *models.EntityNote, first, last int64) bool {
	return note != nil && note.Metadata != nil && note.ID > first && (last == 0 || note.ID <= last)
}

func (c *bugCredit) intervalCutoff(entries []*models.EntityHistory, notes []*models.EntityNote, reviewsOnly ...bool) (int64, error) {
	if c.endID == 0 {
		return 0, nil
	}
	if c.historyIndex != nil {
		entry := c.historyIndex.byID[c.endID]
		if entry == nil {
			return 0, fmt.Errorf("review cutoff is unbound")
		}
		return c.indexedBoundary(entry, notes, len(reviewsOnly) > 0 && reviewsOnly[0])
	}
	for _, entry := range entries {
		if entry != nil && entry.ID == c.endID {
			return intervalNoteBoundary(entry, notes)
		}
	}
	return 0, fmt.Errorf("review cutoff is unbound")
}

func (c *bugCredit) indexedBoundary(entry *models.EntityHistory, notes []*models.EntityNote, reviewsOnly bool) (int64, error) {
	if c.historyIndex != nil {
		return c.historyIndex.boundary(entry, reviewsOnly)
	}
	return intervalNoteBoundary(entry, notes)
}

func intervalBoundaryMatch(entry *models.EntityHistory) ([]string, error) {
	if entry == nil || entry.Notes == nil {
		return nil, fmt.Errorf("missing interval boundary")
	}
	match := bugBoundGateEvent.FindStringSubmatch(*entry.Notes)
	if match == nil {
		return nil, fmt.Errorf("unbound interval boundary")
	}
	return match, nil
}

func intervalNoteBoundary(entry *models.EntityHistory, notes []*models.EntityNote) (int64, error) {
	match, err := intervalBoundaryMatch(entry)
	if err != nil {
		return 0, err
	}
	var id int64
	for _, note := range notes {
		if note == nil || note.Metadata == nil {
			continue
		}
		var s bugIntervalSummary
		if json.Unmarshal([]byte(*note.Metadata), &s) != nil {
			continue
		}
		if s.matchesBoundary(match) {
			if id != 0 {
				return 0, fmt.Errorf("ambiguous interval boundary")
			}
			id = note.ID
		}
	}
	if id == 0 {
		return 0, fmt.Errorf("missing interval boundary note")
	}
	return id, nil
}

func (s bugIntervalSummary) validIdentity() bool {
	return s.RunID != "" && s.Gate != "" && bugCreditOperationDigest.MatchString(s.Digest)
}

func hasHistoryReason(entry *models.EntityHistory, reason string) bool {
	return entry != nil && entry.Notes != nil && *entry.Notes == reason
}

func summaryStateIdentity(s *gaterun.OperationState, req gatepersist.Request, summary bugIntervalSummary) bool {
	return s.RunID == summary.RunID && s.EntityKey == req.EntityKey && s.EntityType == string(req.EntityType) && s.Gate == summary.Gate && s.OperationDigest == summary.Digest
}

func (c *bugCredit) requireSummaryTransition(ctx context.Context, req gatepersist.Request, summary bugIntervalSummary, note *models.EntityNote, entries []*models.EntityHistory, plan string) error {
	if !summary.validIdentity() {
		return fmt.Errorf("invalid interval summary")
	}
	root := filepath.Dir(filepath.Dir(filepath.Dir(req.RunDir)))
	dir, err := gaterun.ExistingRunDir(root, summary.RunID)
	if err != nil {
		return err
	}
	state, exists, err := gaterun.LoadOperationState(dir)
	if err != nil || !exists {
		return fmt.Errorf("summary operation unavailable")
	}
	if !summaryStateIdentity(state, req, summary) {
		return fmt.Errorf("summary operation identity mismatch")
	}
	switch state.PersistenceState {
	case gaterun.PersistenceStatePending, gaterun.PersistenceStateComplete:
		return nil
	case gaterun.PersistenceStateTransitioned:
	default:
		return fmt.Errorf("summary operation state invalid")
	}
	reason := gatepersist.BoundTransitionReason(summary.Gate, summary.Outcome, summary.RunID, summary.Digest)
	for _, entry := range c.historyForReason(entries, reason) {
		if hasHistoryReason(entry, reason) {
			return nil
		}
	}
	return c.verifyNoTransition(ctx, req, summary, note, state, plan)
}

func (c *bugCredit) matchesNoTransitionRoute(summary bugIntervalSummary, state *gaterun.OperationState) bool {
	target, role, ok := c.route(summary.Gate, summary.Outcome)
	return ok && string(role) == summary.Role && c.normalize(target) == c.normalize(state.SourceStatus) && c.normalize(state.SourceStatus) == summary.Gate
}

func (c *bugCredit) verifyNoTransition(ctx context.Context, req gatepersist.Request, summary bugIntervalSummary, note *models.EntityNote, state *gaterun.OperationState, plan string) error {
	if c.route == nil || state.AdmissionVersion != gatepersist.CurrentAdmissionVersion {
		return fmt.Errorf("applied gate summary has no bound transition")
	}
	if !c.matchesNoTransitionRoute(summary, state) {
		return fmt.Errorf("same-status route is unverified")
	}
	dir, data, err := intervalEventArtifacts(req, summary, state.SourceStatus)
	if err != nil {
		return err
	}
	envelope, err := workercontrol.Decode(data)
	if err != nil {
		return err
	}
	result, err := gateresult.Decode(envelope.GateResult)
	if err != nil {
		return err
	}
	if err = gatepersist.VerifySummaryProvenance(note, state, summary.Gate, summary.Digest, result.Summary); err != nil {
		return err
	}
	return c.checkIntervalResult(ctx, req, dir, data, summary, plan)
}
