package services

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/entitytype"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/sprint"
)

// GetNextTask returns the single next eligible item to work on from the active sprint.
// Selection logic (four-tier stable sort, TD-8):
//  1. sprint_order ASC NULLS LAST (ordered items before unordered)
//  2. ExecutionOrder ASC NULLS LAST
//  3. Priority ASC (lower number = higher priority — preserves existing semantics)
//  4. AssignedAt ASC (oldest first — FIFO tiebreaker)
//
// sort.SliceStable is used (not sort.Slice) so that full ties preserve insertion order,
// giving AI agents deterministic results across repeated calls.
//
// Filters out terminal items for each entity-type workflow so the sprint queue can return
// any open assigned entity regardless of whether it is a task, bug, change card, or
// tech-debt item. If agentType is non-empty, only items for that agent are considered.
//
// The returned BacklogItemView has SprintOrder, SprintKey, and SelectionReason populated.
func (s *SprintService) GetNextTask(ctx context.Context, agentType string) (*BacklogItemView, error) {
	selection, err := s.selectExecutionSprintCandidates(ctx, SprintSelectionInput{AgentType: agentType, Limit: 2})
	if err != nil {
		return nil, err
	}
	if len(selection.Items) == 0 {
		return nil, nil
	}
	winner := selection.Items[0]
	var runnerUp *BacklogItemView
	if len(selection.Items) > 1 {
		runnerUp = selection.Items[1]
	}
	winner.SelectionReason = computeSelectionReason(winner, runnerUp)
	winner.PortfolioEpicKey = selection.PortfolioEpicKey
	winner.ExcludedByReason = selection.ExcludedByReason

	slog.Debug("sprint.next.selection",
		"reason", winner.SelectionReason,
		"sprint_id", winner.SprintKey,
		"key", winner.Key,
	)

	return winner, nil
}

// SprintSelectionInput describes one read-only sprint selection request. An
// explicit SprintKey supports planning previews as well as active-sprint use.
type SprintSelectionInput struct {
	SprintKey string
	AgentType string
	Limit     int
}

// SprintSelection is the ordered, read-only result shared by plan consumers.
type SprintSelection struct {
	SprintKey        string
	Preview          bool
	Items            []*BacklogItemView
	PortfolioEpicKey string         `json:"portfolio_epic_key,omitempty"`
	ExcludedByReason map[string]int `json:"excluded_by_reason,omitempty"`
}

// SelectSprint returns eligible backlog candidates for one sprint without
// claiming, dispatching, or mutating workflow state.
func (s *SprintService) SelectSprint(ctx context.Context, input SprintSelectionInput) (*SprintSelection, error) {
	if strings.TrimSpace(input.SprintKey) == "" {
		return nil, errors.New("sprint key is required")
	}
	sprintEntity, err := s.GetSprint(ctx, input.SprintKey)
	if err != nil {
		return nil, fmt.Errorf("get sprint %s for selection: %w", input.SprintKey, err)
	}
	planningStatuses := s.workflowSvc.GetStatusesByPhase("planning")
	executionStatuses := s.workflowSvc.GetStatusesByPhase("execution")
	if !workflowStatusMatchesAny(s.workflowSvc, string(sprintEntity.Status), planningStatuses) &&
		!workflowStatusMatchesAny(s.workflowSvc, string(sprintEntity.Status), executionStatuses) {
		return nil, fmt.Errorf("sprint %s is not in a planning or execution phase", sprintEntity.Key)
	}

	backlog, err := s.GetSprintBacklog(ctx, sprintEntity.Key, BacklogOptions{View: "grouped"})
	if err != nil {
		return nil, fmt.Errorf("get sprint %s backlog for selection: %w", sprintEntity.Key, err)
	}
	candidates := collectSprintSelectionCandidates(backlog, sprintEntity.Key, newSprintPullWorkflowIndex(s.workflowSvc, input.AgentType))
	portfolioEpicKey, excludedByReason, err := s.filterAndSortSelection(ctx, sprintEntity.ID, &candidates, input.Limit)
	if err != nil {
		return nil, err
	}
	return &SprintSelection{
		SprintKey:        sprintEntity.Key,
		Preview:          workflowStatusMatchesAny(s.workflowSvc, string(sprintEntity.Status), planningStatuses),
		Items:            candidates,
		PortfolioEpicKey: portfolioEpicKey,
		ExcludedByReason: excludedByReason,
	}, nil
}

func collectSprintSelectionCandidates(backlog *SprintBacklog, sprintKey string, workflowIndex sprintPullWorkflowIndex) []*BacklogItemView {
	candidates := make([]*BacklogItemView, 0)
	for _, group := range backlog.Groups {
		for _, item := range group.Items {
			if workflowIndex.allows(item.EntityType, item.Status) {
				item.SprintKey = sprintKey
				item.RequiresExpansion = isSprintExpansionCandidate(item.EntityType)
				candidates = append(candidates, item)
			}
		}
	}
	return candidates
}

func (s *SprintService) filterAndSortSelection(ctx context.Context, sprintID int64, candidates *[]*BacklogItemView, limit int) (string, map[string]int, error) {
	if err := s.filterSprintSelectionClaims(ctx, candidates); err != nil {
		return "", nil, err
	}
	if err := s.filterSprintSelectionQuestions(ctx, candidates); err != nil {
		return "", nil, err
	}
	portfolioEpicKey, excludedByReason, err := s.filterSprintSelectionAdmission(ctx, sprintID, candidates)
	if err != nil {
		return "", nil, err
	}
	sortSprintSelection(*candidates)
	if limit > 0 && len(*candidates) > limit {
		*candidates = (*candidates)[:limit]
	}
	return portfolioEpicKey, excludedByReason, nil
}

func isSprintExpansionCandidate(entityType string) bool {
	return entityType == entitytype.WorkflowFeature || entityType == entitytype.WorkflowEpic
}

// SelectActiveSprint selects from the first execution-phase sprint using the
// same read-only selection rules as an explicit sprint key.
func (s *SprintService) SelectActiveSprint(ctx context.Context, input SprintSelectionInput) (*SprintSelection, error) {
	sprints, err := s.executionSprints(ctx)
	if err != nil {
		return nil, err
	}
	if len(sprints) == 0 {
		return nil, errors.New("no active sprint found (start a sprint first)")
	}
	input.SprintKey = sprints[0].Key
	return s.SelectSprint(ctx, input)
}

// selectExecutionSprintCandidates preserves the legacy sprint-next selection
// domain: all execution-phase sprints contribute candidates before the shared
// four-tier order is applied. The plan root intentionally remains singular via
// SelectActiveSprint because Shark normally permits one active sprint.
func (s *SprintService) selectExecutionSprintCandidates(ctx context.Context, input SprintSelectionInput) (*SprintSelection, error) {
	sprints, err := s.executionSprints(ctx)
	if err != nil {
		return nil, err
	}
	if len(sprints) == 0 {
		return nil, errors.New("no active sprint found (start a sprint first)")
	}
	candidates := make([]*BacklogItemView, 0)
	result := &SprintSelection{SprintKey: sprints[0].Key, Items: candidates}
	for index, sprintEntity := range sprints {
		selection, err := s.SelectSprint(ctx, SprintSelectionInput{SprintKey: sprintEntity.Key, AgentType: input.AgentType})
		if err != nil {
			return nil, err
		}
		candidates = append(candidates, selection.Items...)
		if index == 0 {
			result.PortfolioEpicKey = selection.PortfolioEpicKey
		}
		for reason, count := range selection.ExcludedByReason {
			if result.ExcludedByReason == nil {
				result.ExcludedByReason = make(map[string]int, len(selection.ExcludedByReason))
			}
			result.ExcludedByReason[reason] += count
		}
	}
	sortSprintSelection(candidates)
	if input.Limit > 0 && len(candidates) > input.Limit {
		candidates = candidates[:input.Limit]
	}
	result.Items = candidates
	return result, nil
}

func (s *SprintService) executionSprints(ctx context.Context) ([]*models.Sprint, error) {
	execution := s.workflowSvc.GetStatusesByPhase("execution")
	if len(execution) == 0 {
		execution = []string{"active"}
	}
	sprints, err := s.listSprintsByWorkflowStatuses(ctx, execution)
	if err != nil {
		return nil, fmt.Errorf("failed to list sprints in execution phase: %w", err)
	}
	return sprints, nil
}

func (s *SprintService) filterSprintSelectionClaims(ctx context.Context, candidates *[]*BacklogItemView) error {
	if s.claimReader == nil {
		return nil
	}
	if reader, ok := s.claimReader.(SprintActiveClaimReader); ok {
		return filterClaimsWithActiveReader(ctx, reader, candidates)
	}
	unclaimed := make([]*BacklogItemView, 0, len(*candidates))
	for _, candidate := range *candidates {
		claimable, err := s.claimReader.IsClaimable(ctx, entitytype.WorkflowLevelOrSelf(candidate.EntityType), candidate.Key)
		if err != nil {
			return fmt.Errorf("check claim for %s %s: %w", candidate.EntityType, candidate.Key, err)
		}
		if claimable {
			unclaimed = append(unclaimed, candidate)
		}
	}
	*candidates = unclaimed
	return nil
}

func filterClaimsWithActiveReader(ctx context.Context, reader SprintActiveClaimReader, candidates *[]*BacklogItemView) error {
	activeClaims, err := reader.ListActiveReadOnly(ctx, time.Now().UTC())
	if err != nil {
		return fmt.Errorf("list active claims for sprint selection: %w", err)
	}
	active := make(map[string]struct{}, len(activeClaims))
	for _, claim := range activeClaims {
		if claim != nil {
			active[claim.EntityType+"\x00"+claim.EntityKey] = struct{}{}
		}
	}
	unclaimed := make([]*BacklogItemView, 0, len(*candidates))
	for _, candidate := range *candidates {
		key := entitytype.WorkflowLevelOrSelf(candidate.EntityType) + "\x00" + candidate.Key
		if _, claimed := active[key]; !claimed {
			unclaimed = append(unclaimed, candidate)
		}
	}
	*candidates = unclaimed
	return nil
}

func (s *SprintService) filterSprintSelectionQuestions(ctx context.Context, candidates *[]*BacklogItemView) error {
	if s.questionBlocker == nil {
		return nil
	}
	ready := make([]*BacklogItemView, 0, len(*candidates))
	for _, candidate := range *candidates {
		block, err := s.questionBlocker.Check(ctx, models.EntityType(entitytype.WorkflowLevelOrSelf(candidate.EntityType)), candidate.Key)
		if err != nil {
			return fmt.Errorf("check Question gate for %s %s: %w", candidate.EntityType, candidate.Key, err)
		}
		if block == nil {
			ready = append(ready, candidate)
		}
	}
	*candidates = ready
	return nil
}

// filterSprintSelectionAdmission applies the shared, read-only roadmap
// evaluator after the existing workflow, claim, and Question gates. A blocked
// candidate is omitted; evaluator failures are surfaced so planning and
// dispatch never fail open when roadmap evidence is unavailable.
func (s *SprintService) filterSprintSelectionAdmission(ctx context.Context, sprintID int64, candidates *[]*BacklogItemView) (string, map[string]int, error) {
	if s.admissionSvc == nil {
		return "", nil, nil
	}
	admissionCandidates := make([]sprintAdmissionCandidate, 0, len(*candidates))
	for _, candidate := range *candidates {
		admissionCandidates = append(admissionCandidates, sprintAdmissionCandidate{Key: candidate.Key, EntityType: candidate.EntityType, EntityID: candidate.EntityID})
	}
	decisions, err := s.evaluateAndOverride(ctx, sprintID, admissionCandidates)
	if err != nil {
		return "", nil, fmt.Errorf("evaluate roadmap admission: %w", err)
	}
	eligible := make([]*BacklogItemView, 0, len(*candidates))
	excluded := make(map[string]int)
	portfolioEpicKey := ""
	for index, candidate := range *candidates {
		decision := decisions[index]
		portfolioEpicKey = decision.PortfolioEpicKey
		if decision.State != SprintAdmissionBlocked {
			eligible = append(eligible, candidate)
		} else {
			excluded[string(decision.ReasonCode)]++
		}
	}
	*candidates = eligible
	return portfolioEpicKey, excluded, nil
}

type sprintAdmissionCandidate struct {
	Key        string
	EntityType string
	EntityID   int64
}

// evaluateAndOverride evaluates one immutable admission snapshot and applies
// any persisted exception for the same sprint/entity identity. Keeping both
// reads together prevents selection, planning, readiness, and bulk addition
// from drifting in override treatment.
func (s *SprintService) evaluateAndOverride(ctx context.Context, sprintID int64, candidates []sprintAdmissionCandidate) ([]SprintAdmissionDecision, error) {
	if s.admissionSvc == nil || len(candidates) == 0 {
		return nil, nil
	}
	keys := make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		keys = append(keys, candidate.Key)
	}
	decisions, err := s.admissionSvc.EvaluateCandidates(ctx, keys)
	if err != nil {
		return nil, fmt.Errorf("evaluate candidates: %w", err)
	}
	if len(decisions) != len(candidates) {
		return nil, fmt.Errorf("evaluate candidates: returned %d decisions for %d candidates", len(decisions), len(candidates))
	}
	overrides, err := s.repo.ListActiveAdmissionOverrides(ctx, sprintID)
	if err != nil {
		return nil, fmt.Errorf("list admission overrides: %w", err)
	}
	for index, candidate := range candidates {
		decisions[index] = decisions[index].WithOverride(overrides[sprint.AdmissionOverrideKey(candidate.EntityType, candidate.EntityID)])
	}
	return decisions, nil
}

func compareOptionalIntAscNullsLast(a, b *int) (cmp int, decided bool) {
	if a == nil && b == nil {
		return 0, false
	}
	if a != nil && b == nil {
		return -1, true
	}
	if a == nil {
		return 1, true
	}
	if *a != *b {
		if *a < *b {
			return -1, true
		}
		return 1, true
	}
	return 0, false
}

func sortSprintSelection(candidates []*BacklogItemView) {
	sort.SliceStable(candidates, func(i, j int) bool {
		a, b := candidates[i], candidates[j]
		if cmp, ok := compareOptionalIntAscNullsLast(a.SprintOrder, b.SprintOrder); ok {
			return cmp < 0
		}
		if cmp, ok := compareOptionalIntAscNullsLast(a.ExecutionOrder, b.ExecutionOrder); ok {
			return cmp < 0
		}
		if a.Priority != b.Priority {
			return a.Priority < b.Priority
		}
		return a.AssignedAt.Before(b.AssignedAt)
	})
}

// computeSelectionReason determines which sort tier differentiated the winner from the
// runner-up. If there is only one candidate (runnerUp == nil), returns "assigned_at"
// as the default (AC-T2: no index-out-of-bounds on candidates[1]).
//
// Returns exactly one of: "sprint_order", "execution_order", "priority", "assigned_at".
func computeSelectionReason(top, runnerUp *BacklogItemView) string {
	if runnerUp == nil {
		return "assigned_at"
	}
	if _, ok := compareOptionalIntAscNullsLast(top.SprintOrder, runnerUp.SprintOrder); ok {
		return "sprint_order"
	}
	if _, ok := compareOptionalIntAscNullsLast(top.ExecutionOrder, runnerUp.ExecutionOrder); ok {
		return "execution_order"
	}
	if top.Priority != runnerUp.Priority {
		return "priority"
	}
	return "assigned_at"
}
