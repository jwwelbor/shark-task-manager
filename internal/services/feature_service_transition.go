package services

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

// TransitionStatusWithTx validates and performs a feature status transition
// inside caller-owned tx without touching *sql.DB directly, returning post-commit
// callbacks for FTS5 indexing and post-hooks.
func (s *FeatureService) TransitionStatusWithTx(ctx context.Context, tx *sql.Tx, featureKey string, targetStatus string, opts TransitionOptions) (*TransitionResult, []func(), error) {
	if tx == nil {
		return nil, nil, fmt.Errorf("transition feature %s: transaction is required", featureKey)
	}
	return s.transitionFeatureWithTx(ctx, tx, featureKey, targetStatus, opts, nil)
}

// TransitionReviewReworkWithTx applies one configured feature rework route inside
// caller-owned tx, returning post-commit callbacks.
func (s *FeatureService) TransitionReviewReworkWithTx(ctx context.Context, tx *sql.Tx, featureKey, outcomeKey, targetAssertion, reason, agent string, parent ParentLeaseAuthority, verifier ParentLeaseTxVerifier) (*TransitionResult, []func(), error) {
	if tx == nil {
		return nil, nil, fmt.Errorf("review rework transition feature %s: transaction is required", featureKey)
	}
	return s.transitionFeatureWithTx(ctx, tx, featureKey, targetAssertion, TransitionOptions{
		Reason:  reason,
		Agent:   agent,
		Outcome: outcomeKey,
	}, &reviewReworkTransitionRequest{outcomeKey: outcomeKey, parent: parent, leaseVerifier: verifier})
}

func (s *FeatureService) transitionFeatureWithTx(ctx context.Context, tx *sql.Tx, featureKey, targetStatus string, opts TransitionOptions, rework *reviewReworkTransitionRequest) (*TransitionResult, []func(), error) {
	features := DefaultTransitionFeatures()
	features.ResolveOrchestratorAction = false
	repo := s.featureTxEntityRepo(tx)

	result, err := s.runFeatureTransitionTx(ctx, tx, repo, featureKey, targetStatus, opts, features, rework)
	if err != nil {
		return nil, nil, err
	}
	if err := s.maintainFeatureAggregatesTx(ctx, tx, repo, featureKey, result); err != nil {
		return nil, nil, err
	}
	postCommit := []func(){
		func() {
			s.applyFeatureTransitionPostHooks(ctx, featureKey, result)
			_ = indexEntityIfConfigured(ctx, s.searchIndexer, models.EntityTypeFeature, result.EntityID)
		},
	}
	return result, postCommit, nil
}

func (s *FeatureService) featureTxEntityRepo(tx *sql.Tx) EntityRepository {
	txRepo, ok := s.repo.(featureAggregateTxRepository)
	if !ok {
		return wrapEntityRepoWithTx(s.entityRepo, tx)
	}
	trepo := s.featureTransactionRepository(txRepo, tx)
	if tx != nil {
		txReader, ok := txRepo.(featureTxReader)
		if !ok {
			txErr := fmt.Errorf("feature repository %T does not support transactional reads", s.repo)
			trepo.getByKey = func(context.Context, string) (models.Entity, error) { return nil, txErr }
			trepo.getByID = func(context.Context, int64) (models.Entity, error) { return nil, txErr }
			return trepo
		}
		trepo.getByKey = func(ctx context.Context, key string) (models.Entity, error) {
			return txReader.GetByKeyTx(ctx, tx, key)
		}
		trepo.getByID = func(ctx context.Context, id int64) (models.Entity, error) {
			return txReader.GetByIDTx(ctx, tx, id)
		}
	}
	return trepo
}

func (s *FeatureService) runFeatureTransitionTx(ctx context.Context, tx *sql.Tx, repo EntityRepository, featureKey, targetStatus string, opts TransitionOptions, features TransitionFeatures, rework *reviewReworkTransitionRequest) (*TransitionResult, error) {
	if rework != nil {
		return s.entitySvc.TransitionReviewReworkWithTx(ctx, tx, repo,
			models.EntityTypeFeature, featureKey, rework.outcomeKey, targetStatus, opts,
			features, nil, rework.parent, rework.leaseVerifier)
	}
	return s.entitySvc.TransitionStatusWithTx(ctx, tx, repo, models.EntityTypeFeature, featureKey, targetStatus, opts,
		features, nil)
}

func (s *FeatureService) maintainFeatureAggregatesTx(ctx context.Context, tx *sql.Tx, repo EntityRepository, featureKey string, result *TransitionResult) error {
	if s.aggregateCoordinator == nil || !result.Transitioned {
		return nil
	}
	feature, err := s.loadFeatureInTx(ctx, tx, repo, featureKey, result.EntityID)
	if err != nil {
		return fmt.Errorf("failed to load feature %s for aggregate maintenance: %w", featureKey, err)
	}
	return s.refreshFeatureEpicAggregateTx(ctx, tx, feature.EpicID, featureKey, result)
}

func (s *FeatureService) refreshFeatureEpicAggregateTx(ctx context.Context, tx *sql.Tx, epicID int64, featureKey string, result *TransitionResult) error {
	triggerKind := "transition"
	featureWf := s.entitySvc.GetWorkflowService().ForLevel(workflow.LevelFeature)
	if featureWf.IsTerminalStatus(result.FromStatus) && !featureWf.IsTerminalStatus(result.ToStatus) {
		triggerKind = "regression"
	}
	if err := s.aggregateCoordinator.RefreshEpicStatus(ctx, tx, epicID, cascadeTrigger{
		triggerKey: featureKey, triggerKind: triggerKind, triggerType: models.EntityTypeFeature, startLeg: cascadeLegEpic,
	}); err != nil {
		return fmt.Errorf("failed to maintain feature aggregates: %w", err)
	}
	return nil
}

type featureTxReader interface {
	GetByKeyTx(ctx context.Context, tx *sql.Tx, key string) (*models.Feature, error)
	GetByIDTx(ctx context.Context, tx *sql.Tx, id int64) (*models.Feature, error)
}

func (s *FeatureService) loadFeatureInTx(ctx context.Context, tx *sql.Tx, repo EntityRepository, key string, id int64) (*models.Feature, error) {
	if txReader, ok := s.repo.(featureTxReader); ok {
		return txReader.GetByIDTx(ctx, tx, id)
	}
	if tx != nil {
		if _, isAggTx := s.repo.(featureAggregateTxRepository); isAggTx {
			return nil, fmt.Errorf("feature repository %T does not support transactional reads", s.repo)
		}
	}
	entity, err := repo.GetByKey(ctx, key)
	if err != nil {
		return nil, err
	}
	f, ok := entity.(*models.Feature)
	if !ok {
		return nil, fmt.Errorf("expected *models.Feature, got %T", entity)
	}
	return f, nil
}

// TransitionReviewRework applies one configured child rework route while the
// parent lease and feature status/history/aggregate writes share a DB
// transaction. targetAssertion is GateResult v1's required target_status.
func (s *FeatureService) TransitionReviewRework(ctx context.Context, featureKey, outcomeKey, targetAssertion, reason, agent string, parent ParentLeaseAuthority, verifier ParentLeaseTxVerifier) (*TransitionResult, error) {
	return s.transitionStatus(ctx, featureKey, targetAssertion, TransitionOptions{
		Reason:  reason,
		Agent:   agent,
		Outcome: outcomeKey,
	}, &reviewReworkTransitionRequest{outcomeKey: outcomeKey, parent: parent, leaseVerifier: verifier})
}

func (s *FeatureService) transitionStatus(ctx context.Context, featureKey string, targetStatus string, opts TransitionOptions, rework *reviewReworkTransitionRequest) (*TransitionResult, error) {
	ctx, span := s.getTracer().Start(ctx, "FeatureService.TransitionStatus",
		trace.WithAttributes(
			attribute.String("feature.key", featureKey),
			attribute.String("feature.target_status", targetStatus),
		),
	)
	defer span.End()

	var result *TransitionResult
	if s.aggregateCoordinator != nil {
		var err error
		result, err = s.transitionFeatureWithAggregates(ctx, featureKey, targetStatus, opts, rework)
		if err != nil {
			return nil, recordSpanError(span, err)
		}
	} else {
		if rework != nil {
			return nil, fmt.Errorf("review rework transition for feature %s requires aggregate transaction support", featureKey)
		}
		// Delegate shared logic to EntityService.
		var err error
		result, err = s.entitySvc.TransitionStatus(
			ctx, s.entityRepo, models.EntityTypeFeature, featureKey, targetStatus, opts,
			DefaultTransitionFeatures(), s.makeResolveActionFn(ctx),
		)
		if err != nil {
			return nil, recordSpanError(span, err)
		}
	}

	s.applyFeatureTransitionPostHooks(ctx, featureKey, result)
	if err := indexEntityIfConfigured(ctx, s.searchIndexer, models.EntityTypeFeature, result.EntityID); err != nil {
		return nil, recordSpanError(span, err)
	}

	return result, nil
}

func (s *FeatureService) applyFeatureTransitionPostHooks(ctx context.Context, featureKey string, result *TransitionResult) {
	// Post-hook: count child tasks
	if s.taskRepo != nil {
		tasks, listErr := s.taskRepo.ListByFeature(ctx, result.EntityID)
		if listErr == nil {
			result.ChildCount = len(tasks)
		}
	}

	// Cascade post-hook: reopen terminal epic when a feature regresses from
	// a terminal status to a non-terminal status (AC-02 / REQ-F-001).
	if s.aggregateCoordinator == nil && s.cascadeEnabled() {
		featureWf := s.entitySvc.GetWorkflowService().ForLevel(workflow.LevelFeature)
		if featureWf.IsTerminalStatus(result.FromStatus) && !featureWf.IsTerminalStatus(result.ToStatus) {
			cascadeParentReopens(ctx, s.cascadeDepsBundle(), cascadeTrigger{
				triggerKey:  featureKey,
				triggerKind: "regression",
				triggerType: models.EntityTypeFeature,
				startLeg:    cascadeLegEpic,
				featureID:   result.EntityID,
			})
		}
	}
}

func (s *FeatureService) transitionFeatureWithAggregates(ctx context.Context, featureKey, targetStatus string, opts TransitionOptions, rework *reviewReworkTransitionRequest) (*TransitionResult, error) {
	var result *TransitionResult
	featureForAggregate, err := s.repo.GetByKey(ctx, featureKey)
	if err != nil {
		return nil, fmt.Errorf("failed to get feature %s for aggregate transition: %w", featureKey, err)
	}
	if featureForAggregate == nil {
		return nil, fmt.Errorf("feature not found: %s", featureKey)
	}
	txRepo, ok := s.repo.(featureAggregateTxRepository)
	if !ok {
		return nil, fmt.Errorf("feature repository does not support aggregate transactions")
	}
	tx, err := txRepo.BeginTx(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to begin feature transition transaction: %w", err)
	}
	defer rollbackAfterAggregateMutation(tx)
	txEntityRepo := s.featureTxEntityRepo(tx)
	result, err = s.applyFeatureTransitionTx(ctx, tx, txEntityRepo, featureKey, targetStatus, opts, rework)
	if err != nil {
		return nil, err
	}
	if err := s.finishFeatureTransitionTx(ctx, tx, featureForAggregate, featureKey, result); err != nil {
		return nil, err
	}
	if result.Transitioned {
		if refreshed, getErr := s.repo.GetByKey(ctx, featureKey); getErr == nil && refreshed != nil {
			result.OrchestratorAction = s.makeResolveActionFn(ctx)(refreshed, result.ToStatus)
		}
	}
	return result, nil
}

func (s *FeatureService) featureTransactionRepository(txRepo featureAggregateTxRepository, tx *sql.Tx) *transactionalEntityRepo {
	return &transactionalEntityRepo{
		EntityRepository: s.entityRepo,
		updateStatus: func(ctx context.Context, id int64, status string) error {
			return txRepo.UpdateStatusTx(ctx, tx, id, status, nil, nil)
		},
		updateStatusIfCurrent: func(ctx context.Context, id int64, expected, status string) (bool, error) {
			return txRepo.UpdateStatusIfCurrentTx(ctx, tx, id, models.FeatureStatus(expected), models.FeatureStatus(status))
		},
	}
}

func (s *FeatureService) applyFeatureTransitionTx(ctx context.Context, tx *sql.Tx, txEntityRepo EntityRepository, featureKey, targetStatus string, opts TransitionOptions, rework *reviewReworkTransitionRequest) (*TransitionResult, error) {
	features := DefaultTransitionFeatures()
	features.ResolveOrchestratorAction = false
	if rework != nil {
		return s.entitySvc.TransitionReviewReworkWithTx(ctx, tx, txEntityRepo,
			models.EntityTypeFeature, featureKey, rework.outcomeKey, targetStatus, opts,
			features, nil, rework.parent, rework.leaseVerifier)
	}
	return s.entitySvc.TransitionStatusWithTx(ctx, tx, txEntityRepo, models.EntityTypeFeature, featureKey, targetStatus, opts,
		features, nil)
}

func (s *FeatureService) finishFeatureTransitionTx(ctx context.Context, tx *sql.Tx, featureForAggregate *models.Feature, featureKey string, result *TransitionResult) error {
	if result.Transitioned {
		if err := s.refreshFeatureEpicAggregateTx(ctx, tx, featureForAggregate.EpicID, featureKey, result); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit feature transition: %w", err)
	}
	return nil
}
