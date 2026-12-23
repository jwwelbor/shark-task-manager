package services

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

type completionTargets struct {
	epicStatus            models.EpicStatus
	featureStatus         models.FeatureStatus
	taskStatus            models.TaskStatus
	taskWf                *workflow.Service
	reviewStatuses        []string
	completedTaskStatuses []models.TaskStatus
}

func resolveCompletedTaskStatuses(taskWf *workflow.Service, taskStatus string) []models.TaskStatus {
	statuses := []models.TaskStatus{models.TaskStatus(taskStatus)}
	if taskWf == nil || taskWf.GetWorkflow() == nil {
		return statuses
	}
	wfCfg := taskWf.GetWorkflow()
	var aliases []string
	for alias, target := range taskWf.StatusAliasMap() {
		if strings.EqualFold(alias, taskStatus) || !strings.EqualFold(target, taskStatus) {
			continue
		}
		if _, isStep := wfCfg.GetStep(alias); isStep {
			continue
		}
		aliases = append(aliases, alias)
	}
	slices.Sort(aliases)
	for _, alias := range aliases {
		statuses = append(statuses, models.TaskStatus(alias))
	}
	return statuses
}

func resolveTaskCompletionTargets(wfSvc *workflow.Service) (completionTargets, error) {
	taskWf := wfSvc.ForLevel(workflow.LevelTask)
	taskStatus, err := taskWf.CompletionTerminalStatus()
	if err != nil {
		return completionTargets{}, err
	}
	reviewStatuses := taskWf.GetStatusesByPhase("review")
	if len(reviewStatuses) == 0 {
		reviewStatuses = []string{"ready_for_review"}
	}
	return completionTargets{
		taskStatus:            models.TaskStatus(taskStatus),
		taskWf:                taskWf,
		reviewStatuses:        reviewStatuses,
		completedTaskStatuses: resolveCompletedTaskStatuses(taskWf, taskStatus),
	}, nil
}

func resolveFeatureCompletionTarget(wfSvc *workflow.Service) (models.FeatureStatus, error) {
	featureStatus, err := wfSvc.ForLevel(workflow.LevelFeature).CompletionTerminalStatus()
	if err != nil {
		return "", err
	}
	return models.FeatureStatus(featureStatus), nil
}

func resolveEpicCompletionTargets(wfSvc *workflow.Service) (completionTargets, error) {
	targets, err := resolveTaskCompletionTargets(wfSvc)
	if err != nil {
		return completionTargets{}, err
	}
	featureStatus, err := resolveFeatureCompletionTarget(wfSvc)
	if err != nil {
		return completionTargets{}, err
	}
	epicStatus, err := wfSvc.ForLevel(workflow.LevelEpic).CompletionTerminalStatus()
	if err != nil {
		return completionTargets{}, err
	}
	targets.featureStatus = featureStatus
	targets.epicStatus = models.EpicStatus(epicStatus)
	return targets, nil
}

func (t completionTargets) isTaskCompleted(status models.TaskStatus) bool {
	if len(t.completedTaskStatuses) == 0 {
		return status == t.taskStatus
	}
	return slices.ContainsFunc(t.completedTaskStatuses, func(cand models.TaskStatus) bool {
		return strings.EqualFold(string(status), string(cand))
	})
}

func (t completionTargets) isTaskReviewReady(status models.TaskStatus) bool {
	norm := string(status)
	if t.taskWf != nil {
		norm = t.taskWf.NormalizeStatus(norm)
	}
	for _, s := range t.reviewStatuses {
		cand := s
		if t.taskWf != nil {
			cand = t.taskWf.NormalizeStatus(s)
		}
		if strings.EqualFold(norm, cand) {
			return true
		}
	}
	return false
}

func (t completionTargets) isTaskSatisfiedForComplete(status models.TaskStatus) bool {
	return t.isTaskCompleted(status) || t.isTaskReviewReady(status)
}

// requireCompletionRoute rejects completing a feature or epic from a step its
// workflow does not let finish, so `complete` cannot skip review and approval.
// A parking step lists every step as an exit, so it never counts as a route.
// --force is the explicit override, as it is for `status set`.
func requireCompletionRoute(wf *workflow.Service, entityType models.EntityType, key, status string, force bool) error {
	if force {
		return nil
	}
	completed, err := wf.CompletionTerminalStatus()
	if err != nil {
		return err
	}
	if strings.EqualFold(wf.NormalizeStatus(status), wf.NormalizeStatus(completed)) {
		return nil
	}
	if wf.IsParkingStatus(status) || wf.ValidateTransition(status, completed) != nil {
		message := fmt.Sprintf(
			"%s %s cannot be completed from %q: advance it through its workflow, or use --force to skip the remaining steps",
			entityType, key, status)
		return rejectTransition(errors.New(message), message)
	}
	return nil
}

// requireFeatureCompletionRoute guards a feature without tasks. A feature with
// tasks only completes its tasks here; its own status follows from them.
func (s *FeatureService) requireFeatureCompletionRoute(feature *models.Feature, force bool) error {
	return requireCompletionRoute(s.entitySvc.GetWorkflowService(), models.EntityTypeFeature, feature.Key, string(feature.Status), force)
}

// requireEpicCompletionRoutes checks the epic and every child feature that
// completing the epic would also complete.
func (s *EpicService) requireEpicCompletionRoutes(epic *models.Epic, features []*models.Feature, force bool) error {
	wf := s.entitySvc.GetWorkflowService()
	if err := requireCompletionRoute(wf, models.EntityTypeEpic, epic.Key, string(epic.Status), force); err != nil {
		return err
	}
	featureWf := wf.ForLevel(workflow.LevelFeature)
	for _, feature := range features {
		if slices.Contains(featureWf.GetTerminalStatuses(), featureWf.NormalizeStatus(string(feature.Status))) {
			continue // already finished, for example cancelled
		}
		if err := requireCompletionRoute(featureWf, models.EntityTypeFeature, feature.Key, string(feature.Status), force); err != nil {
			return err
		}
	}
	return nil
}
