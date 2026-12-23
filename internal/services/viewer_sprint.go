// Package services provides the business logic layer for the shark task manager.
package services

import (
	"context"
	"fmt"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

func (s *ViewerService) resolveSprint(ctx context.Context, key string) (*models.Sprint, error) {
	if s.sprintSvc == nil {
		return nil, fmt.Errorf("viewer sprint: sprint service not wired")
	}

	normalized := strings.ToUpper(strings.TrimSpace(key))
	if normalized != "" {
		sprintEntity, err := s.sprintSvc.GetSprint(ctx, normalized)
		if err != nil {
			return nil, fmt.Errorf("viewer sprint: failed to load sprint %q: %w", normalized, err)
		}
		return sprintEntity, nil
	}

	// Prefer an execution sprint; fall back to planning if none exists.
	sprintWorkflow := s.workflowSvc.ForLevel(workflow.LevelSprint)
	statuses := append([]string{}, sprintWorkflow.GetStatusesByPhase("execution")...)
	statuses = append(statuses, sprintWorkflow.GetStatusesByPhase("planning")...)
	for _, status := range statuses {
		sprints, err := s.sprintSvc.ListSprints(ctx, &SprintListFilters{Status: status})
		if err != nil {
			return nil, fmt.Errorf("viewer sprint: failed to list %s sprint: %w", status, err)
		}
		if len(sprints) > 0 {
			return sprints[0], nil
		}
	}
	return nil, fmt.Errorf("sprint not found: no execution or planning sprint found")
}

func (s *ViewerService) buildSprintCatalog(ctx context.Context) (*SprintCatalog, error) {
	if s.sprintSvc == nil {
		return nil, fmt.Errorf("viewer sprint: sprint service not wired")
	}

	sprintWorkflow := s.workflowSvc.ForLevel(workflow.LevelSprint)
	activeStatuses := append([]string{}, sprintWorkflow.GetStatusesByPhase("execution")...)
	activeStatuses = append(activeStatuses, sprintWorkflow.GetStatusesByPhase("review")...)
	upcomingStatuses := sprintWorkflow.GetStatusesByPhase("planning")
	archivedStatuses := sprintWorkflow.GetStatusesByPhase("done")

	catalog := &SprintCatalog{
		Active:   []*models.Sprint{},
		Upcoming: []*models.Sprint{},
		Archived: []*models.Sprint{},
	}

	loadInto := func(statuses []string, target *[]*models.Sprint) error {
		for _, status := range statuses {
			sprints, err := s.sprintSvc.ListSprints(ctx, &SprintListFilters{Status: status})
			if err != nil {
				return fmt.Errorf("viewer sprint: failed to list %s sprints: %w", status, err)
			}
			*target = append(*target, sprints...)
		}
		return nil
	}

	if err := loadInto(activeStatuses, &catalog.Active); err != nil {
		return nil, err
	}
	if err := loadInto(upcomingStatuses, &catalog.Upcoming); err != nil {
		return nil, err
	}
	if err := loadInto(archivedStatuses, &catalog.Archived); err != nil {
		return nil, err
	}

	return catalog, nil
}

// SprintOverview returns the current sprint's operational bundle for the Overview subview.
// It composes the sprint identity, backlog/status buckets, readiness, capacity, and optional
// analytics summary from the existing sprint services.
func (s *ViewerService) SprintOverview(ctx context.Context, key string) (*SprintOverviewResponse, error) {
	sprintEntity, err := s.resolveSprint(ctx, key)
	if err != nil {
		return nil, err
	}
	catalog, err := s.buildSprintCatalog(ctx)
	if err != nil {
		return nil, err
	}

	// View:"grouped" ensures backlog.groups is always populated so the viewer sidebar
	// can aggregate items by status_category into the four display buckets (ready,
	// in_progress, blocked, done) via SPRINT_BUCKET_MAP.  Without this, active sprints
	// default to the "ordered" view which populates backlog.items instead of
	// backlog.groups, leaving all sidebar bucket counts at zero.
	backlog, err := s.sprintSvc.GetSprintBacklog(ctx, sprintEntity.Key, BacklogOptions{View: "grouped"})
	if err != nil {
		return nil, fmt.Errorf("viewer sprint overview: failed to load backlog: %w", err)
	}

	readiness, err := s.sprintSvc.GetSprintReadiness(ctx, sprintEntity.Key)
	if err != nil {
		return nil, fmt.Errorf("viewer sprint overview: failed to load readiness: %w", err)
	}

	capacity, err := s.sprintSvc.GetSprintCapacity(ctx, sprintEntity.Key)
	if err != nil {
		return nil, fmt.Errorf("viewer sprint overview: failed to load capacity: %w", err)
	}

	// Summary is only available for completed/archived sprints; skip it for others.
	var summary *SprintSummaryResult
	if s.sprintAnalyticsSvc != nil {
		if s.isSprintSummaryStatus(string(sprintEntity.Status)) {
			summary, err = s.sprintAnalyticsSvc.GetSummary(ctx, sprintEntity.Key, false)
			if err != nil {
				return nil, fmt.Errorf("viewer sprint overview: failed to load summary: %w", err)
			}
		}
	}

	return &SprintOverviewResponse{
		Sprint:    sprintEntity,
		Backlog:   backlog,
		Readiness: readiness,
		Capacity:  capacity,
		Catalog:   catalog,
		Summary:   summary,
	}, nil
}

// SprintPlan returns the planning bundle for the Plan subview.
// It delegates to the existing SprintService.PlanSprint composition.
func (s *ViewerService) SprintPlan(ctx context.Context, key string) (*SprintPlanView, error) {
	sprintEntity, err := s.resolveSprint(ctx, key)
	if err != nil {
		return nil, err
	}
	catalog, err := s.buildSprintCatalog(ctx)
	if err != nil {
		return nil, err
	}

	view, err := s.sprintSvc.PlanSprint(ctx, sprintEntity.Key)
	if err != nil {
		return nil, fmt.Errorf("viewer sprint plan: failed to load plan: %w", err)
	}
	view.Catalog = catalog
	return view, nil
}

// SprintReport returns the reporting bundle for the Report subview.
// It composes burndown, velocity, and summary analytics from the sprint analytics service.
func (s *ViewerService) SprintReport(ctx context.Context, key string) (*SprintReportResponse, error) {
	sprintEntity, err := s.resolveSprint(ctx, key)
	if err != nil {
		return nil, err
	}
	catalog, err := s.buildSprintCatalog(ctx)
	if err != nil {
		return nil, err
	}
	if s.sprintAnalyticsSvc == nil {
		return nil, fmt.Errorf("viewer sprint report: sprint analytics service not wired")
	}

	burndown, err := s.sprintAnalyticsSvc.GetBurndown(ctx, sprintEntity.Key)
	if err != nil {
		return nil, fmt.Errorf("viewer sprint report: failed to load burndown: %w", err)
	}

	velocity, err := s.sprintAnalyticsSvc.GetVelocity(ctx, 6)
	if err != nil {
		return nil, fmt.Errorf("viewer sprint report: failed to load velocity: %w", err)
	}

	summary, err := s.sprintAnalyticsSvc.GetSummary(ctx, sprintEntity.Key, false)
	if err != nil {
		if s.isSprintSummaryStatus(string(sprintEntity.Status)) {
			return nil, fmt.Errorf("viewer sprint report: failed to load summary: %w", err)
		}
		summary = nil // summary not yet available for in-progress sprints
	}

	return &SprintReportResponse{
		Sprint:   sprintEntity,
		Burndown: burndown,
		Velocity: velocity,
		Catalog:  catalog,
		Summary:  summary,
	}, nil
}

func (s *ViewerService) isSprintSummaryStatus(status string) bool {
	meta := s.workflowSvc.ForLevel(workflow.LevelSprint).GetStatusMetadata(status)
	return meta.Phase == "done"
}
