package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

type activeHistoryContext struct {
	req                       gatepersist.Request
	notes                     []*models.EntityNote
	entries                   []*models.EntityHistory
	index                     *reviewHistoryIndex
	lower, upper, first, last int64
}

func (c *bugCredit) activeFindingHistory(ctx context.Context, req gatepersist.Request) (*activeReviewFindings, error) {
	if c.activeHistoryLoaded {
		return c.activeHistory, c.activeHistoryErr
	}
	c.activeHistoryLoaded = true
	c.activeHistory, c.activeHistoryErr = c.loadActiveFindingHistory(ctx, req)
	return c.activeHistory, c.activeHistoryErr
}

func (c *bugCredit) loadActiveFindingHistory(ctx context.Context, req gatepersist.Request) (*activeReviewFindings, error) {
	index, err := c.reviewHistory(ctx, req)
	if err != nil {
		return nil, err
	}
	notes, entries := index.notes, index.history
	bounds := activeHistoryContext{req: req, notes: notes, entries: entries, index: index, upper: c.endID}
	bounds.lower, err = c.activeReviewResumeBoundary(req, notes, entries)
	if err != nil {
		return nil, err
	}
	bounds.last, err = c.intervalCutoff(entries, notes)
	if err != nil {
		return nil, err
	}
	bounds.first, err = activeResumeNoteBoundary(req, notes, index, bounds.lower, bounds.last)
	if err != nil {
		return nil, err
	}
	observeReviewWork(ctx, reviewWorkEvent{kind: "history-fold", run: req.RunID, phase: req.Gate, cutoff: c.endID})
	return c.foldActiveHistory(ctx, bounds)
}

func activeResumeNoteBoundary(req gatepersist.Request, notes []*models.EntityNote, index *reviewHistoryIndex, lower, last int64) (int64, error) {
	if lower == 0 {
		return 0, nil
	}
	for _, note := range notes {
		if activeNoteAfterBoundary(note, last) {
			continue
		}
		marker, ok, err := services.ParseReworkResumeMarker(note, req.EntityType, req.EntityKey)
		if err != nil {
			return 0, err
		}
		if !ok {
			continue
		}
		audit, err := resumeAudit(note, marker, index.byReason[note.Content])
		if err != nil {
			return 0, err
		}
		if audit.ID == lower {
			return note.ID, nil
		}
	}
	return 0, fmt.Errorf("resume note boundary unavailable")
}

func (c *bugCredit) foldActiveHistory(ctx context.Context, b activeHistoryContext) (*activeReviewFindings, error) {
	notes := append([]*models.EntityNote(nil), b.notes...)
	sort.SliceStable(notes, func(i, j int) bool { return noteID(notes[i]) < noteID(notes[j]) })
	var events []orderedActiveReviewEvent
	seenHistory := map[int64]bool{}
	var lastHistory, firstReview int64
	for _, note := range notes {
		if !inNoteInterval(note, b.first, b.last) {
			continue
		}
		summary, isSummary, err := parseActiveHistorySummary(note)
		if err != nil {
			return nil, err
		}
		if !isSummary {
			continue
		}
		event, entry, applied, err := c.activeHistorySummary(ctx, b, note, summary)
		if err != nil {
			return nil, err
		}
		if !applied {
			continue
		}
		lastHistory, firstReview, err = updateActiveHistoryOrder(entry, summary, lastHistory, firstReview, seenHistory)
		if err != nil {
			return nil, err
		}
		events = append(events, orderedActiveReviewEvent{order: note.ID, run: summary.RunID, digest: summary.Digest, event: event})
	}
	if err := c.activeHistoryCompleteness(b, seenHistory, firstReview); err != nil {
		return nil, err
	}
	return foldOrderedActiveReviewEvents(events)
}

func (c *bugCredit) activeHistorySummary(ctx context.Context, b activeHistoryContext, note *models.EntityNote, summary bugIntervalSummary) (activeReviewEvent, *models.EntityHistory, bool, error) {
	state, err := activeHistoryState(b.req, summary)
	if err != nil {
		return activeReviewEvent{}, nil, false, err
	}
	applied, err := activeHistoryApplied(state)
	if err != nil || !applied {
		return activeReviewEvent{}, nil, false, err
	}
	reason := gatepersist.BoundTransitionReason(summary.Gate, summary.Outcome, summary.RunID, summary.Digest)
	match, err := activeHistoryTransition(b.index.byReason[reason], summary)
	if err != nil {
		return activeReviewEvent{}, nil, false, err
	}
	if match != nil {
		if match.ID <= b.lower || c.afterCutoff(match.ID) {
			return activeReviewEvent{}, nil, false, fmt.Errorf("gate summary outside review interval")
		}
		event, err := c.activeReviewBoundEvent(ctx, b.req, match, b.notes)
		return event, match, true, err
	}
	event, err := c.activeReviewNoTransition(ctx, b.req, summary, note, state)
	return event, nil, true, err
}

func (c *bugCredit) activeHistoryCompleteness(b activeHistoryContext, seen map[int64]bool, firstReview int64) error {
	for _, entry := range b.entries {
		if c.activeHistoryOutside(entry, b.lower) {
			continue
		}
		if forcedAfterFirstReview(entry, firstReview) {
			return errReviewForcedHistory
		}
		if missingActiveHistorySummary(entry, seen) {
			return fmt.Errorf("review transition has no ordered summary")
		}
	}
	return nil
}

func activeHistoryTransition(entries []*models.EntityHistory, summary bugIntervalSummary) (*models.EntityHistory, error) {
	reason := gatepersist.BoundTransitionReason(summary.Gate, summary.Outcome, summary.RunID, summary.Digest)
	var match *models.EntityHistory
	for _, entry := range entries {
		if !hasHistoryReason(entry, reason) {
			continue
		}
		if match != nil {
			return nil, fmt.Errorf("ambiguous review transition")
		}
		match = entry
	}
	return match, nil
}

func activeHistoryApplied(state *gaterun.OperationState) (bool, error) {
	if state.PersistenceState == gaterun.PersistenceStatePending || state.PersistenceState == gaterun.PersistenceStateComplete {
		return false, nil
	}
	if state.PersistenceState != gaterun.PersistenceStateTransitioned {
		return false, fmt.Errorf("gate summary operation not applied")
	}
	return true, nil
}

func activeHistoryState(req gatepersist.Request, summary bugIntervalSummary) (*gaterun.OperationState, error) {
	if !summary.validIdentity() {
		return nil, fmt.Errorf("invalid gate summary")
	}
	root := filepath.Dir(filepath.Dir(filepath.Dir(req.RunDir)))
	dir, err := gaterun.ExistingRunDir(root, summary.RunID)
	if err != nil {
		return nil, err
	}
	state, exists, err := gaterun.LoadOperationState(dir)
	if err != nil || !exists || !summaryStateIdentity(state, req, summary) {
		return nil, fmt.Errorf("gate summary operation unavailable")
	}
	return state, nil
}

func firstActiveReview(summary bugIntervalSummary, first int64) bool {
	return summary.Gate == "code_review" && first == 0
}
func (c *bugCredit) activeHistoryOutside(entry *models.EntityHistory, lower int64) bool {
	return entry == nil || entry.ID <= lower || c.afterCutoff(entry.ID)
}
func forcedAfterFirstReview(entry *models.EntityHistory, first int64) bool {
	return entry.Forced && (first == 0 || entry.ID > first)
}
func missingActiveHistorySummary(entry *models.EntityHistory, seen map[int64]bool) bool {
	return entry.Notes != nil && strings.HasPrefix(*entry.Notes, "gate ") && !seen[entry.ID]
}

func parseActiveHistorySummary(note *models.EntityNote) (bugIntervalSummary, bool, error) {
	var summary bugIntervalSummary
	if json.Unmarshal([]byte(*note.Metadata), &summary) != nil {
		return summary, false, fmt.Errorf("invalid review history note")
	}
	return summary, summary.RecordKind == "gate_summary", nil
}

func updateActiveHistoryOrder(entry *models.EntityHistory, summary bugIntervalSummary, last, first int64, seen map[int64]bool) (int64, int64, error) {
	if entry == nil {
		return last, first, nil
	}
	if entry.ID <= last {
		return last, first, fmt.Errorf("review event order is unverified")
	}
	seen[entry.ID] = true
	if firstActiveReview(summary, first) {
		first = entry.ID
	}
	return entry.ID, first, nil
}
