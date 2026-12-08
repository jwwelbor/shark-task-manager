package gatepersist

import (
	"encoding/json"
	"fmt"

	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/models"
)

// VerifySummaryProvenance checks the parent-authored summary and its completed
// create-once suboperation against the immutable result's summary text.
func VerifySummaryProvenance(note *models.EntityNote, state *gaterun.OperationState, gate, digest, summary string) error {
	if note == nil || note.Metadata == nil || state == nil || note.NoteType != models.NoteType("review") {
		return fmt.Errorf("gate summary is unavailable")
	}
	var meta map[string]any
	if err := json.Unmarshal([]byte(*note.Metadata), &meta); err != nil {
		return err
	}
	op := gateSummaryOperation(summaryFrom(gate, summary))
	sub := op.suboperationID(digest)
	if note.Content != op.content || meta[metaContentDigest] != op.contentDigest() || meta[metaSuboperationID] != sub || !state.HasCompleted(sub) {
		return fmt.Errorf("gate summary provenance mismatch")
	}
	return nil
}
