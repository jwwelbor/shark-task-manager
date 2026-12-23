package services

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/keys"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/sprint"
)

// ---------------------------------------------------------------------------
// AddEntityInput — DTO for AddEntityToSprint (T-E19-F03-005)
// ---------------------------------------------------------------------------

// AddEntityInput contains the parameters for assigning an entity to a sprint.
//
// SprintKey and EntityKey are required. AgentType and EstimatedSize are optional
// hints used only for the advisory capacity-warning check; if omitted the check
// is skipped gracefully.
type AddEntityInput struct {
	// SprintKey is the sprint to assign to (e.g., "S024").
	SprintKey string
	// EntityKey is the entity to assign (e.g., "E07-F01-001", "B001", "C001", "TD-001").
	EntityKey string
	// AgentType is an optional hint for capacity-warning computation (e.g., "backend").
	// When empty the capacity check is skipped.
	AgentType string
	// EstimatedSize is the entity's size (story points) used in the capacity check.
	// Zero means "unknown size"; the capacity check treats unknown-size entities as
	// contributing 0 points (advisory only — does not block).
	EstimatedSize int
	// Position is an optional 1-based position for the new assignment in the sprint order.
	// When nil (no --at flag), the item is appended after all ordered items: sprint_order = max + 1.
	// When set, the item is inserted at the given position and all items at >= position are
	// shifted up by 1. Must be in the range [1, count+1]; count+1 is equivalent to append.
	// Validation: returns error if Position <= 0 or Position > count+1.
	Position *int
	// OverrideReason authorizes an otherwise blocked roadmap admission.
	OverrideReason string
}

// CapacityWarning is returned alongside the assignment when assigning an entity
// would push an agent type over its configured capacity. It is advisory only —
// the assignment still succeeds. Enforcement is deferred to E19-F05.
type CapacityWarning struct {
	// AgentType is the agent-type bucket that exceeded capacity (e.g., "backend").
	AgentType string
	// Capacity is the configured capacity in story points.
	Capacity float64
	// Allocated is the projected allocated points after this assignment.
	// Always > Capacity when a warning is emitted.
	Allocated float64
}

// ---------------------------------------------------------------------------
// resolveEntityTypeAndID maps an entity key to (sprintEntityType, entityID).
//
// Sprint entity_type strings ("task", "bug", "change_card", "tech_debt") differ
// from the keys package EntityType constants, so this helper translates between
// the two representations. Tech-debt keys (TD-###) are not handled by
// keys.KeyService.Parse — IsTechDebtKey is used as a fallback.
// ---------------------------------------------------------------------------

func resolveEntityTypeAndID(ctx context.Context, repo SprintRepository, entityKey string) (string, int64, error) {
	parsed := keys.NewKeyService().Parse(entityKey)
	type lookup struct {
		name string
		fn   func(context.Context, string) (int64, error)
	}
	byType := map[keys.EntityType]lookup{
		keys.EntityTypeTask:    {"task", repo.GetTaskIDByKey},
		keys.EntityTypeBug:     {"bug", repo.GetBugIDByKey},
		keys.EntityTypeChange:  {"change_card", repo.GetChangeCardIDByKey},
		keys.EntityTypeEpic:    {"epic", repo.GetEpicIDByKey},
		keys.EntityTypeFeature: {"feature", repo.GetFeatureIDByKey},
	}
	if spec, ok := byType[parsed.EntityType]; ok {
		return lookupEntityID(ctx, spec.name, entityKey, parsed.Normalized, spec.fn)
	}
	return resolveFallbackEntityTypeAndID(ctx, repo, entityKey, parsed.EntityType)
}

func lookupEntityID(ctx context.Context, entityType, rawKey, normalized string, fn func(context.Context, string) (int64, error)) (string, int64, error) {
	id, err := fn(ctx, normalized)
	if err != nil {
		return "", 0, fmt.Errorf("%s %q not found: %w", entityType, rawKey, err)
	}
	return entityType, id, nil
}

func resolveFallbackEntityTypeAndID(ctx context.Context, repo SprintRepository, entityKey string, parsedType keys.EntityType) (string, int64, error) {
	normalized := strings.ToUpper(strings.TrimSpace(entityKey))
	// Tech-debt keys (TD-###) are not handled by KeyService.Parse.
	if keys.IsTechDebtKey(entityKey) {
		return lookupEntityID(ctx, "tech_debt", entityKey, normalized, repo.GetTechDebtIDByKey)
	}
	if keys.IsChangeCardKey(entityKey) {
		return lookupEntityID(ctx, "change_card", entityKey, normalized, repo.GetChangeCardIDByKey)
	}
	return "", 0, fmt.Errorf(
		"unsupported entity type %q for sprint assignment: entity key %q must be a task, bug, change-card (canonical CC-###; C###/CC### aliases accepted), or tech-debt (TD-###) key",
		parsedType, entityKey,
	)
}

// ---------------------------------------------------------------------------
// AddEntityToSprint — T-E19-F03-005 / T-E19-F07-003
// ---------------------------------------------------------------------------

// AddEntityToSprint assigns any supported entity to a sprint.
//
// Steps:
//  1. Resolve sprint by key.
//  2. Validate Position when provided (must be >= 1 before any repo call).
//  3. Parse entity key to determine entity_type (task/bug/change_card/tech_debt).
//  4. Resolve entity_id by querying the entity's table.
//  5. Check for an existing active assignment; return ConflictError naming the
//     conflicting sprint if one is found.
//  6. Determine sprint_order:
//     - Position nil: auto-assign = MaxSprintOrder + 1 (FIFO append).
//     - Position set: validate against current count; insert at position and shift siblings.
//  7. Call repo.AddAssignment with sprint_order populated.
//  8. For insert-at-position: call RenumberAssignmentsTx to shift items >= position.
//  9. Compute capacity warning if capacityRepo and AgentType are provided
//     (advisory only — never blocks).
//
// Returns the created SprintAssignment and an optional CapacityWarning.
// A non-nil CapacityWarning does NOT indicate failure; the assignment was created.
func (s *SprintService) AddEntityToSprint(ctx context.Context, input AddEntityInput) (*models.SprintAssignment, *CapacityWarning, error) {
	sprintEntity, err := s.validateAssignableSprint(ctx, input)
	if err != nil {
		return nil, nil, err
	}
	entityType, entityID, err := resolveEntityTypeAndID(ctx, s.repo, input.EntityKey)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to resolve entity %q for sprint assignment: %w", input.EntityKey, err)
	}
	admissionDecision, err := s.checkAddEntityAdmission(ctx, input)
	if err != nil {
		return nil, nil, err
	}
	if err := s.ensureNoActiveAssignment(ctx, input.EntityKey, entityType, entityID); err != nil {
		return nil, nil, err
	}
	targetOrder, shiftOps, err := s.planAddAssignmentOrder(ctx, sprintEntity.ID, input)
	if err != nil {
		return nil, nil, err
	}
	// Insert with sprint_order=NULL first when shifting siblings so idx_sprint_assignments_order_unique cannot collide before RenumberAssignmentsTx runs.
	insertOrder := &targetOrder
	if len(shiftOps) > 0 {
		insertOrder = nil
	}
	assignment := &models.SprintAssignment{
		SprintID:    sprintEntity.ID,
		EntityType:  entityType,
		EntityID:    entityID,
		AssignedAt:  time.Now().UTC(),
		SprintOrder: insertOrder,
	}
	if err := s.addEntityAssignmentWithShift(ctx, addAssignmentTxParams{
		input: input, sprintEntity: sprintEntity, entityType: entityType, entityID: entityID,
		assignment: assignment, shiftOps: shiftOps, targetOrder: targetOrder, admissionDecision: admissionDecision,
	}); err != nil {
		return nil, nil, err
	}
	var warning *CapacityWarning
	if s.capacityRepo != nil && input.AgentType != "" {
		warning = s.computeCapacityWarning(ctx, sprintEntity.ID, input.AgentType, input.EstimatedSize)
	}
	return assignment, warning, nil
}

func (s *SprintService) validateAssignableSprint(ctx context.Context, input AddEntityInput) (*models.Sprint, error) {
	// Per spec §4.2.1 step 1, only sprints in planning or execution phases accept assignments.
	sprintEntity, err := s.repo.GetByKey(ctx, input.SprintKey)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve sprint %q: %w", input.SprintKey, err)
	}
	if !s.sprintAcceptsAssignments(string(sprintEntity.Status)) {
		return nil, fmt.Errorf(
			"cannot assign entity to sprint %s: sprint is in %q status (only sprints in the planning or execution phases accept new assignments; valid statuses: %s)",
			input.SprintKey, sprintEntity.Status, strings.Join(s.assignableSprintStatuses(), ", "),
		)
	}
	if input.Position != nil && *input.Position < 1 {
		return nil, fmt.Errorf("invalid position %d for sprint %s: position must be >= 1", *input.Position, input.SprintKey)
	}
	return sprintEntity, nil
}

func (s *SprintService) checkAddEntityAdmission(ctx context.Context, input AddEntityInput) (SprintAdmissionDecision, error) {
	if s.admissionSvc == nil {
		return SprintAdmissionDecision{}, nil
	}
	decision, err := s.admissionSvc.Evaluate(ctx, input.EntityKey)
	if err != nil {
		return SprintAdmissionDecision{}, fmt.Errorf("failed to evaluate roadmap admission for %q: %w", input.EntityKey, err)
	}
	if decision.State == SprintAdmissionBlocked && !validSprintOverrideReason(input.OverrideReason) {
		return SprintAdmissionDecision{}, fmt.Errorf("roadmap admission blocked for %q: %s", input.EntityKey, decision.ReasonCode)
	}
	return decision, nil
}

func (s *SprintService) ensureNoActiveAssignment(ctx context.Context, entityKey, entityType string, entityID int64) error {
	existing, err := s.repo.GetActiveAssignment(ctx, entityType, entityID)
	if err != nil {
		return fmt.Errorf("failed to check existing assignment for %q: %w", entityKey, err)
	}
	if existing == nil {
		return nil
	}
	conflictingKey := fmt.Sprintf("sprint id %d", existing.SprintID)
	if conflictingSprint, lookupErr := s.repo.GetByID(ctx, existing.SprintID); lookupErr == nil {
		conflictingKey = conflictingSprint.Key
	}
	return fmt.Errorf("entity %q is already assigned to sprint %s: remove it first before reassigning", entityKey, conflictingKey)
}

func (s *SprintService) planAddAssignmentOrder(ctx context.Context, sprintID int64, input AddEntityInput) (int, []sprint.RenumberOp, error) {
	if input.Position == nil {
		maxOrder, err := s.repo.MaxSprintOrder(ctx, sprintID)
		if err != nil {
			return 0, nil, fmt.Errorf("failed to determine sprint order for %q in sprint %s: %w", input.EntityKey, input.SprintKey, err)
		}
		return maxOrder + 1, nil, nil
	}
	orderedItems, err := s.repo.ListOrderedAssignments(ctx, sprintID)
	if err != nil {
		return 0, nil, fmt.Errorf("failed to list ordered assignments for sprint %s: %w", input.SprintKey, err)
	}
	pos := *input.Position
	orderedCount := countOrderedAssignments(orderedItems)
	if pos > orderedCount+1 {
		return 0, nil, fmt.Errorf("position %d is out of range: sprint has %d ordered items (valid range: 1..%d)", pos, orderedCount, orderedCount+1)
	}
	return pos, buildInsertShiftOps(orderedItems, pos), nil
}

func countOrderedAssignments(items []*models.SprintAssignment) int {
	n := 0
	for _, item := range items {
		if item.SprintOrder != nil {
			n++
		}
	}
	return n
}

func buildInsertShiftOps(orderedItems []*models.SprintAssignment, pos int) []sprint.RenumberOp {
	if len(orderedItems) == 0 || pos > len(orderedItems) {
		return nil
	}
	shiftOps := make([]sprint.RenumberOp, 0, len(orderedItems)-pos+1)
	for _, item := range orderedItems {
		if item.SprintOrder != nil && *item.SprintOrder >= pos {
			newPos := *item.SprintOrder + 1
			shiftOps = append(shiftOps, sprint.RenumberOp{AssignmentID: item.ID, NewPosition: &newPos})
		}
	}
	return shiftOps
}

func validSprintOverrideReason(reason string) bool {
	length := len([]rune(strings.TrimSpace(reason)))
	return length >= 20 && length <= 500
}

// computeCapacityWarning returns a non-nil CapacityWarning if adding an entity
// with the given agentType and size would exceed the sprint's configured capacity
// for that agent type. Returns nil if capacity is not configured or not exceeded.
//
// This method is advisory — it never blocks the assignment.
func (s *SprintService) computeCapacityWarning(ctx context.Context, sprintID int64, agentType string, newSize int) *CapacityWarning {
	if s.capacityRepo == nil || agentType == "" {
		return nil
	}

	capacities, err := s.capacityRepo.GetCapacity(ctx, sprintID)
	if err != nil {
		// Capacity lookup failure is non-fatal: skip the warning rather than
		// failing the assignment.
		return nil
	}

	// Find capacity record for this agent type
	var agentCap *models.SprintCapacity
	for _, cap := range capacities {
		if cap.AgentType == agentType {
			agentCap = cap
			break
		}
	}
	if agentCap == nil {
		// No capacity configured for this agent type — no warning possible.
		return nil
	}

	// Compute projected allocation after adding the new entity.
	currentAlloc := 0.0
	if agentCap.AllocatedPoints != nil {
		currentAlloc = *agentCap.AllocatedPoints
	}
	projected := currentAlloc + float64(newSize)

	if projected <= agentCap.CapacityPoints {
		return nil
	}

	return &CapacityWarning{
		AgentType: agentType,
		Capacity:  agentCap.CapacityPoints,
		Allocated: projected,
	}
}

// ---------------------------------------------------------------------------
// RemoveEntityFromSprint — T-E19-F03-005
// ---------------------------------------------------------------------------

// RemoveEntityFromSprint soft-deletes the active assignment for an entity from a sprint.
//
// Steps:
//  1. Resolve sprint by key.
//  2. Parse entity key and resolve entity ID.
//  3. Verify an active assignment exists (return not-found error if none).
//  4. Call repo.RemoveAssignment to soft-delete (sets removed_at).
//
// Returns an error if the entity is not currently assigned to any sprint.
func (s *SprintService) RemoveEntityFromSprint(ctx context.Context, sprintKey, entityKey string) error {
	// Step 1: Resolve sprint
	sprintEntity, err := s.repo.GetByKey(ctx, sprintKey)
	if err != nil {
		return fmt.Errorf("failed to resolve sprint %q: %w", sprintKey, err)
	}

	// Step 2: Parse entity key and resolve entity ID
	entityType, entityID, err := resolveEntityTypeAndID(ctx, s.repo, entityKey)
	if err != nil {
		return fmt.Errorf("failed to resolve entity %q for sprint removal: %w", entityKey, err)
	}

	// Step 3: Verify active assignment exists (TC-R08 counter-factual: must not skip this check)
	existing, err := s.repo.GetActiveAssignment(ctx, entityType, entityID)
	if err != nil {
		return fmt.Errorf("failed to check active assignment for %q: %w", entityKey, err)
	}
	if existing == nil {
		return fmt.Errorf("entity %q is not assigned to any active sprint", entityKey)
	}

	// Step 4: Soft-delete the assignment
	if err := s.repo.RemoveAssignment(ctx, sprintEntity.ID, entityType, entityID); err != nil {
		return fmt.Errorf("failed to remove %q from sprint %s: %w", entityKey, sprintKey, err)
	}

	return nil
}
