package services

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/jwwelbor/shark-task-manager/internal/models"
)

// transactionalEntityRepo overlays transaction-aware reads and status writes on
// an existing EntityRepository.
type transactionalEntityRepo struct {
	EntityRepository
	getByKey              func(context.Context, string) (models.Entity, error)
	getByID               func(context.Context, int64) (models.Entity, error)
	updateStatus          func(context.Context, int64, string) error
	updateStatusIfCurrent func(context.Context, int64, string, string) (bool, error)
}

func (r *transactionalEntityRepo) GetByKey(ctx context.Context, key string) (models.Entity, error) {
	if r.getByKey != nil {
		return r.getByKey(ctx, key)
	}
	return r.EntityRepository.GetByKey(ctx, key)
}

func (r *transactionalEntityRepo) GetByID(ctx context.Context, id int64) (models.Entity, error) {
	if r.getByID != nil {
		return r.getByID(ctx, id)
	}
	return r.EntityRepository.GetByID(ctx, id)
}

func (r *transactionalEntityRepo) UpdateStatus(ctx context.Context, id int64, status string) error {
	return r.updateStatus(ctx, id, status)
}

func (r *transactionalEntityRepo) UpdateStatusIfCurrent(ctx context.Context, id int64, expectedCurrentStatus, newStatus string) (bool, error) {
	return r.updateStatusIfCurrent(ctx, id, expectedCurrentStatus, newStatus)
}

// wrapEntityRepoWithTx returns a transaction-scoped EntityRepository when tx
// is non-nil and repo implements EntityTxRepository (unless already wrapped).
func wrapEntityRepoWithTx(repo EntityRepository, tx *sql.Tx) EntityRepository {
	if tx == nil || repo == nil {
		return repo
	}
	if _, already := repo.(*transactionalEntityRepo); already {
		return repo
	}
	if _, isTaskAdapter := repo.(*taskEntityRepoAdapter); isTaskAdapter {
		return repo
	}
	txRepo, ok := repo.(EntityTxRepository)
	if !ok {
		txErr := fmt.Errorf("entity repository %T does not support transactions", repo)
		return &transactionalEntityRepo{
			EntityRepository: repo,
			getByKey:         func(context.Context, string) (models.Entity, error) { return nil, txErr },
			getByID:          func(context.Context, int64) (models.Entity, error) { return nil, txErr },
			updateStatus:     func(context.Context, int64, string) error { return txErr },
			updateStatusIfCurrent: func(context.Context, int64, string, string) (bool, error) {
				return false, txErr
			},
		}
	}
	return &transactionalEntityRepo{
		EntityRepository: repo,
		getByKey: func(ctx context.Context, key string) (models.Entity, error) {
			return txRepo.GetByKeyTx(ctx, tx, key)
		},
		getByID: func(ctx context.Context, id int64) (models.Entity, error) {
			return txRepo.GetByIDTx(ctx, tx, id)
		},
		updateStatus: func(ctx context.Context, id int64, status string) error {
			return txRepo.UpdateStatusTx(ctx, tx, id, status)
		},
		updateStatusIfCurrent: func(ctx context.Context, id int64, expected, next string) (bool, error) {
			return txRepo.UpdateStatusIfCurrentTx(ctx, tx, id, expected, next)
		},
	}
}
