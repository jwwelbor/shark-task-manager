package services

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

// EntityHistoryRecorder creates entity history records during status transitions.
// Defined at point of use (consumer side) per Go best practice.
// Satisfied by *repository.EntityHistoryRepository.
type EntityHistoryRecorder interface {
	Create(ctx context.Context, history *models.EntityHistory) error
}

// ReviewReworkQuestionBlocker checks a child Question hold through the same
// transaction that will apply the routed review rework.
type ReviewReworkQuestionBlocker interface {
	CheckWithTx(ctx context.Context, tx *sql.Tx, entityType models.EntityType, entityKey string, entityID int64) (*QuestionBlock, error)
}

// EntityHistoryOpts holds optional parameters for recording entity history.
type EntityHistoryOpts struct {
	Agent          string // who performed the transition
	Reason         string // why the transition occurred
	IsBackward     bool   // whether this is a backward transition
	UseAsRejection bool   // if true and Reason != "", stores Reason in RejectionReason instead of Notes
}

// recordEntityHistory records a status transition to the entity_history table
// and returns the inserted row ID (or 0 if repo is nil or the insert fails).
// Non-blocking: errors are logged but not propagated.
// All four services (EntityService, BugService, ChangeCardService, TaskService) use this
// shared helper to avoid duplicated history-recording logic.
func recordEntityHistory(ctx context.Context, repo EntityHistoryRecorder, entityType models.EntityType, entityID int64, fromStatus, toStatus string, force bool, opts EntityHistoryOpts) int64 {
	if repo == nil {
		return 0
	}
	history := newEntityHistory(entityType, entityID, fromStatus, toStatus, force, opts)
	if err := repo.Create(ctx, history); err != nil {
		slog.Warn("failed to record entity history", "entity_type", entityType, "error", err)
		return 0
	}
	return history.ID
}

func newEntityHistory(entityType models.EntityType, entityID int64, fromStatus, toStatus string, force bool, opts EntityHistoryOpts) *models.EntityHistory {
	history := &models.EntityHistory{
		EntityType: entityType,
		EntityID:   entityID,
		ToStatus:   toStatus,
		Forced:     force,
		ChangedAt:  time.Now(),
	}
	if fromStatus != "" {
		history.FromStatus = &fromStatus
	}
	if opts.Agent != "" {
		history.ChangedBy = &opts.Agent
	}
	if opts.Reason != "" {
		if opts.UseAsRejection {
			history.RejectionReason = &opts.Reason
		} else {
			history.Notes = &opts.Reason
		}
	}
	return history
}

// RejectionNoteCreator creates rejection notes during backward/forced transitions.
// Satisfied directly by *repository.EntityNoteRepository — no adapter needed.
type RejectionNoteCreator interface {
	CreateRejectionNote(ctx context.Context, entityType models.EntityType, entityID int64,
		historyID int64, fromStatus, toStatus, reason, rejectedBy string, documentPath *string) (*models.EntityNote, error)
}

// RejectionNoteTxCreator creates a rejection note inside a caller-owned
// transition transaction.
type RejectionNoteTxCreator interface {
	CreateRejectionNoteWithTx(ctx context.Context, tx *sql.Tx, entityType models.EntityType, entityID int64,
		historyID int64, fromStatus, toStatus, reason, rejectedBy string, documentPath *string) (*models.EntityNote, error)
}

// TransitionFeatures controls which optional steps of the TransitionStatus
// algorithm are active for a given entity type.
type TransitionFeatures struct {
	// DetectBackward enables backward transition detection and reason requirement.
	// Set to true for Epic, Feature, Task.
	// Set to false for Bug, ChangeCard.
	DetectBackward bool

	// CreateRejectionNotes enables rejection note creation during backward/forced
	// transitions. When true and EntityService.noteRepo is set, notes are created
	// directly by EntityService.TransitionStatus. No post-hook needed.
	CreateRejectionNotes bool

	// ResolveOrchestratorAction enables orchestrator action resolution.
	// Set to true for all entity types.
	ResolveOrchestratorAction bool
}

// DefaultTransitionFeatures returns the full feature set used by Epic, Feature, and Task.
func DefaultTransitionFeatures() TransitionFeatures {
	return TransitionFeatures{
		DetectBackward:            true,
		CreateRejectionNotes:      true,
		ResolveOrchestratorAction: true,
	}
}

// SimpleTransitionFeatures returns the reduced feature set used by Bug and ChangeCard.
func SimpleTransitionFeatures() TransitionFeatures {
	return TransitionFeatures{
		DetectBackward:            false,
		CreateRejectionNotes:      false,
		ResolveOrchestratorAction: true,
	}
}

// ResolveActionFn is a callback that generates a PopulatedAction for a given
// entity and target status. Entity-specific services provide this to include
// their enrichment data, document repos, and relationship repos in the
// placeholder generation.
type ResolveActionFn func(entity models.Entity, status string) *config.PopulatedAction

// EntityService provides shared status transition logic for all entity types.
// Entity-specific services compose this and delegate shared steps to it.
type EntityService struct {
	workflowSvc           *workflow.Service
	reworkQuestionBlocker ReviewReworkQuestionBlocker
	noteRepo              RejectionNoteCreator  // optional, for rejection notes during transitions
	historyRepo           EntityHistoryRecorder // optional, for history recording during transitions
	advanceGuardRepo      AdvanceGuardRecorder  // optional, for replay protection during guarded advances
	advanceGuardCfg       config.AdvanceGuardConfig
}

// NewEntityService creates an EntityService with the workflow service dependency.
// The provided workflow service should be the root (unscoped) service.
// Use ForLevel() to create level-scoped instances for specific entity types.
func NewEntityService(workflowSvc *workflow.Service) *EntityService {
	requireNonNil(workflowSvc, "EntityService requires a non-nil workflow.Service")
	return &EntityService{
		workflowSvc: workflowSvc,
	}
}

// ForLevel returns a new EntityService scoped to the specified workflow level.
// This is used by entity-specific services to get correct status flows for their entity type.
// Level constants: workflow.LevelEpic, workflow.LevelFeature, workflow.LevelTask.
func (s *EntityService) ForLevel(level string) *EntityService {
	return &EntityService{
		workflowSvc:           s.workflowSvc.ForLevel(level),
		reworkQuestionBlocker: s.reworkQuestionBlocker,
		noteRepo:              s.noteRepo,
		historyRepo:           s.historyRepo,
		advanceGuardRepo:      s.advanceGuardRepo,
		advanceGuardCfg:       s.advanceGuardCfg,
	}
}

// SetReviewReworkQuestionBlocker wires the fail-closed transaction-bound
// Question gate used only by structured review rework.
func (s *EntityService) SetReviewReworkQuestionBlocker(blocker ReviewReworkQuestionBlocker) {
	s.reworkQuestionBlocker = blocker
}

// SetNoteRepo sets the rejection note repository. Optional — degrades gracefully.
// The *repository.EntityNoteRepository satisfies RejectionNoteCreator directly.
func (s *EntityService) SetNoteRepo(noteRepo RejectionNoteCreator) {
	s.noteRepo = noteRepo
}

// SetHistoryRepo sets the entity history recorder. Optional — degrades gracefully.
// The *repository.EntityHistoryRepository satisfies EntityHistoryRecorder directly.
func (s *EntityService) SetHistoryRepo(repo EntityHistoryRecorder) {
	s.historyRepo = repo
}

// SetAdvanceGuard wires the optional replay-protection repository and config.
func (s *EntityService) SetAdvanceGuard(cfg config.AdvanceGuardConfig, repo AdvanceGuardRecorder) {
	s.advanceGuardCfg = cfg
	s.advanceGuardRepo = repo
}

// ValidateAndNormalize validates a transition and normalizes the target status.
// If force is true, validation is skipped and the target is returned unchanged.
// Returns the (possibly normalized) target status and any validation error.
func (s *EntityService) ValidateAndNormalize(currentStatus, targetStatus string, force bool) (string, error) {
	if !force {
		if err := s.workflowSvc.ValidateTransition(currentStatus, targetStatus); err != nil {
			return "", err
		}
		targetStatus = s.workflowSvc.NormalizeStatus(targetStatus)
	}
	return targetStatus, nil
}

// DetectBackward checks if a transition is backward and enforces reason requirements.
// Returns isBackward flag and any error (BackwardReasonError if reason missing).
// If force is true and IsBackwardTransition errors, isBackward is set to false (graceful).
func (s *EntityService) DetectBackward(currentStatus, targetStatus string, force bool, reason string) (bool, error) {
	isBackward, err := s.workflowSvc.IsBackwardTransition(currentStatus, targetStatus)
	if err != nil {
		if !force {
			return false, fmt.Errorf("could not determine transition direction: %w", err)
		}
		return false, nil
	}
	return s.enforceBackwardReason(currentStatus, targetStatus, force, reason, isBackward)
}

func (s *EntityService) enforceBackwardReason(currentStatus, targetStatus string, force bool, reason string, isBackward bool) (bool, error) {
	if isBackward && !force {
		wf := s.workflowSvc.GetWorkflow()
		requireReason := wf == nil || wf.RequireRejectionReason
		if requireReason && reason == "" {
			return true, &BackwardReasonError{FromStatus: currentStatus, ToStatus: targetStatus}
		}
	}
	return isBackward, nil
}

// GetWorkflowService returns the underlying workflow service.
// Used by entity-specific services that need direct access for
// ValidateStatus, IsTerminalStatus, GetTransitionInfo, etc.
func (s *EntityService) GetWorkflowService() *workflow.Service {
	return s.workflowSvc
}

// ResolveActionForStatus resolves the orchestrator action for a target status.
// Uses the provided placeholders map to populate the action instruction template.
// Returns nil gracefully for nil workflow, missing metadata, or nil OrchestratorAction.
func (s *EntityService) ResolveActionForStatus(status string, placeholders map[string]string) *config.PopulatedAction {
	wf := s.workflowSvc.GetWorkflow()
	if wf == nil || wf.StatusMetadata == nil {
		return nil
	}
	meta, exists := wf.StatusMetadata[status]
	if !exists || meta.OrchestratorAction == nil {
		return nil
	}
	return meta.OrchestratorAction.ToPopulatedAction(placeholders)
}

// GetNextStatus returns available status transitions for an entity.
// The resolveActionFn callback generates entity-specific orchestrator actions
// per transition target.
func (s *EntityService) GetNextStatus(
	ctx context.Context,
	repo EntityRepository,
	entityType models.EntityType,
	key string,
	resolveActionFn ResolveActionFn,
) (*NextStatusInfo, error) {
	entity, err := repo.GetByKey(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("failed to get %s: %w", entityType, err)
	}
	if entity == nil {
		return nil, fmt.Errorf("%s not found: %s", entityType, key)
	}

	// Resolve on read (route-based-workflow.md §5): an entity still parked
	// under a pre-migration status name (e.g. a bug at "reported") reports and
	// looks up transitions using its step's canonical name ("draft").
	currentStatus := s.workflowSvc.NormalizeStatus(entity.GetStatus())
	transitions := s.workflowSvc.GetTransitionInfo(currentStatus)
	currentMeta := s.workflowSvc.GetStatusMetadata(currentStatus)

	wrapped := make([]TransitionInfoWithAction, 0, len(transitions))
	for _, t := range transitions {
		var action *config.PopulatedAction
		if resolveActionFn != nil {
			action = resolveActionFn(entity, t.TargetStatus)
		}
		wrapped = append(wrapped, TransitionInfoWithAction{
			TransitionInfo:     t,
			OrchestratorAction: action,
		})
	}

	canonicalKey := key
	if k := strings.TrimSpace(entity.GetKey()); k != "" {
		canonicalKey = k
	}

	return &NextStatusInfo{
		EntityType:           entityType,
		EntityKey:            canonicalKey,
		CurrentStatus:        currentStatus,
		CurrentPhase:         currentMeta.Phase,
		AvailableTransitions: wrapped,
		IsTerminal:           s.workflowSvc.IsTerminalStatus(currentStatus),
		Outcomes:             s.workflowSvc.GetOutcomes(currentStatus),
		ResultContract:       s.workflowSvc.GetResultContract(currentStatus),
		OutcomeRoles:         s.workflowSvc.GetOutcomeRoles(currentStatus),
	}, nil
}

// GetNextStatusForEntity is like GetNextStatus but accepts a pre-fetched entity,
// avoiding a redundant DB lookup when the caller already has the entity.
func (s *EntityService) GetNextStatusForEntity(
	entityType models.EntityType,
	key string,
	entity models.Entity,
	resolveActionFn ResolveActionFn,
) *NextStatusInfo {
	// Resolve on read — see GetNextStatus.
	currentStatus := s.workflowSvc.NormalizeStatus(entity.GetStatus())
	transitions := s.workflowSvc.GetTransitionInfo(currentStatus)
	currentMeta := s.workflowSvc.GetStatusMetadata(currentStatus)

	wrapped := make([]TransitionInfoWithAction, 0, len(transitions))
	for _, t := range transitions {
		var action *config.PopulatedAction
		if resolveActionFn != nil {
			action = resolveActionFn(entity, t.TargetStatus)
		}
		wrapped = append(wrapped, TransitionInfoWithAction{
			TransitionInfo:     t,
			OrchestratorAction: action,
		})
	}

	canonicalKey := key
	if k := strings.TrimSpace(entity.GetKey()); k != "" {
		canonicalKey = k
	}

	return &NextStatusInfo{
		EntityType:           entityType,
		EntityKey:            canonicalKey,
		CurrentStatus:        currentStatus,
		CurrentPhase:         currentMeta.Phase,
		AvailableTransitions: wrapped,
		IsTerminal:           s.workflowSvc.IsTerminalStatus(currentStatus),
		Outcomes:             s.workflowSvc.GetOutcomes(currentStatus),
		ResultContract:       s.workflowSvc.GetResultContract(currentStatus),
		OutcomeRoles:         s.workflowSvc.GetOutcomeRoles(currentStatus),
	}
}
