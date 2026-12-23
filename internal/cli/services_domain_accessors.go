package cli

import (
	"context"
	"fmt"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	claimrepo "github.com/jwwelbor/shark-task-manager/internal/repository/claim"
	"github.com/jwwelbor/shark-task-manager/internal/repository/entityrel"
	planhierarchyrepo "github.com/jwwelbor/shark-task-manager/internal/repository/planhierarchy"
	portfoliorepo "github.com/jwwelbor/shark-task-manager/internal/repository/portfolio"
	questionrepo "github.com/jwwelbor/shark-task-manager/internal/repository/question"
	sprintrepo "github.com/jwwelbor/shark-task-manager/internal/repository/sprint"
	"github.com/jwwelbor/shark-task-manager/internal/repository/worksession"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

// GetChangeCardService returns a ChangeCardService instance.
// Creates a new instance each call with the global DB connection and workflow service.
// Panics on DB failure (matching existing GetDB pattern for CLI entry points).
func GetChangeCardService() *services.ChangeCardService {
	db, err := GetDB(context.Background())
	if err != nil {
		panic(fmt.Sprintf("failed to get database: %v", err))
	}
	changeCardRepo := repository.NewChangeCardRepository(db)
	epicRepo := repository.NewEpicRepository(db)
	featureRepo := repository.NewFeatureRepository(db)

	projectRoot, _ := FindProjectRoot()
	if projectRoot == "" {
		projectRoot = "."
	}

	entitySvc := GetEntityService()
	entityRepo := GetEntityRegistry().MustGetRepository(models.EntityTypeChange)

	svc := services.NewChangeCardService(changeCardRepo, entitySvc, entityRepo, epicRepo, featureRepo, projectRoot)
	docRepo := repository.NewDocumentRepository(db)
	entityDocRepo := repository.NewEntityDocumentRepository(db)
	svc.SetWritableDocRepo(docRepo, entityDocRepo, projectRoot)

	svc.SetTagService(GetTagService())
	svc.SetSizeEnforcement(getSizeEnforcement())
	svc.SetSearchIndexer(repository.NewSearchRepository(db))
	return svc
}

// GetBugService returns a BugService instance.
// Creates a new instance each call with the global DB connection and workflow service.
// Panics on DB failure (matching existing GetDB pattern for CLI entry points).
func GetBugService() *services.BugService {
	db, err := GetDB(context.Background())
	if err != nil {
		panic(fmt.Sprintf("failed to get database: %v", err))
	}
	bugRepo := repository.NewBugRepository(db)
	epicRepo := repository.NewEpicRepository(db)
	featureRepo := repository.NewFeatureRepository(db)
	taskRepo := repository.NewTaskRepository(db)

	projectRoot, _ := FindProjectRoot()
	if projectRoot == "" {
		projectRoot = "."
	}

	entitySvc := GetEntityService()
	entityRepo := GetEntityRegistry().MustGetRepository(models.EntityTypeBug)

	tagSvc := GetTagService()
	svc := services.NewBugService(bugRepo, entitySvc, entityRepo, epicRepo, featureRepo, taskRepo, projectRoot, tagSvc)
	svc.SetSizeEnforcement(getSizeEnforcement())
	svc.SetSearchIndexer(repository.NewSearchRepository(db))
	docRepo := repository.NewDocumentRepository(db)
	entityDocRepo := repository.NewEntityDocumentRepository(db)
	svc.SetWritableDocRepo(docRepo, entityDocRepo, projectRoot)
	return svc
}

// GetTechDebtService returns a TechDebtService instance.
// Creates a new instance each call with the global DB connection and workflow service.
// Panics on DB failure (matching existing GetDB pattern for CLI entry points).
func GetTechDebtService() *services.TechDebtService {
	db, err := GetDB(context.Background())
	if err != nil {
		panic(fmt.Sprintf("failed to get database: %v", err))
	}
	tdRepo := repository.NewTechDebtRepository(db)

	projectRoot, _ := FindProjectRoot()
	if projectRoot == "" {
		projectRoot = "."
	}

	entitySvc := GetEntityService()
	entityRepo := GetEntityRegistry().MustGetRepository(models.EntityTypeTechDebt)

	tagSvc := GetTagService()
	svc := services.NewTechDebtService(tdRepo, entitySvc, entityRepo, projectRoot, tagSvc)
	svc.SetSizeEnforcement(getSizeEnforcement())
	svc.SetSearchIndexer(repository.NewSearchRepository(db))
	docRepo := repository.NewDocumentRepository(db)
	entityDocRepo := repository.NewEntityDocumentRepository(db)
	svc.SetWritableDocRepo(docRepo, entityDocRepo, projectRoot)
	return svc
}

// GetQuestionService returns the direct service for the bounded Question entity.
func GetQuestionService() *services.QuestionService {
	db, err := GetDB(context.Background())
	if err != nil {
		panic(fmt.Sprintf("failed to get database for QuestionService: %v", err))
	}
	svc, err := services.NewQuestionService(repository.NewQuestionRepository(db))
	if err != nil {
		panic(fmt.Sprintf("failed to create QuestionService: %v", err))
	}
	svc.SetHistoryRepo(repository.NewEntityHistoryRepository(db))
	svc.SetSearchIndexer(repository.NewSearchRepository(db))
	svc.SetClaimReader(GetClaimService())
	svc.SetFocusedReadDependencies(entityrel.NewEntityRelationshipRepository(db), GetEntityRegistry())
	svc.SetEntityTransitioner(GetEntityService(), GetEntityRegistry().MustGetRepository(models.EntityTypeQuestion))
	projectRoot, _ := FindProjectRoot()
	if projectRoot == "" {
		projectRoot = "."
	}
	svc.SetProjectRoot(projectRoot)
	return svc
}

// GetQuestionBlocker returns the read-only direct Question gate used by
// dispatch and transition boundaries.
func GetQuestionBlocker() *services.QuestionBlocker {
	db, err := GetDB(context.Background())
	if err != nil {
		panic(fmt.Sprintf("failed to get database for QuestionBlocker: %v", err))
	}
	blocker, err := services.NewQuestionBlocker(
		repository.NewEntityRelationshipRepository(db), GetEntityRegistry(), GetQuestionService(),
	)
	if err != nil {
		panic(fmt.Sprintf("failed to create QuestionBlocker: %v", err))
	}
	blocker.SetTransactionReaders(entityrel.NewEntityRelationshipRepository(db), questionrepo.NewQuestionRepository(db))
	return blocker
}

// GetQuestionDocumentService returns the generic EntityDocumentService wired for Questions.
func GetQuestionDocumentService(ctx context.Context) *services.EntityDocumentService {
	db, err := GetDB(ctx)
	if err != nil {
		panic(fmt.Sprintf("failed to get database for question documents: %v", err))
	}
	projectRoot, _ := FindProjectRoot()
	if projectRoot == "" {
		projectRoot = "."
	}
	entityRepo := GetEntityRegistry().MustGetRepository(models.EntityTypeQuestion)
	return services.NewEntityDocumentService(
		repository.NewDocumentRepository(db),
		repository.NewEntityDocumentRepository(db),
		services.EntityLookupFnFromRepo(entityRepo),
		projectRoot,
	)
}

// GetCascadeService returns a CascadeService instance.
// Used by the in-process `shark run` controller.
func GetCascadeService() *services.CascadeService {
	db, err := GetDB(context.Background())
	if err != nil {
		panic(fmt.Sprintf("failed to get database: %v", err))
	}
	taskRepo := repository.NewTaskRepository(db)
	epicRepo := repository.NewEpicRepository(db)
	featureRepo := repository.NewFeatureRepository(db)
	workflowSvc := GetWorkflowService()
	return services.NewCascadeService(taskRepo, epicRepo, featureRepo, workflowSvc)
}

// GetDashboardAnalyticsService returns a DashboardAnalyticsService instance.
func GetDashboardAnalyticsService() *services.DashboardAnalyticsService {
	db, err := GetDB(context.Background())
	if err != nil {
		panic(fmt.Sprintf("failed to get database: %v", err))
	}
	bugRepo := repository.NewBugRepository(db)
	ccRepo := repository.NewChangeCardRepository(db)
	tdRepo := repository.NewTechDebtRepository(db)
	return services.NewDashboardAnalyticsService(bugRepo, ccRepo, tdRepo)
}

// GetConfigService returns a stateless ConfigService instance.
func GetConfigService() *services.ConfigService {
	return services.NewConfigService()
}

// GetEntityHistoryService returns an EntityHistoryService instance.
func GetEntityHistoryService() *services.EntityHistoryService {
	db, err := GetDB(context.Background())
	if err != nil {
		panic(fmt.Sprintf("failed to get database for EntityHistoryService: %v", err))
	}
	historyRepo := repository.NewEntityHistoryRepository(db)
	return services.NewEntityHistoryService(historyRepo, GetEntityRegistry())
}

// GetEntityRelationshipService returns an EntityRelationshipService instance.
func GetEntityRelationshipService() *services.EntityRelationshipService {
	db, err := GetDB(context.Background())
	if err != nil {
		panic(fmt.Sprintf("failed to get database for EntityRelationshipService: %v", err))
	}
	repo := repository.NewEntityRelationshipRepository(db)
	taskRepo := repository.NewTaskRepository(db)
	return services.NewEntityRelationshipService(repo, taskRepo)
}

// GetSprintService returns a SprintService instance.
func GetSprintService() *services.SprintService {
	db, err := GetDB(context.Background())
	if err != nil {
		panic(fmt.Sprintf("failed to get database: %v", err))
	}
	cfg, _ := GetConfig() // nil-safe; sprint_defaults read from .sharkconfig.json
	sprintRepo := repository.NewSprintRepository(db)
	workflowSvc := GetWorkflowService()
	svc := services.NewSprintService(sprintRepo, workflowSvc, sprintRepo, sprintRepo, cfg, db)
	svc.SetExternalTaskLookupRepo(repository.NewTaskRepository(db))
	// B059: wire generic status-transition dispatch for `shark next`/`shark status set|advance`.
	svc.EnableWorkflowDispatch(GetEntityService(), services.NewSprintRepositoryAdapter(sprintRepo))
	// B044: wire claim-awareness so GetNextTask never returns an actively-claimed item.
	svc.SetClaimReader(GetClaimService())
	svc.SetQuestionBlocker(GetQuestionBlocker())
	portfolioSnapshot := portfoliorepo.NewRepository(db)
	svc.SetAdmissionService(services.NewSprintAdmissionService(
		services.NewPortfolioSprintAdmissionEvidenceReader(
			portfolioSnapshot,
			GetPortfolioAdviceService(),
			GetPortfolioPlanningService(),
			GetWorkflowService(),
		),
	))
	return svc
}

// GetSprintAnalyticsService returns a SprintAnalyticsService instance.
func GetSprintAnalyticsService() *services.SprintAnalyticsService {
	db, err := GetDB(context.Background())
	if err != nil {
		panic(fmt.Sprintf("failed to get database: %v", err))
	}
	analyticsRepo := &sprintAnalyticsAdapter{repo: sprintrepo.NewSprintAnalyticsRepository(db)}
	sprintRepo := repository.NewSprintRepository(db)
	svc := services.NewSprintAnalyticsService(analyticsRepo, sprintRepo)
	svc.SetWorkflow(GetWorkflowService())
	return svc
}

// GetClaimService returns a ClaimService backed by the global DB connection.
func GetClaimService() *services.ClaimService {
	db, err := GetDB(context.Background())
	if err != nil {
		panic(fmt.Sprintf("failed to get database: %v", err))
	}
	var ttl *time.Duration
	if cfg, cfgErr := GetConfig(); cfgErr == nil && cfg != nil && cfg.ClaimTTLSeconds != nil {
		resolved := time.Duration(*cfg.ClaimTTLSeconds) * time.Second
		ttl = &resolved
	}
	svc := services.NewClaimService(claimrepo.NewRepository(db), ttl)
	svc.SetSessionLog(worksession.NewWorkSessionRepository(db))
	svc.SetTaskResolver(repository.NewTaskRepository(db))
	return svc
}

// GetHarnessResolver returns a HarnessResolver backed by the global DB connection.
func GetHarnessResolver() *services.HarnessResolver {
	db, err := GetDB(context.Background())
	if err != nil {
		panic(fmt.Sprintf("failed to get database: %v", err))
	}
	resolver := services.NewHarnessResolver(claimrepo.NewRepository(db))
	if cfg, cfgErr := GetConfig(); cfgErr == nil && cfg != nil && cfg.ClaimTTLSeconds != nil {
		resolver.SetTTL(time.Duration(*cfg.ClaimTTLSeconds) * time.Second)
	}
	return resolver
}

// GetPortfolioAdviceService returns a read-only portfolio advice service.
func GetPortfolioAdviceService() *services.PortfolioAdviceService {
	db, err := GetDB(context.Background())
	if err != nil {
		panic(fmt.Sprintf("failed to get database: %v", err))
	}
	return services.NewPortfolioAdviceServiceFromSnapshot(
		portfoliorepo.NewRepository(db),
		GetClaimService(),
		GetWorkflowService(),
	)
}

// GetPlanHierarchyService returns the one-query direct-child reader.
func GetPlanHierarchyService() *services.PlanHierarchyService {
	db, err := GetDB(context.Background())
	if err != nil {
		panic(fmt.Sprintf("failed to get database: %v", err))
	}
	return services.NewPlanHierarchyService(
		planhierarchyrepo.NewRepository(db),
		GetWorkflowService(),
		GetClaimService(),
		services.PlanHierarchyEdgeReaders{
			Relationships:    GetEntityRelationshipService(),
			Registry:         GetEntityRegistry(),
			TaskDependencies: repository.NewTaskRepository(db),
		},
	)
}

// GetPortfolioPlanningService returns the stateless selector for bare `shark plan`.
func GetPortfolioPlanningService() *services.PortfolioPlanningService {
	return services.NewPortfolioPlanningService()
}

// GetStandalonePlanningService returns the selector for standalone collection roots.
func GetStandalonePlanningService() *services.StandalonePlanningService {
	dependencies := services.NewStandaloneHardDependencyService(
		GetEntityRelationshipService(),
		GetEntityRegistry(),
		GetWorkflowService(),
	)
	return services.NewStandalonePlanningService(
		GetBugService(),
		GetChangeCardService(),
		GetTechDebtService(),
		GetClaimService(),
		dependencies,
	)
}
