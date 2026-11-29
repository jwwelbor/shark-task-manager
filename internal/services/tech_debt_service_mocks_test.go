package services

import (
	"context"
	"fmt"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/techdebt"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

// mockTechDebtRepo implements TechDebtRepository for testing.
type mockTechDebtRepo struct {
	createFn          func(ctx context.Context, td *models.TechDebt) error
	getByKeyFn        func(ctx context.Context, key string) (*models.TechDebt, error)
	getByIDFn         func(ctx context.Context, id int64) (*models.TechDebt, error)
	updateFn          func(ctx context.Context, td *models.TechDebt) error
	deleteFn          func(ctx context.Context, id int64) error
	updateStatusFn    func(ctx context.Context, id int64, status models.TechDebtStatus) error
	generateNextKeyFn func(ctx context.Context) (string, error)
	listFn            func(ctx context.Context) ([]*models.TechDebt, error)
	listWithFiltersFn func(ctx context.Context, filters techdebt.TechDebtFilters) ([]*models.TechDebt, error)
	countByStatusFn   func(ctx context.Context) (map[string]int, error)
	countByCategoryFn func(ctx context.Context) (map[string]int, error)
}

func (m *mockTechDebtRepo) Create(ctx context.Context, td *models.TechDebt) error {
	if m.createFn != nil {
		return m.createFn(ctx, td)
	}
	return nil
}

func (m *mockTechDebtRepo) GetByKey(ctx context.Context, key string) (*models.TechDebt, error) {
	if m.getByKeyFn != nil {
		return m.getByKeyFn(ctx, key)
	}
	return nil, fmt.Errorf("not found: %s", key)
}

func (m *mockTechDebtRepo) GetByID(ctx context.Context, id int64) (*models.TechDebt, error) {
	if m.getByIDFn != nil {
		return m.getByIDFn(ctx, id)
	}
	return nil, fmt.Errorf("not found: %d", id)
}

func (m *mockTechDebtRepo) Update(ctx context.Context, td *models.TechDebt) error {
	if m.updateFn != nil {
		return m.updateFn(ctx, td)
	}
	return nil
}

func (m *mockTechDebtRepo) Delete(ctx context.Context, id int64) error {
	if m.deleteFn != nil {
		return m.deleteFn(ctx, id)
	}
	return nil
}

func (m *mockTechDebtRepo) UpdateStatus(ctx context.Context, id int64, status models.TechDebtStatus) error {
	if m.updateStatusFn != nil {
		return m.updateStatusFn(ctx, id, status)
	}
	return nil
}

func (m *mockTechDebtRepo) GenerateNextKey(ctx context.Context) (string, error) {
	if m.generateNextKeyFn != nil {
		return m.generateNextKeyFn(ctx)
	}
	return "TD-001", nil
}

func (m *mockTechDebtRepo) List(ctx context.Context) ([]*models.TechDebt, error) {
	if m.listFn != nil {
		return m.listFn(ctx)
	}
	return []*models.TechDebt{}, nil
}

func (m *mockTechDebtRepo) ListWithFilters(ctx context.Context, filters techdebt.TechDebtFilters) ([]*models.TechDebt, error) {
	if m.listWithFiltersFn != nil {
		return m.listWithFiltersFn(ctx, filters)
	}
	return []*models.TechDebt{}, nil
}

func (m *mockTechDebtRepo) CountByStatus(ctx context.Context) (map[string]int, error) {
	if m.countByStatusFn != nil {
		return m.countByStatusFn(ctx)
	}
	return map[string]int{}, nil
}

func (m *mockTechDebtRepo) CountByCategory(ctx context.Context) (map[string]int, error) {
	if m.countByCategoryFn != nil {
		return m.countByCategoryFn(ctx)
	}
	return map[string]int{}, nil
}

// mockTDEntityRepo is a minimal EntityRepository adapter for tech-debt tests.
type mockTDEntityRepo struct {
	tdRepo *mockTechDebtRepo
}

func (m *mockTDEntityRepo) GetByKey(ctx context.Context, key string) (models.Entity, error) {
	return m.tdRepo.GetByKey(ctx, key)
}

func (m *mockTDEntityRepo) GetByID(ctx context.Context, id int64) (models.Entity, error) {
	return m.tdRepo.GetByID(ctx, id)
}

func (m *mockTDEntityRepo) UpdateStatus(ctx context.Context, id int64, status string) error {
	return m.tdRepo.UpdateStatus(ctx, id, models.TechDebtStatus(status))
}

func (m *mockTDEntityRepo) UpdateStatusIfCurrent(ctx context.Context, id int64, expectedCurrentStatus, newStatus string) (bool, error) {
	td, err := m.tdRepo.GetByID(ctx, id)
	if err != nil {
		return false, err
	}
	if td == nil || !strings.EqualFold(string(td.Status), expectedCurrentStatus) {
		return false, nil
	}
	return true, m.tdRepo.UpdateStatus(ctx, id, models.TechDebtStatus(newStatus))
}

func (m *mockTDEntityRepo) Update(ctx context.Context, entity models.Entity) error {
	td, ok := entity.(*models.TechDebt)
	if !ok {
		return fmt.Errorf("expected *models.TechDebt, got %T", entity)
	}
	return m.tdRepo.Update(ctx, td)
}

func (m *mockTDEntityRepo) GetContextData(_ context.Context, _ int64) (*string, error) {
	return nil, nil
}

func (m *mockTDEntityRepo) UpdateContextData(_ context.Context, _ int64, _ *string) error {
	return nil
}

func newTDWorkflowSvc() *workflow.Service {
	return workflow.NewService("")
}

func newTechDebtService(repo *mockTechDebtRepo) *TechDebtService {
	wfSvc := newTDWorkflowSvc()
	entitySvc := NewEntityService(wfSvc)
	entityRepo := &mockTDEntityRepo{tdRepo: repo}
	return NewTechDebtService(repo, entitySvc, entityRepo, "", nil)
}
