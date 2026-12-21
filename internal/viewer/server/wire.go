package server

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	viewerapi "github.com/jwwelbor/shark-task-manager/internal/api/viewer"
	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	"github.com/jwwelbor/shark-task-manager/internal/repository/bug"
	"github.com/jwwelbor/shark-task-manager/internal/repository/changecard"
	"github.com/jwwelbor/shark-task-manager/internal/repository/entitydoc"
	"github.com/jwwelbor/shark-task-manager/internal/repository/idea"
	repnote "github.com/jwwelbor/shark-task-manager/internal/repository/note"
	sprintrepo "github.com/jwwelbor/shark-task-manager/internal/repository/sprint"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/templates"
)

func applyTemplateConfig(projectRoot string) {
	configPath := filepath.Join(projectRoot, ".sharkconfig.json")
	mgr := config.NewManager(configPath)
	cfg, _ := mgr.Load()

	templateDir := ""
	sharkDataPath := config.DefaultSharkDataPath
	if cfg != nil {
		templateDir = cfg.GetTemplateDirectory()
		sharkDataPath = cfg.GetSharkDataPath()
	}

	if workflows, err := config.LoadMultiLevelWorkflow(configPath); err == nil && workflows != nil &&
		workflows.TemplateDirectory != nil && *workflows.TemplateDirectory != "" {
		templateDir = *workflows.TemplateDirectory
	}

	templates.SetConfiguredTemplateDir(templateDir)
	templates.SetConfiguredSharkDataPath(sharkDataPath)
	templates.ResetOrchestratorEngine()
}

// loadTagEnforcementConfig reads .sharkconfig.json from projectRoot and
// returns a services.TagEnforcementConfig. If the file is missing or fails
// to parse, an empty fallback is returned so wiring never fails at startup.
func loadTagEnforcementConfig(projectRoot string) services.TagEnforcementConfig {
	configPath := filepath.Join(projectRoot, ".sharkconfig.json")
	mgr := config.NewManager(configPath)
	cfg, err := mgr.Load()
	if err != nil || cfg == nil {
		return services.EmptyTagEnforcementConfig{}
	}
	return cfg
}

// loadClaimTTLSeconds returns the project's configured lease TTL, or nil to
// preserve ClaimService's environment/default fallback when configuration is
// unavailable.
func loadClaimTTL(projectRoot string) *time.Duration {
	mgr := config.NewManager(filepath.Join(projectRoot, ".sharkconfig.json"))
	cfg, err := mgr.Load()
	if err != nil || cfg == nil {
		return nil
	}
	if cfg.ClaimTTLSeconds == nil {
		return nil
	}
	ttl := time.Duration(*cfg.ClaimTTLSeconds) * time.Second
	return &ttl
}

// Compile-time interface satisfaction checks for adapters.
var (
	_ services.WorkSessionRepository             = (*workSessionAdapter)(nil)
	_ services.TaskHistoryRepository             = (*taskHistoryAdapter)(nil)
	_ services.ViewerEntityDocRepository         = (*entityDocAdapter)(nil)
	_ services.ViewerIdeaRepository              = (*ideaAdapter)(nil)
	_ services.ViewerBugListRepository           = (*bugListAdapter)(nil)
	_ services.ViewerChangeCardListRepository    = (*changeCardListAdapter)(nil)
	_ services.ViewerEntityNoteRepository        = (*repnote.EntityNoteRepository)(nil)
	_ services.ViewerEntityDocByEntityRepository = (*entitydoc.EntityDocumentRepository)(nil)
)

// ideaAdapter adapts *idea.IdeaRepository to services.ViewerIdeaRepository.
type ideaAdapter struct {
	repo *idea.IdeaRepository
}

func (a *ideaAdapter) ListAll(ctx context.Context) ([]*models.Idea, error) {
	return a.repo.List(ctx, nil)
}

func (a *ideaAdapter) GetByKey(ctx context.Context, key string) (*models.Idea, error) {
	return a.repo.GetByKey(ctx, key)
}

// bugListAdapter adapts *bug.BugRepository to services.ViewerBugListRepository.
// terminalStatuses comes from workflow.Service.ForLevel(LevelBug).GetTerminalStatuses()
// and is injected at construction time so the adapter uses the project-specific
// terminal set rather than the hardcoded fallback.
type bugListAdapter struct {
	repo             *bug.BugRepository
	terminalStatuses []string
}

func (a *bugListAdapter) ListAll(ctx context.Context, includeTerminal bool) ([]*models.Bug, error) {
	return a.repo.List(ctx, &bug.BugListFilters{
		IncludeTerminal:  includeTerminal,
		TerminalStatuses: a.terminalStatuses,
	})
}

func (a *bugListAdapter) GetByKey(ctx context.Context, key string) (*models.Bug, error) {
	return a.repo.GetByKey(ctx, key)
}

// changeCardListAdapter adapts *changecard.ChangeCardRepository to services.ViewerChangeCardListRepository.
// terminalStatuses comes from workflow.Service.ForLevel(LevelChange).GetTerminalStatuses()
// and is injected at construction time so the adapter uses the project-specific
// terminal set rather than the hardcoded fallback.
type changeCardListAdapter struct {
	repo             *changecard.ChangeCardRepository
	terminalStatuses []string
}

func (a *changeCardListAdapter) ListAll(ctx context.Context, includeTerminal bool) ([]*models.ChangeCard, error) {
	return a.repo.List(ctx, &changecard.ChangeCardRepoFilter{
		IncludeTerminal:  includeTerminal,
		TerminalStatuses: a.terminalStatuses,
	})
}

func (a *changeCardListAdapter) GetByKey(ctx context.Context, key string) (*models.ChangeCard, error) {
	return a.repo.GetByKey(ctx, key)
}

// sprintAnalyticsAdapter adapts *sprintrepo.SprintAnalyticsRepository to the
// services.SprintAnalyticsRepository interface. The concrete repository returns
// repository-layer DTO types, but the service layer uses service-owned DTOs so
// the services package stays repository-agnostic.
type sprintAnalyticsAdapter struct {
	repo *sprintrepo.SprintAnalyticsRepository
}

func (a *sprintAnalyticsAdapter) ListVelocitySprints(ctx context.Context, limit int, statuses []string) ([]services.AnalyticsVelocitySprint, error) {
	sprints, err := a.repo.ListVelocitySprints(ctx, limit, statuses)
	if err != nil {
		return nil, err
	}
	out := make([]services.AnalyticsVelocitySprint, len(sprints))
	for i, sp := range sprints {
		out[i] = services.AnalyticsVelocitySprint{ID: sp.ID, Key: sp.Key, Name: sp.Name}
	}
	return out, nil
}

func (a *sprintAnalyticsAdapter) GetVelocityData(ctx context.Context, limit int) ([]services.AnalyticsVelocityRow, error) {
	rows, err := a.repo.GetVelocityData(ctx, limit)
	if err != nil {
		return nil, err
	}
	out := make([]services.AnalyticsVelocityRow, len(rows))
	for i, r := range rows {
		out[i] = services.AnalyticsVelocityRow{
			SprintKey:        r.SprintKey,
			SprintName:       r.SprintName,
			CompletedSize:    r.CompletedSize,
			UnsizedCompleted: r.UnsizedCompleted,
		}
	}
	return out, nil
}

func (a *sprintAnalyticsAdapter) GetSprintAssignedEntities(ctx context.Context, sprintID int64) ([]services.AnalyticsAssignedEntity, error) {
	entities, err := a.repo.GetSprintAssignedEntities(ctx, sprintID)
	if err != nil {
		return nil, err
	}
	out := make([]services.AnalyticsAssignedEntity, len(entities))
	for i, e := range entities {
		out[i] = services.AnalyticsAssignedEntity{
			Key:        e.Key,
			EntityType: e.EntityType,
			EntityID:   e.EntityID,
			Status:     e.Status,
			AssignedAt: e.AssignedAt,
			RemovedAt:  e.RemovedAt,
			Size:       e.Size,
		}
	}
	return out, nil
}

func (a *sprintAnalyticsAdapter) GetCompletionEvents(ctx context.Context, sprintID int64, start, end time.Time) ([]services.AnalyticsCompletionEvent, error) {
	events, err := a.repo.GetCompletionEvents(ctx, sprintID, start, end)
	if err != nil {
		return nil, err
	}
	out := make([]services.AnalyticsCompletionEvent, len(events))
	for i, ev := range events {
		out[i] = services.AnalyticsCompletionEvent{
			EntityID:   ev.EntityID,
			EntityType: ev.EntityType,
			NewStatus:  ev.NewStatus,
			Timestamp:  ev.Timestamp,
		}
	}
	return out, nil
}

func (a *sprintAnalyticsAdapter) GetCycleTimeByPhase(ctx context.Context, sprintID int64) ([]services.AnalyticsPhaseTimeRow, error) {
	rows, err := a.repo.GetCycleTimeByPhase(ctx, sprintID)
	if err != nil {
		return nil, err
	}
	out := make([]services.AnalyticsPhaseTimeRow, len(rows))
	for i, r := range rows {
		out[i] = services.AnalyticsPhaseTimeRow{
			Phase:       r.Phase,
			AverageDays: r.AverageDays,
		}
	}
	return out, nil
}

// entityDocAdapter adapts *entitydoc.EntityDocumentRepository to the
// services.ViewerEntityDocRepository interface, converting BulkDoc types.
type entityDocAdapter struct {
	repo *entitydoc.EntityDocumentRepository
}

func (a *entityDocAdapter) ListAll(ctx context.Context) ([]*services.BulkEntityDoc, error) {
	raw, err := a.repo.ListAll(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]*services.BulkEntityDoc, len(raw))
	for i, d := range raw {
		out[i] = &services.BulkEntityDoc{
			EntityType: d.EntityType,
			EntityID:   d.EntityID,
			Title:      d.Title,
			FilePath:   d.FilePath,
		}
	}
	return out, nil
}

// workSessionAdapter adapts *repository.WorkSessionRepository to the services.WorkSessionRepository interface.
type workSessionAdapter struct {
	repo *repository.WorkSessionRepository
}

func (a *workSessionAdapter) GetByTaskID(ctx context.Context, taskID int64) ([]*models.WorkSession, error) {
	return a.repo.GetByTaskID(ctx, taskID)
}

func (a *workSessionAdapter) GetSessionStatsByTaskID(ctx context.Context, taskID int64) (*services.WorkSessionStats, error) {
	stats, err := a.repo.GetSessionStatsByTaskID(ctx, taskID)
	if err != nil || stats == nil {
		return nil, err
	}
	return &services.WorkSessionStats{
		TotalSessions:   stats.TotalSessions,
		TotalDuration:   stats.TotalDuration,
		AverageDuration: stats.AverageDuration,
		MedianDuration:  stats.MedianDuration,
		ActiveSession:   stats.ActiveSession,
	}, nil
}

func (a *workSessionAdapter) GetActiveSessionByTaskID(ctx context.Context, taskID int64) (*models.WorkSession, error) {
	return a.repo.GetActiveSessionByTaskID(ctx, taskID)
}

func (a *workSessionAdapter) GetSessionAnalyticsByFeature(ctx context.Context, featureID int64, agentType *string) (*services.SessionAnalytics, error) {
	analytics, err := a.repo.GetSessionAnalyticsByFeature(ctx, featureID, agentType)
	if err != nil || analytics == nil {
		return nil, err
	}
	return &services.SessionAnalytics{
		TotalSessions:          analytics.TotalSessions,
		TotalDuration:          analytics.TotalDuration,
		AverageDuration:        analytics.AverageDuration,
		MedianDuration:         analytics.MedianDuration,
		TasksWithSessions:      analytics.TasksWithSessions,
		TasksWithPauses:        analytics.TasksWithPauses,
		AverageSessionsPerTask: analytics.AverageSessionsPerTask,
		PauseRate:              analytics.PauseRate,
	}, nil
}

func (a *workSessionAdapter) GetSessionAnalyticsByEpic(ctx context.Context, epicID int64, agentType *string) (*services.SessionAnalytics, error) {
	analytics, err := a.repo.GetSessionAnalyticsByEpic(ctx, epicID, agentType)
	if err != nil || analytics == nil {
		return nil, err
	}
	return &services.SessionAnalytics{
		TotalSessions:          analytics.TotalSessions,
		TotalDuration:          analytics.TotalDuration,
		AverageDuration:        analytics.AverageDuration,
		MedianDuration:         analytics.MedianDuration,
		TasksWithSessions:      analytics.TasksWithSessions,
		TasksWithPauses:        analytics.TasksWithPauses,
		AverageSessionsPerTask: analytics.AverageSessionsPerTask,
		PauseRate:              analytics.PauseRate,
	}, nil
}

// taskHistoryAdapter adapts *repository.TaskHistoryRepository to the services.TaskHistoryRepository interface.
type taskHistoryAdapter struct {
	repo *repository.TaskHistoryRepository //nolint:staticcheck // Deprecated: will migrate to EntityHistoryRepository
}

func (a *taskHistoryAdapter) GetHistoryByTaskKey(ctx context.Context, taskKey string) ([]*models.TaskHistory, error) {
	return a.repo.GetHistoryByTaskKey(ctx, taskKey) //nolint:staticcheck // Deprecated: will migrate to EntityHistoryRepository
}

func (a *taskHistoryAdapter) ListWithFilters(ctx context.Context, filters services.HistoryFilters) ([]*models.TaskHistory, error) {
	return a.repo.ListWithFilters(ctx, repository.HistoryFilters{ //nolint:staticcheck // Deprecated: will migrate to EntityHistoryRepository
		Agent:      filters.Agent,
		Since:      filters.Since,
		EpicKey:    filters.EpicKey,
		FeatureKey: filters.FeatureKey,
		OldStatus:  filters.OldStatus,
		NewStatus:  filters.NewStatus,
		Limit:      filters.Limit,
		Offset:     filters.Offset,
	})
}

// ServiceContainer holds all initialized services for HTTP handlers.
type ServiceContainer struct {
	TaskService       *services.TaskService
	FeatureService    *services.FeatureService
	EpicService       *services.EpicService
	BugService        *services.BugService
	ChangeCardService *services.ChangeCardService
	NoteService       *services.NoteService
	ContextService    *services.ContextService
	ResumeService     *services.ResumeService
	ViewerService     *services.ViewerService
	MutationService   *viewerapi.MutationService
	EditSvc           *services.EditService
	// TagService is constructed once and injected into every entity service
	// for tag attach/detach and tag_required_for enforcement.
	TagService      *services.TagService
	SearchService   *services.SearchService
	QuestionService *services.QuestionService
}

// WireServices constructs all services with their dependencies.
// This is the dependency injection root for the HTTP API and the shark web CLI command.
//
// Parameters:
//   - db: database connection (shared across all services)
//   - projectRoot: path to project root for workflow config
//
// Returns:
//   - *ServiceContainer: all services ready to inject into handlers
func WireServices(db *repository.DB, projectRoot string) *ServiceContainer {
	applyTemplateConfig(projectRoot)

	d := newWireDeps(db, projectRoot)
	c := &ServiceContainer{TagService: d.tagSvc}
	d.wireTaskAndQuestion(c)
	d.wireFeature(c)
	d.wireEpic(c)
	d.wireBugAndChangeCard(c)
	d.wireNoteContextResume(c)
	d.wireViewer(c)
	d.wireEditAndSearch(c)
	return c
}

func loadAdvanceGuardConfig(projectRoot string) config.AdvanceGuardConfig {
	cfgPath := filepath.Join(projectRoot, ".sharkconfig.json")
	mgr := config.NewManager(cfgPath)
	cfg, err := mgr.Load()
	if err != nil || cfg == nil {
		return config.AdvanceGuardConfig{}
	}
	return cfg.GetAdvanceGuard()
}

// loadBrowsableFoldersConfig returns dashboard navigation folders configured
// for this project. Path safety remains the ViewerService's responsibility,
// where each path is checked against the project root before exposure.
func loadBrowsableFoldersConfig(projectRoot string) []config.BrowsableFolder {
	cfgPath := filepath.Join(projectRoot, ".sharkconfig.json")
	mgr := config.NewManager(cfgPath)
	cfg, err := mgr.Load()
	if err != nil || cfg == nil {
		return nil
	}
	return cfg.GetBrowsableFolders()
}

// loadAuthTokenFileConfig returns the expanded database.auth_token_file path
// from .sharkconfig.json so ViewerService and EditService can block it if it
// resolves inside projectRoot. Empty values and direct JWT tokens are skipped.
func loadAuthTokenFileConfig(projectRoot string) string {
	data, err := os.ReadFile(filepath.Join(projectRoot, ".sharkconfig.json"))
	if err != nil {
		return ""
	}
	var raw struct {
		Database *struct {
			AuthTokenFile string `json:"auth_token_file"`
		} `json:"database"`
	}
	if err := json.Unmarshal(data, &raw); err != nil || raw.Database == nil {
		return ""
	}
	tokenFile := os.ExpandEnv(raw.Database.AuthTokenFile)
	if strings.HasPrefix(strings.TrimSpace(tokenFile), "eyJ") {
		return ""
	}
	return tokenFile
}
