package services

import (
	"errors"
	"sort"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/repository/sprint"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

// assignableSprintStatuses returns the set of sprint statuses (from the
// configured sprint workflow) that accept new entity assignments. Computed by
// asking workflow.Service which statuses live in the planning and execution
// phases. The result is deduplicated and ordered: planning phase first, then
// execution phase, with within-phase order preserved from workflow.Service.
// "planning" and "execution" are YAML phase labels, not status names.
func (s *SprintService) assignableSprintStatuses() []string {
	return s.sprintStatusesForPhases("planning", "execution")
}

func (s *SprintService) sprintStatusesForPhases(phases ...string) []string {
	seen := make(map[string]bool)
	var result []string
	for _, phase := range phases {
		for _, status := range canonicalWorkflowStatuses(s.workflowSvc, s.workflowSvc.GetStatusesByPhase(phase)) {
			if !seen[status] {
				seen[status] = true
				result = append(result, status)
			}
		}
	}
	return result
}

func (s *SprintService) assignmentOccupyingSprintStatuses() []string {
	return workflowStatusVocabulary(
		s.workflowSvc,
		s.sprintStatusesForPhases("planning", "research", "execution"),
	)
}

// statusInPhase returns the designated status of the configured sprint
// workflow's named phase (the sole candidate, or the one tagged
// primary: true), falling back to the given literal if the workflow defines
// none, so custom workflows with renamed statuses work without code changes.
// A phase with several candidates and no primary designation is an error —
// the sprint lifecycle never picks one arbitrarily.
func (s *SprintService) statusInPhase(phase, fallback string) (string, error) {
	status, err := s.workflowSvc.StatusForPhase(phase)
	return s.canonicalSelectorWithFallback(fallback, status, err)
}

func (s *SprintService) canonicalSelectorWithFallback(fallback, status string, err error) (string, error) {
	selected, selectErr := selectorWithFallback(fallback, status, err)
	if selectErr != nil {
		return "", selectErr
	}
	return s.workflowSvc.NormalizeStatus(selected), nil
}

// selectorWithFallback resolves a named-selector result: the selected status
// on success, the literal fallback when the workflow defines no candidate,
// and the error itself when the selection is ambiguous (never an arbitrary
// pick).
func selectorWithFallback(fallback, status string, err error) (string, error) {
	if err == nil {
		return status, nil
	}
	var noCandidate *config.NoCandidateError
	if errors.As(err, &noCandidate) {
		return fallback, nil
	}
	return "", err
}

// executionPhaseStatus returns the designated status of the configured sprint
// workflow's "execution" phase (falling back to "active").
func (s *SprintService) executionPhaseStatus() (string, error) {
	return s.statusInPhase("execution", "active")
}

// startTransitionTarget resolves the status StartSprint should move a sprint
// to from currentStatus, given the workflow's designated execution-phase
// status (executionStatus).
//
// It prefers a direct hop to executionStatus. When a custom route-based
// planning workflow defines an explicit intermediate pass route instead, it
// advances one hop at a time rather than failing or skipping that gate.
func (s *SprintService) startTransitionTarget(currentStatus, executionStatus string) string {
	if s.workflowSvc.ValidateTransition(currentStatus, executionStatus) == nil {
		return executionStatus
	}
	if s.workflowSvc.IsRouteBased() && workflowStatusMatchesAny(
		s.workflowSvc, currentStatus, s.workflowSvc.GetStatusesByPhase("planning"),
	) {
		if target := s.workflowSvc.GetOutcomes(currentStatus)["pass"]; target != "" {
			return target
		}
	}
	return executionStatus
}

// reviewPhaseStatus returns the designated status of the configured sprint
// workflow's "review" phase (falling back to "closing").
func (s *SprintService) reviewPhaseStatus() (string, error) {
	return s.statusInPhase("review", "closing")
}

// terminalSprintStatus returns the terminal status ArchiveSprint should
// transition into. This specifically wants "the" archive endpoint, so
// terminals whose orchestrator action is "archive" take precedence and the
// primary: true tag breaks any remaining tie (see ArchiveTerminalStatus).
// Falls back to the literal "archived" when the workflow defines no
// terminals, so custom workflows with renamed statuses still work without
// code changes.
func (s *SprintService) terminalSprintStatus() (string, error) {
	status, err := s.workflowSvc.ArchiveTerminalStatus()
	return s.canonicalSelectorWithFallback("archived", status, err)
}

// completedSprintStatus returns the "done"-phase status a sprint moves to
// once its carryover has been processed but before it is archived (e.g.
// "completed"), falling back to "completed" if the workflow defines none.
// Phase alone can't disambiguate this from the terminal status, since both
// typically share the "done" phase, so terminal statuses are excluded (see
// CompletedSprintStatus).
func (s *SprintService) completedSprintStatus() (string, error) {
	status, err := s.workflowSvc.CompletedSprintStatus()
	return s.canonicalSelectorWithFallback("completed", status, err)
}

// sprintAcceptsAssignments reports whether a sprint in the given status may
// accept new entity assignments. Delegates to workflow.Service to discover
// which statuses live in the planning and execution phases, so custom sprint
// workflows with renamed statuses work without code changes.
//
// Comparison is case-insensitive, matching workflow.Service's other status
// comparison helpers (IsTerminalStatus, IsValidTransition).
func (s *SprintService) sprintAcceptsAssignments(status string) bool {
	return workflowStatusMatchesAny(s.workflowSvc, status, s.assignableSprintStatuses())
}

type sprintEntityWorkflowIndex struct {
	workflows        map[string]*workflow.Service
	terminalStatuses map[string]map[string]bool
	successStatuses  map[string]map[string]bool
	blockedStatuses  map[string]map[string]bool
}

func newSprintEntityWorkflowIndex(sprintWorkflow *workflow.Service) sprintEntityWorkflowIndex {
	if sprintWorkflow == nil {
		sprintWorkflow = workflow.NewServiceFromMultiLevel(nil)
	}
	index := sprintEntityWorkflowIndex{
		workflows:        make(map[string]*workflow.Service, len(sprintAssignableWorkflowLevels)),
		terminalStatuses: make(map[string]map[string]bool),
		successStatuses:  make(map[string]map[string]bool),
		blockedStatuses:  make(map[string]map[string]bool),
	}
	for _, level := range sprintAssignableWorkflowLevels {
		index.workflows[normalizeBacklogEntityType(level)] = sprintWorkflow.ForLevel(level)
	}
	for entityType, entityWorkflow := range index.workflows {
		index.terminalStatuses[entityType] = terminalSet(entityWorkflow)
		index.successStatuses[entityType] = successfulTerminalSet(entityWorkflow)
		blockedStatuses := entityWorkflow.GetStatusesByPhase("blocked")
		if len(blockedStatuses) == 0 {
			blockedStatuses = []string{"blocked"}
		}
		index.blockedStatuses[entityType] = normalizedStatusSet(entityWorkflow, blockedStatuses)
	}
	return index
}

func (i sprintEntityWorkflowIndex) workflowFor(entityType string) (*workflow.Service, string, bool) {
	storageEntityType := normalizeBacklogEntityType(entityType)
	entityWorkflow, ok := i.workflows[storageEntityType]
	return entityWorkflow, storageEntityType, ok
}

func (i sprintEntityWorkflowIndex) isTerminal(entityType, status string) bool {
	entityWorkflow, storageEntityType, ok := i.workflowFor(entityType)
	return ok && i.terminalStatuses[storageEntityType][workflowStatusKey(entityWorkflow, status)]
}

// isSuccessfulCompletion reports whether an item is in a terminal workflow
// state that counts as delivered. Terminal abandonment states explicitly opt
// out through exclude_from_progress and must never contribute to sprint
// backlog, summary, velocity, or burndown completion.
func (i sprintEntityWorkflowIndex) isSuccessfulCompletion(entityType, status string) bool {
	entityWorkflow, storageEntityType, ok := i.workflowFor(entityType)
	return ok && i.successStatuses[storageEntityType][workflowStatusKey(entityWorkflow, status)]
}

func (i sprintEntityWorkflowIndex) isBlocked(entityType, status string) bool {
	entityWorkflow, storageEntityType, ok := i.workflowFor(entityType)
	return ok && i.blockedStatuses[storageEntityType][workflowStatusKey(entityWorkflow, status)]
}

func (i sprintEntityWorkflowIndex) openBacklogItems(items []sprint.BacklogItem) []sprint.BacklogItem {
	result := make([]sprint.BacklogItem, 0, len(items))
	for _, item := range items {
		if !i.isTerminal(item.EntityType, item.Status) {
			result = append(result, item)
		}
	}
	return result
}

func (i sprintEntityWorkflowIndex) blockedStatusVocabulary() []string {
	seen := make(map[string]bool)
	var result []string
	for _, level := range sprintAssignableWorkflowLevels {
		entityType := normalizeBacklogEntityType(level)
		entityWorkflow := i.workflows[entityType]
		blockedStatuses := entityWorkflow.GetStatusesByPhase("blocked")
		if len(blockedStatuses) == 0 {
			blockedStatuses = []string{"blocked"}
		}
		for _, status := range workflowStatusVocabulary(entityWorkflow, blockedStatuses) {
			if !seen[status] {
				seen[status] = true
				result = append(result, status)
			}
		}
	}
	return result
}

type sprintPullWorkflowIndex struct {
	entityWorkflows  sprintEntityWorkflowIndex
	requestedRole    string
	eligibleStatuses map[string]map[string]bool
}

func newSprintPullWorkflowIndex(sprintWorkflow *workflow.Service, requestedRole string) sprintPullWorkflowIndex {
	index := sprintPullWorkflowIndex{
		entityWorkflows:  newSprintEntityWorkflowIndex(sprintWorkflow),
		requestedRole:    requestedRole,
		eligibleStatuses: make(map[string]map[string]bool),
	}
	for entityType, entityWorkflow := range index.entityWorkflows.workflows {
		index.eligibleStatuses[entityType] = normalizedStatusSet(entityWorkflow, entityWorkflow.GetStatusesByAgentType(requestedRole))
	}
	return index
}

func (i sprintPullWorkflowIndex) allows(entityType, status string) bool {
	entityWorkflow, storageEntityType, ok := i.entityWorkflows.workflowFor(entityType)
	if !ok {
		return false
	}
	canonicalStatus := workflowStatusKey(entityWorkflow, status)
	if i.entityWorkflows.terminalStatuses[storageEntityType][canonicalStatus] || isHaltedWorkflowStatus(entityWorkflow, status) {
		return false
	}
	return i.requestedRole == "" || i.eligibleStatuses[storageEntityType][canonicalStatus]
}

func normalizedStatusSet(svc *workflow.Service, statuses []string) map[string]bool {
	result := make(map[string]bool, len(statuses))
	for _, status := range statuses {
		result[workflowStatusKey(svc, status)] = true
	}
	return result
}

func workflowStatusKey(svc *workflow.Service, status string) string {
	return strings.ToLower(svc.NormalizeStatus(status))
}

func canonicalWorkflowStatuses(svc *workflow.Service, statuses []string) []string {
	seen := make(map[string]bool, len(statuses))
	result := make([]string, 0, len(statuses))
	for _, status := range statuses {
		canonical := svc.NormalizeStatus(status)
		key := strings.ToLower(canonical)
		if !seen[key] {
			seen[key] = true
			result = append(result, canonical)
		}
	}
	return result
}

func workflowStatusMatchesAny(svc *workflow.Service, status string, candidates []string) bool {
	return normalizedStatusSet(svc, candidates)[workflowStatusKey(svc, status)]
}

// workflowStatusVocabulary returns every persisted spelling equivalent to the
// supplied workflow statuses: the declared keys, their canonical steps, and
// every compatibility alias targeting those steps.
func workflowStatusVocabulary(svc *workflow.Service, statuses []string) []string {
	seen := make(map[string]bool)
	result := make([]string, 0, len(statuses))
	appendStatus := func(status string) {
		if status != "" && !seen[status] {
			seen[status] = true
			result = append(result, status)
		}
	}
	canonicalTargets := normalizedStatusSet(svc, statuses)
	for _, status := range statuses {
		appendStatus(status)
		appendStatus(svc.NormalizeStatus(status))
	}

	aliases := svc.StatusAliasMap()
	aliasNames := make([]string, 0, len(aliases))
	for alias := range aliases {
		aliasNames = append(aliasNames, alias)
	}
	sort.Strings(aliasNames)
	for _, alias := range aliasNames {
		if canonicalTargets[workflowStatusKey(svc, aliases[alias])] {
			appendStatus(alias)
		}
	}
	return result
}

// terminalSet returns canonical terminal statuses for the given workflow level.
func terminalSet(svc *workflow.Service) map[string]bool {
	return normalizedStatusSet(svc, svc.GetTerminalStatuses())
}

func successfulTerminalSet(svc *workflow.Service) map[string]bool {
	statuses := make([]string, 0)
	for _, status := range svc.GetTerminalStatuses() {
		canonical := svc.NormalizeStatus(status)
		if !svc.GetStatusMetadata(canonical).ExcludeFromProgress {
			statuses = append(statuses, canonical)
		}
	}
	return normalizedStatusSet(svc, statuses)
}
