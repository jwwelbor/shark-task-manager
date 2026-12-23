package services

import (
	"context"
	"fmt"
)

type scopeTallies struct {
	plannedSize         int
	plannedCount        int
	unsizedPlanned      int
	addedMidSprintCount int
	addedMidSprintSize  int
	removedCount        int
	removedSize         int
	completedSize       int
	completedCount      int
	unsizedCompleted    int
}

func tallySprintScope(
	entities []AnalyticsAssignedEntity,
	completedSet map[summaryEntityKey]bool,
	isPlanned func(AnalyticsAssignedEntity) bool,
) scopeTallies {
	var t scopeTallies
	for _, e := range entities {
		if isPlanned(e) {
			t.plannedCount++
			if e.Size != nil {
				t.plannedSize += *e.Size
			} else {
				t.unsizedPlanned++
			}
		} else {
			t.addedMidSprintCount++
			if e.Size != nil {
				t.addedMidSprintSize += *e.Size
			}
		}
		if e.RemovedAt != nil {
			t.removedCount++
			if e.Size != nil {
				t.removedSize += *e.Size
			}
		}
		if completedSet[summaryEntityKey{e.EntityType, e.EntityID}] {
			t.completedCount++
			if e.Size != nil {
				t.completedSize += *e.Size
			} else {
				t.unsizedCompleted++
			}
		}
	}
	return t
}

func buildCompletedEntitySet(entities []AnalyticsAssignedEntity, itemWorkflows sprintEntityWorkflowIndex) map[summaryEntityKey]bool {
	completedSet := make(map[summaryEntityKey]bool, len(entities))
	for _, e := range entities {
		if itemWorkflows.isSuccessfulCompletion(e.EntityType, e.Status) {
			completedSet[summaryEntityKey{e.EntityType, e.EntityID}] = true
		}
	}
	return completedSet
}

func (s *SprintAnalyticsService) computeTrailingPriorVelocity(ctx context.Context, sprintKey string) (float64, error) {
	// Spec §4.4 step 5: call GetVelocityData(ctx, 6) to fetch up to 6 completed
	// sprints, then exclude the current sprint from the rows and compute the
	// average over the remaining ≤5 prior sprints.
	priorRows, err := s.velocityRows(ctx, 6)
	if err != nil {
		return 0, fmt.Errorf("failed to get velocity data for sprint %s summary: %w", sprintKey, err)
	}
	var priorTotal, priorCount int
	for _, row := range priorRows {
		if row.SprintKey == sprintKey {
			continue
		}
		priorTotal += row.CompletedSize
		priorCount++
	}
	if priorCount == 0 {
		return 0, nil
	}
	return float64(priorTotal) / float64(priorCount), nil
}

func buildSizeBandDistribution(
	entities []AnalyticsAssignedEntity,
	completedSet map[summaryEntityKey]bool,
) (*float64, []SizeBand) {
	sizeLabelMap := map[int]string{1: "XS", 2: "S", 3: "M", 5: "L", 8: "XL", 13: "XXL"}
	sizeBands := map[string]int{}
	var totalCompletedSized, completedSizedCount int
	for _, e := range entities {
		if completedSet[summaryEntityKey{e.EntityType, e.EntityID}] && e.Size != nil {
			totalCompletedSized += *e.Size
			completedSizedCount++
			if label, ok := sizeLabelMap[*e.Size]; ok {
				sizeBands[label]++
			}
		}
	}
	var avgPtr *float64
	if completedSizedCount > 0 {
		avg := float64(totalCompletedSized) / float64(completedSizedCount)
		avgPtr = &avg
	}
	bandOrder := []string{"XS", "S", "M", "L", "XL", "XXL"}
	var bands []SizeBand
	for _, label := range bandOrder {
		if count := sizeBands[label]; count > 0 {
			bands = append(bands, SizeBand{Label: label, Count: count})
		}
	}
	return avgPtr, bands
}

func collectCarryoverEntities(
	entities []AnalyticsAssignedEntity,
	completedSet map[summaryEntityKey]bool,
	itemWorkflows sprintEntityWorkflowIndex,
) []CarryoverEntity {
	var carryover []CarryoverEntity
	for _, e := range entities {
		if e.RemovedAt == nil &&
			!completedSet[summaryEntityKey{e.EntityType, e.EntityID}] &&
			!itemWorkflows.isTerminal(e.EntityType, e.Status) {
			carryover = append(carryover, CarryoverEntity{
				Key:        e.Key,
				EntityType: e.EntityType,
				Size:       e.Size,
			})
		}
	}
	return carryover
}

func (s *SprintAnalyticsService) populateDetailedSummary(
	ctx context.Context,
	sprintID int64,
	entities []AnalyticsAssignedEntity,
	completedSet map[summaryEntityKey]bool,
	itemWorkflows sprintEntityWorkflowIndex,
	tallies scopeTallies,
	result *SprintSummaryResult,
) {
	result.AddedMidSprintCount = &tallies.addedMidSprintCount
	result.AddedMidSprintSize = &tallies.addedMidSprintSize
	result.RemovedMidSprintCount = &tallies.removedCount
	result.RemovedMidSprintSize = &tallies.removedSize

	// Cycle-time by phase (Decision 4 in spec §5).
	// Empty slice → nil in DTO (TC-S-06, AC-S-3).
	phaseRows, ctErr := s.analyticsRepo.GetCycleTimeByPhase(ctx, sprintID)
	if ctErr == nil && len(phaseRows) > 0 {
		phases := make([]PhaseTime, len(phaseRows))
		for i, row := range phaseRows {
			phases[i] = PhaseTime(row)
		}
		result.CycleTimeByPhase = phases
	}

	avg, bands := buildSizeBandDistribution(entities, completedSet)
	result.AvgCompletedSize = avg
	if len(bands) > 0 {
		result.SizeBandDistribution = bands
	}
	result.CarryoverEntities = collectCarryoverEntities(entities, completedSet, itemWorkflows)
}

// GetSummary returns a sprint summary report for the given sprint key.
// When detailed is true, additional fields are populated: cycle time by phase,
// size-band distribution, carryover entity list, mid-sprint add/remove counts.
//
// Status validation: sprint must be in "completed" or "archived" status.
// Cycle-time graceful degradation (TC-S-06, AC-S-3): when GetCycleTimeByPhase
// returns an empty slice, CycleTimeByPhase is set to nil (not empty slice) so
// JSON callers can distinguish "no data" from "field not computed" (AC-S-4).
func buildBaseSummaryResult(sprintKey, sprintName string, tallies scopeTallies, trailingAvgVelocity float64) *SprintSummaryResult {
	velocityDelta := float64(tallies.completedSize) - trailingAvgVelocity
	var velocityDeltaPct float64
	if trailingAvgVelocity != 0 {
		velocityDeltaPct = velocityDelta / trailingAvgVelocity * 100
	}
	var completionPctBySize float64
	if tallies.plannedSize > 0 {
		completionPctBySize = float64(tallies.completedSize) / float64(tallies.plannedSize) * 100
	}
	return &SprintSummaryResult{
		SprintKey:           sprintKey,
		SprintName:          sprintName,
		PlannedSize:         tallies.plannedSize,
		CompletedSize:       tallies.completedSize,
		CompletionPctBySize: completionPctBySize,
		PlannedCount:        tallies.plannedCount,
		CompletedCount:      tallies.completedCount,
		VelocityThisSprint:  tallies.completedSize,
		TrailingAvgVelocity: trailingAvgVelocity,
		VelocityDelta:       velocityDelta,
		VelocityDeltaPct:    velocityDeltaPct,
		UnsizedPlanned:      tallies.unsizedPlanned,
		UnsizedCompleted:    tallies.unsizedCompleted,
	}
}

func (s *SprintAnalyticsService) GetSummary(ctx context.Context, sprintKey string, detailed bool) (*SprintSummaryResult, error) {
	sp, err := s.sprintRepo.GetByKey(ctx, sprintKey)
	if err != nil {
		return nil, fmt.Errorf("failed to get sprint %s for summary: %w", sprintKey, err)
	}
	status := string(sp.Status)
	if !s.isTerminalSprintStatus(status) {
		return nil, fmt.Errorf(
			"sprint summary is available for completed or archived sprints only; sprint %s is in status %q",
			sprintKey, status,
		)
	}
	entities, err := s.analyticsRepo.GetSprintAssignedEntities(ctx, sp.ID)
	if err != nil {
		return nil, fmt.Errorf("failed to get assigned entities for sprint %s: %w", sprintKey, err)
	}
	itemWorkflows := newSprintEntityWorkflowIndex(s.workflowSvc)
	completedSet := buildCompletedEntitySet(entities, itemWorkflows)
	tallies := tallySprintScope(entities, completedSet, func(e AnalyticsAssignedEntity) bool {
		return !e.AssignedAt.After(sp.StartDate)
	})
	trailingAvgVelocity, err := s.computeTrailingPriorVelocity(ctx, sp.Key)
	if err != nil {
		return nil, err
	}
	result := buildBaseSummaryResult(sp.Key, sp.Name, tallies, trailingAvgVelocity)
	if detailed {
		s.populateDetailedSummary(ctx, sp.ID, entities, completedSet, itemWorkflows, tallies, result)
	}
	return result, nil
}

// summaryEntityKey identifies an entity in the completed-entity set used during
// GetSummary calculations.
type summaryEntityKey struct {
	entityType string
	entityID   int64
}
