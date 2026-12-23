package services

import (
	"errors"
	"slices"
	"strings"

	cfgworkflow "github.com/jwwelbor/shark-task-manager/internal/config/workflow"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

func resolveTaskDependencyPolicy(service *workflow.Service) models.TaskDependencyStatusPolicy {
	wf := service.ForLevel(workflow.LevelTask)
	aliases := wf.StatusAliasMap()
	for alias := range aliases {
		// A configured step takes precedence over an alias of the same name.
		if _, isStep := wf.GetWorkflow().GetStep(alias); isStep {
			delete(aliases, alias)
		}
	}
	policy := models.TaskDependencyStatusPolicy{
		TerminalStatuses:       taskStatusesWithAliases(wf.GetTerminalStatuses(), aliases),
		BlockedStatuses:        taskStatusesWithAliases(wf.GetStatusesByPhase("blocked"), aliases),
		BlockedPhaseConfigured: true,
		UnblockedStatus:        models.TaskStatus(wf.GetDefaultStatus()),
	}
	target, err := wf.StatusForPhase("blocked")
	policy.BlockTarget = models.TaskStatus(target)
	var noCandidate *cfgworkflow.NoCandidateError
	if err != nil && !errors.As(err, &noCandidate) {
		policy.BlockTargetError = &models.DependencyHoldSelectionError{Cause: err}
	}
	return policy
}

func taskStatusesWithAliases(statuses []string, aliases map[string]string) []string {
	members := slices.Clone(statuses)
	for alias, target := range aliases {
		if slices.Contains(statuses, target) {
			members = append(members, alias)
		}
	}
	return members
}

// workflowTerminalStatusesWithAliases returns a level workflow's terminal
// statuses expanded with non-step aliases that resolve to them.
func workflowTerminalStatusesWithAliases(wf *workflow.Service) []string {
	if wf == nil {
		return nil
	}
	aliases := wf.StatusAliasMap()
	if cfg := wf.GetWorkflow(); cfg != nil {
		for alias := range aliases {
			if _, isStep := cfg.GetStep(alias); isStep {
				delete(aliases, alias)
			}
		}
	}
	return taskStatusesWithAliases(wf.GetTerminalStatuses(), aliases)
}

// taskTerminalStatuses includes accepted stored aliases without changing
// terminal classification for other workflow levels.
func taskTerminalStatuses(wf *workflow.Service) []string {
	return workflowTerminalStatusesWithAliases(wf)
}

func taskTerminalStatusMatches(statuses []string, status string) bool {
	return slices.ContainsFunc(statuses, func(candidate string) bool { return strings.EqualFold(candidate, status) })
}
