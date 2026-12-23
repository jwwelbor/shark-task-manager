package services

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/entitytype"
	"github.com/jwwelbor/shark-task-manager/internal/repository/sprint"
)

// ---------------------------------------------------------------------------
// GetSprintBacklog types and method — T-E19-F03-006
// ---------------------------------------------------------------------------

// BacklogOptions carries filter parameters for the backlog view.
// EntityType is "" for all types; "task", "bug", "change_card", "tech_debt" to filter.
// BlockedOnly limits results to entities in a blocked-equivalent workflow status.
// View selects the display mode: "ordered" (pull-queue sorted by sprint_order ASC NULLS LAST)
// or "grouped" (current grouped-by-status behavior). If View is "" the service applies a
// default: "ordered" for active sprints, "grouped" for all other statuses.
type BacklogOptions struct {
	EntityType       string // "" = all types
	BlockedOnly      bool
	View             string // "ordered" | "grouped" | "" (auto-detect from sprint status)
	IncludeCompleted bool   // when true, terminal-status items are included in ordered view
}

// SprintBacklog is the return value of GetSprintBacklog.
type SprintBacklog struct {
	SprintKey         string             `json:"sprint_key"`
	SprintName        string             `json:"sprint_name"`
	TotalCount        int                `json:"total_count"`
	CompletedCount    int                `json:"completed_count"`
	CompletionPercent float64            `json:"completion_percent"`
	Groups            []*BacklogGroup    `json:"groups,omitempty"` // populated in grouped view only
	Items             []*BacklogItemView `json:"items,omitempty"`  // populated in ordered view only
	View              string             `json:"view"`             // "ordered" | "grouped"
}

// BacklogGroup is a set of entities sharing the same status category.
type BacklogGroup struct {
	StatusCategory string             `json:"status_category"` // e.g., "in_progress", "todo", "completed", "blocked"
	Items          []*BacklogItemView `json:"items"`
}

// BacklogItemView is the CLI-friendly projection of a BacklogItem.
type BacklogItemView struct {
	EntityType        string         `json:"entity_type"`
	EntityID          int64          `json:"-"` // internal only, used to match admission overrides
	Key               string         `json:"key"`
	Title             string         `json:"title"`
	Status            string         `json:"status"`
	AgentType         string         `json:"agent_type,omitempty"`
	Priority          int            `json:"priority,omitempty"`
	ExecutionOrder    *int           `json:"execution_order,omitempty"`
	Size              *int           `json:"size,omitempty"`
	AssignedAt        time.Time      `json:"assigned_at,omitempty"`
	DaysBlocked       int            `json:"days_blocked,omitempty"`     // For --blocked view
	SprintOrder       *int           `json:"sprint_order,omitempty"`     // nullable; nil = unordered
	Position          *int           `json:"position,omitempty"`         // 1-based dense rank in ordered view; set even when SprintOrder is nil
	SprintKey         string         `json:"sprint_key,omitempty"`       // set by GetNextTask only
	SelectionReason   string         `json:"selection_reason,omitempty"` // set by GetNextTask only
	RequiresExpansion bool           `json:"requires_expansion,omitempty"`
	PortfolioEpicKey  string         `json:"portfolio_epic_key,omitempty"`
	ExcludedByReason  map[string]int `json:"excluded_by_reason,omitempty"`
}

// ReorderTarget specifies where to move an assignment within the sprint.
// Exactly one of Position, Top, or Bottom must be set; all three set at once
// is a programming error caught by ReorderAssignment at service entry.
type ReorderTarget struct {
	Position *int // 1-based target position; nil if Top or Bottom is set
	Top      bool // move to position 1
	Bottom   bool // move to position max+1 (last)
}

var sprintAssignableWorkflowLevels = []string{
	entitytype.WorkflowTask,
	entitytype.WorkflowBug,
	entitytype.WorkflowChange,
	entitytype.WorkflowTechDebt,
	entitytype.WorkflowFeature,
	entitytype.WorkflowEpic,
}

// validBacklogEntityTypes is the allowlist of storage entity types accepted by
// GetSprintBacklog's EntityType filter. The service validates against this set
// before passing to the repository to prevent invalid values from reaching the
// UNION query.
var validBacklogEntityTypes = func() map[string]bool {
	result := make(map[string]bool, len(sprintAssignableWorkflowLevels))
	for _, level := range sprintAssignableWorkflowLevels {
		result[normalizeBacklogEntityType(level)] = true
	}
	return result
}()

func normalizeBacklogEntityType(raw string) string {
	normalized := entitytype.WorkflowLevelOrSelf(raw)
	if normalized == entitytype.WorkflowChange {
		return "change_card"
	}
	return normalized
}

// GetSprintBacklog returns all entities assigned to a sprint.
//
// View modes (controlled by opts.View):
//   - "ordered":  Items array sorted by sprint_order ASC NULLS LAST, then execution_order, priority,
//     assigned_at. Groups is nil. Each item gets a 1-based dense-rank Position field.
//   - "grouped":  Items is nil. Groups is populated by status category (existing behavior).
//   - "":         Defaults to "ordered" when sprint is active; "grouped" otherwise.
//
// The method:
//  1. Resolves the sprint by key.
//  2. Determines the effective view mode from opts.View + sprint.Status.
//  3. Validates the optional entity-type filter (returns error for invalid types).
//  4. Asks workflow.Service for the blocked-status set when BlockedOnly=true.
//  5. Calls repo.ListBacklog to fetch raw items.
//  6. Builds view-mode output: ordered items list OR grouped-by-status map.
//  7. Computes CompletionPercent as float64 (completed / total * 100); returns 0.0 when total=0.
//
// The blocked-status set is delegated to workflow.Service so that custom workflow
// configurations with non-standard "blocked" status names are handled correctly.
func (s *SprintService) GetSprintBacklog(ctx context.Context, sprintKey string, opts BacklogOptions) (*SprintBacklog, error) {
	// Step 1: Resolve sprint
	sprintEntity, err := s.repo.GetByKey(ctx, sprintKey)
	if err != nil {
		return nil, fmt.Errorf("failed to get sprint %s for backlog: %w", sprintKey, err)
	}

	// Step 2: Resolve effective view mode.
	effectiveView := s.resolveBacklogViewMode(opts.View, string(sprintEntity.Status))

	// Step 3: Validate entity type filter
	entityTypeFilter, err := validateBacklogEntityTypeFilter(opts.EntityType)
	if err != nil {
		return nil, err
	}

	// Step 4: Determine blocked statuses from workflow service (never hardcode "blocked")
	entityWorkflowIndex := newSprintEntityWorkflowIndex(s.workflowSvc)
	blockedStatuses := resolveBacklogBlockedStatuses(entityWorkflowIndex, opts.BlockedOnly)

	// Step 5: Fetch raw backlog items from repository
	items, err := s.repo.ListBacklog(ctx, sprintEntity.ID, entityTypeFilter, opts.BlockedOnly, blockedStatuses...)
	if err != nil {
		return nil, fmt.Errorf("failed to list backlog for sprint %s: %w", sprintKey, err)
	}
	items = filterBlockedBacklogItems(items, entityWorkflowIndex, opts.BlockedOnly)

	totalCount := len(items)
	completedCount := countCompletedBacklogItems(items, entityWorkflowIndex)
	completionPercent := computeCompletionPercent(completedCount, totalCount)

	backlog := &SprintBacklog{
		SprintKey:         sprintKey,
		SprintName:        sprintEntity.Name,
		TotalCount:        totalCount,
		CompletedCount:    completedCount,
		CompletionPercent: completionPercent,
		View:              effectiveView,
	}

	if effectiveView == "ordered" {
		backlog.Items = buildOrderedView(items)
	} else {
		backlog.Groups = buildGroupedView(items)
	}

	return backlog, nil
}

// buildOrderedView converts raw BacklogItems into a sorted Items slice for the ordered view.
// Sorting: sprint_order ASC NULLS LAST, then execution_order ASC NULLS LAST, priority ASC, assigned_at ASC.
// Each item receives a 1-based dense-rank Position field. Items with nil sprint_order receive a Position
// but their SprintOrder field remains nil (the two fields diverge — spec §3.2, TC-019).
func buildOrderedView(items []*sprint.BacklogItem) []*BacklogItemView {
	views := make([]*BacklogItemView, 0, len(items))
	for _, item := range items {
		views = append(views, backlogItemToView(item))
	}

	// Sort: sprint_order ASC NULLS LAST, execution_order ASC NULLS LAST, priority ASC, assigned_at ASC.
	sort.SliceStable(views, func(i, j int) bool {
		return compareBacklogItemViews(views[i], views[j])
	})

	// Assign 1-based dense-rank Position to all items; SprintOrder stays nil for unordered items.
	for i, v := range views {
		pos := i + 1
		v.Position = &pos
	}
	return views
}

func compareBacklogItemViews(a, b *BacklogItemView) bool {
	if cmp, decided := compareOptionalIntAscNullsLast(a.SprintOrder, b.SprintOrder); decided {
		return cmp < 0
	}
	if cmp, decided := compareOptionalIntAscNullsLast(a.ExecutionOrder, b.ExecutionOrder); decided {
		return cmp < 0
	}
	if a.Priority != b.Priority {
		return a.Priority < b.Priority
	}
	return a.AssignedAt.Before(b.AssignedAt)
}

// buildGroupedView groups raw BacklogItems by status category (existing behavior).
// Returns a slice of BacklogGroup in insertion order (stable across calls).
func buildGroupedView(items []*sprint.BacklogItem) []*BacklogGroup {
	groupOrder := make([]string, 0)
	groupMap := make(map[string]*BacklogGroup)

	for _, item := range items {
		v := backlogItemToView(item)

		category := item.Status
		if _, exists := groupMap[category]; !exists {
			groupMap[category] = &BacklogGroup{
				StatusCategory: category,
				Items:          []*BacklogItemView{},
			}
			groupOrder = append(groupOrder, category)
		}
		groupMap[category].Items = append(groupMap[category].Items, v)
	}

	groups := make([]*BacklogGroup, 0, len(groupOrder))
	for _, status := range groupOrder {
		groups = append(groups, groupMap[status])
	}
	return groups
}

// backlogItemToView converts a sprint.BacklogItem into a BacklogItemView.
// Position is not set here; it is assigned by buildOrderedView after sorting.
func backlogItemToView(item *sprint.BacklogItem) *BacklogItemView {
	v := &BacklogItemView{
		EntityType:     item.EntityType,
		EntityID:       item.EntityID,
		Key:            item.Key,
		Title:          item.Title,
		Status:         item.Status,
		Priority:       item.Priority,
		ExecutionOrder: item.ExecutionOrder,
		Size:           item.Size,
		AssignedAt:     item.AssignedAt,
		SprintOrder:    item.SprintOrder, // propagate nullable sprint_order
	}
	if item.AgentType != nil {
		v.AgentType = *item.AgentType
	}
	return v
}

func (s *SprintService) resolveBacklogViewMode(requestedView, status string) string {
	if requestedView != "" {
		return requestedView
	}
	executionStatuses := s.workflowSvc.GetStatusesByPhase("execution")
	if workflowStatusMatchesAny(s.workflowSvc, status, executionStatuses) {
		return "ordered"
	}
	return "grouped"
}

func validateBacklogEntityTypeFilter(entityType string) (*string, error) {
	if entityType == "" {
		return nil, nil
	}
	normalized := normalizeBacklogEntityType(entityType)
	if !validBacklogEntityTypes[normalized] {
		return nil, fmt.Errorf("invalid entity type %q: must be one of task, bug, change, change_card, tech_debt", entityType)
	}
	return &normalized, nil
}

func resolveBacklogBlockedStatuses(idx sprintEntityWorkflowIndex, blockedOnly bool) []string {
	if !blockedOnly {
		return nil
	}
	statuses := idx.blockedStatusVocabulary()
	if len(statuses) == 0 {
		return []string{"blocked"}
	}
	return statuses
}

func filterBlockedBacklogItems(items []*sprint.BacklogItem, idx sprintEntityWorkflowIndex, blockedOnly bool) []*sprint.BacklogItem {
	if !blockedOnly {
		return items
	}
	filtered := make([]*sprint.BacklogItem, 0, len(items))
	for _, item := range items {
		if idx.isBlocked(item.EntityType, item.Status) {
			filtered = append(filtered, item)
		}
	}
	return filtered
}

func countCompletedBacklogItems(items []*sprint.BacklogItem, idx sprintEntityWorkflowIndex) int {
	count := 0
	for _, item := range items {
		if idx.isSuccessfulCompletion(item.EntityType, item.Status) {
			count++
		}
	}
	return count
}

func computeCompletionPercent(completed, total int) float64 {
	if total <= 0 {
		return 0
	}
	return float64(completed) / float64(total) * 100.0
}
