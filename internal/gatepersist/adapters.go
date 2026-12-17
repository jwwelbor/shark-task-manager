package gatepersist

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

// *services.NoteService already satisfies NoteWriter and NoteReader
// structurally (see interfaces.go) — no adapter needed for notes.
// *services.EntityHistoryService already satisfies HistoryReader
// structurally — no adapter needed for history.
// *services.ClaimService already satisfies LeaseReleaser structurally — no
// adapter needed for lease release.
//
// Transitioner and StatusValidator need a small amount of glue over
// *services.EntityService/*services.EntityRegistry and *workflow.Service
// respectively, because their existing methods take more parameters than
// this coordinator's narrow interfaces need (repo lookup, transition
// features, orchestrator-action resolution). Both adapters below are pure
// wiring: they add no business logic of their own, per "Keep persistence
// within the entity and note services" (REQ-F-002).

// WorkflowStatusValidator adapts a root *workflow.Service into
// StatusValidator by scoping to entityType's workflow level for each check.
// IsValidStatus alias-resolves (workflow.Service.IsValidStatus), so a
// pre-migration status name still counts as a defined status.
type WorkflowStatusValidator struct {
	workflowSvc *workflow.Service
}

// NewWorkflowStatusValidator constructs a WorkflowStatusValidator over the
// root (unscoped) workflow service.
func NewWorkflowStatusValidator(workflowSvc *workflow.Service) *WorkflowStatusValidator {
	if workflowSvc == nil {
		panic("gatepersist: NewWorkflowStatusValidator requires a non-nil workflow.Service")
	}
	return &WorkflowStatusValidator{workflowSvc: workflowSvc}
}

// IsValidStatus implements StatusValidator.
func (v *WorkflowStatusValidator) IsValidStatus(entityType models.EntityType, status string) bool {
	return v.workflowSvc.ForLevel(string(entityType)).IsValidStatus(status)
}

// NormalizeStatus resolves aliases using the same workflow as transition validation.
func (v *WorkflowStatusValidator) NormalizeStatus(entityType models.EntityType, status string) string {
	return v.workflowSvc.ForLevel(string(entityType)).NormalizeStatus(status)
}

// ResolveReworkOutcome implements ReworkRouteResolver.
func (v *WorkflowStatusValidator) ResolveReworkOutcome(entityType models.EntityType, fromStatus, outcomeKey string) (string, error) {
	return v.workflowSvc.ForLevel(string(entityType)).ResolveReworkOutcome(fromStatus, outcomeKey)
}

// StatusTxTransitioner is the transactional transition method every typed
// entity service exposes, returning post-commit callbacks (e.g. FTS5 indexing)
// so no *sql.DB work runs inside tx.
type StatusTxTransitioner interface {
	TransitionStatusWithTx(ctx context.Context, tx *sql.Tx, key, targetStatus string, opts services.TransitionOptions) (*services.TransitionResult, []func(), error)
}

// StatusTransitioner is the transition method every typed entity service
// (TaskService, FeatureService, EpicService, BugService, ChangeCardService,
// TechDebtService, QuestionService, SprintService) exposes.
type StatusTransitioner interface {
	TransitionStatus(ctx context.Context, key, targetStatus string, opts services.TransitionOptions) (*services.TransitionResult, error)
}

// TypedTransitionerResolver returns the typed service that owns entityType, or
// nil when the type has none (e.g. ideas).
type TypedTransitionerResolver func(entityType models.EntityType) StatusTransitioner

// EntityServiceTransitioner applies the coordinator's transitions. When a
// TypedTransitionerResolver is set (SetTypedTransitioners), every entity type
// with a typed service transitions through it, so that service's hooks run:
// task dependent auto-unblock and aggregate rollups, feature/epic rollups and
// reopen cascades, the Question target guard, and search indexing. Types
// without a typed service, and instances built without a resolver, fall back
// to the raw *services.EntityService with services.SimpleTransitionFeatures().
// Either way SuppressRejectionNote is set, because this coordinator writes its
// own bounded notes and encodes its own machine-readable kickback token in the
// transition reason — a second, differently-shaped rejection note would
// duplicate that record under a different identity.
type EntityServiceTransitioner struct {
	entitySvc   *services.EntityService
	registry    *services.EntityRegistry
	workflowSvc *workflow.Service
	taskSvc     *services.TaskService
	featureSvc  *services.FeatureService
	leaseCheck  services.ParentLeaseTxVerifier
	typed       TypedTransitionerResolver
}

// NewEntityServiceTransitioner constructs an EntityServiceTransitioner.
func NewEntityServiceTransitioner(entitySvc *services.EntityService, registry *services.EntityRegistry, workflowSvc *workflow.Service) *EntityServiceTransitioner {
	if entitySvc == nil {
		panic("gatepersist: NewEntityServiceTransitioner requires a non-nil EntityService")
	}
	if registry == nil {
		panic("gatepersist: NewEntityServiceTransitioner requires a non-nil EntityRegistry")
	}
	if workflowSvc == nil {
		panic("gatepersist: NewEntityServiceTransitioner requires a non-nil workflow.Service")
	}
	return &EntityServiceTransitioner{entitySvc: entitySvc, registry: registry, workflowSvc: workflowSvc}
}

// SetTypedTransitioners routes Transition through the typed entity services
// resolve returns instead of the raw EntityService.
func (t *EntityServiceTransitioner) SetTypedTransitioners(resolve TypedTransitionerResolver) {
	t.typed = resolve
}

// SetReviewReworkDependencies enables transaction-bound child kickbacks. The
// current built-in review prompts target tasks from features and features from
// epics, so those are the two typed transaction paths required here.
func (t *EntityServiceTransitioner) SetReviewReworkDependencies(taskSvc *services.TaskService, featureSvc *services.FeatureService, leaseCheck services.ParentLeaseTxVerifier, questionBlocker services.ReviewReworkQuestionBlocker) {
	if taskSvc == nil || featureSvc == nil || leaseCheck == nil || questionBlocker == nil {
		panic("gatepersist: review rework dependencies require task, feature, lease, and transaction-bound Question services")
	}
	taskSvc.SetReviewReworkQuestionBlocker(questionBlocker)
	featureSvc.SetReviewReworkQuestionBlocker(questionBlocker)
	t.taskSvc = taskSvc
	t.featureSvc = featureSvc
	t.leaseCheck = leaseCheck
}

// SupportsReviewReworkTarget implements RoutedReworkTransitioner.
func (t *EntityServiceTransitioner) SupportsReviewReworkTarget(entityType models.EntityType) bool {
	return t.leaseCheck != nil && ((entityType == models.EntityTypeTask && t.taskSvc != nil) || (entityType == models.EntityTypeFeature && t.featureSvc != nil))
}

// TransitionReviewRework implements RoutedReworkTransitioner. It deliberately
// dispatches only to the task and feature services that own the supported
// child transaction and aggregate-maintenance paths.
func (t *EntityServiceTransitioner) TransitionReviewRework(ctx context.Context, entityType models.EntityType, entityKey, outcomeKey, targetAssertion, reason, agent string, parent services.ParentLeaseAuthority) (string, bool, error) {
	var result *services.TransitionResult
	var err error
	switch entityType {
	case models.EntityTypeTask:
		if t.taskSvc == nil || t.leaseCheck == nil {
			return "", false, fmt.Errorf("gatepersist: task review rework dependencies are not configured")
		}
		result, err = t.taskSvc.TransitionReviewRework(ctx, entityKey, outcomeKey, targetAssertion, reason, agent, parent, t.leaseCheck)
	case models.EntityTypeFeature:
		if t.featureSvc == nil || t.leaseCheck == nil {
			return "", false, fmt.Errorf("gatepersist: feature review rework dependencies are not configured")
		}
		result, err = t.featureSvc.TransitionReviewRework(ctx, entityKey, outcomeKey, targetAssertion, reason, agent, parent, t.leaseCheck)
	default:
		return "", false, fmt.Errorf("gatepersist: review rework is not supported for %s targets", entityType)
	}
	if err != nil {
		return "", false, err
	}
	return result.FromStatus, result.Transitioned, nil
}

// TransitionReviewReworkWithTx implements RoutedReworkTxTransitioner inside tx.
func (t *EntityServiceTransitioner) TransitionReviewReworkWithTx(ctx context.Context, tx *sql.Tx, entityType models.EntityType, entityKey, outcomeKey, targetAssertion, reason, agent string, parent services.ParentLeaseAuthority) (string, bool, []func(), error) {
	if tx == nil {
		return "", false, nil, fmt.Errorf("gatepersist: transaction is required for review rework")
	}
	var result *services.TransitionResult
	var postCommit []func()
	var err error
	switch entityType {
	case models.EntityTypeTask:
		if t.taskSvc == nil || t.leaseCheck == nil {
			return "", false, nil, fmt.Errorf("gatepersist: task review rework dependencies are not configured")
		}
		result, postCommit, err = t.taskSvc.TransitionReviewReworkWithTx(ctx, tx, entityKey, outcomeKey, targetAssertion, reason, agent, parent, t.leaseCheck)
	case models.EntityTypeFeature:
		if t.featureSvc == nil || t.leaseCheck == nil {
			return "", false, nil, fmt.Errorf("gatepersist: feature review rework dependencies are not configured")
		}
		result, postCommit, err = t.featureSvc.TransitionReviewReworkWithTx(ctx, tx, entityKey, outcomeKey, targetAssertion, reason, agent, parent, t.leaseCheck)
	default:
		return "", false, nil, fmt.Errorf("gatepersist: review rework is not supported for %s targets", entityType)
	}
	if err != nil {
		return "", false, nil, err
	}
	return result.FromStatus, result.Transitioned, postCommit, nil
}

// CurrentStatus implements StatusReader, reusing the same registry lookup
// Transition uses. EntityServiceTransitioner therefore satisfies both
// Transitioner and StatusReader, so callers can wire one instance to both
// Coordinator fields.
//
// The raw stored status is alias-resolved to its canonical step name
// (route-based-workflow.md §5 "resolve on read") before returning, mirroring
// EntityService.GetNextStatus's own NormalizeStatus call. Coordinator's
// pre-transition and already-transitioned verification branches compare
// this value against Request.SourceStatus/TargetStatus, which callers
// always populate from NextStatusInfo.CurrentStatus — itself already
// alias-resolved. Without this, an entity still parked under a
// pre-migration alias (e.g. "ready_for_qa" for the "qa" step) would compare
// its raw alias against the canonical name and fail closed on an
// otherwise-healthy entity.
func (t *EntityServiceTransitioner) CurrentStatus(ctx context.Context, entityType models.EntityType, entityKey string) (string, error) {
	repo, err := t.registry.GetRepository(entityType)
	if err != nil {
		return "", fmt.Errorf("gatepersist: resolve repository for %s: %w", entityType, err)
	}
	entity, err := repo.GetByKey(ctx, entityKey)
	if err != nil {
		return "", fmt.Errorf("gatepersist: get %s %s: %w", entityType, entityKey, err)
	}
	return t.workflowSvc.ForLevel(string(entityType)).NormalizeStatus(entity.GetStatus()), nil
}

// CurrentStatusWithTx implements StatusTxReader inside tx.
func (t *EntityServiceTransitioner) CurrentStatusWithTx(ctx context.Context, tx *sql.Tx, entityType models.EntityType, entityKey string) (string, error) {
	if tx == nil {
		return "", fmt.Errorf("gatepersist: transaction is required")
	}
	repo, err := t.registry.GetRepository(entityType)
	if err != nil {
		return "", fmt.Errorf("gatepersist: resolve repository for %s: %w", entityType, err)
	}
	if txRepo, ok := repo.(services.EntityTxRepository); ok {
		entity, err := txRepo.GetByKeyTx(ctx, tx, entityKey)
		if err != nil {
			return "", fmt.Errorf("gatepersist: get %s %s: %w", entityType, entityKey, err)
		}
		return t.workflowSvc.ForLevel(string(entityType)).NormalizeStatus(entity.GetStatus()), nil
	}
	return "", fmt.Errorf("gatepersist: %s repository does not support transactions", entityType)
}

// ResolveEntityID implements IdentityResolver, reusing the same registry
// lookup CurrentStatus/Transition use. Returning the resolved entity's raw
// database ID (rather than its key) makes this the authoritative "same
// entity" check: GetByKey's alias/suffix-match resolution (e.g.
// FeatureRepository's bare "F05" suffix match) determines the ID, not any
// syntactic property of entityKey itself.
func (t *EntityServiceTransitioner) ResolveEntityID(ctx context.Context, entityType models.EntityType, entityKey string) (int64, error) {
	repo, err := t.registry.GetRepository(entityType)
	if err != nil {
		return 0, fmt.Errorf("gatepersist: resolve repository for %s: %w", entityType, err)
	}
	entity, err := repo.GetByKey(ctx, entityKey)
	if err != nil {
		return 0, fmt.Errorf("gatepersist: get %s %s: %w", entityType, entityKey, err)
	}
	return entity.GetID(), nil
}

// ResolveEntityIDWithTx implements IdentityTxResolver inside tx.
func (t *EntityServiceTransitioner) ResolveEntityIDWithTx(ctx context.Context, tx *sql.Tx, entityType models.EntityType, entityKey string) (int64, error) {
	if tx == nil {
		return 0, fmt.Errorf("gatepersist: transaction is required")
	}
	repo, err := t.registry.GetRepository(entityType)
	if err != nil {
		return 0, fmt.Errorf("gatepersist: resolve repository for %s: %w", entityType, err)
	}
	if txRepo, ok := repo.(services.EntityTxRepository); ok {
		entity, err := txRepo.GetByKeyTx(ctx, tx, entityKey)
		if err != nil {
			return 0, fmt.Errorf("gatepersist: get %s %s: %w", entityType, entityKey, err)
		}
		return entity.GetID(), nil
	}
	return 0, fmt.Errorf("gatepersist: %s repository does not support transactions", entityType)
}

// Transition implements Transitioner. guard's SessionID/FromStatus/Outcome
// are wired into services.TransitionOptions alongside GuardAdvance: true, so
// EntityService's advance_guard replay/CAS protection engages for this
// coordinator's parent-owned transitions whenever advance_guard.enabled is
// configured — mirroring internal/runner/controller.go's
// guardedTransitionOptions pattern for the runner's own dispatch-loop
// transitions. EntityService ANDs GuardAdvance with the configured
// advance_guard.enabled flag itself (shouldUseAdvanceGuard), so passing it
// unconditionally is safe for legacy/unguarded deployments.
//
// Review kickbacks use TransitionReviewRework, which resolves an explicit
// rework_outcomes route and verifies parent authority in the child transaction.
// This ordinary transition path cannot reopen a terminal target.
func (t *EntityServiceTransitioner) Transition(ctx context.Context, entityType models.EntityType, entityKey, targetStatus, reason, agent string, guard TransitionGuard) (string, bool, error) {
	opts := transitionOptionsForGuard(reason, agent, guard)
	result, err := t.applyTransition(ctx, entityType, entityKey, targetStatus, opts)
	if err != nil {
		return "", false, err
	}
	return result.FromStatus, result.Transitioned, nil
}

// TransitionWithTx implements TransitionerTx inside tx, enforcing unconditional
// CAS via ExpectedSource and returning post-commit callbacks.
func (t *EntityServiceTransitioner) TransitionWithTx(ctx context.Context, tx *sql.Tx, entityType models.EntityType, entityKey, targetStatus, reason, agent string, guard TransitionGuard) (string, bool, []func(), error) {
	if tx == nil {
		return "", false, nil, fmt.Errorf("gatepersist: transaction is required")
	}
	opts := transitionOptionsForGuard(reason, agent, guard)
	result, postCommit, err := t.applyTransitionWithTx(ctx, tx, entityType, entityKey, targetStatus, opts)
	if err != nil {
		return "", false, nil, err
	}
	return result.FromStatus, result.Transitioned, postCommit, nil
}

func transitionOptionsForGuard(reason, agent string, guard TransitionGuard) services.TransitionOptions {
	return services.TransitionOptions{
		GateAdmissionVerified: guard.AdmissionVerified,
		Reason:                reason,
		Agent:                 agent,
		SessionID:             guard.SessionID,
		FromStatus:            guard.FromStatus,
		ExpectedSource:        guard.FromStatus,
		Outcome:               guard.Outcome,
		GuardAdvance:          true,
		ResearchRoot:          guard.ResearchRoot,
		VerifyResearchSource:  true,
		SuppressRejectionNote: true,
	}
}

// applyTransition dispatches to the entity's typed service when one is
// resolvable and to the raw EntityService otherwise.
func (t *EntityServiceTransitioner) applyTransition(ctx context.Context, entityType models.EntityType, entityKey, targetStatus string, opts services.TransitionOptions) (*services.TransitionResult, error) {
	if t.typed != nil {
		if svc := t.typed(entityType); svc != nil {
			return svc.TransitionStatus(ctx, entityKey, targetStatus, opts)
		}
	}
	repo, err := t.registry.GetRepository(entityType)
	if err != nil {
		return nil, fmt.Errorf("gatepersist: resolve repository for %s: %w", entityType, err)
	}
	return t.entitySvc.ForLevel(string(entityType)).TransitionStatus(ctx, repo, entityType, entityKey, targetStatus, opts, services.SimpleTransitionFeatures(), nil)
}

func (t *EntityServiceTransitioner) applyTransitionWithTx(ctx context.Context, tx *sql.Tx, entityType models.EntityType, entityKey, targetStatus string, opts services.TransitionOptions) (*services.TransitionResult, []func(), error) {
	if t.typed != nil {
		if svc := t.typed(entityType); svc != nil {
			txSvc, ok := svc.(StatusTxTransitioner)
			if !ok {
				return nil, nil, fmt.Errorf("gatepersist: %s service %T does not support transactions", entityType, svc)
			}
			return txSvc.TransitionStatusWithTx(ctx, tx, entityKey, targetStatus, opts)
		}
	}
	repo, err := t.registry.GetRepository(entityType)
	if err != nil {
		return nil, nil, fmt.Errorf("gatepersist: resolve repository for %s: %w", entityType, err)
	}
	features := services.SimpleTransitionFeatures()
	features.ResolveOrchestratorAction = false
	result, err := t.entitySvc.ForLevel(string(entityType)).TransitionStatusWithTx(ctx, tx, repo, entityType, entityKey, targetStatus, opts, features, nil)
	if err != nil {
		return nil, nil, err
	}
	return result, nil, nil
}
