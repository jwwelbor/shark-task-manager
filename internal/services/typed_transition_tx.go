package services

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/models"
)

func txFeaturesNoResolve(base TransitionFeatures) TransitionFeatures {
	base.ResolveOrchestratorAction = false
	return base
}

// TransitionStatusWithTx validates and performs an epic status transition
// inside caller-owned tx without touching *sql.DB, returning post-commit
// callbacks for base_commit stamping, child count, and FTS5 indexing.
func (s *EpicService) TransitionStatusWithTx(ctx context.Context, tx *sql.Tx, epicKey string, targetStatus string, opts TransitionOptions) (*TransitionResult, []func(), error) {
	if tx == nil {
		return nil, nil, fmt.Errorf("transition epic %s: transaction is required", epicKey)
	}
	result, err := s.entitySvc.TransitionStatusWithTx(
		ctx, tx, s.entityRepo, models.EntityTypeEpic, epicKey, targetStatus, opts,
		txFeaturesNoResolve(DefaultTransitionFeatures()), nil,
	)
	if err != nil {
		return nil, nil, err
	}
	postCommit := []func(){
		func() {
			s.stampBaseCommitIfActive(ctx, result)
			if s.featureRepo != nil {
				if features, listErr := s.featureRepo.ListByEpic(ctx, result.EntityID); listErr == nil {
					result.ChildCount = len(features)
				}
			}
			_ = indexEntityIfConfigured(ctx, s.searchIndexer, models.EntityTypeEpic, result.EntityID)
		},
	}
	return result, postCommit, nil
}

// TransitionStatusWithTx validates and performs a bug status transition inside
// caller-owned tx without touching *sql.DB, returning post-commit FTS5 callbacks.
func (s *BugService) TransitionStatusWithTx(ctx context.Context, tx *sql.Tx, key string, targetStatus string, opts TransitionOptions) (*TransitionResult, []func(), error) {
	if tx == nil {
		return nil, nil, fmt.Errorf("transition bug %s: transaction is required", key)
	}
	result, err := s.entitySvc.TransitionStatusWithTx(
		ctx, tx, s.entityRepo, models.EntityTypeBug, key, targetStatus, opts,
		txFeaturesNoResolve(SimpleTransitionFeatures()), nil,
	)
	if err != nil {
		return nil, nil, err
	}
	postCommit := []func(){
		func() {
			_ = indexEntityIfConfigured(ctx, s.searchIndexer, models.EntityTypeBug, result.EntityID)
		},
	}
	return result, postCommit, nil
}

// TransitionStatusWithTx validates and performs a change-card status transition
// inside caller-owned tx without touching *sql.DB, returning post-commit FTS5 callbacks.
func (s *ChangeCardService) TransitionStatusWithTx(ctx context.Context, tx *sql.Tx, key string, targetStatus string, opts TransitionOptions) (*TransitionResult, []func(), error) {
	if tx == nil {
		return nil, nil, fmt.Errorf("transition change-card %s: transaction is required", key)
	}
	result, err := s.entitySvc.TransitionStatusWithTx(
		ctx, tx, s.entityRepo, models.EntityTypeChange, key, targetStatus, opts,
		txFeaturesNoResolve(SimpleTransitionFeatures()), nil,
	)
	if err != nil {
		return nil, nil, err
	}
	postCommit := []func(){
		func() {
			_ = indexEntityIfConfigured(ctx, s.searchIndexer, models.EntityTypeChange, result.EntityID)
		},
	}
	return result, postCommit, nil
}

// TransitionStatusWithTx validates and performs a tech-debt status transition
// inside caller-owned tx without touching *sql.DB, returning post-commit FTS5 callbacks.
func (s *TechDebtService) TransitionStatusWithTx(ctx context.Context, tx *sql.Tx, key string, targetStatus string, opts TransitionOptions) (*TransitionResult, []func(), error) {
	if tx == nil {
		return nil, nil, fmt.Errorf("transition tech-debt %s: transaction is required", key)
	}
	result, err := s.entitySvc.TransitionStatusWithTx(
		ctx, tx, s.entityRepo, models.EntityTypeTechDebt, key, targetStatus, opts,
		txFeaturesNoResolve(SimpleTransitionFeatures()), nil,
	)
	if err != nil {
		return nil, nil, err
	}
	postCommit := []func(){
		func() {
			_ = indexEntityIfConfigured(ctx, s.searchIndexer, models.EntityTypeTechDebt, result.EntityID)
		},
	}
	return result, postCommit, nil
}

// TransitionStatusWithTx validates and performs a question status transition
// inside caller-owned tx without touching *sql.DB, returning post-commit FTS5 callbacks.
func (s *QuestionService) TransitionStatusWithTx(ctx context.Context, tx *sql.Tx, key, targetStatus string, opts TransitionOptions) (*TransitionResult, []func(), error) {
	if tx == nil {
		return nil, nil, fmt.Errorf("transition question %s: transaction is required", key)
	}
	if s.entitySvc == nil || s.entityRepo == nil {
		return nil, nil, fmt.Errorf("transition question %s: transactional transition requires EntityService and EntityRepository", key)
	}

	target := strings.ToLower(strings.TrimSpace(targetStatus))
	if !allowedQuestionTarget(target) {
		repo := wrapEntityRepoWithTx(s.entityRepo, tx)
		entity, err := repo.GetByKey(ctx, key)
		if err != nil {
			return nil, nil, fmt.Errorf("transition question %s: %w", key, err)
		}
		return nil, nil, ValidateQuestionTransitionTarget(key, entity.GetStatus(), targetStatus)
	}

	result, err := s.entitySvc.TransitionStatusWithTx(
		ctx, tx, s.entityRepo, models.EntityTypeQuestion, key, targetStatus, opts,
		txFeaturesNoResolve(SimpleTransitionFeatures()), nil,
	)
	if err != nil {
		return nil, nil, fmt.Errorf("transition question %s: %w", key, err)
	}
	postCommit := []func(){
		func() {
			_ = indexEntityIfConfigured(ctx, s.searchIndexer, models.EntityTypeQuestion, result.EntityID)
		},
	}
	return result, postCommit, nil
}

// TransitionStatusWithTx validates and performs a sprint status transition
// inside caller-owned tx without touching *sql.DB.
func (s *SprintService) TransitionStatusWithTx(ctx context.Context, tx *sql.Tx, key string, targetStatus string, opts TransitionOptions) (*TransitionResult, []func(), error) {
	if tx == nil {
		return nil, nil, fmt.Errorf("transition sprint %s: transaction is required", key)
	}
	if s.entitySvc == nil || s.entityRepo == nil {
		return nil, nil, fmt.Errorf("sprint workflow dispatch not configured: EnableWorkflowDispatch was not called")
	}
	result, err := s.entitySvc.TransitionStatusWithTx(
		ctx, tx, s.entityRepo, models.EntityTypeSprint, key, targetStatus, opts,
		txFeaturesNoResolve(SimpleTransitionFeatures()), nil,
	)
	if err != nil {
		return nil, nil, err
	}
	return result, nil, nil
}
