package db

import (
	"database/sql"
	"fmt"
)

// migrateV38StepRuns upgrades a v37 database to Schema v38 inside the caller's
// transaction by creating the step_runs provenance table, its two indexes, and
// its key-based polymorphic cascade delete triggers (TD-05, REQ-F-016, REQ-NF-006).
// Pre-existing work_sessions and entity_history rows are never modified or backfilled.
func migrateV38StepRuns(tx *sql.Tx) error {
	if tx == nil {
		return fmt.Errorf("migration v38: transaction is required")
	}
	idxs := stepRunsIndexStatements()
	trigs := stepRunsCascadeTriggerStatements()
	stmts := make([]namedSQL, 0, 1+len(idxs)+len(trigs))
	stmts = append(stmts, namedSQL{"table step_runs", baselineStepRunsTableSQL})
	stmts = append(stmts, idxs...)
	stmts = append(stmts, trigs...)
	if err := execStatements(tx, stmts); err != nil {
		return fmt.Errorf("migration v38 (step_runs): %w", err)
	}
	if err := setSchemaVersionIfNeededExec(tx, 38); err != nil {
		return fmt.Errorf("migration v38 (set schema version): %w", err)
	}
	return nil
}
