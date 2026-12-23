package services

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/jwwelbor/shark-task-manager/internal/models"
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

// cascadeLeg identifies the starting ancestor leg for an aggregate refresh.
type cascadeLeg string

const (
	// cascadeLegFeature starts aggregate refresh at the feature leg (task trigger).
	cascadeLegFeature cascadeLeg = "feature"
	// cascadeLegEpic skips the feature leg and starts at the epic leg (feature trigger).
	cascadeLegEpic cascadeLeg = "epic"
)

// cascadeTrigger describes what fired an aggregate refresh or parent reopen so
// the audit row records the triggering entity and action consistently.
type cascadeTrigger struct {
	triggerKey  string            // e.g. "E07-F01-003"
	triggerKind string            // "regression", "creation", "deletion", etc.
	triggerType models.EntityType // models.EntityTypeTask or models.EntityTypeFeature
	startLeg    cascadeLeg        // cascadeLegFeature or cascadeLegEpic
	featureID   int64             // feature to refresh when startLeg == cascadeLegFeature
	epicID      int64             // epic to refresh when startLeg == cascadeLegEpic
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
