package runner

import (
	"encoding/json"
	"fmt"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/workercontrol"
)

// GateResultHistoryReader joins persisted finding notes to their immutable
// worker result sidecars. Note metadata supplies the entity, gate and run ID;
// the validated GateResult sidecar remains the source of blocker identities.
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

func readGateBlockerSet(projectRoot, runID string) (map[string]struct{}, error) {
	dir, err := gaterun.RunDir(projectRoot, runID)
	if err != nil {
		return nil, fmt.Errorf("resolve persisted blocker run: %w", err)
	}
	data, exists, err := gaterun.ReadResult(dir)
	if err != nil || !exists {
		if err == nil {
			err = fmt.Errorf("result sidecar is missing")
		}
		return nil, fmt.Errorf("read persisted blocker run %s: %w", runID, err)
	}
	envelope, err := workercontrol.Decode(data)
	if err != nil {
		return nil, fmt.Errorf("decode persisted blocker run %s: %w", runID, err)
	}
	result, err := gateresult.Decode(envelope.GateResult)
	if err != nil {
		return nil, fmt.Errorf("decode persisted GateResult %s: %w", runID, err)
	}
	set, err := openGateBlockerSet(result)
	if err != nil {
		return nil, fmt.Errorf("persisted GateResult %s has unknown blocker identity: %w", runID, err)
	}
	return set, nil
}

func gateFindingBlockerIdentity(finding gateresult.Finding) string {
	if finding.Fingerprint != "" {
		return finding.Fingerprint
	}
	return finding.ClassKey
}

func openGateBlockerSet(result *gateresult.GateResult) (map[string]struct{}, error) {
	set := make(map[string]struct{})
	if result == nil {
		return nil, fmt.Errorf("GateResult is missing")
	}
	for _, finding := range result.Findings {
		if finding.Disposition != gateresult.DispositionOpen {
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

// reworkHistoryMadeProgress accepts only a strict subset of the immediately
// prior blocker set and rejects any identity cleared by an earlier result.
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
		if clearedEarlier(history, identity) {
			return false
		}
	}
	return true
}

// clearedEarlier reports whether identity was open in an earlier result while
// some intermediate result before the latest pair did not carry it.
func clearedEarlier(history []map[string]struct{}, identity string) bool {
	for _, earlier := range history[:len(history)-2] {
		if _, existed := earlier[identity]; !existed {
			continue
		}
		for _, middle := range history[1 : len(history)-1] {
			if _, present := middle[identity]; !present {
				return true
			}
		}
	}
	return false
}
