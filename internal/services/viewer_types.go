// Package services provides the business logic layer for the shark task manager.
package services

import (
	"context"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/models"
)

// TagDTO is the narrow projection of models.Tag that the viewer exposes.
// Names are normalized lowercase-ASCII (enforced at F03 add-time).
// (REQ-F-001)
type TagDTO struct {
	Name string `json:"name"`
}

// TagsResponse is the response type for ViewerService.Tags.
// Tags is always a non-nil slice (may be empty) to satisfy AC-01 and ADR-F06-2.
type TagsResponse struct {
	Tags []TagDTO `json:"tags"`
}

// HierarchyOptions carries filter options for ViewerService.Hierarchy.
// Nil/zero values mean "no filter" — identical to pre-F06 behavior.
// (REQ-F-010, ADR-F06-5)
type HierarchyOptions struct {
	Tags            []string // empty → no filter (AC-04 still applies)
	IncludeTerminal bool     // mirror CLI --all: when false, hide terminal-status bugs/change cards at the repo layer
}

// FlatEntity is a lightweight summary of a non-hierarchical entity (bug, change card, tech debt, idea)
// used in the hierarchy sidebar flat sections.
type FlatEntity struct {
	Key         string   `json:"key"`
	Title       string   `json:"title"`
	Status      string   `json:"status"`
	StatusColor string   `json:"status_color"`
	Tags        []string `json:"tags"`           // NEW (REQ-F-003); always non-nil (ADR-F06-2)
	Size        *int     `json:"size,omitempty"` // E27-F11 (REQ-F-001, REQ-F-002, REQ-F-008)
	dbID        int64    // unexported; used for tag decoration and filter. Not serialized.
}

// ----- Request / Response types -----

// StatusColorInfo carries workflow-derived display metadata for a single status bucket.
type StatusColorInfo struct {
	Status         string  `json:"status"`
	Count          int     `json:"count"`
	Color          string  `json:"color"`
	Phase          string  `json:"phase"`
	ProgressWeight float64 `json:"progress_weight"`
}

// SummaryEntityCounts holds per-status counts for one entity type.
type SummaryEntityCounts struct {
	Total    int               `json:"total"`
	ByStatus []StatusColorInfo `json:"by_status"`
}

// SummaryTaskCounts extends SummaryEntityCounts with a blocked count.
type SummaryTaskCounts struct {
	SummaryEntityCounts
	BlockedCount int `json:"blocked_count"`
}

// SummaryBugCounts extends SummaryEntityCounts with severity counts.
type SummaryBugCounts struct {
	SummaryEntityCounts
	BySeverity map[string]int `json:"by_severity,omitempty"`
}

// SummaryResponse is the response type for ViewerService.Summary.
type SummaryResponse struct {
	Epics       SummaryEntityCounts  `json:"epics"`
	Features    SummaryEntityCounts  `json:"features"`
	Tasks       SummaryTaskCounts    `json:"tasks"`
	Bugs        SummaryBugCounts     `json:"bugs"`
	ChangeCards SummaryEntityCounts  `json:"change_cards"`
	TechDebts   *SummaryEntityCounts `json:"tech_debts,omitempty"`
	Ideas       *SummaryEntityCounts `json:"ideas,omitempty"`
}

// HierarchyDoc is a document linked to an epic or feature.
type HierarchyDoc struct {
	Title string `json:"title"`
	Path  string `json:"path"`
}

// HierarchyFeature is a feature with task counts and linked docs.
//
// Per E27-F02 REQ-F-002 / B017, full task data is NOT embedded in the hierarchy
// payload. Clients fetch tasks lazily via `GET /api/v1/viewer/features/{key}/tasks`
// when a feature is expanded. The hierarchy carries only `task_count` and
// `blocked_count` so the sidebar can render summary stats without bulk-loading
// every task on initial page load.
type HierarchyFeature struct {
	*models.Feature
	TaskCount    int             `json:"task_count"`
	BlockedCount int             `json:"blocked_count"`
	StatusColor  string          `json:"status_color"`
	StatusPhase  string          `json:"status_phase"`
	Docs         []*HierarchyDoc `json:"docs"`
	Tags         []string        `json:"tags"` // NEW (REQ-F-003); always non-nil (ADR-F06-2)
}

// HierarchyEpic is an epic with its child features and linked docs embedded.
type HierarchyEpic struct {
	*models.Epic
	Features    []*HierarchyFeature `json:"features"`
	StatusColor string              `json:"status_color"`
	StatusPhase string              `json:"status_phase"`
	Docs        []*HierarchyDoc     `json:"docs"`
	Tags        []string            `json:"tags"` // NEW (REQ-F-003); always non-nil (ADR-F06-2)
}

// HierarchyResponse is the response type for ViewerService.Hierarchy.
type HierarchyResponse struct {
	ProjectName string           `json:"project_name"`
	Epics       []*HierarchyEpic `json:"epics"`
	Questions   []*FlatEntity    `json:"questions,omitempty"`
	Bugs        []*FlatEntity    `json:"bugs,omitempty"`
	ChangeCards []*FlatEntity    `json:"change_cards,omitempty"`
	TechDebts   []*FlatEntity    `json:"tech_debts,omitempty"`
	Ideas       []*FlatEntity    `json:"ideas,omitempty"`
}

// HistoryResponse is the response type for ViewerService.History.
type HistoryResponse struct {
	EntityType models.EntityType       `json:"entity_type"`
	EntityKey  string                  `json:"entity_key"`
	Records    []*models.EntityHistory `json:"records"`
}

// NoteDTO is a single note item returned by ViewerService.Notes.
// Only the six fields documented in REQ-F-020 AC-020.3 are exposed;
// metadata and updated_at are intentionally omitted.
type NoteDTO struct {
	ID        int64  `json:"id"`
	NoteType  string `json:"note_type"`
	Content   string `json:"content"`
	CreatedBy string `json:"created_by,omitempty"`
	CreatedAt string `json:"created_at"`
}

// NotesResponse is the response type for ViewerService.Notes.
// Notes is always a non-nil slice (may be empty) to satisfy AC-020.1.
type NotesResponse struct {
	EntityType models.EntityType `json:"entity_type"`
	EntityKey  string            `json:"entity_key"`
	Notes      []NoteDTO         `json:"notes"`
}

// RelatedDocDTO is a single related document returned by ViewerService.RelatedDocs.
type RelatedDocDTO struct {
	ID       int64  `json:"id"`
	Title    string `json:"title"`
	FilePath string `json:"file_path"`
}

// RelatedDocsResponse is the response type for ViewerService.RelatedDocs.
// Docs is always a non-nil slice (may be empty) to satisfy AC-021.1.
type RelatedDocsResponse struct {
	EntityType models.EntityType `json:"entity_type"`
	EntityKey  string            `json:"entity_key"`
	Docs       []RelatedDocDTO   `json:"docs"`
}

// FileResponse is the response type for ViewerService.File.
type FileResponse struct {
	Exists  bool   `json:"exists"`
	Content string `json:"content,omitempty"`
	Path    string `json:"path,omitempty"` // relative path under project root
}

// FolderFileEntry is one entry returned by ViewerService.FolderFiles.
type FolderFileEntry struct {
	Name  string `json:"name"`
	Path  string `json:"path"` // relative to project root
	IsDir bool   `json:"is_dir"`
	// Size is omitted when metadata is unavailable. A present zero represents a
	// real zero-byte file.
	Size *int64 `json:"size,omitempty"`
}

// FolderFilesResponse is the response type for ViewerService.FolderFiles.
type FolderFilesResponse struct {
	DirPath string             `json:"dir_path"` // relative to project root
	Entries []*FolderFileEntry `json:"entries"`
}

// NavFolder is one folder rendered as a top-level dashboard navigation group.
type NavFolder struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	Path   string `json:"path"`
	Source string `json:"source"`
	Exists bool   `json:"exists"`
}

// NavFoldersResponse is the ordered navigation-folder contract for the viewer.
// Folders is always non-nil so JSON responses use [] rather than null.
type NavFoldersResponse struct {
	Folders []NavFolder `json:"folders"`
}

// FeatureTaskOptions carries filters and pagination for ViewerService.FeatureTasks.
type FeatureTaskOptions struct {
	Status  string // empty = no filter
	Agent   string // empty = no filter
	Blocked *bool  // nil = no filter
	Limit   int    // 0 = use default (200); >500 = clamped to 500
	Offset  int
	Tags    []string // NEW (REQ-F-008); empty → no tag filter
}

// ViewerTask decorates models.Task with workflow-derived display metadata and
// relationship data for the client-side dependency block (REQ-F-008).
type ViewerTask struct {
	*models.Task
	StatusColor   string                `json:"status_color"`
	StatusPhase   string                `json:"status_phase"`
	Relationships []ViewerRelatedEntity `json:"relationships"` // From entity_relationships (all cross-entity links)
	Tags          []string              `json:"tags"`          // NEW (REQ-F-003); always non-nil (ADR-F06-2)
}

// ViewerRelatedEntity represents a single relationship edge from a task's
// perspective, including the other entity's type and key so cross-entity
// links render correctly in the viewer UI.
type ViewerRelatedEntity struct {
	Direction        string                        `json:"direction"`         // "outgoing" | "incoming"
	RelationshipType models.EntityRelationshipType `json:"relationship_type"` // e.g. "depends_on", "related_to"
	EntityType       models.EntityType             `json:"entity_type"`       // e.g. "task", "bug", "feature"
	EntityKey        string                        `json:"entity_key"`        // resolved key of the related entity
}

// FeatureTasksResponse is the response type for ViewerService.FeatureTasks.
type FeatureTasksResponse struct {
	FeatureKey string        `json:"feature_key"`
	Total      int           `json:"total"` // pre-filter count
	Tasks      []*ViewerTask `json:"tasks"`
}

// RecentActivityOptions carries filter/pagination options for ViewerService.RecentActivity.
type RecentActivityOptions struct {
	// Limit caps the number of rows returned. 0 → default 50; >200 → clamped to 200.
	Limit int
	// Offset is reserved for future client-side pagination (not forwarded to the repository).
	Offset int
	// EntityType optionally restricts results to a single entity type (e.g. "task", "epic").
	// Empty string means all entity types are included.
	EntityType string
	// Since optionally restricts results to activity recorded after this time.
	// nil means no lower-bound time filter.
	Since *time.Time
}

// ActivityRecord is one recent activity entry returned by ViewerService.RecentActivity.
// It wraps entityhistory.RecentActivityRow which already includes the entity key and title
// from the INNER JOIN query executed by the repository.
type ActivityRecord struct {
	EntityType string    `json:"entity_type"`
	Key        string    `json:"key"`
	Title      string    `json:"title"`
	FromStatus string    `json:"from_status,omitempty"`
	ToStatus   string    `json:"to_status"`
	ChangedAt  time.Time `json:"changed_at"`
}

// RecentActivityResponse is the response type for ViewerService.RecentActivity.
type RecentActivityResponse struct {
	Records []*ActivityRecord `json:"records"`
}

// WorkflowStatusMeta is metadata for one status in a workflow level.
type WorkflowStatusMeta struct {
	Name           string  `json:"name"`
	Color          string  `json:"color"`
	Phase          string  `json:"phase"`
	ProgressWeight float64 `json:"progress_weight"`
	SprintBucket   *string `json:"sprint_bucket,omitempty"`
}

// WorkflowTransitionMeta describes one valid status transition.
type WorkflowTransitionMeta struct {
	From      string `json:"from"`
	To        string `json:"to"`
	Direction string `json:"direction"` // "forward", "backward", "lateral"
}

// WorkflowLevelMeta holds status and transition metadata for one entity level.
type WorkflowLevelMeta struct {
	Level       string                   `json:"level"`
	Statuses    []WorkflowStatusMeta     `json:"statuses"`
	Transitions []WorkflowTransitionMeta `json:"transitions"`
}

// WorkflowMetaResponse is the response type for ViewerService.WorkflowMeta.
type WorkflowMetaResponse struct {
	Levels map[string]*WorkflowLevelMeta `json:"levels"`
}

// SprintOverviewResponse is the viewer-facing bundle for the Sprint Overview subview.
// It composes the current sprint identity, backlog state, readiness, capacity, and
// optional analytics summary into one read-only payload.
type SprintOverviewResponse struct {
	Sprint    *models.Sprint       `json:"sprint"`
	Backlog   *SprintBacklog       `json:"backlog"`
	Readiness *SprintReadiness     `json:"readiness"`
	Capacity  []CapacityRow        `json:"capacity"`
	Catalog   *SprintCatalog       `json:"catalog,omitempty"`
	Summary   *SprintSummaryResult `json:"summary,omitempty"`
}

// SprintReportResponse is the viewer-facing bundle for the Sprint Report subview.
// It composes burndown, velocity, and summary analytics for the current sprint.
type SprintReportResponse struct {
	Sprint   *models.Sprint       `json:"sprint"`
	Burndown *BurndownResult      `json:"burndown"`
	Velocity *VelocityResult      `json:"velocity"`
	Catalog  *SprintCatalog       `json:"catalog,omitempty"`
	Summary  *SprintSummaryResult `json:"summary"`
}

// SprintCatalog groups sprints for the viewer sidebar tree.
type SprintCatalog struct {
	Active   []*models.Sprint `json:"active"`
	Upcoming []*models.Sprint `json:"upcoming"`
	Archived []*models.Sprint `json:"archived"`
}

// ViewerSprintService is the narrow viewer-facing contract needed to compose sprint
// overview and planning data without importing the full CLI/service stack into tests.
type ViewerSprintService interface {
	ListSprints(ctx context.Context, filters *SprintListFilters) ([]*models.Sprint, error)
	GetSprint(ctx context.Context, key string) (*models.Sprint, error)
	GetSprintBacklog(ctx context.Context, sprintKey string, opts BacklogOptions) (*SprintBacklog, error)
	GetSprintReadiness(ctx context.Context, key string) (*SprintReadiness, error)
	GetSprintCapacity(ctx context.Context, key string) ([]CapacityRow, error)
	PlanSprint(ctx context.Context, key string) (*SprintPlanView, error)
}

// ViewerSprintAnalyticsService is the narrow viewer-facing contract needed to compose
// sprint reporting data without importing the full CLI/service stack into tests.
type ViewerSprintAnalyticsService interface {
	GetBurndown(ctx context.Context, sprintKey string) (*BurndownResult, error)
	GetVelocity(ctx context.Context, n int) (*VelocityResult, error)
	GetSummary(ctx context.Context, sprintKey string, detailed bool) (*SprintSummaryResult, error)
}

var (
	_ ViewerSprintService          = (*SprintService)(nil)
	_ ViewerSprintAnalyticsService = (*SprintAnalyticsService)(nil)
)
