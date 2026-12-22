package db

import (
	"database/sql"
	"errors"
	"fmt"
)

// taskHistoryPairMatchExpr is the single canonical 1-to-1 causal pairing
// predicate shared by all three CASE branches in UnmatchedTaskHistoryQuery.
// Uses exact 64-bit integer milliseconds (never float64 julianday subtraction)
// so exact +2.050s dual-write pairs are always included.
const taskHistoryPairMatchExpr = `e.changed_at = t.timestamp
				OR (
					(e.eh_ms - t.th_ms) BETWEEN 0 AND 2050
					AND NOT (
						t.th_is_last = 1
						AND e.eh_id != e.eh_last_id
						AND EXISTS (
							SELECT 1
							FROM tasks tk
							WHERE tk.id = t.task_id
							  AND tk.status = t.new_status
							  AND tk.status != e.eh_last_to_status
						)
					)
				)`

// UnmatchedTaskHistoryQuery returns task_history IDs (column th_id) that lack
// a 1-to-1 causally paired row in entity_history (entity_type = 'task').
// Metadata columns are intentionally omitted from the pairing key because
// TaskRepository.UpdateStatusIfCurrentTx writes blank metadata to task_history
// while EntityService populates them on entity_history.
const UnmatchedTaskHistoryQuery = `WITH RECURSIVE
th_ord AS MATERIALIZED (
	SELECT
		id AS th_id,
		task_id,
		COALESCE(NULLIF(old_status, ''), '') AS norm_from,
		new_status,
		timestamp,
		th_ms,
		ROW_NUMBER() OVER (
			PARTITION BY task_id, COALESCE(NULLIF(old_status, ''), ''), new_status
			ORDER BY th_ms, id
		) AS th_rn,
		CASE
			WHEN ROW_NUMBER() OVER (
				PARTITION BY task_id
				ORDER BY th_ms DESC, id DESC
			) = 1 THEN 1
			ELSE 0
		END AS th_is_last
	FROM (
		SELECT
			id,
			task_id,
			old_status,
			new_status,
			timestamp,
			CASE
				WHEN strftime('%s', timestamp) IS NOT NULL THEN
					CAST(strftime('%s', timestamp) AS INTEGER) * 1000
					+ CAST(substr(strftime('%f', timestamp), 4, 3) AS INTEGER)
			END AS th_ms
		FROM task_history
	)
),
eh_ord AS MATERIALIZED (
	SELECT
		id AS eh_id,
		entity_id,
		COALESCE(NULLIF(from_status, ''), '') AS norm_from,
		to_status,
		changed_at,
		eh_ms,
		LAST_VALUE(to_status) OVER (
			PARTITION BY entity_id
			ORDER BY eh_ms, id
			ROWS BETWEEN UNBOUNDED PRECEDING AND UNBOUNDED FOLLOWING
		) AS eh_last_to_status,
		LAST_VALUE(id) OVER (
			PARTITION BY entity_id
			ORDER BY eh_ms, id
			ROWS BETWEEN UNBOUNDED PRECEDING AND UNBOUNDED FOLLOWING
		) AS eh_last_id,
		ROW_NUMBER() OVER (
			PARTITION BY entity_id, COALESCE(NULLIF(from_status, ''), ''), to_status
			ORDER BY eh_ms, id
		) AS eh_rn
	FROM (
		SELECT
			id,
			entity_id,
			from_status,
			to_status,
			changed_at,
			CASE
				WHEN strftime('%s', changed_at) IS NOT NULL THEN
					CAST(strftime('%s', changed_at) AS INTEGER) * 1000
					+ CAST(substr(strftime('%f', changed_at), 4, 3) AS INTEGER)
			END AS eh_ms
		FROM entity_history
		WHERE entity_type = 'task'
	)
),
walk(task_id, norm_from, new_status, th_rn, eh_rn, matched_th_id) AS (
	SELECT t.task_id, t.norm_from, t.new_status, 1, 1, NULL
	FROM th_ord t
	INNER JOIN eh_ord e
		ON e.entity_id = t.task_id
	   AND e.norm_from = t.norm_from
	   AND e.to_status = t.new_status
	   AND e.eh_rn = 1
	WHERE t.th_rn = 1
	UNION ALL
	SELECT
		w.task_id,
		w.norm_from,
		w.new_status,
		CASE
			WHEN (` + taskHistoryPairMatchExpr + `) THEN w.th_rn + 1
			WHEN e.eh_ms < t.th_ms THEN w.th_rn
			ELSE w.th_rn + 1
		END,
		CASE
			WHEN (` + taskHistoryPairMatchExpr + `) THEN w.eh_rn + 1
			WHEN e.eh_ms < t.th_ms THEN w.eh_rn + 1
			ELSE w.eh_rn
		END,
		CASE
			WHEN (` + taskHistoryPairMatchExpr + `) THEN t.th_id
			ELSE NULL
		END
	FROM walk w
	INNER JOIN th_ord t
		ON t.task_id = w.task_id
	   AND t.norm_from = w.norm_from
	   AND t.new_status = w.new_status
	   AND t.th_rn = w.th_rn
	INNER JOIN eh_ord e
		ON e.entity_id = w.task_id
	   AND e.norm_from = w.norm_from
	   AND e.to_status = w.new_status
	   AND e.eh_rn = w.eh_rn
),
-- Use EXCEPT (MERGE O(N log N), NULL-safe, never NOT IN) instead of NOT EXISTS
-- against the recursive walk CTE, which SQLite re-scans per row at 5k scale.
unmatched_th AS (
	SELECT th.id AS th_id
	FROM task_history th
	EXCEPT
	SELECT matched_th_id
	FROM walk
	WHERE matched_th_id IS NOT NULL
)
SELECT th_id
FROM unmatched_th`

const (
	hasUnmatchedTaskHistorySQL = `SELECT 1 FROM (` + UnmatchedTaskHistoryQuery + `) LIMIT 1`
	backfillTaskHistorySQL     = `INSERT INTO entity_history (
	entity_type,
	entity_id,
	from_status,
	to_status,
	changed_by,
	notes,
	forced,
	rejection_reason,
	changed_at
)
SELECT
	'task',
	th.task_id,
	th.old_status,
	th.new_status,
	th.agent,
	th.notes,
	COALESCE(th.forced, 0),
	th.rejection_reason,
	th.timestamp
FROM (` + UnmatchedTaskHistoryQuery + `) u
INNER JOIN task_history th ON th.id = u.th_id
ORDER BY th.id`
)

// BackfillTaskHistoryToEntityHistory copies unmatched task_history rows into
// entity_history verbatim inside a write transaction, returning the number of
// rows inserted. Re-running when already reconciled inserts 0 rows.
func BackfillTaskHistoryToEntityHistory(db *sql.DB) (int64, error) {
	if db == nil {
		return 0, fmt.Errorf("backfill task_history to entity_history: database is required")
	}
	tx, err := db.Begin()
	if err != nil {
		return 0, fmt.Errorf("begin task_history backfill transaction: %w", err)
	}
	defer func() {
		// Safe after Commit (returns sql.ErrTxDone, which is intentionally ignored).
		_ = tx.Rollback()
	}()

	inserted, err := backfillTaskHistoryToEntityHistoryTx(tx)
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit task_history backfill transaction: %w", err)
	}
	return inserted, nil
}

// backfillTaskHistoryToEntityHistoryTx inserts every unmatched task_history row
// into entity_history verbatim within the caller's active transaction.
func backfillTaskHistoryToEntityHistoryTx(tx *sql.Tx) (int64, error) {
	if tx == nil {
		return 0, fmt.Errorf("backfill task_history to entity_history: transaction is required")
	}
	result, err := tx.Exec(backfillTaskHistorySQL)
	if err != nil {
		return 0, fmt.Errorf("backfill task_history to entity_history: %w", err)
	}
	inserted, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("read backfilled entity_history row count: %w", err)
	}
	return inserted, nil
}

// hasUnmatchedTaskHistory reports whether at least one task_history row lacks
// a paired row in entity_history using UnmatchedTaskHistoryQuery.
func hasUnmatchedTaskHistory(exec sqlExecutor) (bool, error) {
	var found int
	err := exec.QueryRow(hasUnmatchedTaskHistorySQL).Scan(&found)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("check unmatched task_history: %w", err)
	}
	return true, nil
}

// reconcileTaskHistoryIfNeeded performs a read-only check first and opens a
// write transaction only when unmatched task_history rows require backfill.
func reconcileTaskHistoryIfNeeded(db *sql.DB) (int64, error) {
	if db == nil {
		return 0, fmt.Errorf("reconcile task_history: database is required")
	}
	needed, err := hasUnmatchedTaskHistory(db)
	if err != nil {
		return 0, err
	}
	if !needed {
		return 0, nil
	}
	return BackfillTaskHistoryToEntityHistory(db)
}
