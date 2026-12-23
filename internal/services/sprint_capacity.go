package services

import (
	"context"
	"fmt"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/sprint"
)

// ---------------------------------------------------------------------------
// SetSprintCapacity and GetSprintCapacity — T-E19-F05-006
// ---------------------------------------------------------------------------

// CapacityRow is one row in the sprint capacity display, computed at query time.
// AllocatedPoints is Σ size of assigned entities for this agent type.
// Remaining = CapacityPoints - AllocatedPoints (can be negative, indicating overcommit).
// UnsizedAssigned is the count of assigned entities with size IS NULL for this agent type.
type CapacityRow struct {
	AgentType       string  `json:"agent_type"`
	CapacityPoints  float64 `json:"capacity_points"`
	AllocatedPoints float64 `json:"allocated_points"`
	Remaining       float64 `json:"remaining"`
	UnsizedAssigned int     `json:"unsized_assigned"`
}

// SetSprintCapacityInput contains parameters for setting sprint capacity.
type SetSprintCapacityInput struct {
	// SprintKey identifies the sprint (e.g., "S024"). Required.
	SprintKey string
	// AgentType is the agent type bucket (e.g., "backend"). Required.
	AgentType string
	// Points is the capacity in story points. Must be > 0.
	Points float64
}

// SetSprintCapacity creates or updates a capacity row for a (sprint, agent_type) pair.
//
// Steps:
//  1. Validates that Points > 0 (returns error before any repo call).
//  2. Resolves sprint key to ID via SprintRepository.GetByKey.
//  3. Calls SprintCapacityRepository.SetCapacity (upsert via ON CONFLICT DO UPDATE).
//  4. Returns the upserted SprintCapacity model.
//
// Returns error if capacityRepo is nil, points <= 0, sprint not found, or repo fails.
func (s *SprintService) SetSprintCapacity(ctx context.Context, input SetSprintCapacityInput) (*models.SprintCapacity, error) {
	// Require capacityRepo: SetSprintCapacity cannot work without it.
	if s.capacityRepo == nil {
		return nil, fmt.Errorf("SetSprintCapacity requires capacityRepo; service was constructed without one")
	}

	// Validate points > 0 before any repo call (TC-014-03: SetCapacity must NOT be called).
	if input.Points <= 0 {
		return nil, fmt.Errorf("capacity points must be > 0; got %v", input.Points)
	}

	// Resolve sprint key → ID.
	sprintEntity, err := s.repo.GetByKey(ctx, input.SprintKey)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve sprint %q for capacity set: %w", input.SprintKey, err)
	}

	// Upsert capacity row.
	cap := &models.SprintCapacity{
		SprintID:       sprintEntity.ID,
		AgentType:      input.AgentType,
		CapacityPoints: input.Points,
	}
	if err := s.capacityRepo.SetCapacity(ctx, cap); err != nil {
		return nil, fmt.Errorf("failed to set capacity for sprint %s agent %s: %w",
			input.SprintKey, input.AgentType, err)
	}

	return cap, nil
}

// GetSprintCapacity returns capacity vs. allocation for all agent types in a sprint.
//
// Steps:
//  1. Resolves sprint key to ID.
//  2. Fetches capacity rows via SprintCapacityRepository.GetCapacity (one query).
//  3. Fetches active assignments with size via SprintAssignmentQueryRepository.GetAssignmentsWithSize
//     (one query, issued even when capacity rows are absent to satisfy the two-query contract).
//  4. Computes AllocatedPoints and UnsizedAssigned per agent type in-memory.
//  5. Returns a CapacityRow per configured agent type. Remaining may be negative.
//
// Returns empty slice (not error) when no capacity rows exist for the sprint (AC-6).
// Exactly two repository calls are issued regardless of data presence (spec §2.4).
// Returns error if sprint not found or repository calls fail.
func (s *SprintService) GetSprintCapacity(ctx context.Context, key string) ([]CapacityRow, error) {
	// Resolve sprint key → ID.
	sprintEntity, err := s.repo.GetByKey(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve sprint %q for capacity show: %w", key, err)
	}

	// Fetch capacity rows — always issue this query (one of the two guaranteed queries).
	var capacities []*models.SprintCapacity
	if s.capacityRepo != nil {
		capacities, err = s.capacityRepo.GetCapacity(ctx, sprintEntity.ID)
		if err != nil {
			return nil, fmt.Errorf("failed to get capacity for sprint %s: %w", key, err)
		}
	}

	// Fetch assignments with size — always issue this query (second of the two guaranteed queries).
	// Issued even when capacity rows are absent so callers can rely on a fixed two-query pattern.
	var assignments []sprint.AssignmentWithSize
	if s.assignmentRepo != nil {
		assignments, err = s.assignmentRepo.GetAssignmentsWithSize(ctx, sprintEntity.ID)
		if err != nil {
			return nil, fmt.Errorf("failed to get assignments for sprint %s capacity view: %w", key, err)
		}
	}

	// No capacity rows configured — return empty slice (not error, per AC-6).
	// NOTE: both queries above are always issued; the early return here is correct because
	// there is no capacity configuration to build rows from, but the assignment query
	// was still executed (two-query contract is satisfied before this check).
	if len(capacities) == 0 {
		return []CapacityRow{}, nil
	}

	return buildCapacityRows(assignments, capacities), nil
}

// ---------------------------------------------------------------------------
// GetSprintReadiness — T-E19-F05-005
// ---------------------------------------------------------------------------

// ReadinessFactor is a single factor in the sprint readiness score.

// ---------------------------------------------------------------------------
// PlanSprint — T-E19-F05-004
// ---------------------------------------------------------------------------

// SprintPlanView is the composite output of PlanSprint.
// It aggregates the unassigned backlog, capacity utilization, and readiness score
// so CLI formatters can render the three planning sections without additional calls.
type SprintPlanView struct {
	Sprint           *models.Sprint       `json:"sprint"`
	Backlog          []sprint.BacklogItem `json:"backlog"`
	Capacity         []CapacityRow        `json:"capacity"`
	Readiness        *SprintReadiness     `json:"readiness"`
	Catalog          *SprintCatalog       `json:"catalog,omitempty"`
	PortfolioEpicKey string               `json:"portfolio_epic_key,omitempty"`
	ExcludedByReason map[string]int       `json:"excluded_by_reason,omitempty"`
}

// PlanSprint returns the composite planning view for a sprint.
//
// The view contains three sections rendered by the CLI:
//  1. Backlog: unassigned entities eligible for assignment (all entity types)
//  2. Capacity: per-agent-type capacity vs. allocated story points
//  3. Readiness: 0-100 readiness score with 6-factor breakdown
//
// Implementation strategy:
//   - Step 1: Resolve sprint key → entity (one GetByKey call)
//   - Step 2: List unassigned backlog from assignmentRepo (all types)
//   - Step 3: GetAssignmentsWithSize for the resolved sprint ID (capacity + readiness)
//   - Step 4: GetCapacity for the resolved sprint ID (capacity + readiness)
//   - Steps 5-6: Compute CapacityRow slice and SprintReadiness in-memory
//
// When assignmentRepo or capacityRepo is nil, the corresponding sections
// degrade gracefully to empty slices and a score-0 readiness.
func (s *SprintService) PlanSprint(ctx context.Context, key string) (*SprintPlanView, error) {
	sprintEntity, err := s.repo.GetByKey(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve sprint %q for plan: %w", key, err)
	}
	backlog, err := s.loadPlanBacklog(ctx, key)
	if err != nil {
		return nil, err
	}
	portfolioEpicKey, excludedByReason, err := s.filterSprintPlanAdmission(ctx, sprintEntity.ID, &backlog)
	if err != nil {
		return nil, fmt.Errorf("failed to evaluate roadmap admission for sprint %s plan: %w", key, err)
	}
	assignments, capacityModels, err := s.loadPlanAssignmentsAndCapacity(ctx, sprintEntity.ID, key)
	if err != nil {
		return nil, err
	}
	readiness, err := s.buildPlanReadiness(ctx, sprintEntity.ID, key, assignments, capacityModels)
	if err != nil {
		return nil, err
	}
	return &SprintPlanView{
		Sprint:           sprintEntity,
		Backlog:          backlog,
		Capacity:         buildCapacityRows(assignments, capacityModels),
		Readiness:        readiness,
		PortfolioEpicKey: portfolioEpicKey,
		ExcludedByReason: excludedByReason,
	}, nil
}

func (s *SprintService) loadPlanBacklog(ctx context.Context, key string) ([]sprint.BacklogItem, error) {
	if s.assignmentRepo == nil {
		return []sprint.BacklogItem{}, nil
	}
	allTypes := make([]string, 0, len(sprintAssignableWorkflowLevels))
	for _, level := range sprintAssignableWorkflowLevels {
		allTypes = append(allTypes, normalizeBacklogEntityType(level))
	}
	backlog, err := s.assignmentRepo.ListUnassignedBacklog(ctx, allTypes, s.assignmentOccupyingSprintStatuses()...)
	if err != nil {
		return nil, fmt.Errorf("failed to list unassigned backlog for sprint %s plan: %w", key, err)
	}
	backlog = newSprintEntityWorkflowIndex(s.workflowSvc).openBacklogItems(backlog)
	if backlog == nil {
		return []sprint.BacklogItem{}, nil
	}
	return backlog, nil
}

func (s *SprintService) loadPlanAssignmentsAndCapacity(ctx context.Context, sprintID int64, key string) ([]sprint.AssignmentWithSize, []*models.SprintCapacity, error) {
	var assignments []sprint.AssignmentWithSize
	var err error
	if s.assignmentRepo != nil {
		if assignments, err = s.assignmentRepo.GetAssignmentsWithSize(ctx, sprintID); err != nil {
			return nil, nil, fmt.Errorf("failed to get assignments for sprint %s plan: %w", key, err)
		}
	}
	var capacityModels []*models.SprintCapacity
	if s.capacityRepo != nil {
		if capacityModels, err = s.capacityRepo.GetCapacity(ctx, sprintID); err != nil {
			return nil, nil, fmt.Errorf("failed to get capacity for sprint %s plan: %w", key, err)
		}
	}
	return assignments, capacityModels, nil
}

func (s *SprintService) buildPlanReadiness(ctx context.Context, sprintID int64, key string, assignments []sprint.AssignmentWithSize, capacityModels []*models.SprintCapacity) (*SprintReadiness, error) {
	assignedKeys := buildAssignedKeys(assignments)
	extDepTerminal, err := s.computeExternalDependencyTerminalStatus(ctx, assignments, assignedKeys)
	if err != nil {
		return nil, fmt.Errorf("failed to compute external dependency terminal status for sprint %s plan: %w", key, err)
	}
	readiness := computeReadinessFromData(assignments, capacityModels, extDepTerminal, assignedKeys)
	if err := s.applyReadinessAdmission(ctx, sprintID, assignments, readiness); err != nil {
		return nil, fmt.Errorf("failed to evaluate roadmap admission for sprint %s plan: %w", key, err)
	}
	return readiness, nil
}

func (s *SprintService) filterSprintPlanAdmission(ctx context.Context, sprintID int64, backlog *[]sprint.BacklogItem) (string, map[string]int, error) {
	if s.admissionSvc == nil || len(*backlog) == 0 {
		return "", nil, nil
	}
	candidates := make([]sprintAdmissionCandidate, 0, len(*backlog))
	for _, item := range *backlog {
		candidates = append(candidates, sprintAdmissionCandidate{Key: item.Key, EntityType: item.EntityType, EntityID: item.EntityID})
	}
	decisions, err := s.evaluateAndOverride(ctx, sprintID, candidates)
	if err != nil {
		return "", nil, err
	}
	allowed := make([]sprint.BacklogItem, 0, len(*backlog))
	excluded := make(map[string]int)
	portfolioEpicKey := ""
	for index, item := range *backlog {
		decision := decisions[index]
		portfolioEpicKey = decision.PortfolioEpicKey
		if decision.State == SprintAdmissionBlocked {
			excluded[string(decision.ReasonCode)]++
			continue
		}
		allowed = append(allowed, item)
	}
	*backlog = allowed
	return portfolioEpicKey, excluded, nil
}

// buildCapacityRows builds a CapacityRow slice from in-memory assignment and capacity data.
// Shared by GetSprintCapacity (after its two guaranteed queries) and PlanSprint (which
// fetches the same data as part of its broader composite query set).
func buildCapacityRows(assignments []sprint.AssignmentWithSize, capacityModels []*models.SprintCapacity) []CapacityRow {
	if len(capacityModels) == 0 {
		return []CapacityRow{}
	}
	allocatedByAgent := make(map[string]float64)
	unsizedByAgent := make(map[string]int)
	for _, a := range assignments {
		if a.AgentType == nil || *a.AgentType == "" {
			continue
		}
		agent := *a.AgentType
		if a.Size == nil {
			unsizedByAgent[agent]++
		} else {
			allocatedByAgent[agent] += float64(*a.Size)
		}
	}
	rows := make([]CapacityRow, 0, len(capacityModels))
	for _, c := range capacityModels {
		alloc := allocatedByAgent[c.AgentType]
		rows = append(rows, CapacityRow{
			AgentType:       c.AgentType,
			CapacityPoints:  c.CapacityPoints,
			AllocatedPoints: alloc,
			Remaining:       c.CapacityPoints - alloc,
			UnsizedAssigned: unsizedByAgent[c.AgentType],
		})
	}
	return rows
}

// computeReadinessFromData is the shared in-memory computation kernel used by both
// GetSprintReadiness (post-query) and PlanSprint (plan path), which each compute their
// own extDepTerminal via computeExternalDependencyTerminalStatus so the two commands
// agree on Factor 2 for identical inputs (B058).
//
// It aggregates capacity/allocation totals, builds the dependency-check index,
// collects unsized/oversized lists, and then calls each of the six factor helpers.
// Identical inputs always produce identical output (deterministic).
//
// extDepTerminal is the (possibly nil) set of external (non-sprint-assigned)
// task dependency keys that are terminal elsewhere; see
// computeDependencySatisfactionFactor.
//
// assignedKeys is the uppercased set of this sprint's assignment keys,
// built once by the caller via buildAssignedKeys and shared with
// computeExternalDependencyTerminalStatus (rather than rebuilt here).
func computeReadinessFromData(assignments []sprint.AssignmentWithSize, capacities []*models.SprintCapacity, extDepTerminal map[string]bool, assignedKeys map[string]bool) *SprintReadiness {
	// ─── Zero-entity degenerate case (spec AC-12) ──────────────────────────
	// When no entities are assigned, the overall score is 0 and all factor
	// scores are also 0, regardless of what individual formulae would produce.
	if len(assignments) == 0 {
		emptyFactors := []ReadinessFactor{
			{Name: "Capacity utilization", Score: 0, MaxScore: 25, Detail: "Sprint has no assigned entities"},
			{Name: "Dependency satisfaction", Score: 0, MaxScore: 20, Detail: "Sprint has no assigned entities"},
			{Name: "Task count", Score: 0, MaxScore: 15, Detail: "Sprint has no assigned entities"},
			{Name: "Agent balance", Score: 0, MaxScore: 15, Detail: "Sprint has no assigned entities"},
			{Name: "Sizing coverage", Score: 0, MaxScore: 15, Detail: "Sprint has no assigned entities"},
			{Name: "Oversized-entity flag", Score: 0, MaxScore: 10, Detail: "Sprint has no assigned entities"},
		}
		return &SprintReadiness{
			OverallScore:      0,
			Factors:           emptyFactors,
			UnsizedEntities:   []sprint.BacklogItem{},
			OversizedEntities: []sprint.BacklogItem{},
		}
	}

	totalEntities := len(assignments)
	totalCapacity, totalAllocated := aggregateCapacityTotals(assignments, capacities)
	unsized, oversized := collectSizedAnomalies(assignments)

	// ─── Factor 1: Capacity utilization (0-25) ─────────────────────────────
	f1 := computeCapacityUtilizationFactor(totalCapacity, totalAllocated)

	// ─── Factor 2: Dependency satisfaction (0-20) ──────────────────────────
	f2 := computeDependencySatisfactionFactor(assignments, assignedKeys, extDepTerminal)

	// ─── Factor 3: Task count (0-15) ───────────────────────────────────────
	f3 := computeTaskCountFactor(totalEntities)

	// ─── Factor 4: Agent balance (0-15) ────────────────────────────────────
	f4 := computeAgentBalanceFactor(assignments)

	// ─── Factor 5: Sizing coverage (0-15) ──────────────────────────────────
	f5 := computeSizingCoverageFactor(assignments)

	// ─── Factor 6: Oversized-entity flag (0-10) ────────────────────────────
	f6 := computeOversizedEntityFactor(assignments)

	factors := []ReadinessFactor{f1, f2, f3, f4, f5, f6}

	overall := 0
	for _, f := range factors {
		overall += f.Score
	}
	if overall > 100 {
		overall = 100
	}

	return &SprintReadiness{
		OverallScore:      overall,
		Factors:           factors,
		UnsizedEntities:   unsized,
		OversizedEntities: oversized,
	}
}

func aggregateCapacityTotals(assignments []sprint.AssignmentWithSize, capacities []*models.SprintCapacity) (totalCapacity, totalAllocated float64) {
	for _, c := range capacities {
		totalCapacity += c.CapacityPoints
	}
	for _, a := range assignments {
		if a.Size != nil {
			totalAllocated += float64(*a.Size)
		}
	}
	return totalCapacity, totalAllocated
}

func collectSizedAnomalies(assignments []sprint.AssignmentWithSize) (unsized, oversized []sprint.BacklogItem) {
	unsized = []sprint.BacklogItem{}
	oversized = []sprint.BacklogItem{}
	for _, a := range assignments {
		if a.Size == nil {
			unsized = append(unsized, sprint.BacklogItem{Key: a.Key, Title: a.Title})
		} else if models.IsOversized(a.Size) {
			oversized = append(oversized, sprint.BacklogItem{Key: a.Key, Title: a.Title})
		}
	}
	return unsized, oversized
}
