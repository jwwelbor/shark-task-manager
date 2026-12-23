package services

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/sprint"
)

// BulkAddInput specifies the target sprint and optional selection filters for
// BulkAddToSprint. If both FeatureKey and EntityTypes are provided, FeatureKey
// takes precedence; supplying neither bulk-assigns all eligible unassigned entities.
type BulkAddInput struct {
	// SprintKey identifies the target sprint (e.g., "S024"). Required.
	SprintKey string

	// FeatureKey limits bulk-assignment to tasks from this feature (e.g., "E07-F34").
	// When set, only tasks whose key has this feature as a prefix are considered.
	// Mutually exclusive with EntityTypes (FeatureKey wins if both set).
	FeatureKey string

	// EntityTypes limits bulk-assignment to these entity types (e.g., ["bug", "change_card"]).
	// Valid values: "task", "bug", "change_card", "tech_debt".
	// Empty slice means all supported types.
	EntityTypes []string
	// OverrideReason applies to blocked candidates admitted exceptionally.
	OverrideReason string
}

// BulkAddResult summarises the outcome of a BulkAddToSprint call.
type BulkAddResult struct {
	// AddedByType maps entity_type -> count of entities successfully added.
	AddedByType map[string]int

	// SkippedByType maps entity_type -> count of entities skipped
	// (already assigned to an active/planning sprint, or in a non-assignable status).
	SkippedByType map[string]int

	// CapacityWarnings is non-nil when the bulk assignment pushed one or more
	// agent types over their configured capacity. Advisory only — never blocks.
	CapacityWarnings []*CapacityWarning
}

// BulkAddToSprint assigns multiple eligible entities to a sprint in one operation.
//
// "Eligible" means:
//   - Entity is not already actively assigned to another sprint.
//   - When FeatureKey is set, task key must match the feature key prefix.
//
// The method calls assignmentRepo.ListUnassignedBacklog to discover candidates,
// then optionally filters by FeatureKey, then calls assignmentRepo.BulkAssign
// for the eligible subset. Already-assigned entities are silently skipped (not errors).
//
// Returns a BulkAddResult with per-type counts. A nil assignmentRepo is
// a configuration error and returns an error immediately.
func (s *SprintService) BulkAddToSprint(ctx context.Context, input BulkAddInput) (*BulkAddResult, error) {
	if s.assignmentRepo == nil {
		return nil, fmt.Errorf("BulkAddToSprint requires assignmentRepo; service was constructed without one")
	}
	sprintEntity, err := s.repo.GetByKey(ctx, input.SprintKey)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve sprint %q for bulk add: %w", input.SprintKey, err)
	}
	entityTypes := input.EntityTypes
	if input.FeatureKey != "" {
		entityTypes = []string{"task"}
	}
	candidates, err := s.assignmentRepo.ListUnassignedBacklog(ctx, entityTypes, s.assignmentOccupyingSprintStatuses()...)
	if err != nil {
		return nil, fmt.Errorf("failed to list unassigned backlog for bulk add to sprint %s: %w", input.SprintKey, err)
	}
	result := &BulkAddResult{AddedByType: make(map[string]int), SkippedByType: make(map[string]int)}
	filtered := s.filterBulkCandidates(candidates, input.FeatureKey, result)
	filtered, err = s.applyBulkAdmission(ctx, sprintEntity.ID, input, filtered, result)
	if err != nil {
		return nil, err
	}
	if len(filtered) == 0 {
		return result, nil
	}
	inserted, err := s.insertBulkAssignments(ctx, sprintEntity.ID, input.SprintKey, filtered)
	if err != nil {
		return nil, err
	}
	recordBulkCounts(filtered, inserted, result)
	s.appendBulkCapacityWarnings(ctx, sprintEntity.ID, filtered, result)
	return result, nil
}

func (s *SprintService) filterBulkCandidates(candidates []sprint.BacklogItem, featureKey string, result *BulkAddResult) []sprint.BacklogItem {
	idx := newSprintEntityWorkflowIndex(s.workflowSvc)
	prefix := strings.ToUpper(strings.TrimSpace(featureKey))
	filtered := make([]sprint.BacklogItem, 0, len(candidates))
	for _, c := range candidates {
		if idx.isTerminal(c.EntityType, c.Status) {
			result.SkippedByType[c.EntityType]++
			continue
		}
		if featureKey != "" && !matchesFeatureKeyPrefix(c.Key, prefix) {
			result.SkippedByType[c.EntityType]++
			continue
		}
		filtered = append(filtered, c)
	}
	return filtered
}

func matchesFeatureKeyPrefix(key, featurePrefix string) bool {
	upperKey := strings.ToUpper(key)
	return strings.Contains(upperKey, "-"+featurePrefix+"-") || strings.HasPrefix(upperKey, featurePrefix+"-")
}

func (s *SprintService) applyBulkAdmission(ctx context.Context, sprintID int64, input BulkAddInput, filtered []sprint.BacklogItem, result *BulkAddResult) ([]sprint.BacklogItem, error) {
	if s.admissionSvc == nil || len(filtered) == 0 {
		return filtered, nil
	}
	admissionCandidates := make([]sprintAdmissionCandidate, 0, len(filtered))
	for _, c := range filtered {
		admissionCandidates = append(admissionCandidates, sprintAdmissionCandidate{Key: c.Key, EntityType: c.EntityType, EntityID: c.EntityID})
	}
	decisions, err := s.evaluateAndOverride(ctx, sprintID, admissionCandidates)
	if err != nil {
		return nil, fmt.Errorf("failed to evaluate roadmap admission for bulk add to sprint %s: %w", input.SprintKey, err)
	}
	bulkEligible := make([]sprint.BacklogItem, 0, len(filtered))
	for i, c := range filtered {
		if decisions[i].State != SprintAdmissionBlocked {
			bulkEligible = append(bulkEligible, c)
			continue
		}
		if !validSprintOverrideReason(input.OverrideReason) {
			result.SkippedByType[c.EntityType]++
			continue
		}
		if _, _, addErr := s.AddEntityToSprint(ctx, AddEntityInput{
			SprintKey: input.SprintKey, EntityKey: c.Key, OverrideReason: input.OverrideReason,
		}); addErr != nil {
			return nil, fmt.Errorf("failed to add overridden bulk candidate %q: %w", c.Key, addErr)
		}
		result.AddedByType[c.EntityType]++
	}
	return bulkEligible, nil
}

func (s *SprintService) insertBulkAssignments(ctx context.Context, sprintID int64, sprintKey string, filtered []sprint.BacklogItem) (int, error) {
	maxOrder, err := s.repo.MaxSprintOrder(ctx, sprintID)
	if err != nil {
		return 0, fmt.Errorf("failed to determine sprint order for bulk add to sprint %s: %w", sprintKey, err)
	}
	// Assign dense provisional orders (maxOrder+1..maxOrder+N) before INSERT OR IGNORE.
	toAssign := make([]models.SprintAssignment, 0, len(filtered))
	for i, item := range filtered {
		order := maxOrder + i + 1
		toAssign = append(toAssign, models.SprintAssignment{SprintID: sprintID, EntityType: item.EntityType, EntityID: item.EntityID, SprintOrder: &order})
	}
	inserted, err := s.assignmentRepo.BulkAssign(ctx, sprintID, toAssign)
	if err != nil {
		return 0, fmt.Errorf("failed to bulk assign to sprint %s: %w", sprintKey, err)
	}
	// Step 6a: If INSERT OR IGNORE skipped rows, repair sprint_order gaps densely.
	if len(filtered)-inserted > 0 && inserted > 0 {
		if err := s.repairBulkOrderGaps(ctx, sprintID, sprintKey, maxOrder); err != nil {
			return 0, err
		}
	}
	return inserted, nil
}

func (s *SprintService) repairBulkOrderGaps(ctx context.Context, sprintID int64, sprintKey string, maxOrder int) error {
	orderedAfter, listErr := s.repo.ListOrderedAssignments(ctx, sprintID)
	if listErr != nil {
		// Best-effort gap repair: bulk assignment already succeeded; keep assigned rows.
		slog.Warn("sprint.bulk_add: failed to list ordered assignments for gap repair", "sprint_key", sprintKey, "error", listErr)
		return nil
	}
	var ops []sprint.RenumberOp
	for _, a := range orderedAfter {
		if a.SprintOrder != nil && *a.SprintOrder > maxOrder {
			newPos := maxOrder + len(ops) + 1
			ops = append(ops, sprint.RenumberOp{AssignmentID: a.ID, NewPosition: &newPos})
		}
	}
	if len(ops) == 0 {
		return nil
	}
	if err := s.repo.RenumberAssignmentsTx(ctx, nil, sprintID, ops); err != nil {
		return fmt.Errorf("failed to repair sprint order after bulk add for sprint %s: %w", sprintKey, err)
	}
	return nil
}

func recordBulkCounts(filtered []sprint.BacklogItem, inserted int, result *BulkAddResult) {
	filteredByType := make(map[string]int)
	for _, item := range filtered {
		filteredByType[item.EntityType]++
	}
	skippedTotal := len(filtered) - inserted
	for et, count := range filteredByType {
		if skippedTotal <= 0 {
			result.AddedByType[et] += count
			continue
		}
		skip := bulkMin(skippedTotal, count)
		result.AddedByType[et] += count - skip
		result.SkippedByType[et] += skip
		skippedTotal -= skip
	}
}

func (s *SprintService) appendBulkCapacityWarnings(ctx context.Context, sprintID int64, filtered []sprint.BacklogItem, result *BulkAddResult) {
	if s.capacityRepo == nil {
		return
	}
	newSizeByAgent := make(map[string]int)
	for _, item := range filtered {
		if item.AgentType != nil && *item.AgentType != "" {
			sz := 0
			if item.Size != nil {
				sz = *item.Size
			}
			newSizeByAgent[*item.AgentType] += sz
		}
	}
	for agentType, newSize := range newSizeByAgent {
		if w := s.computeCapacityWarning(ctx, sprintID, agentType, newSize); w != nil {
			result.CapacityWarnings = append(result.CapacityWarnings, w)
		}
	}
}

// GetCarryoverBehavior returns the configured default carryover behavior from
// sprint_defaults.carryover_behavior in .sharkconfig.json.
//
// Returns the configured value, or "" if not configured (callers should default
// to "next" per spec §4.5 when the result is "").
func (s *SprintService) GetCarryoverBehavior() string {
	if s.cfg == nil || s.cfg.SprintDefaults == nil {
		return ""
	}
	return s.cfg.SprintDefaults.CarryoverBehavior
}

// bulkMin returns the smaller of two ints. Named to avoid collision with
// Go 1.21+ built-in min in environments where toolchain version varies.
func bulkMin(a, b int) int {
	if a < b {
		return a
	}
	return b
}
