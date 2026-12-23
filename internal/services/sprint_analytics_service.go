package services

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	sprint "github.com/jwwelbor/shark-task-manager/internal/repository/sprint"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

// SprintAnalyticsService orchestrates sprint analytics queries (E19-F04).
// It is read-only and has no workflow validation dependencies; it is kept
// separate from SprintService to maintain single responsibility
// (Decision 3 in spec §5).
type SprintAnalyticsService struct {
	analyticsRepo SprintAnalyticsRepository // required
	sprintRepo    SprintRepository          // required for burndown / summary (may be nil for velocity-only use)
	now           func() time.Time          // injectable time source; defaults to time.Now
	workflowSvc   *workflow.Service
}

// velocitySprintRepository is implemented by the production analytics adapter.
// It projects workflow-derived done-phase sprint candidates; this service then
// classifies the assigned items using their entity-specific workflows.
type velocitySprintRepository interface {
	ListVelocitySprints(ctx context.Context, limit int, statuses []string) ([]AnalyticsVelocitySprint, error)
}

// SetWorkflow configures sprint and task status classification for analytics.
func (s *SprintAnalyticsService) SetWorkflow(workflowSvc *workflow.Service) {
	s.workflowSvc = workflowSvc
}

// NewSprintAnalyticsService creates a SprintAnalyticsService.
// analyticsRepo is required. sprintRepo is required for GetBurndown and
// GetSummary but may be nil if only GetVelocity is called.
func NewSprintAnalyticsService(
	analyticsRepo SprintAnalyticsRepository,
	sprintRepo SprintRepository,
) *SprintAnalyticsService {
	return &SprintAnalyticsService{
		analyticsRepo: analyticsRepo,
		sprintRepo:    sprintRepo,
		now:           time.Now,
	}
}

// newSprintAnalyticsServiceWithClock creates a SprintAnalyticsService with an
// injectable time source. Used in tests to control "today" deterministically.
// See TC-B-12 (nil ActualRemaining for future days).
func newSprintAnalyticsServiceWithClock(
	analyticsRepo SprintAnalyticsRepository,
	sprintRepo SprintRepository,
	now func() time.Time,
) *SprintAnalyticsService {
	return &SprintAnalyticsService{
		analyticsRepo: analyticsRepo,
		sprintRepo:    sprintRepo,
		now:           now,
	}
}

// GetVelocity returns velocity data for the last n completed sprints.
//
// Validation: n must be in the range [1, 100]. Values outside this range
// return an error without calling the repository.
//
// Trailing average is the mean of CompletedSize values across all returned
// rows, including rows with zero CompletedSize (zero-velocity sprints
// contribute 0 to the numerator but are included in the denominator).
// This matches AC-V-4 and TC-V-07.
//
// InsufficientData is set to true when the repository returns fewer than 3
// rows; this is informational only and does not cause an error (AC-V-5,
// TC-V-09).
func (s *SprintAnalyticsService) GetVelocity(ctx context.Context, n int) (*VelocityResult, error) {
	// Validate n range (AC-V-2, TC-V-04)
	if n < 1 || n > 100 {
		return nil, fmt.Errorf("sprints must be between 1 and 100, got %d", n)
	}

	rows, err := s.velocityRows(ctx, n)
	if err != nil {
		return nil, fmt.Errorf("failed to get velocity data: %w", err)
	}

	// Build per-sprint breakdown
	sprints := make([]VelocitySprint, len(rows))
	var totalSize int
	for i, row := range rows {
		sprints[i] = VelocitySprint{
			Key:              row.SprintKey,
			Name:             row.SprintName,
			CompletedSize:    row.CompletedSize,
			UnsizedCompleted: row.UnsizedCompleted,
		}
		totalSize += row.CompletedSize
	}

	// Compute trailing average.
	// Denominator is len(rows) — zero-velocity sprints are included (AC-V-4).
	// When len(rows) == 0 the average is 0.0; no divide-by-zero (TC-V-08).
	var trailingAverage float64
	if len(rows) > 0 {
		trailingAverage = float64(totalSize) / float64(len(rows))
	}

	result := &VelocityResult{
		Sprints:          sprints,
		TrailingAverage:  trailingAverage,
		SprintCount:      len(rows),
		InsufficientData: len(rows) < 3, // AC-V-5, TC-V-09
	}

	return result, nil
}

// GetBurndown returns burndown data for the sprint identified by sprintKey.
// If sprintKey is empty, the current active sprint is used (AC-B-1, TC-B-01).
//
// The burndown is reconstructed from multi-entity entity_history events
// (task, bug, change_card mapped from 'change', tech_debt) via
// analyticsRepo.GetCompletionEvents.
//
// ActualRemaining is nil for calendar days that fall after today's date
// (AC-B-8, TC-B-12). IdealRemaining is always populated. The ideal line
// resets piecewise whenever entities are added or removed mid-sprint
// (AC-B-3, TC-B-06).
func (s *SprintAnalyticsService) GetBurndown(ctx context.Context, sprintKey string) (*BurndownResult, error) {
	sp, err := s.resolveBurndownSprint(ctx, sprintKey)
	if err != nil {
		return nil, err
	}
	if s.isPlanningSprintStatus(string(sp.Status)) {
		return &BurndownResult{
			SprintKey:  sp.Key,
			SprintName: sp.Name,
			DataPoints: []BurndownDataPoint{},
		}, nil
	}
	entities, err := s.analyticsRepo.GetSprintAssignedEntities(ctx, sp.ID)
	if err != nil {
		return nil, fmt.Errorf("failed to get assigned entities for sprint %q: %w", sp.Key, err)
	}
	completionEvents, err := s.analyticsRepo.GetCompletionEvents(ctx, sp.ID, sp.StartDate, sp.EndDate)
	if err != nil {
		return nil, fmt.Errorf("failed to get completion events for sprint %q: %w", sp.Key, err)
	}
	completedAt := s.buildCompletedAtMap(completionEvents)
	startDay := truncateToDay(sp.StartDate)
	initialTotal := computeSizeAtDay(entities, startDay)
	unsizedTotal := countUnsizedAtDay(entities, startDay)
	dataPoints := buildBurndownDataPoints(entities, completedAt, startDay, truncateToDay(sp.EndDate), truncateToDay(s.now()), initialTotal)
	return &BurndownResult{
		SprintKey:    sp.Key,
		SprintName:   sp.Name,
		TotalSize:    initialTotal,
		UnsizedTotal: unsizedTotal,
		DataPoints:   dataPoints,
	}, nil
}

func (s *SprintAnalyticsService) resolveBurndownSprint(ctx context.Context, sprintKey string) (*models.Sprint, error) {
	if sprintKey != "" {
		sp, err := s.sprintRepo.GetByKey(ctx, sprintKey)
		if err != nil {
			return nil, fmt.Errorf("failed to get sprint %q: %w", sprintKey, err)
		}
		return sp, nil
	}
	activeStatuses := []string{"active"}
	if s.workflowSvc != nil {
		activeStatuses = s.workflowSvc.ForLevel(workflow.LevelSprint).GetStatusesByPhase("execution")
	}
	for _, activeStatus := range activeStatuses {
		filters := &sprint.SprintListFilters{Status: sprintStatusPtr(activeStatus)}
		listed, err := s.sprintRepo.List(ctx, filters)
		if err != nil {
			return nil, fmt.Errorf("failed to find active sprint: %w", err)
		}
		if len(listed) > 0 {
			return listed[0], nil
		}
	}
	return nil, fmt.Errorf("no active sprint found")
}

func (s *SprintAnalyticsService) buildCompletedAtMap(completionEvents []AnalyticsCompletionEvent) map[burndownEntityKey]time.Time {
	completedAt := make(map[burndownEntityKey]time.Time)
	itemWorkflows := newSprintEntityWorkflowIndex(s.workflowSvc)
	for _, ev := range completionEvents {
		if itemWorkflows.isSuccessfulCompletion(ev.EntityType, ev.NewStatus) {
			k := burndownEntityKey{entityType: ev.EntityType, entityID: ev.EntityID}
			if existing, ok := completedAt[k]; !ok || ev.Timestamp.Before(existing) {
				completedAt[k] = ev.Timestamp
			}
		}
	}
	return completedAt
}

func buildBurndownDataPoints(
	entities []AnalyticsAssignedEntity,
	completedAt map[burndownEntityKey]time.Time,
	startDay, endDay, today time.Time,
	initialTotal int,
) []BurndownDataPoint {
	durationDays := int(endDay.Sub(startDay).Hours()/24) + 1
	if durationDays < 1 {
		durationDays = 1
	}
	dataPoints := make([]BurndownDataPoint, 0, durationDays)
	idealCurrentSize := float64(initialTotal)
	idealSegmentStart := startDay
	for dayOffset := 0; dayOffset < durationDays; dayOffset++ {
		currentDay := startDay.AddDate(0, 0, dayOffset)
		if dayOffset > 0 {
			prevTotal := computeSizeAtDay(entities, startDay.AddDate(0, 0, dayOffset-1))
			if currTotal := computeSizeAtDay(entities, currentDay); currTotal != prevTotal {
				idealCurrentSize = float64(currTotal)
				idealSegmentStart = currentDay
			}
		}
		idealRemaining := computeIdealRemaining(idealCurrentSize, idealSegmentStart, currentDay, endDay)
		dp := BurndownDataPoint{
			Date:             currentDay,
			IdealRemaining:   idealRemaining,
			UnsizedRemaining: countUnsizedAtDay(entities, currentDay),
		}
		if !currentDay.After(today) {
			f := float64(computeActualRemainingAtDay(entities, completedAt, currentDay))
			dp.ActualRemaining = &f
		}
		dataPoints = append(dataPoints, dp)
	}
	return dataPoints
}

func computeIdealRemaining(idealCurrentSize float64, segmentStart, currentDay, endDay time.Time) float64 {
	if currentDay.Equal(endDay) {
		return 0.0
	}
	segmentDays := int(endDay.Sub(segmentStart).Hours()/24) + 1
	daysElapsed := int(currentDay.Sub(segmentStart).Hours() / 24)
	if segmentDays <= 0 {
		return 0.0
	}
	return idealCurrentSize * float64(segmentDays-daysElapsed) / float64(segmentDays)
}

// =============================================================================
// Private helpers
// =============================================================================

// burndownEntityKey identifies an entity in the completion-event map used
// during burndown reconstruction.
type burndownEntityKey struct {
	entityType string
	entityID   int64
}

// sprintStatusPtr returns a pointer to a SprintStatus — used to populate filter structs.
func sprintStatusPtr(s string) *models.SprintStatus {
	status := models.SprintStatus(s)
	return &status
}

// truncateToDay truncates a time to midnight UTC for day-boundary comparisons.
func truncateToDay(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

func (s *SprintAnalyticsService) isPlanningSprintStatus(status string) bool {
	if s.workflowSvc != nil {
		sprintWf := s.workflowSvc.ForLevel(workflow.LevelSprint)
		norm := sprintWf.NormalizeStatus(status)
		for _, candidate := range sprintWf.GetStatusesByPhase("planning") {
			if strings.EqualFold(sprintWf.NormalizeStatus(candidate), norm) {
				return true
			}
		}
		return false
	}
	return status == "planning"
}

func (s *SprintAnalyticsService) isTerminalSprintStatus(status string) bool {
	if s.workflowSvc != nil {
		return s.workflowSvc.ForLevel(workflow.LevelSprint).GetStatusMetadata(status).Phase == "done"
	}
	return status == "completed" || status == "archived"
}

func (s *SprintAnalyticsService) velocityRows(ctx context.Context, limit int) ([]AnalyticsVelocityRow, error) {
	if repo, ok := s.analyticsRepo.(velocitySprintRepository); ok {
		sprints, err := repo.ListVelocitySprints(ctx, limit, s.successfulDoneSprintStatuses())
		if err != nil {
			return nil, err
		}
		itemWorkflows := newSprintEntityWorkflowIndex(s.workflowSvc)
		rows := make([]AnalyticsVelocityRow, 0, len(sprints))
		for _, sp := range sprints {
			entities, err := s.analyticsRepo.GetSprintAssignedEntities(ctx, sp.ID)
			if err != nil {
				return nil, fmt.Errorf("failed to get assigned entities for velocity sprint %s: %w", sp.Key, err)
			}
			row := AnalyticsVelocityRow{SprintKey: sp.Key, SprintName: sp.Name}
			for _, entity := range entities {
				if !itemWorkflows.isSuccessfulCompletion(entity.EntityType, entity.Status) {
					continue
				}
				if entity.Size == nil {
					row.UnsizedCompleted++
					continue
				}
				row.CompletedSize += *entity.Size
			}
			rows = append(rows, row)
		}
		return rows, nil
	}

	// Compatibility seam for existing in-memory analytics fakes. Production
	// adapters implement velocitySprintRepository above, so delivery metrics
	// always use current status and workflow-derived sprint selection.
	return s.analyticsRepo.GetVelocityData(ctx, limit)
}

func (s *SprintAnalyticsService) successfulDoneSprintStatuses() []string {
	workflowSvc := s.workflowSvc
	if workflowSvc == nil {
		workflowSvc = workflow.NewServiceFromMultiLevel(nil)
	}
	sprintWorkflow := workflowSvc.ForLevel(workflow.LevelSprint)
	statuses := make([]string, 0)
	for _, status := range sprintWorkflow.GetStatusesByPhase("done") {
		canonical := sprintWorkflow.NormalizeStatus(status)
		if !sprintWorkflow.GetStatusMetadata(canonical).ExcludeFromProgress {
			statuses = append(statuses, canonical)
		}
	}
	return workflowStatusVocabulary(sprintWorkflow, statuses)
}

// computeSizeAtDay returns the total sized value of all entities that are
// "active" on the given day: assigned on or before the day AND not removed
// before the day (removed_at IS NULL or removed_at > day end-of-day).
//
// Unsized entities (Size == nil) contribute 0 to the sum (per Decision 5 in spec).
func computeSizeAtDay(entities []AnalyticsAssignedEntity, day time.Time) int {
	dayEnd := day.Add(24*time.Hour - time.Nanosecond)
	total := 0
	for _, e := range entities {
		if !isActiveOnDay(e, day, dayEnd) {
			continue
		}
		if e.Size != nil {
			total += *e.Size
		}
	}
	return total
}

// countUnsizedAtDay counts entities active on the given day that have no size.
func countUnsizedAtDay(entities []AnalyticsAssignedEntity, day time.Time) int {
	dayEnd := day.Add(24*time.Hour - time.Nanosecond)
	count := 0
	for _, e := range entities {
		if isActiveOnDay(e, day, dayEnd) && e.Size == nil {
			count++
		}
	}
	return count
}

// isActiveOnDay returns true when an entity is active (assigned but not removed)
// within the given day window.
func isActiveOnDay(e AnalyticsAssignedEntity, dayStart, dayEnd time.Time) bool {
	// Entity must be assigned on or before the end of the day.
	if e.AssignedAt.After(dayEnd) {
		return false
	}
	// If removed, the removal must not have happened before the start of the day.
	if e.RemovedAt != nil && e.RemovedAt.Before(dayStart) {
		return false
	}
	return true
}

// computeActualRemainingAtDay computes the actual remaining Σ size on the
// given calendar day. An entity is "remaining" if it has not reached a terminal
// status as of end-of-day on that day based on entity_history completion events
// across all sprint-eligible entity types (task, bug, change_card, tech_debt).
func computeActualRemainingAtDay(
	entities []AnalyticsAssignedEntity,
	completedAt map[burndownEntityKey]time.Time,
	day time.Time,
) int {
	dayStart := day
	dayEnd := day.Add(24*time.Hour - time.Nanosecond)

	total := 0
	for _, e := range entities {
		if !isActiveOnDay(e, dayStart, dayEnd) {
			continue
		}
		k := burndownEntityKey{entityType: e.EntityType, entityID: e.EntityID}
		if completionTime, ok := completedAt[k]; ok && !completionTime.After(dayEnd) {
			// Completed on or before end of this day -- does not count.
			continue
		}
		if e.Size != nil {
			total += *e.Size
		}
	}
	return total
}
