package services

import (
	"errors"
	"fmt"
	"slices"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

// requireCompletionRoute rejects completing a feature or epic from a step its
// workflow does not let finish, so `complete` cannot skip review and approval.
// A parking step lists every step as an exit, so it never counts as a route.
// --force is the explicit override, as it is for `status set`.
func requireCompletionRoute(wf *workflow.Service, entityType models.EntityType, key, status string, force bool) error {
	completed := string(models.FeatureStatusCompleted)
	if force || wf.NormalizeStatus(status) == completed {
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
