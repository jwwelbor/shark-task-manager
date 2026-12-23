package services

import (
	"context"
	"fmt"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/sprint"
)

type ReadinessFactor struct {
	// Name is the human-readable label (e.g., "Capacity utilization").
	Name string `json:"name"`
	// Score is the factor's individual score within [0, MaxScore].
	Score int `json:"score"`
	// MaxScore is the maximum possible score for this factor.
	MaxScore int `json:"max_score"`
	// Detail is a one-line explanation of this factor's result.
	Detail string `json:"detail"`
}

// SprintReadiness is the output of GetSprintReadiness.
// It contains the overall score (0-100), per-factor breakdown, and entity lists.
type SprintReadiness struct {
	// OverallScore is the sum of all factor scores, capped at 100.
	OverallScore int `json:"overall_score"`
	// Factors contains exactly 6 ReadinessFactor entries.
	Factors []ReadinessFactor `json:"factors"`
	// UnsizedEntities lists assigned entities with size IS NULL.
	UnsizedEntities []sprint.BacklogItem `json:"unsized_entities"`
	// OversizedEntities lists assigned entities with size >= 8.
	OversizedEntities []sprint.BacklogItem      `json:"oversized_entities"`
	Admission         []SprintAdmissionDecision `json:"admission,omitempty"`
}

// GetSprintReadiness computes the 0-100 readiness score for a sprint.
//
// After resolving the sprint key via s.repo.GetByKey, fetches data via one
// guaranteed repository call plus up to two conditional ones:
//  1. assignmentRepo.GetAssignmentsWithSize (guaranteed) — all active assignments
//     with size, title, depends_on
//  2. capacityRepo.GetCapacity (conditional on s.capacityRepo != nil) — all
//     capacity rows for the sprint
//  3. SprintExternalTaskLookupRepo.GetByKeys (conditional; may run as multiple chunked
//     batches — see computeExternalDependencyTerminalStatus) — batch lookup of
//     dependency keys that are NOT assigned to this sprint, to determine
//     whether they are already terminal (e.g. completed in a prior sprint).
//     Skipped when there are no such external dependencies, or when the
//     service was constructed without a *repository.DB.
//
// All six factor scores are then computed in-memory — no additional DB queries per factor.
// The result is deterministic: identical inputs always produce the same output.
//
// Six factors (total max: 100):
//  1. Capacity utilization     (0-25)
//  2. Dependency satisfaction  (0-20)
//  3. Task count               (0-15)
//  4. Agent balance            (0-15)
//  5. Sizing coverage          (0-15)
//  6. Oversized-entity flag    (0-10)
func (s *SprintService) GetSprintReadiness(ctx context.Context, key string) (*SprintReadiness, error) {
	// Require assignmentRepo: readiness scoring requires assignment data.
	if s.assignmentRepo == nil {
		return nil, fmt.Errorf("GetSprintReadiness requires assignmentRepo; service was constructed without one")
	}

	// Resolve sprint key → ID (one repo call via SprintRepository).
	sprintEntity, err := s.repo.GetByKey(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve sprint %q for readiness: %w", key, err)
	}

	// ─── Query 1 of 2: assignments with size, title, depends_on ────────────
	assignments, err := s.assignmentRepo.GetAssignmentsWithSize(ctx, sprintEntity.ID)
	if err != nil {
		return nil, fmt.Errorf("failed to get assignments for sprint %s readiness: %w", key, err)
	}

	// ─── Query 2 of 2: capacity rows ───────────────────────────────────────
	var capacities []*models.SprintCapacity
	if s.capacityRepo != nil {
		capacities, err = s.capacityRepo.GetCapacity(ctx, sprintEntity.ID)
		if err != nil {
			return nil, fmt.Errorf("failed to get capacity for sprint %s readiness: %w", key, err)
		}
	}

	// ─── Conditional lookup: terminal status of external (non-sprint) task
	// dependencies, so completed prerequisites from other sprints satisfy
	// Factor 2 instead of being penalized (B058). ─────────────────────────
	assignedKeys := buildAssignedKeys(assignments)
	extDepTerminal, err := s.computeExternalDependencyTerminalStatus(ctx, assignments, assignedKeys)
	if err != nil {
		return nil, fmt.Errorf("failed to compute external dependency terminal status for sprint %s readiness: %w", key, err)
	}

	// ─── In-memory computation only from here ──────────────────────────────
	readiness := computeReadinessFromData(assignments, capacities, extDepTerminal, assignedKeys)
	if err := s.applyReadinessAdmission(ctx, sprintEntity.ID, assignments, readiness); err != nil {
		return nil, err
	}
	return readiness, nil
}

func (s *SprintService) applyReadinessAdmission(ctx context.Context, sprintID int64, assignments []sprint.AssignmentWithSize, readiness *SprintReadiness) error {
	if s.admissionSvc == nil {
		return nil
	}
	candidates := make([]sprintAdmissionCandidate, 0, len(assignments))
	for _, assignment := range assignments {
		candidates = append(candidates, sprintAdmissionCandidate{Key: assignment.Key, EntityType: assignment.EntityType, EntityID: assignment.EntityID})
	}
	decisions, err := s.evaluateAndOverride(ctx, sprintID, candidates)
	if err != nil {
		return fmt.Errorf("evaluate roadmap admission for readiness: %w", err)
	}
	readiness.Admission = decisions
	blocked := make([]SprintAdmissionDecision, 0)
	for _, decision := range decisions {
		if decision.State == SprintAdmissionBlocked {
			blocked = append(blocked, decision)
		}
	}
	detail := "All assigned work passes roadmap admission"
	if len(blocked) > 0 {
		keys := make([]string, 0, len(blocked))
		for _, decision := range blocked {
			keys = append(keys, fmt.Sprintf("%s (%s)", decision.CandidateKey, decision.ReasonCode))
		}
		detail = "Blocked roadmap work: " + strings.Join(keys, ", ")
		readiness.OverallScore = 0
	}
	readiness.Factors = append(readiness.Factors, ReadinessFactor{Name: "Roadmap admission", Score: 0, MaxScore: 0, Detail: detail})
	return nil
}

// buildAssignedKeys builds the uppercased set of this sprint's assignment
// keys, shared by computeExternalDependencyTerminalStatus and
// computeReadinessFromData so it is computed exactly once per readiness
// calculation instead of twice.

// else: score = int(utilization / 0.5 * 25)
// computeCapacityUtilizationFactor computes Factor 1 (Capacity utilization, 0-25).
//
// Algorithm from spec §2.4:
//
//	if totalCapacity == 0: score = 0
//	utilization = totalAllocated / totalCapacity
//	if 0.5 <= utilization <= 1.0: score = 25
//	elif utilization > 1.0: score = max(0, 25 - int((utilization-1.0)*50))
func computeCapacityUtilizationFactor(totalCapacity, totalAllocated float64) ReadinessFactor {
	const maxScore = 25
	name := "Capacity utilization"

	if totalCapacity == 0 {
		return ReadinessFactor{
			Name:     name,
			Score:    0,
			MaxScore: maxScore,
			Detail:   "No capacity configured for this sprint",
		}
	}

	utilization := totalAllocated / totalCapacity
	var score int
	var detail string

	switch {
	case utilization >= 0.5 && utilization <= 1.0:
		score = 25
		detail = fmt.Sprintf("Utilization %.0f%% is in the optimal range (50-100%%)", utilization*100)
	case utilization > 1.0:
		penalty := int((utilization - 1.0) * 50)
		score = maxScore - penalty
		if score < 0 {
			score = 0
		}
		detail = fmt.Sprintf("Overcommitted at %.0f%% — penalty applied", utilization*100)
	default:
		// utilization < 0.5
		score = int(utilization / 0.5 * 25)
		detail = fmt.Sprintf("Utilization %.0f%% is below 50%% — sprint is under-loaded", utilization*100)
	}

	return ReadinessFactor{Name: name, Score: score, MaxScore: maxScore, Detail: detail}
}

// computeDependencySatisfactionFactor computes Factor 2 (Dependency satisfaction, 0-20).
//
// For each task in the sprint, parses depends_on JSON ([]string of task keys).
// A dependency is "satisfied" if either:
//   - the dependency key is also assigned to the sprint, OR
//   - the dependency key is terminal (e.g. completed) in some other/historical
//     sprint, per extDepTerminal (B058: completed external dependencies must
//     not be penalized just because they aren't assigned to this sprint).
//
// Unsatisfied = dependencies that are neither assigned to this sprint nor
// terminal elsewhere (this also covers dependency keys that don't exist at
// all — they are simply absent from extDepTerminal, so they stay unsatisfied).
// score = max(0, 20 - unsatisfied_count)
//
// Non-task entities are excluded (bugs/changes/tech-debts have no depends_on).
func computeDependencySatisfactionFactor(
	assignments []sprint.AssignmentWithSize,
	assignedKeys map[string]bool,
	extDepTerminal map[string]bool,
) ReadinessFactor {
	const maxScore = 20
	name := "Dependency satisfaction"

	unsatisfied := 0
	malformed := 0
	for _, a := range assignments {
		deps, ok, err := parseAssignmentDependsOn(a)
		if !ok {
			continue
		}
		if err != nil {
			// Malformed JSON — treat as no dependencies (graceful degradation) but track count
			malformed++
			continue
		}
		for _, dep := range deps {
			depUpper := strings.ToUpper(dep)
			if assignedKeys[depUpper] || extDepTerminal[depUpper] {
				continue
			}
			unsatisfied++
		}
	}

	score := maxScore - unsatisfied
	if score < 0 {
		score = 0
	}

	var detail string
	if unsatisfied == 0 {
		detail = "All task dependencies are satisfied (assigned to this sprint or already completed)"
	} else {
		detail = fmt.Sprintf("%d unsatisfied external task dependenc%s", unsatisfied,
			pluralize(unsatisfied, "y", "ies"))
	}
	if malformed > 0 {
		detail += fmt.Sprintf(" (%d %s had malformed depends_on)",
			malformed, pluralize(malformed, "entity", "entities"))
	}

	return ReadinessFactor{Name: name, Score: score, MaxScore: maxScore, Detail: detail}
}

// computeTaskCountFactor computes Factor 3 (Task count, 0-15).
//
// Algorithm from spec §2.4:
//
//	if totalEntities == 0: score = 0
//	elif totalEntities >= 3: score = 15
//	else: score = int(totalEntities / 3.0 * 15)
func computeTaskCountFactor(totalEntities int) ReadinessFactor {
	const maxScore = 15
	name := "Task count"

	var score int
	var detail string
	switch {
	case totalEntities == 0:
		score = 0
		detail = "Sprint has no assigned entities"
	case totalEntities >= 3:
		score = 15
		detail = fmt.Sprintf("%d entities assigned — at or above the minimum of 3", totalEntities)
	default:
		score = int(float64(totalEntities) / 3.0 * 15)
		detail = fmt.Sprintf("%d %s assigned — below the recommended minimum of 3",
			totalEntities, pluralize(totalEntities, "entity", "entities"))
	}

	return ReadinessFactor{Name: name, Score: score, MaxScore: maxScore, Detail: detail}
}

// computeAgentBalanceFactor computes Factor 4 (Agent balance, 0-15).
//
// 15 pts if >=2 distinct non-nil agent_type values are present; 0 pts otherwise.
func computeAgentBalanceFactor(assignments []sprint.AssignmentWithSize) ReadinessFactor {
	const maxScore = 15
	name := "Agent balance"

	distinct := make(map[string]bool)
	for _, a := range assignments {
		if a.AgentType != nil && *a.AgentType != "" {
			distinct[*a.AgentType] = true
		}
	}

	var score int
	var detail string
	if len(distinct) >= 2 {
		score = 15
		detail = fmt.Sprintf("%d distinct agent types present — sprint is well balanced", len(distinct))
	} else if len(distinct) == 1 {
		score = 0
		for at := range distinct {
			detail = fmt.Sprintf("Only one agent type (%s) — consider adding cross-functional work", at)
		}
	} else {
		score = 0
		detail = "No agent types assigned — sprint has no attributed work"
	}

	return ReadinessFactor{Name: name, Score: score, MaxScore: maxScore, Detail: detail}
}

// computeSizingCoverageFactor computes Factor 5 (Sizing coverage, 0-15).
//
// 15 pts if all entities have non-nil size; 1 pt deducted per unsized entity, floor 0.
func computeSizingCoverageFactor(assignments []sprint.AssignmentWithSize) ReadinessFactor {
	const maxScore = 15
	name := "Sizing coverage"

	unsizedCount := 0
	for _, a := range assignments {
		if a.Size == nil {
			unsizedCount++
		}
	}

	score := maxScore - unsizedCount
	if score < 0 {
		score = 0
	}

	var detail string
	if unsizedCount == 0 {
		detail = "All assigned entities have a size estimate"
	} else {
		detail = fmt.Sprintf("%d unsized %s — add size estimates to improve planning accuracy",
			unsizedCount, pluralize(unsizedCount, "entity", "entities"))
	}

	return ReadinessFactor{Name: name, Score: score, MaxScore: maxScore, Detail: detail}
}

// computeOversizedEntityFactor computes Factor 6 (Oversized-entity flag, 0-10).
//
// 10 pts if no assigned entity is oversized; 0 pts if any is.
// Per spec §1.1.3 AC-7, oversized starts at models.OversizedFrom (XL).
func computeOversizedEntityFactor(assignments []sprint.AssignmentWithSize) ReadinessFactor {
	const maxScore = 10
	name := "Oversized-entity flag"

	oversizedCount := 0
	for _, a := range assignments {
		if models.IsOversized(a.Size) {
			oversizedCount++
		}
	}

	var score int
	var detail string
	if oversizedCount == 0 {
		score = 10
		detail = "No oversized entities (size >= 8) — all work items are appropriately sized"
	} else {
		score = 0
		detail = fmt.Sprintf("%d oversized %s (size >= 8) — consider breaking them down before sprint start",
			oversizedCount, pluralize(oversizedCount, "entity", "entities"))
	}

	return ReadinessFactor{Name: name, Score: score, MaxScore: maxScore, Detail: detail}
}
