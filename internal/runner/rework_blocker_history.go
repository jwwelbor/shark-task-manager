package runner

import (
	"encoding/json"
	"fmt"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/models"
)

// GateResultHistoryReader reads persisted GateResult summary and finding notes
// directly from SQLite entity_notes.
type GateResultHistoryReader struct {
	Notes       gatepersist.NoteReader
	ProjectRoot string
}

type gateSummaryNote struct {
	RunID      string `json:"run_id"`
	Gate       string `json:"gate"`
	RecordKind string `json:"record_kind"`
	Role       string `json:"role"`
	OutcomeKey string `json:"outcome_key"`
}

type gateFindingNote struct {
	RunID       string `json:"run_id"`
	Gate        string `json:"gate"`
	RecordKind  string `json:"record_kind"`
	Severity    string `json:"severity"`
	ClassKey    string `json:"class_key"`
	Fingerprint string `json:"fingerprint"`
	Disposition string `json:"disposition"`
}

func gateSummaryMetadata(note *models.EntityNote, gate string) (gateSummaryNote, bool, error) {
	metadata, include, err := decodeGateSummary(note)
	if err != nil || !include || metadata.Gate != gate {
		return gateSummaryNote{}, false, err
	}
	return metadata, true, nil
}

// decodeGateSummary decodes a GateResult summary note of any gate. Undecodable
// metadata and a summary without run identity or role fail closed.
func decodeGateSummary(note *models.EntityNote) (gateSummaryNote, bool, error) {
	if note == nil || note.Metadata == nil {
		return gateSummaryNote{}, false, nil
	}
	var metadata gateSummaryNote
	if err := json.Unmarshal([]byte(*note.Metadata), &metadata); err != nil {
		return gateSummaryNote{}, false, fmt.Errorf("decode persisted blocker metadata: %w", err)
	}
	if metadata.RecordKind != "gate_summary" {
		return gateSummaryNote{}, false, nil
	}
	if metadata.RunID == "" || metadata.Role == "" || metadata.Gate == "" {
		return gateSummaryNote{}, false, fmt.Errorf("persisted blocker note %d has no run identity, gate or role", note.ID)
	}
	return metadata, true, nil
}

// decodeGateFinding decodes a persisted review-finding note. Undecodable
// metadata or findings missing run identity, severity, or disposition fail closed.
func decodeGateFinding(note *models.EntityNote) (gateFindingNote, bool, error) {
	if note == nil || note.Metadata == nil {
		return gateFindingNote{}, false, nil
	}
	var metadata gateFindingNote
	if err := json.Unmarshal([]byte(*note.Metadata), &metadata); err != nil {
		return gateFindingNote{}, false, fmt.Errorf("decode persisted blocker metadata: %w", err)
	}
	if metadata.RecordKind != "finding" {
		return gateFindingNote{}, false, nil
	}
	if metadata.RunID == "" || metadata.Severity == "" || metadata.Disposition == "" {
		return gateFindingNote{}, false, fmt.Errorf("persisted finding note %d has no run identity, severity or disposition", note.ID)
	}
	return metadata, true, nil
}

// collectRunBlockers builds each run's open blocker set from persisted finding
// notes after the active resume marker. Only findings with disposition=="open"
// and severity=="blocker" enter the blocker set; non-blockers are excluded.
func collectRunBlockers(notes []*models.EntityNote, after int64) (map[string]map[string]struct{}, error) {
	byRun := make(map[string]map[string]struct{})
	for _, note := range notes {
		if noteID(note) <= after {
			continue
		}
		finding, include, err := decodeGateFinding(note)
		if err != nil {
			return nil, err
		}
		if !include {
			continue
		}
		if finding.Disposition != string(gateresult.DispositionOpen) || finding.Severity != gateresult.SeverityBlocker {
			continue
		}
		identity := findingBlockerIdentity(finding.Fingerprint, finding.ClassKey)
		if identity == "" {
			return nil, fmt.Errorf("persisted finding note %d has no stable blocker identity", note.ID)
		}
		set := byRun[finding.RunID]
		if set == nil {
			set = make(map[string]struct{})
			byRun[finding.RunID] = set
		}
		set[identity] = struct{}{}
	}
	return byRun, nil
}

func findingBlockerIdentity(fingerprint, classKey string) string {
	if fingerprint != "" {
		return fingerprint
	}
	return classKey
}

func gateFindingBlockerIdentity(finding gateresult.Finding) string {
	return findingBlockerIdentity(finding.Fingerprint, finding.ClassKey)
}

func openGateBlockerSet(result *gateresult.GateResult) (map[string]struct{}, error) {
	set := make(map[string]struct{})
	if result == nil {
		return nil, fmt.Errorf("GateResult is missing")
	}
	for _, finding := range result.Findings {
		if finding.Disposition != gateresult.DispositionOpen || finding.Severity != gateresult.SeverityBlocker {
			continue
		}
		identity := gateFindingBlockerIdentity(finding)
		if identity == "" {
			return nil, fmt.Errorf("open finding has no stable blocker identity")
		}
		set[identity] = struct{}{}
	}
	return set, nil
}

// ReworkHistoryMadeProgress accepts only a strict subset of the immediately
// prior blocker set and rejects any blocker identity cleared by an earlier
// result and subsequently reopened.
func ReworkHistoryMadeProgress(history []map[string]struct{}) bool {
	if len(history) < 2 {
		return true
	}
	previous, current := history[len(history)-2], history[len(history)-1]
	if len(current) >= len(previous) {
		return false
	}
	for identity := range current {
		if _, existed := previous[identity]; !existed {
			return false
		}
		if reopened(history[:len(history)-1], identity) {
			return false
		}
	}
	return true
}
