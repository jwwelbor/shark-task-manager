package runner

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/trackerattempts"
)

// bugParentTriageObservation is injected by the parent after observing the
// host triage action. It is carried as envelope evidence by the host adapter,
// never accepted from the dispatched worker's original envelope.
type bugParentTriageObservation struct {
	CandidateIdentity bugReviewIdentity `json:"candidate_identity"`
	ObservedBy        string            `json:"observed_by"`
	// RunID names the review run whose dispatch window was observed. It is
	// absent from observations written before the binding existed.
	RunID string `json:"run_id,omitempty"`
	// TrackerAttemptLedger binds the observation to the run's ledger of
	// attempted tracker writes. Observations from before it existed omit it.
	TrackerAttemptLedger *bugTrackerAttemptLedger `json:"tracker_attempt_ledger,omitempty"`
	Actions              []bugParentTriageAction  `json:"actions"`
}

type bugTrackerAttemptLedger struct {
	RunID   string `json:"run_id"`
	SHA256  string `json:"sha256"`
	Entries int    `json:"entries"`
}

type bugParentTriageAction struct {
	FindingID     string `json:"finding_id"`
	Action        string `json:"action"`
	Edits         *int   `json:"edits"`
	TrackerWrites *int   `json:"tracker_writes"`
	// EditAttempts is the parent-measured number of source entries touched in
	// the review run's dispatch window, including edits later restored.
	// Observations from before this field existed omit it.
	EditAttempts *int `json:"edit_attempts,omitempty"`
	// TrackerAttempts is the number of tracker write attempts the ledger
	// attributes to this finding, including attempts rejected before mutation.
	TrackerAttempts *int `json:"tracker_attempts,omitempty"`
}

func validateBugParentTriageObservation(req gatepersist.Request, scope bugCandidateScope, decisions map[bugFindingKey]bugReviewDecision) error {
	return validateBugParentTriageObservationRaw(req, scope, decisions, nil)
}

// validateBugParentTriageObservationRaw derives the expected host actions from
// the raw angle findings together with their decisions, so relabeling a raw
// blocker cannot suppress the host action it requires.
func validateBugParentTriageObservationRaw(req gatepersist.Request, scope bugCandidateScope, decisions map[bugFindingKey]bugReviewDecision, raw map[bugFindingKey]string) error {
	expected, err := expectedBugHostActions(decisions, raw)
	if err != nil || len(expected) == 0 {
		return err
	}
	return verifyParentTriageObservation(req, scope, decisions, expected)
}

func verifyParentTriageObservation(req gatepersist.Request, scope bugCandidateScope, decisions map[bugFindingKey]bugReviewDecision, expected map[string]string) error {
	if !req.ParentObservationInjected {
		return fmt.Errorf("parent-observed report-only triage receipt is required")
	}
	_, data, err := readBugEvidence(req, "bug_parent_triage_observation")
	if err != nil {
		return fmt.Errorf("parent-observed report-only triage receipt is required: %w", err)
	}
	var observation bugParentTriageObservation
	if err := decodeStrict(data, &observation); err != nil {
		return fmt.Errorf("invalid parent triage observation: %w", err)
	}
	if !observation.CandidateIdentity.matches(scope) || observation.ObservedBy != "parent" {
		return fmt.Errorf("parent triage observation does not match frozen findings")
	}
	if observation.RunID != "" && observation.RunID != filepath.Base(req.RunDir) {
		return fmt.Errorf("parent triage observation belongs to review run %q, not %q", observation.RunID, filepath.Base(req.RunDir))
	}
	if err := checkHostActions(expected, observation.Actions); err != nil {
		return err
	}
	return observation.verifyTrackerAttempts(req, expected, decisions)
}

const (
	bugHostActionReportOnly = "report_only"
	bugHostActionTriage     = "triage"
)

// expectedBugHostActions maps each finding that needs a host action to that
// action. A report-only nit is observed as report_only; a raw blocker that was
// reclassified without refutation or a report-only withdrawal requires triage.
func expectedBugHostActions(decisions map[bugFindingKey]bugReviewDecision, raw map[bugFindingKey]string) (map[string]string, error) {
	expected := make(map[string]string)
	for key, decision := range decisions {
		action := ""
		switch {
		// The Rider writer uses report-only. Earlier B087 packets used report_only.
		case decision.Severity != "blocker" && (decision.Disposition == "report-only" || decision.Disposition == "report_only"):
			action = bugHostActionReportOnly
		case raw[key.site()] == "blocker" && decision.Severity != "blocker" && decision.Disposition != "refuted":
			action = bugHostActionTriage
		default:
			continue
		}
		if strings.TrimSpace(decision.FindingID) == "" {
			return nil, fmt.Errorf("report-only finding ID is required")
		}
		if _, exists := expected[decision.FindingID]; exists {
			return nil, fmt.Errorf("duplicate report-only finding ID %s", decision.FindingID)
		}
		expected[decision.FindingID] = action
	}
	return expected, nil
}

func checkHostActions(expected map[string]string, actions []bugParentTriageAction) error {
	observed := make(map[string]bool, len(expected))
	for _, action := range actions {
		want, ok := expected[action.FindingID]
		if !ok {
			return fmt.Errorf("unexpected report-only observation for %q", action.FindingID)
		}
		if observed[action.FindingID] {
			return fmt.Errorf("duplicate report-only observation for %s", action.FindingID)
		}
		if err := action.verify(want); err != nil {
			return err
		}
		observed[action.FindingID] = true
	}
	for id, want := range expected {
		if !observed[id] {
			if want == bugHostActionTriage {
				return fmt.Errorf("missing triage observation for %s", id)
			}
			return fmt.Errorf("missing report-only observation for %s", id)
		}
	}
	return nil
}

func (action bugParentTriageAction) verify(want string) error {
	if action.Action != want {
		return fmt.Errorf("%s: expected %s host action", action.FindingID, want)
	}
	if err := action.verifyEditAttempts(want); err != nil {
		return err
	}
	if want == bugHostActionTriage {
		return action.verifyTriageCounters()
	}
	return action.verifyReportOnlyCounters()
}

func (action bugParentTriageAction) verifyTriageCounters() error {
	if action.Edits == nil || action.TrackerWrites == nil || *action.Edits < 0 || *action.TrackerWrites < 0 {
		return fmt.Errorf("%s: triage requires observed edits and tracker_writes counters", action.FindingID)
	}
	return nil
}

func (action bugParentTriageAction) verifyReportOnlyCounters() error {
	if action.Edits == nil || *action.Edits != 0 {
		return fmt.Errorf("%s: report-only requires observed edits of zero", action.FindingID)
	}
	if action.TrackerWrites == nil || *action.TrackerWrites != 0 {
		return fmt.Errorf("%s: report-only requires observed tracker_writes of zero", action.FindingID)
	}
	return nil
}

// rawBugFindingSeverities reads the six-angle raw findings, keeping the most
// severe label when angles repeat a finding.
func rawBugFindingSeverities(req gatepersist.Request) (map[bugFindingKey]string, error) {
	_, data, err := readBugEvidence(req, "bug_review_angles")
	if err != nil {
		return nil, err
	}
	return rawSeveritiesFromAngles(data)
}

func rawSeveritiesFromAngles(data []byte) (map[bugFindingKey]string, error) {
	var angles map[string]bugAngle
	if err := decodeReviewAngles(data, &angles); err != nil {
		return nil, err
	}
	rank := map[string]int{"nit": 1, "non-blocker": 2, "blocker": 3}
	raw := make(map[bugFindingKey]string)
	for _, angle := range angles {
		for _, f := range angle.Findings {
			key := f.site()
			if rank[f.Severity] > rank[raw[key]] {
				raw[key] = f.Severity
			}
		}
	}
	return raw, nil
}

func decodeStrict(data []byte, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return fmt.Errorf("trailing JSON data")
	}
	return nil
}

func (action bugParentTriageAction) verifyEditAttempts(want string) error {
	if action.EditAttempts == nil {
		return nil
	}
	attempts := *action.EditAttempts
	switch {
	case attempts < 0:
		return fmt.Errorf("%s: edit_attempts must not be negative", action.FindingID)
	case action.Edits != nil && attempts < *action.Edits:
		return fmt.Errorf("%s: edit_attempts cannot be fewer than committed edits", action.FindingID)
	case want == bugHostActionReportOnly && attempts != 0:
		return fmt.Errorf("%s: report-only requires observed edit_attempts of zero", action.FindingID)
	}
	return nil
}

// verifyTrackerAttempts admits the observation's tracker attempt counts only
// when they equal what the run's own ledger attributes to each finding. The
// ledger is re-read and re-hashed here, so a count that disagrees with it, a
// ledger changed after observation or one bound to another run is rejected.
func (o bugParentTriageObservation) verifyTrackerAttempts(req gatepersist.Request, expected map[string]string, decisions map[bugFindingKey]bugReviewDecision) error {
	if o.TrackerAttemptLedger == nil {
		return o.verifyMissingTrackerLedger(expected)
	}
	return o.verifyPresentTrackerLedger(req, expected, decisions)
}

func (o bugParentTriageObservation) verifyMissingTrackerLedger(expected map[string]string) error {
	for _, action := range expected {
		if action == bugHostActionReportOnly {
			return fmt.Errorf("report-only withdrawal requires the run's tracker attempt ledger")
		}
	}
	for _, action := range o.Actions {
		if action.TrackerAttempts != nil {
			return fmt.Errorf("%s: tracker_attempts requires the tracker attempt ledger", action.FindingID)
		}
	}
	return nil
}

func (o bugParentTriageObservation) verifyPresentTrackerLedger(req gatepersist.Request, expected map[string]string, decisions map[bugFindingKey]bugReviewDecision) error {
	runID := filepath.Base(req.RunDir)
	if o.TrackerAttemptLedger.RunID != runID {
		return fmt.Errorf("tracker attempt ledger belongs to review run %q, not %q", o.TrackerAttemptLedger.RunID, runID)
	}
	ledger, err := readRunLedger(req.RunDir, runID)
	if err != nil {
		return err
	}
	if ledger.SHA256 != o.TrackerAttemptLedger.SHA256 || len(ledger.Entries) != o.TrackerAttemptLedger.Entries {
		return fmt.Errorf("tracker attempt ledger changed after the parent observed it")
	}
	all := make([]bugReviewDecision, 0, len(decisions))
	for _, decision := range decisions {
		all = append(all, decision)
	}
	totalWrites := 0
	for _, entry := range ledger.Entries {
		if entry.Write {
			totalWrites++
		}
	}
	for _, action := range o.Actions {
		if err := verifyTrackerActionAttempts(action, expected[action.FindingID], *ledger, all, totalWrites); err != nil {
			return err
		}
	}
	return nil
}

func verifyTrackerActionAttempts(action bugParentTriageAction, want string, ledger trackerattempts.Ledger, decisions []bugReviewDecision, totalWrites int) error {
	if action.TrackerAttempts == nil {
		return fmt.Errorf("%s: tracker_attempts is required with a tracker attempt ledger", action.FindingID)
	}
	got := findingWriteAttempts(ledger, action.FindingID, decisions)
	if *action.TrackerAttempts != got {
		return fmt.Errorf("%s: tracker_attempts %d does not match %d attempts in the run ledger", action.FindingID, *action.TrackerAttempts, got)
	}
	if want == bugHostActionReportOnly && got != 0 {
		return fmt.Errorf("%s: report-only requires zero attempted tracker writes, ledger has %d", action.FindingID, got)
	}
	// tracker_writes counts the whole entity's new notes, the same value on
	// every action, so it is compared with the whole run's write attempts,
	// never with one finding's share of them.
	if action.TrackerWrites != nil && totalWrites < *action.TrackerWrites {
		return fmt.Errorf("%s: the run ledger records %d write attempts, fewer than the %d committed tracker_writes", action.FindingID, totalWrites, *action.TrackerWrites)
	}
	return nil
}
