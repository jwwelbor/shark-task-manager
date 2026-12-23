package server

import (
	"fmt"

	viewerapi "github.com/jwwelbor/shark-task-manager/internal/api/viewer"
	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	claimrepo "github.com/jwwelbor/shark-task-manager/internal/repository/claim"
	"github.com/jwwelbor/shark-task-manager/internal/repository/entitydoc"
	"github.com/jwwelbor/shark-task-manager/internal/repository/entityrel"
	"github.com/jwwelbor/shark-task-manager/internal/repository/idea"
	repnote "github.com/jwwelbor/shark-task-manager/internal/repository/note"
	sprintrepo "github.com/jwwelbor/shark-task-manager/internal/repository/sprint"
	tagrepo "github.com/jwwelbor/shark-task-manager/internal/repository/tag"
	techdebtrepo "github.com/jwwelbor/shark-task-manager/internal/repository/techdebt"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/taskcreation"
	"github.com/jwwelbor/shark-task-manager/internal/templates"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

// wireDeps bundles the shared repositories and infrastructure services that
// the individual service constructors in WireServices depend on.
type wireDeps struct {
	db            *repository.DB
	projectRoot   string
	cfg           *config.Config
	authTokenPath string
	workflowSvc   *workflow.Service

	taskRepo     *repository.TaskRepository
	questionRepo *repository.QuestionRepository
	featureRepo  *repository.FeatureRepository
	epicRepo     *repository.EpicRepository
	techDebtRepo *techdebtrepo.TechDebtRepository
	noteRepo     *repository.EntityNoteRepository
	historyRepo  *repository.TaskHistoryRepository //nolint:staticcheck // Deprecated: will migrate to EntityHistoryRepository

	creatorSvc     *taskcreation.Creator
	entitySvc      *services.EntityService
	registry       *services.EntityRegistry
	bugRepo        *repository.BugRepository
	changeCardRepo *repository.ChangeCardRepository

	entityHistoryRepo    *repository.EntityHistoryRepository
	tagSvc               *services.TagService
	searchRepo           *repository.SearchRepository
	aggregateCoordinator *services.AggregateMutationCoordinator

	// Services shared between wiring steps.
	entityRelSvc *services.EntityRelationshipService
}

// newWireDeps constructs the workflow service, repositories and shared
// infrastructure (entity service, registry, history, tags, search).
func newWireDeps(db *repository.DB, projectRoot string, cfg *config.Config, authTokenPath string) *wireDeps {
	d := &wireDeps{db: db, projectRoot: projectRoot, cfg: cfg, authTokenPath: authTokenPath}
	// Step 1: Initialize workflow service (shared dependency)
	d.workflowSvc = workflow.NewService(projectRoot)
	d.initRepositories()
	d.initCreator()
	d.initEntityCore()
	d.initHistoryTagsSearch()
	return d
}

// initRepositories constructs repositories (data access layer).
func (d *wireDeps) initRepositories() {
	d.taskRepo = repository.NewTaskRepository(d.db)
	d.questionRepo = repository.NewQuestionRepository(d.db)
	d.featureRepo = repository.NewFeatureRepository(d.db)
	d.epicRepo = repository.NewEpicRepository(d.db)
	d.techDebtRepo = techdebtrepo.NewTechDebtRepository(d.db)
	d.noteRepo = repository.NewEntityNoteRepository(d.db)
	d.historyRepo = repository.NewTaskHistoryRepository(d.db) //nolint:staticcheck // Deprecated: will migrate to EntityHistoryRepository
}

// initCreator constructs the taskcreation.Creator for task file creation.
func (d *wireDeps) initCreator() {
	keygen := taskcreation.NewKeyGenerator(d.taskRepo, d.featureRepo)
	validator := taskcreation.NewValidator(d.epicRepo, d.featureRepo, d.taskRepo)
	renderer := templates.NewRenderer(templates.NewLoader("")) // use embedded templates
	d.creatorSvc = taskcreation.NewCreator(d.db, keygen, validator, renderer, d.taskRepo, d.historyRepo, d.epicRepo, d.featureRepo, d.projectRoot, d.workflowSvc)
}

// initEntityCore constructs EntityService and EntityRegistry (shared infrastructure).
func (d *wireDeps) initEntityCore() {
	d.entitySvc = services.NewEntityService(d.workflowSvc)
	d.entitySvc.SetNoteRepo(d.noteRepo) // Wire rejection note creation into EntityService
	d.registry = services.NewEntityRegistry()
	d.registry.Register(models.EntityTypeEpic, services.NewEpicRepositoryAdapter(d.epicRepo))
	d.registry.Register(models.EntityTypeFeature, services.NewFeatureRepositoryAdapter(d.featureRepo))
	d.registry.Register(models.EntityTypeTask, services.NewTaskRepositoryAdapter(d.taskRepo))
	d.registry.Register(models.EntityTypeQuestion, services.NewQuestionRepositoryAdapter(d.questionRepo))
	d.bugRepo = repository.NewBugRepository(d.db)
	d.registry.Register(models.EntityTypeBug, services.NewBugRepositoryAdapter(d.bugRepo))
	d.changeCardRepo = repository.NewChangeCardRepository(d.db)
	d.registry.Register(models.EntityTypeChange, services.NewChangeCardRepositoryAdapter(d.changeCardRepo))
	d.registry.Register(models.EntityTypeTechDebt, services.NewTechDebtRepositoryAdapter(d.techDebtRepo))
}

// initHistoryTagsSearch constructs the polymorphic history repository, the
// shared TagService (injected into every entity service, mirroring the CLI
// accessor so both entry points behave identically; an empty-stub config
// fallback disables enforcement if config load fails), the search repository
// and the aggregate mutation coordinator.
func (d *wireDeps) initHistoryTagsSearch() {
	d.entityHistoryRepo = repository.NewEntityHistoryRepository(d.db)
	d.entitySvc.SetHistoryRepo(d.entityHistoryRepo)
	var advGuard config.AdvanceGuardConfig
	if d.cfg != nil {
		advGuard = d.cfg.GetAdvanceGuard()
	}
	d.entitySvc.SetAdvanceGuard(advGuard, repository.NewAdvanceGuardRepository(d.db))

	tagEnforcementCfg := tagEnforcementFromConfig(d.cfg)
	d.tagSvc = services.NewTagService(
		tagrepo.NewTagRepository(d.db),
		tagrepo.NewEntityTagRepository(d.db),
		tagEnforcementCfg,
	)
	d.searchRepo = repository.NewSearchRepository(d.db)
	d.aggregateCoordinator = services.NewAggregateMutationCoordinator(repository.NewProgressMutationRepository(), d.workflowSvc)
}

// wireTaskAndQuestion constructs TaskService and QuestionService.
func (d *wireDeps) wireTaskAndQuestion(c *ServiceContainer) {
	taskService := services.NewTaskService(d.taskRepo, d.entitySvc, d.creatorSvc)
	questionService, err := services.NewQuestionService(d.questionRepo)
	if err != nil {
		panic(fmt.Sprintf("failed to create QuestionService: %v", err))
	}
	questionService.SetHistoryRepo(d.entityHistoryRepo)
	questionService.SetSearchIndexer(d.searchRepo)
	questionService.SetClaimReader(services.NewClaimService(claimrepo.NewRepository(d.db), claimTTLFromConfig(d.cfg)))
	questionService.SetFocusedReadDependencies(entityrel.NewEntityRelationshipRepository(d.db), d.registry)
	questionService.SetEntityTransitioner(d.entitySvc, d.registry.MustGetRepository(models.EntityTypeQuestion))
	questionService.SetProjectRoot(d.projectRoot)
	taskService.SetEntityHistoryRepo(d.entityHistoryRepo)
	taskService.SetTagService(d.tagSvc)
	taskService.SetSearchIndexer(d.searchRepo)
	taskService.SetAggregateMutationCoordinator(d.aggregateCoordinator)
	c.TaskService = taskService
	c.QuestionService = questionService
}

// wireFeature constructs FeatureService and cross-wires it with TaskService
// (auto-reopen behavior and cascade reopen dependencies).
func (d *wireDeps) wireFeature(c *ServiceContainer) {
	featureService := services.NewFeatureService(
		d.featureRepo, d.entitySvc,
		d.registry.MustGetRepository(models.EntityTypeFeature),
		d.taskRepo, d.epicRepo,
	)
	featureService.SetEntityHistoryRepo(d.entityHistoryRepo)
	featureService.SetTagService(d.tagSvc)
	featureService.SetSearchIndexer(d.searchRepo)
	featureService.SetAggregateMutationCoordinator(d.aggregateCoordinator)

	// Wire FeatureService into TaskService for auto-reopen behavior
	c.TaskService.SetFeatureService(featureService)

	// Wire cascade reopen dependencies
	c.TaskService.SetCascadeDeps(d.db, d.featureRepo, d.epicRepo, d.entityHistoryRepo, d.entityHistoryRepo)
	featureService.SetCascadeDeps(d.db, d.epicRepo, d.entityHistoryRepo, d.entityHistoryRepo)
	c.FeatureService = featureService
}

// wireEpic constructs EpicService and its analytics service.
func (d *wireDeps) wireEpic(c *ServiceContainer) {
	epicService := services.NewEpicService(
		d.epicRepo,
		d.entitySvc,
		d.registry.MustGetRepository(models.EntityTypeEpic),
		d.featureRepo,
		d.taskRepo,
	)
	epicService.SetTagService(d.tagSvc)
	epicService.SetSearchIndexer(d.searchRepo)
	epicService.SetBaseCommitSupport(d.entityHistoryRepo, d.projectRoot)
	epicService.SetAggregateMutationCoordinator(d.aggregateCoordinator)

	analyticsSvc := services.NewEpicAnalyticsService(d.epicRepo, d.taskRepo, d.workflowSvc.ForLevel(workflow.LevelTask).GetStatusesByPhase("blocked"))
	analyticsSvc.SetFeatureWorkflow(d.workflowSvc.ForLevel(workflow.LevelFeature))
	epicService.SetAnalyticsService(analyticsSvc)
	c.EpicService = epicService
}

// wireBugAndChangeCard constructs BugService and ChangeCardService.
func (d *wireDeps) wireBugAndChangeCard(c *ServiceContainer) {
	bugService := services.NewBugService(
		d.bugRepo,
		d.entitySvc,
		d.registry.MustGetRepository(models.EntityTypeBug),
		d.epicRepo, d.featureRepo, d.taskRepo,
		d.projectRoot,
		d.tagSvc,
	)
	bugService.SetSearchIndexer(d.searchRepo)

	changeCardService := services.NewChangeCardService(
		d.changeCardRepo,
		d.entitySvc,
		d.registry.MustGetRepository(models.EntityTypeChange),
		d.epicRepo, d.featureRepo,
		d.projectRoot,
	)
	changeCardService.SetTagService(d.tagSvc)
	changeCardService.SetSearchIndexer(d.searchRepo)
	c.BugService = bugService
	c.ChangeCardService = changeCardService
}

// wireNoteContextResume constructs NoteService, ContextService and ResumeService.
func (d *wireDeps) wireNoteContextResume(c *ServiceContainer) {
	noteService, err := services.NewNoteService(d.noteRepo, d.registry)
	if err != nil {
		panic(fmt.Sprintf("failed to create NoteService: %v", err))
	}
	noteService.SetSearchIndexer(d.searchRepo)

	contextService, err := services.NewContextService(d.registry)
	if err != nil {
		panic(fmt.Sprintf("failed to create ContextService: %v", err))
	}
	resumeService, err := services.NewResumeService(d.epicRepo, d.featureRepo, d.taskRepo, d.noteRepo, d.registry)
	if err != nil {
		panic(fmt.Sprintf("failed to create ResumeService: %v", err))
	}
	c.NoteService = noteService
	c.ContextService = contextService
	c.ResumeService = resumeService
}

// wireViewer constructs EntityRelationshipService, the sprint services,
// ViewerService and MutationService.
func (d *wireDeps) wireViewer(c *ServiceContainer) {
	// Step 5: Construct EntityRelationshipService for use by ViewerService.
	entityRelRepo := entityrel.NewEntityRelationshipRepository(d.db)
	d.entityRelSvc = services.NewEntityRelationshipService(entityRelRepo, d.taskRepo)

	// Step 5a: Construct SprintService and SprintAnalyticsService for Sprint-mode viewer data.
	sprintRepo := sprintrepo.NewSprintRepository(d.db)
	sprintAnalyticsRepo := sprintrepo.NewSprintAnalyticsRepository(d.db)
	sprintSvc := services.NewSprintService(sprintRepo, d.workflowSvc, sprintRepo, sprintRepo, nil, d.db)
	sprintSvc.SetExternalTaskLookupRepo(d.taskRepo)
	sprintAnalyticsSvc := services.NewSprintAnalyticsService(&sprintAnalyticsAdapter{repo: sprintAnalyticsRepo}, sprintRepo)
	sprintAnalyticsSvc.SetWorkflow(d.workflowSvc)

	// Step 5b: Construct ViewerService for the read-only dashboard API.
	c.ViewerService = d.newViewerService(sprintSvc, sprintAnalyticsSvc)

	// Step 5c: Construct MutationService for the viewer mutation API.
	c.MutationService = viewerapi.NewMutationService(
		c.EpicService,
		c.FeatureService,
		c.TaskService,
		c.NoteService,
		d.entityRelSvc,
		viewerapi.NewRegistryEntityResolver(d.registry),
	)
}

// newViewerService constructs ViewerService for the read-only dashboard API.
func (d *wireDeps) newViewerService(sprintSvc *services.SprintService, sprintAnalyticsSvc *services.SprintAnalyticsService) *services.ViewerService {
	viewerService := services.NewViewerService(
		d.epicRepo,
		d.featureRepo,
		d.taskRepo,
		d.bugRepo,
		d.changeCardRepo,
		d.entityHistoryRepo,
		d.workflowSvc,
		nil, // statusCalc: optional, not required for current viewer endpoints
		d.projectRoot,
		d.entityRelSvc,
		d.registry,
	)
	viewerService.WithEntityDocRepo(&entityDocAdapter{repo: entitydoc.NewEntityDocumentRepository(d.db)})
	viewerService.WithIdeaRepo(&ideaAdapter{repo: idea.NewIdeaRepository(d.db)})
	viewerService.WithBugListRepo(&bugListAdapter{
		repo:             d.bugRepo,
		terminalStatuses: d.workflowSvc.ForLevel(workflow.LevelBug).GetTerminalStatuses(),
	})
	viewerService.WithChangeCardListRepo(&changeCardListAdapter{
		repo:             d.changeCardRepo,
		terminalStatuses: d.workflowSvc.ForLevel(workflow.LevelChange).GetTerminalStatuses(),
	})
	viewerService.WithTechDebtRepo(d.techDebtRepo)
	viewerService.WithQuestionRepo(d.questionRepo)
	viewerService.WithNoteRepo(repnote.NewEntityNoteRepository(d.db))
	viewerService.WithDocByEntityRepo(entitydoc.NewEntityDocumentRepository(d.db))
	viewerService.WithSprintService(sprintSvc)
	viewerService.WithSprintAnalyticsService(sprintAnalyticsSvc)
	var folders []config.BrowsableFolder
	if d.cfg != nil {
		folders = d.cfg.GetBrowsableFolders()
	}
	viewerService.WithBrowsableFolders(folders)
	viewerService.WithAuthTokenFile(d.authTokenPath)
	// Wire tag service for decoration and filtering (REQ-F-015, T-E28-F06-002).
	viewerService.WithTagService(d.tagSvc)
	return viewerService
}

// wireEditAndSearch constructs EditService for the file-write endpoint and
// SearchService with TagService wired for the tag post-filter (REQ-F-011,
// spec §2.8.3).
func (d *wireDeps) wireEditAndSearch(c *ServiceContainer) {
	c.EditSvc = services.NewEditService(d.projectRoot).WithAuthTokenFile(d.authTokenPath)
	c.SearchService = services.NewSearchService(d.searchRepo, d.tagSvc)
}
