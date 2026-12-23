package services

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

// EntityHistoryTxRecorder writes history rows inside a caller-owned transaction.
type EntityHistoryTxRecorder interface {
	CreateTx(ctx context.Context, tx *sql.Tx, history *models.EntityHistory) error
}

// levelWorkflow is the narrow per-level workflow interface required when
// resolving parent reopen targets. Satisfied by *workflow.Service after
// ForLevel scoping.
type levelWorkflow interface {
	IsTerminalStatus(status string) bool
	GetTerminalStatuses() []string
	PrimaryAggregationStatus() (string, error)
	GetInitialStatusString() string
}

// cascadeTrigger describes what fired an aggregate refresh or parent reopen so
// the audit row records the triggering entity and action consistently.
type cascadeTrigger struct {
	triggerKey  string            // e.g. "E07-F01-003"
	triggerKind string            // "regression", "creation", "deletion", etc.
	triggerType models.EntityType // models.EntityTypeTask or models.EntityTypeFeature
}

// buildAutoReopenNotes produces the structured notes string for an auto-reopen
// history row:
//
//	auto_reopen: triggered by <triggerKey> <triggerKind> (<triggerType>)
//	auto_reopen: triggered by <triggerKey> <triggerKind> (<triggerType>) [fallback: <fallbackKind>]
func buildAutoReopenNotes(trigger cascadeTrigger, fallbackKind string) string {
	base := fmt.Sprintf("auto_reopen: triggered by %s %s (%s)",
		trigger.triggerKey, trigger.triggerKind, trigger.triggerType)
	if fallbackKind != "" {
		return base + " [fallback: " + fallbackKind + "]"
	}
	return base
}

func isWorkflowTerminalNormalized(wf *workflow.Service, status string) bool {
	return wf != nil && wf.IsTerminalStatus(wf.NormalizeStatus(status))
}

func isWorkflowTerminalRegression(wf *workflow.Service, fromStatus, toStatus string) bool {
	return wf != nil && isWorkflowTerminalNormalized(wf, fromStatus) && !isWorkflowTerminalNormalized(wf, toStatus)
}
