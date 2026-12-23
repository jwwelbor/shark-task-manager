package services

import (
	"context"
	"fmt"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

// DisplayEpicRepository is the interface DisplayService needs for epic data access.
type DisplayEpicRepository interface {
	GetByKey(ctx context.Context, key string) (*models.Epic, error)
	GetFeatureProgressDataByEpic(ctx context.Context, epicID int64) ([]repository.FeatureProgressData, error)
	GetFeatureStatusRollup(ctx context.Context, epicID int64) (map[string]int, error)
	GetTaskStatusRollup(ctx context.Context, epicID int64) (map[string]int, error)
}

// DisplayFeatureRepository is the interface DisplayService needs for feature data access.
type DisplayFeatureRepository interface {
	GetByKey(ctx context.Context, key string) (*models.Feature, error)
	ListByEpic(ctx context.Context, epicID int64) ([]*models.Feature, error)
	GetTaskStatusBreakdown(ctx context.Context, featureID int64) (map[models.TaskStatus]int, error)
}

// DisplayTaskRepository is the interface DisplayService needs for task data access.
type DisplayTaskRepository interface {
	GetTaskCountForFeature(ctx context.Context, featureID int64) (int, error)
	ListBlockedTasksByEpic(ctx context.Context, epicKey string, blockedStatuses []string) ([]*models.Task, error)
	ListByFeature(ctx context.Context, featureID int64) ([]*models.Task, error)
}

// DisplayNoteRepository is the interface DisplayService needs for note data access.
type DisplayNoteRepository interface {
	GetByEntity(ctx context.Context, entityType models.EntityType, entityID int64) ([]*models.EntityNote, error)
}

// DisplayTemplateEnrichmentRepository is the interface DisplayService needs for template enrichment data access.
type DisplayTemplateEnrichmentRepository interface {
	GetEpicEnrichment(ctx context.Context, epicID int64) (*config.TemplateEnrichmentData, error)
	GetFeatureEnrichment(ctx context.Context, featureID int64) (*config.TemplateEnrichmentData, error)
	GetTaskEnrichment(ctx context.Context, taskID int64) (*config.TemplateEnrichmentData, error)
}

// DisplayMode indicates whether an entity is in planning or aggregation mode
type DisplayMode string

const (
	// DisplayModePlanning means the entity has its own workflow status (not aggregating children)
	DisplayModePlanning DisplayMode = "planning"
	// DisplayModeAggregation means the entity derives progress from children
	DisplayModeAggregation DisplayMode = "aggregation"
)

// WorkflowPosition represents where an entity is in its workflow
type WorkflowPosition struct {
	Statuses      []string `json:"statuses"`
	CurrentIndex  int      `json:"current_index"`
	CurrentStatus string   `json:"current_status"`
}

// FeatureDisplayItem represents a feature in the epic's feature list
type FeatureDisplayItem struct {
	Feature   *models.Feature `json:"feature"`
	TaskCount int             `json:"task_count"`
	Mode      DisplayMode     `json:"display_mode"`
	Phase     string          `json:"phase,omitempty"`
}

// EpicDisplayInfo contains all data needed to render an epic's details
type EpicDisplayInfo struct {
	Epic *models.Epic `json:"epic"`
	Mode DisplayMode  `json:"display_mode"`

	// Planning mode fields
	Phase            string            `json:"phase,omitempty"`
	PhaseDescription string            `json:"phase_description,omitempty"`
	WorkflowPosition *WorkflowPosition `json:"workflow_position,omitempty"`

	// Aggregation mode fields
	Progress        float64              `json:"progress_pct,omitempty"`
	Features        []FeatureDisplayItem `json:"features,omitempty"`
	FeatureRollup   map[string]int       `json:"feature_status_rollup,omitempty"`
	TaskRollup      map[string]int       `json:"task_status_rollup,omitempty"`
	BlockedTasks    []*models.Task       `json:"impediments,omitempty"`
	ApprovalBacklog int                  `json:"approval_backlog_count,omitempty"`
	RelatedDocs     []*models.Document   `json:"related_documents,omitempty"`

	// Common fields
	Notes              []*models.EntityNote    `json:"notes,omitempty"`
	ContextData        *models.ContextData     `json:"context_data,omitempty"`
	ResolvedPath       string                  `json:"path,omitempty"`
	Filename           string                  `json:"filename,omitempty"`
	StatusSource       string                  `json:"status_source"`
	ValidTransitions   []string                `json:"valid_transitions,omitempty"`
	OrchestratorAction *config.PopulatedAction `json:"orchestrator_action,omitempty"`
}

// FeatureDisplayInfo contains all data needed to render a feature's details
type FeatureDisplayInfo struct {
	Feature *models.Feature `json:"feature"`
	Mode    DisplayMode     `json:"display_mode"`

	// Planning mode fields
	Phase            string            `json:"phase,omitempty"`
	PhaseDescription string            `json:"phase_description,omitempty"`
	WorkflowPosition *WorkflowPosition `json:"workflow_position,omitempty"`

	// Aggregation mode fields
	Tasks           []*models.Task     `json:"tasks,omitempty"`
	StatusBreakdown []StatusCountItem  `json:"status_breakdown,omitempty"`
	RelatedDocs     []*models.Document `json:"related_documents,omitempty"`

	// Common fields
	Notes              []*models.EntityNote    `json:"notes,omitempty"`
	ContextData        *models.ContextData     `json:"context_data,omitempty"`
	ResolvedPath       string                  `json:"path,omitempty"`
	StatusSource       string                  `json:"status_source"`
	ValidTransitions   []string                `json:"valid_transitions,omitempty"`
	OrchestratorAction *config.PopulatedAction `json:"orchestrator_action,omitempty"`
}

// StatusCountItem is a simplified status count for JSON output
type StatusCountItem struct {
	Status string `json:"status"`
	Count  int    `json:"count"`
}

// DisplayServiceDeps holds the repository dependencies for DisplayService.
// All fields use narrow interfaces to enable testing with mock implementations.
type DisplayServiceDeps struct {
	EpicRepo               DisplayEpicRepository
	FeatureRepo            DisplayFeatureRepository
	TaskRepo               DisplayTaskRepository
	DocumentRepo           config.DocumentRepository
	NoteRepo               DisplayNoteRepository
	TaskRelRepo            config.TaskRelationshipRepository
	TemplateEnrichmentRepo DisplayTemplateEnrichmentRepository
	HistoryRepo            EpicHistoryLister
	ProjectRoot            string
}

// DisplayService encapsulates the planning-vs-aggregation display logic.
// It determines whether an entity should show its own workflow position
// or aggregated child progress based on workflow configuration.
type DisplayService struct {
	deps            DisplayServiceDeps
	epicWorkflow    *config.WorkflowConfig
	featureWorkflow *config.WorkflowConfig
	workflowSvc     *workflow.Service
}

// NewDisplayService creates a new DisplayService with pre-wired dependencies.
// Callers are responsible for constructing and injecting all repository dependencies.
// It loads level-specific workflow configurations from workflowSvc.
func NewDisplayService(deps DisplayServiceDeps, workflowSvc *workflow.Service) *DisplayService {
	return &DisplayService{
		deps:            deps,
		epicWorkflow:    workflowSvc.ForLevel(workflow.LevelEpic).GetWorkflow(),
		featureWorkflow: workflowSvc.ForLevel(workflow.LevelFeature).GetWorkflow(),
		workflowSvc:     workflowSvc,
	}
}

// DetermineEpicDisplayMode checks the epic's current status against workflow config
// to decide if it should show planning or aggregation mode.
func (s *DisplayService) DetermineEpicDisplayMode(epic *models.Epic) DisplayMode {
	return s.determineDisplayMode(string(epic.Status), s.epicWorkflow)
}

// DetermineEpicDisplayModeByStatus checks an epic status string against workflow config
// to decide planning vs aggregation mode. No database access required.
func (s *DisplayService) DetermineEpicDisplayModeByStatus(status string) DisplayMode {
	return s.determineDisplayMode(status, s.epicWorkflow)
}

// GetEpicPhase returns the workflow phase for an epic status, or empty string if unavailable.
func (s *DisplayService) GetEpicPhase(status string) string {
	if s.epicWorkflow == nil {
		return ""
	}
	if meta, found := s.epicWorkflow.GetStatusMetadata(status); found {
		return meta.Phase
	}
	return ""
}

// DetermineFeatureDisplayMode checks the feature's current status against workflow config
// to decide if it should show planning or aggregation mode.
func (s *DisplayService) DetermineFeatureDisplayMode(feature *models.Feature) DisplayMode {
	return s.determineDisplayMode(string(feature.Status), s.featureWorkflow)
}

// GetFeaturePhase returns the workflow phase for a feature status, or empty string if unavailable.
func (s *DisplayService) GetFeaturePhase(status string) string {
	if s.featureWorkflow == nil {
		return ""
	}
	if meta, found := s.featureWorkflow.GetStatusMetadata(status); found {
		return meta.Phase
	}
	return ""
}

// determineDisplayMode is the core algorithm for deciding planning vs aggregation.
func (s *DisplayService) determineDisplayMode(currentStatus string, wfCfg *config.WorkflowConfig) DisplayMode {
	if wfCfg == nil {
		return DisplayModeAggregation
	}

	// Check if current status is in _aggregation_ special statuses
	aggStatuses, exists := wfCfg.SpecialStatuses[config.AggregationStatusKey]
	if exists {
		for _, aggStatus := range aggStatuses {
			if strings.EqualFold(aggStatus, currentStatus) {
				return DisplayModeAggregation
			}
		}
	}

	// Check is_planning from status metadata
	meta, found := wfCfg.GetStatusMetadata(currentStatus)
	if found && meta.IsPlanning {
		return DisplayModePlanning
	}

	// Default: aggregation (includes terminal statuses like completed)
	return DisplayModeAggregation
}

// BuildWorkflowPosition constructs the workflow position data for display.
func (s *DisplayService) BuildWorkflowPosition(currentStatus string, wfCfg *config.WorkflowConfig) *WorkflowPosition {
	if wfCfg == nil {
		return nil
	}

	// Build ordered status list from status_flow keys
	// Use a topological ordering approach: start from _start_ statuses and follow transitions
	ordered := buildOrderedStatuses(wfCfg)

	currentIdx := -1
	for i, st := range ordered {
		if strings.EqualFold(st, currentStatus) {
			currentIdx = i
			break
		}
	}

	return &WorkflowPosition{
		Statuses:      ordered,
		CurrentIndex:  currentIdx,
		CurrentStatus: currentStatus,
	}
}

// buildOrderedStatuses creates a linear ordering of statuses from the workflow.
// It follows the "happy path" (first transition at each step) from start to terminal.
func buildOrderedStatuses(wfCfg *config.WorkflowConfig) []string {
	if wfCfg == nil {
		return nil
	}

	// Find start status
	startStatuses, exists := wfCfg.SpecialStatuses[config.StartStatusKey]
	if !exists || len(startStatuses) == 0 {
		return nil
	}

	// Build the "happy path" by following first transitions
	wfSvc := workflow.NewServiceFromMultiLevel(&config.MultiLevelWorkflow{Task: wfCfg}).ForLevel(workflow.LevelTask)
	seen := make(map[string]bool)
	var ordered []string
	current := startStatuses[0] //shark:ordered _start_ preserves the author's declaration order

	for {
		if seen[current] {
			break
		}
		seen[current] = true
		ordered = append(ordered, current)

		transitions, ok := wfCfg.StatusFlow[current]
		if !ok || len(transitions) == 0 {
			break
		}

		// Follow first transition (happy path), skip special statuses
		next := nextHappyStatus(transitions, wfSvc)
		if next == "" {
			break
		}
		current = next
	}

	return ordered
}

func nextHappyStatus(transitions []string, wfSvc *workflow.Service) string {
	for _, t := range transitions {
		if isSkippedHappyStatus(t, wfSvc) {
			continue
		}
		return t
	}
	return ""
}

func isSkippedHappyStatus(status string, wfSvc *workflow.Service) bool {
	if wfSvc.IsParkingStatus(status) || wfSvc.IsBlockedStatus(status) {
		return true
	}
	meta := wfSvc.GetStatusMetadata(status)
	if meta.ExcludeFromProgress || strings.EqualFold(meta.Phase, "paused") {
		return true
	}
	return (meta.Phase == "" || strings.EqualFold(meta.Phase, "any")) && isLegacySkippedHappyStatus(status, wfSvc)
}

func isLegacySkippedHappyStatus(status string, wfSvc *workflow.Service) bool {
	return (len(wfSvc.GetStatusesByPhase("blocked")) == 0 && strings.EqualFold(status, "blocked")) ||
		(len(wfSvc.GetStatusesByPhase("paused")) == 0 && strings.EqualFold(status, "on_hold"))
}

// GetEpicDisplayInfo assembles all data needed to display an epic.
func (s *DisplayService) GetEpicDisplayInfo(ctx context.Context, epicKey string) (*EpicDisplayInfo, error) {
	epic, err := s.deps.EpicRepo.GetByKey(ctx, epicKey)
	if err != nil {
		return nil, fmt.Errorf("failed to get epic: %w", err)
	}

	mode := s.DetermineEpicDisplayMode(epic)

	info := &EpicDisplayInfo{
		Epic: epic,
		Mode: mode,
	}

	if mode == DisplayModePlanning {
		if err := s.populateEpicPlanningInfo(ctx, info); err != nil {
			return nil, err
		}
	} else {
		if err := s.populateEpicAggregationInfo(ctx, info); err != nil {
			return nil, err
		}
	}

	// Populate valid transitions
	info.ValidTransitions = s.workflowSvc.ForLevel(workflow.LevelEpic).GetValidTransitions(string(epic.Status))
	if info.ValidTransitions == nil {
		info.ValidTransitions = []string{}
	}

	// Populate orchestrator action for both modes
	info.OrchestratorAction = s.ResolveEpicAction(ctx, epic)

	return info, nil
}

// GetFeatureDisplayInfo assembles all data needed to display a feature.
func (s *DisplayService) GetFeatureDisplayInfo(ctx context.Context, featureKey string) (*FeatureDisplayInfo, error) {
	feature, err := s.deps.FeatureRepo.GetByKey(ctx, featureKey)
	if err != nil {
		return nil, fmt.Errorf("failed to get feature: %w", err)
	}

	mode := s.DetermineFeatureDisplayMode(feature)

	info := &FeatureDisplayInfo{
		Feature: feature,
		Mode:    mode,
	}

	if mode == DisplayModePlanning {
		if err := s.populateFeaturePlanningInfo(ctx, info); err != nil {
			return nil, err
		}
	} else {
		if err := s.populateFeatureAggregationInfo(ctx, info); err != nil {
			return nil, err
		}
	}

	// Populate valid transitions
	info.ValidTransitions = s.workflowSvc.ForLevel(workflow.LevelFeature).GetValidTransitions(string(feature.Status))
	if info.ValidTransitions == nil {
		info.ValidTransitions = []string{}
	}

	// Populate orchestrator action for both modes
	info.OrchestratorAction = s.ResolveFeatureAction(ctx, feature)

	return info, nil
}

// populateEpicPlanningInfo fills in planning-mode fields for an epic.
// It also fetches features so they are visible even in planning mode.
func (s *DisplayService) populateEpicPlanningInfo(ctx context.Context, info *EpicDisplayInfo) error {
	status := string(info.Epic.Status)
	meta, found := s.epicWorkflow.GetStatusMetadata(status)

	info.StatusSource = "workflow"

	if found {
		info.Phase = meta.Phase
		info.PhaseDescription = meta.Description
	}

	info.WorkflowPosition = s.BuildWorkflowPosition(status, s.epicWorkflow)

	// Always fetch features so they're visible even in planning mode
	featureItems, err := s.buildEpicFeatureItems(ctx, info.Epic.ID)
	if err != nil {
		return err
	}
	info.Features = featureItems
	info.Notes = s.fetchEntityNotes(ctx, models.EntityTypeEpic, info.Epic.ID)
	info.ContextData = parseOptionalContextData(info.Epic.ContextData)
	info.RelatedDocs = s.fetchEpicRelatedDocs(ctx, info.Epic.ID)
	return nil
}

func (s *DisplayService) buildEpicFeatureItems(ctx context.Context, epicID int64) ([]FeatureDisplayItem, error) {
	features, err := s.deps.FeatureRepo.ListByEpic(ctx, epicID)
	if err != nil {
		return nil, fmt.Errorf("failed to list features: %w", err)
	}
	items := make([]FeatureDisplayItem, 0, len(features))
	for _, feature := range features {
		taskCount, err := s.deps.TaskRepo.GetTaskCountForFeature(ctx, feature.ID)
		if err != nil {
			taskCount = 0
		}
		featureMode := s.DetermineFeatureDisplayMode(feature)
		featurePhase := ""
		if featureMode == DisplayModePlanning {
			if meta, found := s.featureWorkflow.GetStatusMetadata(string(feature.Status)); found {
				featurePhase = meta.Phase
			}
		}
		items = append(items, FeatureDisplayItem{
			Feature:   feature,
			TaskCount: taskCount,
			Mode:      featureMode,
			Phase:     featurePhase,
		})
	}
	return items, nil
}

func (s *DisplayService) fetchEntityNotes(ctx context.Context, entityType models.EntityType, entityID int64) []*models.EntityNote {
	if s.deps.NoteRepo != nil {
		if notes, err := s.deps.NoteRepo.GetByEntity(ctx, entityType, entityID); err == nil && notes != nil {
			return notes
		}
	}
	return make([]*models.EntityNote, 0)
}

func parseOptionalContextData(raw *string) *models.ContextData {
	if raw == nil || *raw == "" {
		return nil
	}
	cd, err := models.FromJSON(*raw)
	if err != nil {
		return nil
	}
	return cd
}

func (s *DisplayService) fetchEpicRelatedDocs(ctx context.Context, epicID int64) []*models.Document {
	if docs, err := s.deps.DocumentRepo.ListForEpic(ctx, epicID); err == nil && docs != nil {
		return docs
	}
	return make([]*models.Document, 0)
}
