package runner

import (
	"context"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/workercontrol"
)

func gateFindingBlockerIdentity(finding gateresult.Finding) string {
	if finding.Fingerprint != "" {
		return finding.Fingerprint
	}
	return finding.ClassKey
}

// parentFileCheckFailure represents the deterministic file-check rejection as
// the existing structured blocker shape consumed by bug rework decisions.
func parentFileCheckFailure(entityKey string, check bugFileCheckResult) *gateresult.GateResult {
	message := fmt.Sprintf("run_id=%s check=%s baseline-relative Go file-length precheck failed; review dispatch is blocked.", check.RunID, bugFileLengthCheckName)
	if check.Output != "" {
		message += " " + check.Output
	}
	return &gateresult.GateResult{
		SchemaVersion: 1,
		Summary:       truncateFileCheckSummary(message, gateresult.SummaryMaxBytes),
		Findings: []gateresult.Finding{{
			Severity:         "blocker",
			ClassKey:         "deterministic-precheck",
			ClassStatement:   "Changed Go source exceeds the Craft Rubric file-length limit or the check could not run.",
			Fingerprint:      bugFileLengthCheckName,
			AffectedIDs:      []string{entityKey},
			EvidencePointers: []string{bugFileLengthCheckName},
			Disposition:      gateresult.DispositionOpen,
		}},
	}
}

// bugRecurrenceRecord is the retained instance evidence a successor review
// cites when a new fingerprint appears inside a completed sweep's scope.
type bugRecurrenceRecord struct {
	Kind                  string   `json:"kind"`
	PriorRunID            string   `json:"prior_run_id"`
	PriorInstanceFinger   string   `json:"prior_instance_fingerprint"`
	ClassKey              string   `json:"class_key"`
	Scope                 []string `json:"scope"`
	RenewedEnumeration    []string `json:"renewed_enumeration"`
	EnumeratedAtCandidate string   `json:"candidate,omitempty"`
}

// bugPriorSweep is a completed sweep from an accepted, applied result of the
// same bug, resolved from the owning project's history rather than from
// anything the successor submitted.
type bugPriorSweep struct {
	RunID string
	Sweep gateresult.DefectClassSweep
}

type bugOccurrence struct {
	class, fingerprint string
	sites, evidence    []string
}

// verifyBugRecurrence requires explicit recurrence evidence for every new
// occurrence inside the scope of the latest accepted completed sweep of its
// class, and blocks when the required history cannot be verified.
func verifyBugRecurrence(ctx context.Context, req gatepersist.Request, history gatepersist.HistoryReader) error {
	if req.EntityType != models.EntityTypeBug || req.Gate != "code_review" || req.Result == nil {
		return nil
	}
	occurrences := currentBugOccurrences(req.Result)
	if len(occurrences) == 0 {
		return nil
	}
	if history == nil {
		return fmt.Errorf("recurrence history is required to classify successor findings")
	}
	prior, unsupported, err := acceptedBugSweeps(ctx, req, history)
	if err != nil {
		return fmt.Errorf("recurrence history unavailable: %w", err)
	}
	return verifyBugOccurrences(req, occurrences, prior, unsupported)
}

func verifyBugOccurrences(req gatepersist.Request, occurrences []bugOccurrence, prior []bugPriorSweep, unsupported map[string]map[string]bool) error {
	for _, occurrence := range occurrences {
		if err := rejectUnsupportedCitation(req, occurrence, unsupported); err != nil {
			return err
		}
		match := latestRecurrenceMatch(prior, occurrence)
		if match == nil {
			continue
		}
		if err := requireRecurrenceEvidence(req, occurrence, *match); err != nil {
			return fmt.Errorf("class %s fingerprint %s recurs inside accepted sweep %s: %w", occurrence.class, occurrence.fingerprint, match.RunID, err)
		}
	}
	return nil
}

func currentBugOccurrences(result *gateresult.GateResult) []bugOccurrence {
	var out []bugOccurrence
	for _, finding := range result.Findings {
		out = append(out, bugOccurrence{finding.ClassKey, finding.Fingerprint, finding.AffectedIDs, finding.EvidencePointers})
	}
	for _, sweep := range result.RemediationSweeps {
		for _, instance := range sweep.Instances {
			out = append(out, bugOccurrence{sweep.ClassKey, instance.Fingerprint, []string{instance.SitePointer}, instance.EvidencePointers})
		}
	}
	return out
}

// rejectUnsupportedCitation rejects a recurrence that cites a prior run whose
// completed sweep no longer resolves its guard evidence for that class.
func rejectUnsupportedCitation(req gatepersist.Request, occurrence bugOccurrence, unsupported map[string]map[string]bool) error {
	root := bugEvidenceProject(req)
	for _, pointer := range occurrence.evidence {
		if !filepath.IsLocal(pointer) {
			continue
		}
		data, err := readBoundedBugEvidence(root, pointer, bugEvidenceLimit(""))
		if err != nil {
			continue
		}
		var record bugRecurrenceRecord
		if decodeStrict(data, &record) != nil || record.Kind != "recurrence" {
			continue
		}
		if unsupported[record.PriorRunID][record.ClassKey] {
			return fmt.Errorf("class %s fingerprint %s recurrence cites run %s whose completed sweep fails guard re-verification", occurrence.class, occurrence.fingerprint, record.PriorRunID)
		}
	}
	return nil
}

// acceptedBugSweeps lists completed sweeps retained by applied results, oldest
// first, plus the run and class of every completed sweep whose guard evidence
// no longer verifies.
func acceptedBugSweeps(ctx context.Context, req gatepersist.Request, history gatepersist.HistoryReader) ([]bugPriorSweep, map[string]map[string]bool, error) {
	entries, err := history.GetHistory(ctx, req.EntityType, req.EntityKey)
	if err != nil {
		return nil, nil, err
	}
	unsupported := map[string]map[string]bool{}
	sort.Slice(entries, func(i, j int) bool { return entries[i].ID < entries[j].ID })
	parent := filepath.Dir(filepath.Dir(filepath.Dir(req.RunDir)))
	var out []bugPriorSweep
	for _, entry := range entries {
		if entry == nil || entry.Notes == nil || !isCodeReviewTransitionNote(*entry.Notes) {
			continue
		}
		runID, digest := bugGateRunAndDigest(*entry.Notes)
		sweeps, bad, err := appliedRunSweeps(parent, req, runID, digest)
		if err != nil {
			return nil, nil, err
		}
		for _, sweep := range sweeps {
			out = append(out, bugPriorSweep{runID, sweep})
		}
		for _, class := range bad {
			if unsupported[runID] == nil {
				unsupported[runID] = map[string]bool{}
			}
			unsupported[runID][class] = true
		}
	}
	return out, unsupported, nil
}

func isCodeReviewTransitionNote(note string) bool {
	match := bugGateTransitionNote.FindStringSubmatch(note)
	return match != nil && match[1] == "code_review"
}

func bugGateRunAndDigest(note string) (string, string) {
	fields := strings.Fields(note)
	return fields[5], fields[7]
}

func appliedRunSweeps(parent string, req gatepersist.Request, runID, digest string) ([]gateresult.DefectClassSweep, []string, error) {
	dir, data, accepted, err := readAcceptedRunReceipt(parent, req, runID, digest)
	if err != nil {
		return nil, nil, err
	}
	if !accepted {
		return nil, nil, nil // not an accepted, applied result: it supplies no authority
	}
	envelope, err := workercontrol.Decode(data)
	if err != nil {
		return nil, nil, err
	}
	result, err := gateresult.Decode(envelope.GateResult)
	if err != nil {
		return nil, nil, err
	}
	// Historical guard records bind to this run's own retained candidate.
	runReq := gatepersist.Request{RunDir: dir, EvidenceRoot: req.EvidenceRoot, EnvelopeJSON: data, EntityKey: req.EntityKey, EntityType: req.EntityType}
	var complete []gateresult.DefectClassSweep
	var bad []string
	for _, sweep := range result.RemediationSweeps {
		if sweep.Status != "complete" {
			continue
		}
		// A claimed completion earns historical credit only while its paired
		// guard evidence still resolves; otherwise it supplies no authority.
		if verifyBugSweepGuard(req, sweep, runReq) == nil {
			complete = append(complete, sweep)
		} else {
			bad = append(bad, sweep.ClassKey)
		}
	}
	return complete, bad, nil
}

func readAcceptedRunReceipt(parent string, req gatepersist.Request, runID, digest string) (string, []byte, bool, error) {
	dir, err := gaterun.RunDir(parent, runID)
	if err != nil {
		return "", nil, false, err
	}
	state, exists, err := gaterun.LoadOperationState(dir)
	if err != nil || !exists {
		return "", nil, false, fmt.Errorf("accepted run %s operation state is unavailable", runID)
	}
	if !isAcceptedAppliedRun(state, req.EntityKey, digest) {
		return dir, nil, false, nil
	}
	data, exists, err := gaterun.ReadResult(dir)
	if err != nil || !exists {
		return "", nil, false, fmt.Errorf("accepted run %s result is unavailable", runID)
	}
	if err := verifyAcceptedRunIdentity(dir, req, runID, digest, data); err != nil {
		return "", nil, false, err
	}
	return dir, data, true, nil
}

func isAcceptedAppliedRun(state *gaterun.OperationState, entityKey, digest string) bool {
	return state.PersistenceState == gaterun.PersistenceStateTransitioned && state.OperationDigest == digest && strings.EqualFold(state.EntityKey, entityKey)
}

func verifyAcceptedRunIdentity(dir string, req gatepersist.Request, runID, digest string, data []byte) error {
	identity, exists, err := gaterun.ReadIdentity(dir)
	if err != nil || !exists {
		return fmt.Errorf("accepted run %s identity is unavailable", runID)
	}
	computed, err := gaterun.ComputeBoundOperationDigest(req.EntityKey, string(req.EntityType), "code_review", "code_review", data, identity.PlanRoot, identity.PlanCommit, identity.PlanBlob)
	if err != nil || computed != digest {
		return fmt.Errorf("accepted run %s result does not match its receipt", runID)
	}
	return nil
}

func sitePath(site string) string {
	if i := strings.LastIndex(site, ":"); i > 0 {
		return site[:i]
	}
	return site
}

func scopeCovers(scope []string, site string) bool {
	path := sitePath(site)
	for _, member := range scope {
		if member == path || member == site || strings.HasPrefix(path, strings.TrimSuffix(member, "/")+"/") {
			return true
		}
	}
	return false
}

// latestRecurrenceMatch returns the newest accepted completed sweep of the same
// class whose scope covers a site of a fingerprint it has not already seen.
func latestRecurrenceMatch(prior []bugPriorSweep, occurrence bugOccurrence) *bugPriorSweep {
	for _, candidate := range prior {
		if candidate.Sweep.ClassKey == occurrence.class && seenInSweep(candidate.Sweep, occurrence.fingerprint) {
			return nil // a recorded fingerprint follows the existing same-fingerprint path
		}
	}
	for i := len(prior) - 1; i >= 0; i-- {
		candidate := prior[i]
		if candidate.Sweep.ClassKey != occurrence.class {
			continue
		}
		for _, site := range occurrence.sites {
			if scopeCovers(candidate.Sweep.SearchScope, site) {
				return &candidate
			}
		}
	}
	return nil
}

func seenInSweep(sweep gateresult.DefectClassSweep, fingerprint string) bool {
	for _, instance := range sweep.Instances {
		if instance.Fingerprint == fingerprint {
			return true
		}
	}
	return false
}

func requireRecurrenceEvidence(req gatepersist.Request, occurrence bugOccurrence, match bugPriorSweep) error {
	root := bugEvidenceProject(req)
	for _, pointer := range occurrence.evidence {
		if !filepath.IsLocal(pointer) {
			continue
		}
		data, err := readBoundedBugEvidence(root, pointer, bugEvidenceLimit(""))
		if err != nil {
			continue
		}
		var record bugRecurrenceRecord
		if decodeStrict(data, &record) != nil || record.Kind != "recurrence" {
			continue
		}
		return checkRecurrenceRecord(record, match)
	}
	return fmt.Errorf("explicit recurrence evidence citing the prior sweep, its class and scope is required")
}

func checkRecurrenceRecord(record bugRecurrenceRecord, match bugPriorSweep) error {
	if record.PriorRunID != match.RunID || record.ClassKey != match.Sweep.ClassKey || !seenInSweep(match.Sweep, record.PriorInstanceFinger) {
		return fmt.Errorf("recurrence cites a different sweep than the latest accepted one")
	}
	if !sameMembers(record.Scope, match.Sweep.SearchScope) {
		return fmt.Errorf("recurrence scope differs from the prior sweep's recorded scope")
	}
	enumerated := make(map[string]bool, len(record.RenewedEnumeration))
	for _, member := range record.RenewedEnumeration {
		enumerated[member] = true
	}
	for _, member := range match.Sweep.SearchScope {
		if !enumerated[member] {
			return fmt.Errorf("renewed enumeration omits %s from the prior scope", member)
		}
	}
	return nil
}

func sameMembers(a, b []string) bool {
	set := make(map[string]bool, len(a))
	for _, v := range a {
		set[v] = true
	}
	if len(set) != len(b) {
		return false
	}
	for _, v := range b {
		if !set[v] {
			return false
		}
	}
	return true
}
