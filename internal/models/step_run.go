package models

import (
	"fmt"
	"strings"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/modelclass"
)

// StepRunResult represents the closed lifecycle state of a step_runs row (spec §1.3).
type StepRunResult string

const (
	StepRunResultRunning       StepRunResult = "running"
	StepRunResultSucceeded     StepRunResult = "succeeded"
	StepRunResultPreworkFailed StepRunResult = "prework_failed"
	StepRunResultPartwayFailed StepRunResult = "partway_failed"
)

// StepRunRecordedBy identifies whether a step_runs row was recorded by `shark run`
// or `shark claim --route`.
type StepRunRecordedBy string

const (
	StepRunRecordedByRun   StepRunRecordedBy = "run"
	StepRunRecordedByClaim StepRunRecordedBy = "claim"
)

// StepRunIndependence records the independence classification written at insert time (spec §2.3).
type StepRunIndependence string

const (
	StepRunIndependenceNotRequired           StepRunIndependence = "not_required"
	StepRunIndependenceVerified              StepRunIndependence = "verified"
	StepRunIndependenceUnverifiedSingleRoute StepRunIndependence = "unverified_single_route"
	StepRunIndependenceUnverifiedUnknown     StepRunIndependence = "unverified_unknown_model"
	StepRunIndependenceOverridden            StepRunIndependence = "overridden"
)

// StepRun represents a single execution attempt recorded in the step_runs table (Schema v38).
type StepRun struct {
	ID             int64               `json:"id" db:"id"`
	EntityType     EntityType          `json:"entity_type" db:"entity_type"`
	EntityKey      string              `json:"entity_key" db:"entity_key"`
	Step           string              `json:"step" db:"step"`
	Attempt        int                 `json:"attempt" db:"attempt"`
	Launcher       string              `json:"launcher" db:"launcher"`
	RequestedModel string              `json:"requested_model" db:"requested_model"`
	ReportedModel  string              `json:"reported_model" db:"reported_model"`
	ModelClass     string              `json:"model_class" db:"model_class"`
	RouteSource    string              `json:"route_source" db:"route_source"`
	RecordedBy     StepRunRecordedBy   `json:"recorded_by" db:"recorded_by"`
	SessionID      string              `json:"session_id" db:"session_id"`
	RunID          string              `json:"run_id" db:"run_id"`
	Result         StepRunResult       `json:"result" db:"result"`
	FailureClass   string              `json:"failure_class" db:"failure_class"`
	OutputTokens   *int                `json:"output_tokens,omitempty" db:"output_tokens"`
	Independence   StepRunIndependence `json:"independence" db:"independence"`
	OverrideReason string              `json:"override_reason" db:"override_reason"`
	StartedAt      time.Time           `json:"started_at" db:"started_at"`
	EndedAt        *time.Time          `json:"ended_at,omitempty" db:"ended_at"`
}

// AllStepRunResults returns a copy of all closed step_runs.result values (spec §1.3).
func AllStepRunResults() []StepRunResult {
	return []StepRunResult{
		StepRunResultRunning,
		StepRunResultSucceeded,
		StepRunResultPreworkFailed,
		StepRunResultPartwayFailed,
	}
}

// StepRunAuthorClassification maps every closed step_runs.result value to whether
// it counts as authored work for independence checks (spec §1.3, REQ-F-023).
// Every state is listed explicitly with no default catch-all.
func StepRunAuthorClassification() map[StepRunResult]bool {
	return map[StepRunResult]bool{
		StepRunResultRunning:       true,
		StepRunResultSucceeded:     true,
		StepRunResultPartwayFailed: true,
		StepRunResultPreworkFailed: false,
	}
}

// IsValid reports whether r is a valid closed StepRunResult value.
func (r StepRunResult) IsValid() bool {
	switch r {
	case StepRunResultRunning, StepRunResultSucceeded, StepRunResultPreworkFailed, StepRunResultPartwayFailed:
		return true
	default:
		return false
	}
}

// IsTerminal reports whether r is one of the three terminal StepRunResult states.
func (r StepRunResult) IsTerminal() bool {
	switch r {
	case StepRunResultSucceeded, StepRunResultPreworkFailed, StepRunResultPartwayFailed:
		return true
	default:
		return false
	}
}

// IsValid reports whether rb is a valid StepRunRecordedBy value.
func (rb StepRunRecordedBy) IsValid() bool {
	return rb == StepRunRecordedByRun || rb == StepRunRecordedByClaim
}

// IsValid reports whether ind is a valid StepRunIndependence value.
func (ind StepRunIndependence) IsValid() bool {
	switch ind {
	case StepRunIndependenceNotRequired,
		StepRunIndependenceVerified,
		StepRunIndependenceUnverifiedSingleRoute,
		StepRunIndependenceUnverifiedUnknown,
		StepRunIndependenceOverridden:
		return true
	default:
		return false
	}
}

func isValidStepRunLauncher(launcher string) bool {
	return launcher == "claude" || launcher == "codex" || launcher == "agy"
}

func isValidStepRunRouteSource(source string) bool {
	return source == "flag" || source == "config_step" || source == "workflow_step"
}

// Validate checks structural invariants for a StepRun before persistence.
func (sr *StepRun) Validate() error {
	if sr == nil {
		return fmt.Errorf("step run is required")
	}
	if !ValidEntityTypes[sr.EntityType] {
		return fmt.Errorf("invalid entity_type %q", sr.EntityType)
	}
	if strings.TrimSpace(sr.EntityKey) == "" {
		return fmt.Errorf("entity_key is required")
	}
	if strings.TrimSpace(sr.Step) == "" {
		return fmt.Errorf("step is required")
	}
	if sr.Attempt < 1 {
		return fmt.Errorf("attempt must be >= 1, got %d", sr.Attempt)
	}
	return sr.validateRouteAndLifecycle()
}

func (sr *StepRun) validateRouteAndLifecycle() error {
	if !isValidStepRunLauncher(sr.Launcher) {
		return fmt.Errorf("invalid launcher %q", sr.Launcher)
	}
	if sr.ModelClass != "" && !modelclass.IsValid(sr.ModelClass) {
		return fmt.Errorf("invalid model_class %q", sr.ModelClass)
	}
	if !isValidStepRunRouteSource(sr.RouteSource) {
		return fmt.Errorf("invalid route_source %q", sr.RouteSource)
	}
	if !sr.RecordedBy.IsValid() {
		return fmt.Errorf("invalid recorded_by %q", sr.RecordedBy)
	}
	if !sr.Result.IsValid() {
		return fmt.Errorf("invalid result %q", sr.Result)
	}
	if sr.Result == StepRunResultRunning && sr.EndedAt != nil {
		return fmt.Errorf("ended_at must be nil while result is running")
	}
	if !sr.Independence.IsValid() {
		return fmt.Errorf("invalid independence %q", sr.Independence)
	}
	return nil
}
