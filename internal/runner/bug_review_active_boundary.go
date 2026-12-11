package runner

import (
	"fmt"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

// activeReviewResumeBoundary uses history IDs only after joining each marker to
// its unique status audit. Note IDs are never compared to history IDs.
func (c *bugCredit) activeReviewResumeBoundary(req gatepersist.Request, notes []*models.EntityNote, history []*models.EntityHistory) (int64, error) {
	cutoff, err := c.intervalCutoff(history, notes)
	if err != nil {
		return 0, err
	}
	var lower int64
	for _, note := range notes {
		if activeNoteAfterBoundary(note, cutoff) {
			continue
		}
		marker, ok, err := services.ParseReworkResumeMarker(note, req.EntityType, req.EntityKey)
		if err != nil {
			return 0, err
		}
		if !ok {
			continue
		}
		audit, err := resumeAudit(note, marker, c.historyForReason(history, note.Content))
		if err != nil {
			return 0, err
		}
		if c.afterCutoff(audit.ID) {
			continue
		}
		if c.hasUnreviewedSummary(notes, marker.AuthorizesThroughNoteID, note.ID) {
			return 0, fmt.Errorf("resume history has unreviewed evidence")
		}
		if audit.ID > lower {
			lower = audit.ID
		}
	}
	return lower, nil
}

func activeNoteAfterBoundary(note *models.EntityNote, cutoff int64) bool {
	return cutoff != 0 && noteID(note) > cutoff
}
