package cli

import (
	"context"
	"fmt"
	"path/filepath"
	"sync"
	"sync/atomic"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

// serviceContainer holds all lazily-initialized singleton services.
// Using a single struct makes ResetServices() safe: we swap the entire
// container atomically instead of reassigning individual sync.Once values
// (which would be a data race if any goroutine is mid-initialization).
type serviceContainer struct {
	registryOnce sync.Once
	registry     *services.EntityRegistry

	entityServiceOnce sync.Once
	entityService     *services.EntityService

	actionServiceOnce sync.Once
	actionService     config.ActionService
	actionServiceErr  error

	noteServiceOnce sync.Once
	noteService     *services.NoteService
	noteServiceErr  error

	contextServiceOnce sync.Once
	contextService     *services.ContextService

	resumeServiceOnce sync.Once
	resumeService     *services.ResumeService
	resumeServiceErr  error
}

// globalContainer is accessed only through loadContainer / storeContainer.
// Using atomic.Pointer ensures that a call to ResetServices() is immediately
// visible to any goroutine that subsequently calls a Get* function, without
// requiring a separate mutex or unsafe.
//
//nolint:gochecknoglobals // Intentional package-level singleton for CLI entry points.
var globalContainer atomic.Pointer[serviceContainer]

func init() {
	storeContainer(new(serviceContainer))
}

func loadContainer() *serviceContainer {
	if c := globalContainer.Load(); c != nil {
		return c
	}
	c := new(serviceContainer)
	if globalContainer.CompareAndSwap(nil, c) {
		return c
	}
	return globalContainer.Load()
}

func storeContainer(c *serviceContainer) {
	globalContainer.Store(c)
}

// GetEntityRegistry returns the global EntityRegistry, initializing it if needed.
// Uses sync.Once for thread-safe lazy initialization.
// Panics on DB failure (matching existing GetDB pattern for CLI entry points).
func GetEntityRegistry() *services.EntityRegistry {
	c := loadContainer()
	c.registryOnce.Do(func() {
		db, err := GetDB(context.Background())
		if err != nil {
			panic(fmt.Sprintf("failed to get database for EntityRegistry: %v", err))
		}

		c.registry = services.NewEntityRegistry()
		c.registry.Register(models.EntityTypeEpic,
			services.NewEpicRepositoryAdapter(repository.NewEpicRepository(db)))
		c.registry.Register(models.EntityTypeFeature,
			services.NewFeatureRepositoryAdapter(repository.NewFeatureRepository(db)))
		c.registry.Register(models.EntityTypeTask,
			services.NewTaskRepositoryAdapter(repository.NewTaskRepository(db)))
		c.registry.Register(models.EntityTypeBug,
			services.NewBugRepositoryAdapter(repository.NewBugRepository(db)))
		c.registry.Register(models.EntityTypeChange,
			services.NewChangeCardRepositoryAdapter(repository.NewChangeCardRepository(db)))
		c.registry.Register(models.EntityTypeTechDebt,
			services.NewTechDebtRepositoryAdapter(repository.NewTechDebtRepository(db)))
		// B030: register sprint and idea adapters so polymorphic services
		// (NoteService, ContextService, EntityHistoryService, etc.) can
		// resolve S### and I-YYYY-MM-DD-## keys to their backing entities.
		c.registry.Register(models.EntityTypeSprint,
			services.NewSprintRepositoryAdapter(repository.NewSprintRepository(db)))
		c.registry.Register(models.EntityTypeIdea,
			services.NewIdeaRepositoryAdapter(repository.NewIdeaRepository(db)))
		c.registry.Register(models.EntityTypeQuestion,
			services.NewQuestionRepositoryAdapter(repository.NewQuestionRepository(db)))
	})
	return c.registry
}

// GetEntityService returns the global EntityService, initializing it if needed.
// Uses sync.Once for thread-safe lazy initialization.
// Wires the optional RejectionNoteCreator for rejection notes during transitions.
func GetEntityService() *services.EntityService {
	c := loadContainer()
	c.entityServiceOnce.Do(func() {
		workflowSvc := GetWorkflowService()
		c.entityService = services.NewEntityService(workflowSvc)
		// Wire optional note repo for rejection notes during transitions
		db, err := GetDB(context.Background())
		if err == nil {
			c.entityService.SetNoteRepo(repository.NewEntityNoteRepository(db))
			c.entityService.SetHistoryRepo(repository.NewEntityHistoryRepository(db))
			if cfg, cfgErr := GetConfig(); cfgErr == nil && cfg != nil {
				c.entityService.SetAdvanceGuard(cfg.GetAdvanceGuard(), repository.NewAdvanceGuardRepository(db))
			}
		}
	})
	return c.entityService
}

// GetActionService returns the global ActionService, initializing it if needed.
// Uses sync.Once for thread-safe lazy initialization.
// Returns (config.ActionService, error) because config.NewActionService can fail.
func GetActionService(ctx context.Context) (config.ActionService, error) {
	c := loadContainer()
	c.actionServiceOnce.Do(func() {
		projectRoot, err := FindProjectRoot()
		if err != nil || projectRoot == "" {
			projectRoot = "."
		}
		configPath := filepath.Join(projectRoot, ".sharkconfig.json")
		svc, err := config.NewActionService(configPath)
		if err != nil {
			c.actionServiceErr = fmt.Errorf("failed to create ActionService: %w", err)
			return
		}
		c.actionService = svc
	})

	if c.actionServiceErr != nil {
		return nil, c.actionServiceErr
	}
	return c.actionService, nil
}

// GetNoteService returns the global NoteService, initializing it if needed.
func GetNoteService(ctx context.Context) (*services.NoteService, error) {
	c := loadContainer()
	c.noteServiceOnce.Do(func() {
		db, err := GetDB(ctx)
		if err != nil {
			c.noteServiceErr = fmt.Errorf("failed to get database for NoteService: %w", err)
			return
		}

		noteRepo := repository.NewEntityNoteRepository(db)
		svc, svcErr := services.NewNoteService(noteRepo, GetEntityRegistry())
		if svcErr != nil {
			c.noteServiceErr = fmt.Errorf("failed to create NoteService: %w", svcErr)
			return
		}
		svc.SetSearchIndexer(repository.NewSearchRepository(db))
		c.noteService = svc
	})

	if c.noteServiceErr != nil {
		return nil, c.noteServiceErr
	}
	return c.noteService, nil
}

// GetContextService returns the global ContextService, initializing it if needed.
// Unlike GetNoteService/GetResumeService, this never fails because its only
// dependency (GetEntityRegistry) panics on failure rather than returning an error.
func GetContextService() *services.ContextService {
	c := loadContainer()
	c.contextServiceOnce.Do(func() {
		svc, err := services.NewContextService(GetEntityRegistry())
		if err != nil {
			panic(fmt.Sprintf("failed to create ContextService: %v", err))
		}
		c.contextService = svc
	})
	return c.contextService
}

// GetResumeService returns the global ResumeService, initializing it if needed.
func GetResumeService(ctx context.Context) (*services.ResumeService, error) {
	c := loadContainer()
	c.resumeServiceOnce.Do(func() {
		db, err := GetDB(ctx)
		if err != nil {
			c.resumeServiceErr = fmt.Errorf("failed to get database for ResumeService: %w", err)
			return
		}

		epicRepo := repository.NewEpicRepository(db)
		featureRepo := repository.NewFeatureRepository(db)
		taskRepo := repository.NewTaskRepository(db)
		noteRepo := repository.NewEntityNoteRepository(db)
		sessionRepo := &resumeSessionAdapter{repo: repository.NewWorkSessionRepository(db)}

		svc, svcErr := services.NewResumeService(epicRepo, featureRepo, taskRepo, noteRepo, GetEntityRegistry())
		if svcErr != nil {
			c.resumeServiceErr = fmt.Errorf("failed to create ResumeService: %w", svcErr)
			return
		}
		svc.SetSessionRepo(sessionRepo)
		svc.SetWorkflowService(GetWorkflowService())
		c.resumeService = svc
	})

	if c.resumeServiceErr != nil {
		return nil, c.resumeServiceErr
	}
	return c.resumeService, nil
}

// resetEntityService resets only the entity service singleton within the current container.
// Called by ResetWorkflowService to invalidate the EntityService when the workflow changes.
func resetEntityService() {
	storeContainer(new(serviceContainer))
}

// ResetServices replaces the global service container with a fresh one.
// All lazily-initialized singletons (EntityRegistry, EntityService, ActionService,
// NoteService, ContextService, ResumeService) are discarded and will be
// re-initialized on the next call.
//
// For testing only. Do not call from production code.
func ResetServices() {
	storeContainer(new(serviceContainer))

	// Reset observability state for test isolation
	ResetObservability()
}
