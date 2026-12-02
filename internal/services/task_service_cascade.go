package services

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

// SetCascadeDeps wires the optional cascade reopen dependencies.
// All five parameters must be non-nil for the cascade to fire; any nil value
// disables the cascade silently (graceful degradation per AC-T5).
func (s *TaskService) SetCascadeDeps(db txBeginner, fr CascadeFeatureRepo, er CascadeEpicRepo, hq ParentReopenHistoryQuerier, ht EntityHistoryTxRecorder) {
	s.cascadeDB = db
	s.cascadeFeatureRepo = fr
	s.cascadeEpicRepo = er
	s.cascadeHistQuerier = hq
	s.cascadeHistTx = ht
}

// cascadeEnabled returns true iff all five cascade dependencies are non-nil.
func (s *TaskService) cascadeEnabled() bool {
	return s.cascadeDB != nil && s.cascadeFeatureRepo != nil && s.cascadeEpicRepo != nil && s.cascadeHistQuerier != nil && s.cascadeHistTx != nil
}

// cascadeDepsBundle packages the cascade dependencies into the cascadeDeps struct.
func (s *TaskService) cascadeDepsBundle() cascadeDeps {
	return cascadeDeps{
		db:             s.cascadeDB,
		featureRepo:    s.cascadeFeatureRepo,
		epicRepo:       s.cascadeEpicRepo,
		historyQuerier: s.cascadeHistQuerier,
		historyTx:      s.cascadeHistTx,
		workflowSvc:    &workflowProviderAdapter{svc: s.entitySvc.GetWorkflowService()},
	}
}

// recalculateFeatureProgress triggers a feature progress recalculation after a task
// status change. Non-fatal: logs a warning on error and ignores nil featureService.
// Only recalculates when featureID is non-zero (i.e., task is associated with a feature).
func (s *TaskService) recalculateFeatureProgress(ctx context.Context, featureID int64) {
	if s.featureService == nil || featureID == 0 {
		return
	}
	if err := s.featureService.RecalculateAndSetProgress(ctx, featureID); err != nil {
		slog.Warn("feature progress recalculation failed after task status change",
			"feature_id", featureID, "error", err)
	}
}

// maybeReopenParentFeature checks if the parent feature is in a terminal status
// and reopens it. When cascade deps are wired, it uses cascadeParentReopens for
// the full two-level walk (feature + epic) with history lookup. When cascade deps
// are not wired, it falls back to the legacy single-level aggregation-status jump.
//
// Best-effort: logs a warning on failure, never fails the caller.
//
// Parameters:
//   - ctx: context for cancellation
//   - featureKey: key of the parent feature (e.g., "E01-F01")
//   - taskKey: key of the newly created task (for audit logging)
func (s *TaskService) maybeReopenParentFeature(ctx context.Context, featureKey string, taskKey string) {
	if !s.cascadeEnabled() {
		// Preserve legacy behavior when cascade dependencies are not wired (e.g., in tests).
		s.legacyMaybeReopenParentFeature(ctx, featureKey, taskKey)
		return
	}

	// Look up the feature by key to obtain its ID for the cascade trigger.
	if s.featureService == nil {
		return
	}
	feature, err := s.featureService.GetFeature(ctx, featureKey)
	if err != nil || feature == nil {
		return
	}

	cascadeParentReopens(ctx, s.cascadeDepsBundle(), cascadeTrigger{
		triggerKey:  taskKey,
		triggerKind: "creation",
		triggerType: models.EntityTypeTask,
		startLeg:    cascadeLegFeature,
		featureID:   feature.ID,
	})
}

// legacyMaybeReopenParentFeature is the original inline reopen logic preserved
// verbatim as a fallback for when cascade dependencies are not wired (AC-T3).
func (s *TaskService) legacyMaybeReopenParentFeature(ctx context.Context, featureKey string, taskKey string) {
	if s.featureService == nil {
		return
	}

	feature, err := s.featureService.GetFeature(ctx, featureKey)
	if err != nil {
		slog.Warn("auto-reopen check for feature failed", "feature", featureKey, "error", err)
		return
	}
	if feature == nil {
		return
	}

	featureWf := s.entitySvc.GetWorkflowService().ForLevel(workflow.LevelFeature)
	if !featureWf.IsTerminalStatus(string(feature.Status)) {
		return
	}

	target, ok := reopenTargetStatus(featureWf, featureKey)
	if !ok {
		return
	}
	targetStatus := models.FeatureStatus(target)

	oldStatus := string(feature.Status)
	_, err = s.featureService.UpdateFeature(ctx, feature.Key, FeatureUpdates{
		Status: &targetStatus,
	})
	if err != nil {
		slog.Warn("auto-reopen of feature failed", "feature", featureKey, "error", err)
		return
	}

	// Record history for the auto-reopen
	notes := fmt.Sprintf("auto-reopened: new task %s created under terminal feature", taskKey)
	recordEntityHistory(ctx, s.entityHistoryRepo, models.EntityTypeFeature, feature.ID,
		oldStatus, string(targetStatus), false, EntityHistoryOpts{
			Agent:  "system",
			Reason: notes,
		})
}

// reopenTargetStatus resolves the status a terminal feature reopens to.
// Best-effort side effect: on an ambiguous config we skip the reopen and warn
// rather than guessing a target, but a workflow with no aggregation step still
// falls back to its initial status, matching the other reopen paths.
func reopenTargetStatus(featureWf *workflow.Service, featureKey string) (string, bool) {
	target, err := featureWf.PrimaryAggregationStatus()
	if err == nil {
		return target, true
	}
	var noCandidate *config.NoCandidateError
	if errors.As(err, &noCandidate) {
		return featureWf.GetInitialStatusString(), true
	}
	slog.Warn("auto-reopen of feature skipped", "feature", featureKey, "error", err)
	return "", false
}
