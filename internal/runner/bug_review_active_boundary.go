package runner

import (
	"fmt"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

const resumeAuditPrefix = "Human resumed automatic rework: "

// requireResumeMarkers is the audit-to-marker join: every resume audit needs
// exactly one marker, or a lost or unreadable note would hide the resume.
// claimed counts the markers already joined to each history ID.
func requireResumeMarkers(history []*models.EntityHistory, claimed map[int64]int) error {
	for _, entry := range history {
		if !isResumeAudit(entry) {
			continue
		}
		switch claimed[entry.ID] {
		case 1:
		case 0:
			return fmt.Errorf("resume audit has no marker")
		default:
			return fmt.Errorf("resume markers share one audit")
		}
	}
	return nil
}

func isResumeAudit(entry *models.EntityHistory) bool {
	if entry == nil || entry.Notes == nil || entry.FromStatus == nil || entry.Forced {
		return false
	}
	return *entry.FromStatus == entry.ToStatus && strings.HasPrefix(*entry.Notes, resumeAuditPrefix)
}

// activeReviewResumeBoundary uses history IDs only after joining each marker to
// its unique status audit. Note IDs are never compared to history IDs.
func (c *bugCredit) activeReviewResumeBoundary(req gatepersist.Request, notes []*models.EntityNote, history []*models.EntityHistory) (int64, error) {
	var lower int64
	claimed := map[int64]int{}
	for _, note := range notes {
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
		if c.hasUnreviewedSummary(notes, marker.AuthorizesThroughNoteID, note.ID) {
			return 0, fmt.Errorf("resume history has unreviewed evidence")
		}
		claimed[audit.ID]++
		if audit.ID > lower {
			lower = audit.ID
		}
	}
	return lower, requireResumeMarkers(history, claimed)
}
