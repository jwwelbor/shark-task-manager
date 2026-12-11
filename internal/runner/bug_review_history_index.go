package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/models"
)

// reviewHistoryIndex is scoped to one dispatch, admission, or QA evaluation.
type reviewHistoryIndex struct {
	notes                 []*models.EntityNote
	reviews               []*models.EntityNote
	history               []*models.EntityHistory
	byReason              map[string][]*models.EntityHistory
	summaries             map[string][]reviewIndexedSummary
	invalidMetadata       bool
	invalidReviewMetadata bool
	summaryIDs            []int64
}

type reviewIndexedSummary struct {
	note  *models.EntityNote
	value bugIntervalSummary
}

func (c *bugCredit) evaluationCredit(preloaded bool) *bugCredit {
	if preloaded {
		return c
	}
	local := *c
	local.historyIndex, local.historyIndexErr = nil, nil
	local.activeHistory, local.activeHistoryErr, local.activeHistoryLoaded = nil, nil, false
	return &local
}

func hasReviewPredecessor(memo map[string]*bugPredecessor, unit bugCarriedUnit) bool {
	key := unit.PredecessorRun + "/" + unit.PredecessorOperation
	if unit.Version == 2 {
		key = "v2/" + key
	}
	return memo[key] != nil
}

func (c *bugCredit) reviewHistory(ctx context.Context, req gatepersist.Request) (*reviewHistoryIndex, error) {
	if c.historyIndex != nil || c.historyIndexErr != nil {
		return c.historyIndex, c.historyIndexErr
	}
	notes, err := c.notes.ListNotes(ctx, req.EntityType, req.EntityKey, []string{"review", "review-finding", "decision"})
	if err != nil {
		c.historyIndexErr = err
		return nil, err
	}
	history, err := c.history.GetHistory(ctx, req.EntityType, req.EntityKey)
	if err != nil {
		c.historyIndexErr = err
		return nil, err
	}
	notes, visible, err := c.beforeAcceptedReview(notes, history)
	if err != nil {
		c.historyIndexErr = err
		return nil, err
	}
	index := &reviewHistoryIndex{notes: notes, history: visible.earlier, byReason: map[string][]*models.EntityHistory{}, summaries: map[string][]reviewIndexedSummary{}}
	observeReviewWork(ctx, reviewWorkEvent{kind: "history-index", run: req.RunID, phase: req.Gate, cutoff: c.endID})
	index.indexNotes(notes)
	sort.Slice(index.summaryIDs, func(a, b int) bool { return index.summaryIDs[a] < index.summaryIDs[b] })
	index.indexHistory(visible.reasons)
	c.historyIndex = index
	return index, nil
}

// replayHistory is the only history the index builder can reach: the entries
// before the accepted review, and those plus the accepted entry for reason
// lookups, which activeHistorySummary needs to see the accepted transition.
type replayHistory struct {
	earlier []*models.EntityHistory
	reasons []*models.EntityHistory
}

// beforeAcceptedReview limits a QA replay to what the accepted review's own
// admission could see. Its summary is the first note that operation wrote and
// endID is its transition, so both bounds are exclusive.
func (c *bugCredit) beforeAcceptedReview(notes []*models.EntityNote, history []*models.EntityHistory) ([]*models.EntityNote, replayHistory, error) {
	if c.endID == 0 {
		return notes, replayHistory{earlier: history, reasons: history}, nil
	}
	accepted, earlier := splitAtAccepted(history, c.endID)
	if accepted == nil {
		return nil, replayHistory{}, fmt.Errorf("review cutoff is unbound")
	}
	var reviews []*models.EntityNote
	for _, note := range notes {
		if isReviewNote(note) {
			reviews = append(reviews, note)
		}
	}
	cut, err := intervalNoteBoundary(accepted, reviews)
	if err != nil {
		return nil, replayHistory{}, err
	}
	var visible []*models.EntityNote
	for _, note := range notes {
		if note != nil && note.ID < cut {
			visible = append(visible, note)
		}
	}
	return visible, replayHistory{earlier: earlier, reasons: append(append([]*models.EntityHistory(nil), earlier...), accepted)}, nil
}

func splitAtAccepted(history []*models.EntityHistory, acceptedID int64) (accepted *models.EntityHistory, earlier []*models.EntityHistory) {
	for _, entry := range history {
		switch {
		case entry == nil:
		case entry.ID == acceptedID:
			accepted = entry
		case entry.ID < acceptedID:
			earlier = append(earlier, entry)
		}
	}
	return accepted, earlier
}

func (i *reviewHistoryIndex) indexNotes(notes []*models.EntityNote) {
	for _, note := range notes {
		// Treat an untyped result conservatively as a possible review note.
		if isReviewNote(note) {
			i.reviews = append(i.reviews, note)
		}
		if note == nil || note.Metadata == nil {
			continue
		}
		if isGateSummaryNote(note) {
			i.summaryIDs = append(i.summaryIDs, note.ID)
		}
		var summary bugIntervalSummary
		if err := json.Unmarshal([]byte(*note.Metadata), &summary); err != nil {
			i.invalidMetadata = true
			if isReviewNote(note) {
				i.invalidReviewMetadata = true
			}
			continue
		}
		key := summary.RunID + "/" + summary.Digest
		i.summaries[key] = append(i.summaries[key], reviewIndexedSummary{note, summary})
	}
}

func isReviewNote(note *models.EntityNote) bool {
	return note != nil && (note.NoteType == "" || note.NoteType == models.NoteType("review"))
}

func (c *bugCredit) hasUnreviewedSummary(notes []*models.EntityNote, through, marker int64) bool {
	if c.historyIndex == nil {
		return unreviewedSummary(notes, through, marker) != 0
	}
	ids := c.historyIndex.summaryIDs
	pos := sort.Search(len(ids), func(i int) bool { return ids[i] > through })
	return pos < len(ids) && ids[pos] < marker
}

func (c *bugCredit) notesForSummary(notes []*models.EntityNote, summary bugIntervalSummary) []*models.EntityNote {
	if c.historyIndex == nil {
		return notes
	}
	var result []*models.EntityNote
	for _, item := range c.historyIndex.summaries[summary.RunID+"/"+summary.Digest] {
		result = append(result, item.note)
	}
	return result
}

func (i *reviewHistoryIndex) indexHistory(history []*models.EntityHistory) {
	for _, entry := range history {
		if entry == nil {
			continue
		}
		if entry.Notes != nil {
			i.byReason[*entry.Notes] = append(i.byReason[*entry.Notes], entry)
		}
	}
}

func (i *reviewHistoryIndex) summary(match []string, reviewsOnly bool) (bugIntervalSummary, error) {
	var result bugIntervalSummary
	if i.hasInvalidMetadata(reviewsOnly) {
		return result, fmt.Errorf("invalid gate summary metadata")
	}
	found := false
	for _, item := range i.summaries[match[3]+"/"+match[4]] {
		candidate := item.value
		if !item.included(reviewsOnly) || !candidate.matchesRun(match) {
			continue
		}
		if found || !candidate.matchesBoundary(match) {
			return result, fmt.Errorf("ambiguous gate summary")
		}
		result, found = candidate, true
	}
	if !found {
		return result, fmt.Errorf("gate transition has no matching summary")
	}
	return result, nil
}

func (i *reviewHistoryIndex) hasInvalidMetadata(reviewsOnly bool) bool {
	return (!reviewsOnly && i.invalidMetadata) || (reviewsOnly && i.invalidReviewMetadata)
}

func (item reviewIndexedSummary) included(reviewsOnly bool) bool {
	return !reviewsOnly || isReviewNote(item.note)
}

func (c *bugCredit) historyForReason(history []*models.EntityHistory, reason string) []*models.EntityHistory {
	if c.historyIndex != nil {
		return c.historyIndex.byReason[reason]
	}
	return history
}

func (c *bugCredit) indexedSummary(notes []*models.EntityNote, match []string, reviewsOnly bool) (bugIntervalSummary, error) {
	if c.historyIndex != nil {
		return c.historyIndex.summary(match, reviewsOnly)
	}
	return intervalSummary(notes, match)
}

func (i *reviewHistoryIndex) boundary(entry *models.EntityHistory, reviewsOnly bool) (int64, error) {
	match, err := intervalBoundaryMatch(entry)
	if err != nil {
		return 0, err
	}
	var id int64
	for _, item := range i.summaries[match[3]+"/"+match[4]] {
		if !item.included(reviewsOnly) {
			continue
		}
		if !item.value.matchesBoundary(match) {
			continue
		}
		if id != 0 {
			return 0, fmt.Errorf("ambiguous interval boundary")
		}
		id = item.note.ID
	}
	if id == 0 {
		return 0, fmt.Errorf("missing interval boundary note")
	}
	return id, nil
}
