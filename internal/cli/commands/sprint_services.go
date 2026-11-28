package commands

import (
	"context"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

// sprintLifecycleServicer defines the lifecycle-focused sprint operations used
// by create/get/list/update/start/close/archive commands.
type sprintLifecycleServicer interface {
	CreateSprint(ctx context.Context, input services.CreateSprintInput) (*models.Sprint, error)
	GetSprint(ctx context.Context, key string) (*models.Sprint, error)
	ListSprints(ctx context.Context, filters *services.SprintListFilters) ([]*models.Sprint, error)
	UpdateSprint(ctx context.Context, key string, updates services.UpdateSprintInput) (*models.Sprint, error)
	DeleteSprint(ctx context.Context, key string) error
	StartSprint(ctx context.Context, key string) (*models.Sprint, error)
	CloseSprint(ctx context.Context, key string) (*models.Sprint, error)
	CloseSprintWithCarryover(ctx context.Context, key string, mode services.CarryoverMode) (*services.SprintCloseResult, error)
	SubmitSprintGoalReview(ctx context.Context, input services.SubmitSprintGoalReviewInput) (*models.SprintGoalReview, error)
	ArchiveSprint(ctx context.Context, key string) (*models.Sprint, error)
	// CountNullSprintOrder returns the count of active assignments with sprint_order = NULL
	// for the given sprint. Used by runSprintStart to surface the REQ-F-009 soft warning.
	CountNullSprintOrder(ctx context.Context, sprintKey string) (int, error)
}

// sprintAssignmentServicer defines the assignment/backlog operations used by
// add/remove/backlog commands and bulk-add flows.
type sprintAssignmentServicer interface {
	// F03: entity assignment and backlog
	AddEntityToSprint(ctx context.Context, input services.AddEntityInput) (*models.SprintAssignment, *services.CapacityWarning, error)
	RemoveEntityFromSprint(ctx context.Context, sprintKey, entityKey string) error
	GetSprintBacklog(ctx context.Context, sprintKey string, opts services.BacklogOptions) (*services.SprintBacklog, error)
	BulkAddToSprint(ctx context.Context, input services.BulkAddInput) (*services.BulkAddResult, error)
	GetNextTask(ctx context.Context, agentType string) (*services.BacklogItemView, error)
	// F07: sprint-relative ordering
	ReorderAssignment(ctx context.Context, sprintKey, entityKey string, target services.ReorderTarget) (*models.SprintAssignment, []*models.SprintAssignment, error)
}

// sprintPlanningServicer defines the planning/readiness view commands.
type sprintPlanningServicer interface {
	PlanSprint(ctx context.Context, key string) (*services.SprintPlanView, error)
	GetSprintReadiness(ctx context.Context, key string) (*services.SprintReadiness, error)
}

// sprintCapacityServicer defines the sprint capacity commands.
type sprintCapacityServicer interface {
	SetSprintCapacity(ctx context.Context, input services.SetSprintCapacityInput) (*models.SprintCapacity, error)
	GetSprintCapacity(ctx context.Context, key string) ([]services.CapacityRow, error)
}

// sprintAnalyticsServicer defines the interface for sprint analytics operations used by CLI commands.
type sprintAnalyticsServicer interface {
	GetVelocity(ctx context.Context, n int) (*services.VelocityResult, error)
	GetBurndown(ctx context.Context, sprintKey string) (*services.BurndownResult, error)
	GetSummary(ctx context.Context, sprintKey string, detailed bool) (*services.SprintSummaryResult, error)
}

// sprintLifecycleSvcOverride is non-nil only during tests.
var sprintLifecycleSvcOverride sprintLifecycleServicer

// sprintAssignmentSvcOverride is non-nil only during tests.
var sprintAssignmentSvcOverride sprintAssignmentServicer

// sprintPlanningSvcOverride is non-nil only during tests.
var sprintPlanningSvcOverride sprintPlanningServicer

// sprintCapacitySvcOverride is non-nil only during tests.
var sprintCapacitySvcOverride sprintCapacityServicer

// sprintAnalyticsSvcOverride is non-nil only during tests.
var sprintAnalyticsSvcOverride sprintAnalyticsServicer

// getSprintLifecycleService returns the lifecycle service to use, preferring the test override.
func getSprintLifecycleService() sprintLifecycleServicer {
	if sprintLifecycleSvcOverride != nil {
		return sprintLifecycleSvcOverride
	}
	return cli.GetSprintService()
}

// getSprintAssignmentService returns the assignment service to use, preferring the test override.
func getSprintAssignmentService() sprintAssignmentServicer {
	if sprintAssignmentSvcOverride != nil {
		return sprintAssignmentSvcOverride
	}
	return cli.GetSprintService()
}

// getSprintPlanningService returns the planning service to use, preferring the test override.
func getSprintPlanningService() sprintPlanningServicer {
	if sprintPlanningSvcOverride != nil {
		return sprintPlanningSvcOverride
	}
	return cli.GetSprintService()
}

// getSprintCapacityService returns the capacity service to use, preferring the test override.
func getSprintCapacityService() sprintCapacityServicer {
	if sprintCapacitySvcOverride != nil {
		return sprintCapacitySvcOverride
	}
	return cli.GetSprintService()
}

// getSprintAnalyticsService returns the analytics service to use, preferring the test override.
func getSprintAnalyticsService() sprintAnalyticsServicer {
	if sprintAnalyticsSvcOverride != nil {
		return sprintAnalyticsSvcOverride
	}
	return cli.GetSprintAnalyticsService()
}
