package db

import (
	"database/sql"
	"errors"
	"fmt"
)

func epochMillisExpr(col string) string {
	return "CAST(round(unixepoch(" + col + ", 'subsec') * 1000.0) AS INTEGER)"
}

// taskHistoryPairMatchExpr is the single canonical 1-to-1 causal pairing
// predicate shared by all three CASE branches in UnmatchedTaskHistoryQuery.
// Uses exact 64-bit integer milliseconds from a single rounded instant
// (unixepoch(..., 'subsec') * 1000.0) so exact +2.050s and .9995..999999999
// UTC/Z/bare dual-write pairs are always classified consistently.
const taskHistoryPairMatchExpr = `e.changed_at IS t.timestamp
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
// Stage 0 matches exact timestamp + full metadata (ORDER BY id DESC) so a
// backfilled row copied verbatim from task_history re-pairs with its exact
// source on retry; Stages 1 and 2 omit metadata because
// TaskRepository.UpdateStatusIfCurrentTx writes blank metadata to task_history
// while EntityService populates them on entity_history.
var UnmatchedTaskHistoryQuery = `WITH RECURSIVE
th_base AS MATERIALIZED (
	SELECT
		id AS th_id,
		task_id,
		COALESCE(NULLIF(old_status, ''), '') AS norm_from,
		new_status,
		timestamp,
		COALESCE(agent, '') AS norm_by,
		COALESCE(notes, '') AS norm_notes,
		COALESCE(forced, 0) AS norm_forced,
		COALESCE(rejection_reason, '') AS norm_rej,
		th_ms,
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
			agent,
			notes,
			forced,
			task_history.rejection_reason AS rejection_reason,
			` + epochMillisExpr("timestamp") + ` AS th_ms
		FROM task_history
	)
),
eh_base AS MATERIALIZED (
	SELECT
		id AS eh_id,
		entity_id,
		COALESCE(NULLIF(from_status, ''), '') AS norm_from,
		to_status,
		changed_at,
		COALESCE(changed_by, '') AS norm_by,
		COALESCE(notes, '') AS norm_notes,
		COALESCE(forced, 0) AS norm_forced,
		COALESCE(rejection_reason, '') AS norm_rej,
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
		) AS eh_last_id
	FROM (
		SELECT
			id,
			entity_id,
			from_status,
			to_status,
			changed_at,
			changed_by,
			notes,
			forced,
			entity_history.rejection_reason AS rejection_reason,
			` + epochMillisExpr("changed_at") + ` AS eh_ms
		FROM entity_history
		WHERE entity_type = 'task'
	)
),
-- Stage 0: pair exact timestamp + full metadata rows (highest ID first) so a
-- backfilled row copied verbatim from task_history always re-pairs with its
-- exact source row on retry without shifting earlier ambiguous events.
exact_meta_pairs AS MATERIALIZED (
	SELECT t.th_id, e.eh_id
	FROM (
		SELECT
			th_id, task_id, norm_from, new_status, timestamp,
			norm_by, norm_notes, norm_forced, norm_rej,
			ROW_NUMBER() OVER (
				PARTITION BY task_id, norm_from, new_status, timestamp,
					norm_by, norm_notes, norm_forced, norm_rej
				ORDER BY th_id DESC
			) AS meta_rn
		FROM th_base
	) t
	INNER JOIN (
		SELECT
			eh_id, entity_id, norm_from, to_status, changed_at,
			norm_by, norm_notes, norm_forced, norm_rej,
			ROW_NUMBER() OVER (
				PARTITION BY entity_id, norm_from, to_status, changed_at,
					norm_by, norm_notes, norm_forced, norm_rej
				ORDER BY eh_id DESC
			) AS meta_rn
		FROM eh_base
	) e
		ON e.entity_id = t.task_id
	   AND e.norm_from = t.norm_from
	   AND e.to_status = t.new_status
	   AND e.changed_at IS t.timestamp
	   AND e.norm_by = t.norm_by
	   AND e.norm_notes = t.norm_notes
	   AND e.norm_forced = t.norm_forced
	   AND e.norm_rej = t.norm_rej
	   AND e.meta_rn = t.meta_rn
),
-- Stage 1: pair remaining exact-timestamp rows in forward causal order so
-- dual-written same-second rows with blank task_history metadata stay paired.
exact_ts_pairs AS MATERIALIZED (
	SELECT t.th_id, e.eh_id
	FROM (
		SELECT
			tb.th_id, tb.task_id, tb.norm_from, tb.new_status, tb.timestamp,
			ROW_NUMBER() OVER (
				PARTITION BY tb.task_id, tb.norm_from, tb.new_status, tb.timestamp
				ORDER BY tb.th_id ASC
			) AS ts_rn
		FROM th_base tb
		LEFT JOIN exact_meta_pairs mp ON mp.th_id = tb.th_id
		WHERE mp.th_id IS NULL
	) t
	INNER JOIN (
		SELECT
			eb.eh_id, eb.entity_id, eb.norm_from, eb.to_status, eb.changed_at,
			ROW_NUMBER() OVER (
				PARTITION BY eb.entity_id, eb.norm_from, eb.to_status, eb.changed_at
				ORDER BY eb.eh_id ASC
			) AS ts_rn
		FROM eh_base eb
		LEFT JOIN exact_meta_pairs mp ON mp.eh_id = eb.eh_id
		WHERE mp.eh_id IS NULL
	) e
		ON e.entity_id = t.task_id
	   AND e.norm_from = t.norm_from
	   AND e.to_status = t.new_status
	   AND e.changed_at IS t.timestamp
	   AND e.ts_rn = t.ts_rn
),
matched_exact_th AS MATERIALIZED (
	SELECT th_id FROM exact_meta_pairs
	UNION ALL
	SELECT th_id FROM exact_ts_pairs
),
matched_exact_eh AS MATERIALIZED (
	SELECT eh_id FROM exact_meta_pairs
	UNION ALL
	SELECT eh_id FROM exact_ts_pairs
),
-- Stage 2: run the existing fuzzy [0, 2050ms] causal walk on the remaining
-- unpaired rows. Both th_is_last and eh_last_* reflect the FULL causal history
-- before exact-pair removal so exact-matched tails remain visible to the tail
-- guard, while Stage 0 (ORDER BY id DESC) keeps backfilled rows idempotent.
th_ord AS MATERIALIZED (
	SELECT
		tb.th_id,
		tb.task_id,
		tb.norm_from,
		tb.new_status,
		tb.timestamp,
		tb.th_ms,
		tb.th_is_last,
		ROW_NUMBER() OVER (
			PARTITION BY tb.task_id, tb.norm_from, tb.new_status
			ORDER BY tb.th_ms, tb.th_id
		) AS th_rn
	FROM th_base tb
	LEFT JOIN matched_exact_th mt ON mt.th_id = tb.th_id
	WHERE mt.th_id IS NULL
),
eh_ord AS MATERIALIZED (
	SELECT
		eb.eh_id,
		eb.entity_id,
		eb.norm_from,
		eb.to_status,
		eb.changed_at,
		eb.eh_ms,
		eb.eh_last_to_status,
		eb.eh_last_id,
		ROW_NUMBER() OVER (
			PARTITION BY eb.entity_id, eb.norm_from, eb.to_status
			ORDER BY eb.eh_ms, eb.eh_id
		) AS eh_rn
	FROM eh_base eb
	LEFT JOIN matched_exact_eh me ON me.eh_id = eb.eh_id
	WHERE me.eh_id IS NULL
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
			WHEN e.eh_ms IS NULL OR (t.th_ms IS NOT NULL AND e.eh_ms < t.th_ms) THEN w.th_rn
			ELSE w.th_rn + 1
		END,
		CASE
			WHEN (` + taskHistoryPairMatchExpr + `) THEN w.eh_rn + 1
			WHEN e.eh_ms IS NULL OR (t.th_ms IS NOT NULL AND e.eh_ms < t.th_ms) THEN w.eh_rn + 1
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
pass1_unmatched AS MATERIALIZED (
	SELECT th_id
	FROM (
		SELECT th.id AS th_id
		FROM task_history th
		EXCEPT
		SELECT th_id FROM exact_meta_pairs
		EXCEPT
		SELECT th_id FROM exact_ts_pairs
		EXCEPT
		SELECT matched_th_id
		FROM walk
		WHERE matched_th_id IS NOT NULL
	)
),
-- Anticipate same-millisecond tail-flip closure: if backfilling pass1_unmatched
-- makes a non-matching row the new latest entity_history row (same or later
-- epoch ms, or all existing eh rows have NULL ms), a fuzzy-paired th_is_last
-- row matching tasks.status would fail the tail guard on Run 2. Include it in
-- Run 1's backfill so Run 2 is strictly idempotent (0 inserts).
pass1_max_unmatched AS MATERIALIZED (
	SELECT task_id, new_status, th_ms
	FROM (
		SELECT
			tb.task_id,
			tb.new_status,
			tb.th_ms,
			ROW_NUMBER() OVER (
				PARTITION BY tb.task_id
				ORDER BY
					CASE WHEN tb.th_ms IS NULL THEN 0 ELSE 1 END DESC,
					tb.th_ms DESC,
					tb.th_id DESC
			) AS rn
		FROM th_base tb
		INNER JOIN pass1_unmatched u ON u.th_id = tb.th_id
	)
	WHERE rn = 1
),
task_eh_max AS MATERIALIZED (
	SELECT entity_id, MAX(eh_ms) AS max_eh_ms
	FROM eh_base
	GROUP BY entity_id
),
unmatched_th AS (
	SELECT th_id FROM pass1_unmatched
	UNION
	SELECT t.th_id
	FROM th_ord t
	INNER JOIN pass1_max_unmatched u ON u.task_id = t.task_id
	INNER JOIN task_eh_max em ON em.entity_id = t.task_id
	WHERE t.th_is_last = 1
	  AND (
		em.max_eh_ms IS NULL
		OR (u.th_ms IS NOT NULL AND u.th_ms >= em.max_eh_ms)
	  )
	  AND EXISTS (
		SELECT 1
		FROM tasks tk
		WHERE tk.id = t.task_id
		  AND tk.status = t.new_status
		  AND tk.status != u.new_status
	  )
)
SELECT th_id
FROM unmatched_th`

var (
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
