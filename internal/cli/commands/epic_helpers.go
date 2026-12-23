package commands

import (
	"context"
	"path/filepath"
	"sort"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

type epicMutationServicer interface {
	GetEpic(ctx context.Context, key string) (*models.Epic, error)
	GetEpicWithTags(ctx context.Context, key string) (*models.Epic, []string, error)
	GetFeatures(ctx context.Context, epicKey string) ([]*models.Feature, error)
	CreateEpic(ctx context.Context, input services.CreateEpicInput) (*models.Epic, error)
	UpdateEpic(ctx context.Context, key string, updates services.EpicUpdates) (*models.Epic, error)
	DeleteEpic(ctx context.Context, key string) error
	RenameKey(ctx context.Context, oldKey, newKey string) error
	CompleteEpic(ctx context.Context, epicKey string, force bool, agentID string) (*services.EpicCompleteResult, error)
}

var epicSvcOverride epicMutationServicer

func getEpicMutationService() epicMutationServicer {
	if epicSvcOverride != nil {
		return epicSvcOverride
	}
	return cli.GetEpicService()
}

// EpicWithProgress wraps an Epic with its calculated progress.
type EpicWithProgress struct {
	*models.Epic
	ProgressPct float64 `json:"progress_pct"`
}

// FeatureWithDetails wraps a Feature with task count.
type FeatureWithDetails struct {
	*models.Feature
	TaskCount  int    `json:"task_count"`
	IsPlanning bool   `json:"is_planning,omitempty"`
	Phase      string `json:"phase,omitempty"`
}

// EpicTemplateData holds data for epic template rendering.
type EpicTemplateData struct {
	EpicKey     string
	EpicSlug    string
	Title       string
	Description string
	FilePath    string
	Date        string
}

// EpicGetData holds all data needed to display an epic's details.
type EpicGetData struct {
	ResolvedPath         string
	DirPath              string
	Filename             string
	EpicProgress         float64
	FeaturesWithDetails  []FeatureWithDetails
	RelatedDocs          []*models.Document
	FeatureRollup        map[string]int
	TaskRollup           map[string]int
	BlockedTasks         []*models.Task
	ApprovalBacklogCount int
	EpicNotes            []*models.EntityNote
	EpicContext          *models.ContextData
	WorkflowCfg          *config.WorkflowConfig
}

// getRelativePath converts an absolute path to relative path from project root.
func getRelativePath(absPath string, projectRoot string) string {
	relPath, err := filepath.Rel(projectRoot, absPath)
	if err != nil {
		return absPath
	}
	return relPath
}

// sortEpics sorts epics by the specified field.
func sortEpics(epics []EpicWithProgress, sortBy string) {
	switch sortBy {
	case "progress":
		sort.Slice(epics, func(i, j int) bool {
			return epics[i].ProgressPct < epics[j].ProgressPct
		})
	case "status":
		statusOrder := map[models.EpicStatus]int{
			models.EpicStatusDraft:     1,
			models.EpicStatusActive:    2,
			models.EpicStatusCompleted: 3,
			models.EpicStatusArchived:  4,
		}
		sort.Slice(epics, func(i, j int) bool {
			return statusOrder[epics[i].Status] < statusOrder[epics[j].Status]
		})
	default:
		sort.Slice(epics, func(i, j int) bool {
			return epics[i].Key < epics[j].Key
		})
	}
}

// resolveEpicPlanningPath resolves the file path for an epic in planning mode.
// Returns the relative path or empty string if resolution fails.
func resolveEpicPlanningPath(ctx context.Context, epicKey string) string {
	projectRoot, _ := cli.FindProjectRoot()
	if projectRoot == "" {
		return ""
	}
	epicSvc := cli.GetEpicService()
	absPath, err := epicSvc.ResolveEpicPath(ctx, epicKey, projectRoot)
	if err != nil {
		return ""
	}
	return getRelativePath(absPath, projectRoot)
}
