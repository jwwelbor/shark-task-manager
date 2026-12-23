// Package services provides the business logic layer for the shark task manager.
package services

import (
	"context"
	"fmt"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/entityhistory"
	questionrepo "github.com/jwwelbor/shark-task-manager/internal/repository/question"
	"github.com/jwwelbor/shark-task-manager/internal/repository/task"
)

// maxInt is used as a sentinel "infinity" when sorting entities with optional execution_order.
const maxInt = int(^uint(0) >> 1)

// viewerFileSizeLimit is the maximum number of bytes read from an entity file.
// Reads are capped at this value + 1 so that the service can detect oversized
// files without reading them fully into memory.
const viewerFileSizeLimit = 2 * 1024 * 1024 // 2 MiB

// SecurityError is returned by ViewerService.File when a path-traversal attack
// is detected (i.e. the resolved file path lies outside the project root).
type SecurityError struct {
	Path string
}

func (e *SecurityError) Error() string {
	return fmt.Sprintf("path %q is outside the project root (possible traversal attack)", e.Path)
}

// FileTooLargeError is returned by ViewerService.File when an entity file
// exceeds the 2 MiB read limit.
type FileTooLargeError struct {
	Path     string
	LimitMiB int
}

func (e *FileTooLargeError) Error() string {
	return fmt.Sprintf("file %q exceeds the %d MiB read limit", e.Path, e.LimitMiB)
}

// ----- Repository interfaces for ViewerService -----

// ViewerEpicRepository is the minimal epic repository interface used by ViewerService.
type ViewerEpicRepository interface {
	List(ctx context.Context, status *models.EpicStatus) ([]*models.Epic, error)
	CountByStatus(ctx context.Context) (map[string]int, error)
}

// ViewerFeatureRepository is the minimal feature repository interface used by ViewerService.
type ViewerFeatureRepository interface {
	List(ctx context.Context) ([]*models.Feature, error)
	ListByEpic(ctx context.Context, epicID int64) ([]*models.Feature, error)
	GetByKey(ctx context.Context, key string) (*models.Feature, error)
	CountByStatus(ctx context.Context) (map[string]int, error)
}

// ViewerTaskRepository is the minimal task repository interface used by ViewerService.
type ViewerTaskRepository interface {
	List(ctx context.Context) ([]*models.Task, error)
	ListByFeature(ctx context.Context, featureID int64) ([]*models.Task, error)
	GetByKey(ctx context.Context, key string) (*models.Task, error)
	CountByStatus(ctx context.Context) (map[string]int, error)
	CountBlocked(ctx context.Context) (int, error)
	// ListByFeatureWithViewerRelationships returns tasks for a feature with pre-resolved relationship JSON.
	// Used by FeatureTasks (the lazy-load endpoint that replaced inline embedding in Hierarchy — see B017).
	ListByFeatureWithViewerRelationships(ctx context.Context, featureID int64) ([]*models.ViewerTaskWithRelationships, error)
	// CountsByFeature returns total and blocked task counts per feature in a single
	// aggregate query. Used by the hierarchy endpoint (B017) so full task rows are
	// never embedded in the hierarchy payload (E27-F02 REQ-F-002 lazy-load contract).
	CountsByFeature(ctx context.Context) (map[int64]task.FeatureTaskCounts, error)
	// FeatureIDsForTaskIDs returns the distinct feature IDs containing any of
	// the given task IDs. Used by the hierarchy tag-filter prune logic (B017):
	// when tasks are not embedded in the hierarchy, this maps tag-matched task
	// IDs back to their parent features so feature-level prune decisions can
	// still honor task-level tag matches.
	FeatureIDsForTaskIDs(ctx context.Context, taskIDs []int64) (map[int64]struct{}, error)
}

// ViewerBugRepository is the minimal bug repository interface used by ViewerService.
type ViewerBugRepository interface {
	CountByStatus(ctx context.Context) (map[string]int, error)
	CountBySeverity(ctx context.Context) (map[string]int, error)
}

// ViewerChangeCardRepository is the minimal change-card repository interface used by ViewerService.
type ViewerChangeCardRepository interface {
	CountByStatus(ctx context.Context) (map[string]int, error)
}

// ViewerEntityHistoryRepository is the entity-history query interface used by ViewerService.
// It exposes both per-entity lookup and the cross-entity recent-activity method
// that is implemented by T-E27-F02-001.
//
// ListRecentAcrossEntities uses the entityhistory package types directly so that the
// concrete *entityhistory.EntityHistoryRepository satisfies this interface without
// any adapter.
type ViewerEntityHistoryRepository interface {
	ListByEntity(ctx context.Context, entityType models.EntityType, entityID int64) ([]*models.EntityHistory, error)
	ListRecentAcrossEntities(ctx context.Context, opts entityhistory.ListRecentAcrossEntitiesOptions) ([]*entityhistory.RecentActivityRow, error)
}

// BulkEntityDoc is a document linked to an entity, returned by ViewerEntityDocRepository.ListAll.
type BulkEntityDoc struct {
	EntityType string
	EntityID   int64
	Title      string
	FilePath   string
}

// ViewerEntityDocRepository is the minimal interface for bulk-loading all entity-linked documents.
// It is optional — ViewerService degrades gracefully if nil.
type ViewerEntityDocRepository interface {
	ListAll(ctx context.Context) ([]*BulkEntityDoc, error)
}

// ViewerEntityNoteRepository is the minimal note repository interface used by ViewerService.Notes.
// It is optional — ViewerService degrades gracefully if nil (Notes returns empty slice).
type ViewerEntityNoteRepository interface {
	GetByEntity(ctx context.Context, entityType models.EntityType, entityID int64) ([]*models.EntityNote, error)
}

// ViewerEntityDocByEntityRepository is the minimal interface for loading documents for a single entity.
// It is optional — ViewerService degrades gracefully if nil (RelatedDocs returns empty slice).
type ViewerEntityDocByEntityRepository interface {
	ListForEntity(ctx context.Context, entityType models.EntityType, entityID int64) ([]*models.Document, error)
}

// ViewerIdeaRepository is the minimal idea repository interface used by ViewerService.
// It is optional — ViewerService degrades gracefully if nil (ideas section omitted from Summary).
type ViewerIdeaRepository interface {
	ListAll(ctx context.Context) ([]*models.Idea, error)
	GetByKey(ctx context.Context, key string) (*models.Idea, error)
}

// ViewerBugListRepository lists all bugs for the hierarchy sidebar.
// It is optional — ViewerService degrades gracefully if nil (bugs section omitted from Hierarchy).
// Also used by resolveEntityID for bug history lookups.
//
// includeTerminal mirrors the CLI `bug list --all` flag: when false, terminal-status
// bugs (resolved, wont_fix, duplicate) are excluded at the repository layer.
type ViewerBugListRepository interface {
	ListAll(ctx context.Context, includeTerminal bool) ([]*models.Bug, error)
	GetByKey(ctx context.Context, key string) (*models.Bug, error)
}

// ViewerChangeCardListRepository lists all change cards for the hierarchy sidebar.
// It is optional — ViewerService degrades gracefully if nil (change cards section omitted from Hierarchy).
// Also used by resolveFilePath and resolveEntityID for change card lookups.
//
// includeTerminal mirrors the CLI `change list --all` flag: when false, terminal-status
// change cards (completed, declined) are excluded at the repository layer.
type ViewerChangeCardListRepository interface {
	ListAll(ctx context.Context, includeTerminal bool) ([]*models.ChangeCard, error)
	GetByKey(ctx context.Context, key string) (*models.ChangeCard, error)
}

// ViewerTechDebtRepository lists tech-debt entities for the hierarchy sidebar and dashboard summary.
// It is optional — ViewerService degrades gracefully if nil (tech-debt sections omitted).
// Also used by resolveFilePath and resolveEntityID for tech-debt lookups.
type ViewerTechDebtRepository interface {
	ListAll(ctx context.Context) ([]*models.TechDebt, error)
	GetByKey(ctx context.Context, key string) (*models.TechDebt, error)
	CountByStatus(ctx context.Context) (map[string]int, error)
}

// ViewerQuestionRepository resolves Question records for the existing generic
// viewer read paths. It deliberately exposes no focused Question query API;
// F01 only extends the established key-based viewer surfaces.
type ViewerQuestionRepository interface {
	GetByKey(ctx context.Context, key string) (*models.Question, error)
	List(ctx context.Context, filter questionrepo.QuestionListFilter) ([]*models.Question, error)
}

// TagReader is the narrow consumer contract that ViewerService needs from TagService.
// *services.TagService satisfies it. Defined here so the viewer service can be tested
// with an in-memory mock without importing the full tag package chain.
// (REQ-F-015, ADR-F06-3)
type TagReader interface {
	ListTags(ctx context.Context) ([]*models.Tag, error)
	EntityIDsByTags(ctx context.Context, entityType models.EntityType, names []string, op TagQueryOp) ([]int64, error)
	AttachedTagNamesByIDs(ctx context.Context, entityType models.EntityType, entityIDs []int64) (map[int64][]string, error)
}
