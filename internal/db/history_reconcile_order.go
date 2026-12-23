package db

import (
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"
)

type unmatchedTHRef struct {
	thID   int64
	taskID int64
}

type ehOrderRow struct {
	id         int64
	ms         sql.NullInt64
	sec        sql.NullInt64
	normFrom   string
	toStatus   string
	sortMS     sql.NullInt64
	isCreation bool
	anchorRank int
	subEHID    int64
}

type thRankMeta struct {
	id        int64
	rank      int
	sec       sql.NullInt64
	normFrom  string
	newStatus string
}

// BackfillTaskHistoryToEntityHistory copies unmatched task_history rows into
// entity_history verbatim inside a write transaction, preserving causal ID
// ordering and verifying zero unmatched rows remain before commit.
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
// into entity_history verbatim within tx, re-sequences affected tasks'
// entity_history IDs in causal order via two-phase UPDATE (preserving
// sqlite_sequence and avoiding trigger re-fire), and verifies parity before
// returning.
func backfillTaskHistoryToEntityHistoryTx(tx *sql.Tx) (int64, error) {
	if tx == nil {
		return 0, fmt.Errorf("backfill task_history to entity_history: transaction is required")
	}
	unmatched, err := queryUnmatchedTaskHistoryRefs(tx)
	if err != nil {
		return 0, err
	}
	if len(unmatched) == 0 {
		return 0, nil
	}
	prevMaxEHID, affectedTasks, pairedByEH, err := prepareCausalReorderSnapshot(tx, unmatched)
	if err != nil {
		return 0, err
	}
	inserted, err := execBackfillInsert(tx, len(unmatched))
	if err != nil {
		return 0, err
	}
	if len(affectedTasks) > 0 {
		if err := reorderAffectedTaskHistories(tx, prevMaxEHID, affectedTasks, unmatched, pairedByEH); err != nil {
			return 0, err
		}
	}
	if err := verifyTaskHistoryParityTx(tx); err != nil {
		return 0, err
	}
	return inserted, nil
}

func queryUnmatchedTaskHistoryRefs(exec sqlExecutor) ([]unmatchedTHRef, error) {
	q := `SELECT th.id, th.task_id FROM (` + UnmatchedTaskHistoryQuery + `) u INNER JOIN task_history th ON th.id = u.th_id ORDER BY th.id ASC`
	rows, err := exec.Query(q)
	if err != nil {
		return nil, fmt.Errorf("query unmatched task_history rows: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []unmatchedTHRef
	for rows.Next() {
		var r unmatchedTHRef
		if err := rows.Scan(&r.thID, &r.taskID); err != nil {
			return nil, fmt.Errorf("scan unmatched task_history row: %w", err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate unmatched task_history rows: %w", err)
	}
	return out, nil
}

func prepareCausalReorderSnapshot(tx *sql.Tx, unmatched []unmatchedTHRef) (int64, []int64, map[int64]int64, error) {
	var prevMaxEHID int64
	if err := tx.QueryRow(`SELECT COALESCE(MAX(id), 0) FROM entity_history`).Scan(&prevMaxEHID); err != nil {
		return 0, nil, nil, fmt.Errorf("read max entity_history id: %w", err)
	}
	if prevMaxEHID == 0 {
		return 0, nil, nil, nil
	}
	affected, err := findTasksWithPriorHistory(tx, prevMaxEHID, unmatched)
	if err != nil || len(affected) == 0 {
		return prevMaxEHID, nil, nil, err
	}
	// Capture pairings BEFORE insert so backfilled rows cannot flip eh_last_id.
	pairedByEH, err := readPairedTHByEHID(tx)
	if err != nil {
		return 0, nil, nil, err
	}
	return prevMaxEHID, affected, pairedByEH, nil
}

func findTasksWithPriorHistory(tx *sql.Tx, prevMaxEHID int64, unmatched []unmatchedTHRef) ([]int64, error) {
	seen := make(map[int64]bool, len(unmatched))
	args := make([]any, 0, len(unmatched)+1)
	args = append(args, prevMaxEHID)
	placeholders := make([]string, 0, len(unmatched))
	for _, u := range unmatched {
		if seen[u.taskID] {
			continue
		}
		seen[u.taskID] = true
		placeholders = append(placeholders, "?")
		args = append(args, u.taskID)
	}
	q := `SELECT DISTINCT entity_id FROM entity_history WHERE entity_type = 'task' AND id <= ? AND entity_id IN (` +
		strings.Join(placeholders, ",") + `) ORDER BY entity_id ASC`
	rows, err := tx.Query(q, args...)
	if err != nil {
		return nil, fmt.Errorf("find tasks with existing entity_history: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var affected []int64
	for rows.Next() {
		var tid int64
		if err := rows.Scan(&tid); err != nil {
			return nil, fmt.Errorf("scan affected task id: %w", err)
		}
		affected = append(affected, tid)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate affected task ids: %w", err)
	}
	return affected, nil
}

func readPairedTHByEHID(tx *sql.Tx) (map[int64]int64, error) {
	rows, err := tx.Query(taskHistoryMatchedPairsSQL)
	if err != nil {
		return nil, fmt.Errorf("read pre-insert task_history pairings: %w", err)
	}
	defer func() { _ = rows.Close() }()

	paired := make(map[int64]int64)
	for rows.Next() {
		var thID, ehID int64
		if err := rows.Scan(&thID, &ehID); err != nil {
			return nil, fmt.Errorf("scan pre-insert task_history pairing: %w", err)
		}
		paired[ehID] = thID
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate pre-insert task_history pairings: %w", err)
	}
	return paired, nil
}

func execBackfillInsert(tx *sql.Tx, expected int) (int64, error) {
	result, err := tx.Exec(backfillTaskHistorySQL)
	if err != nil {
		return 0, fmt.Errorf("backfill task_history to entity_history: %w", err)
	}
	inserted, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("read backfilled entity_history row count: %w", err)
	}
	if inserted != int64(expected) {
		return 0, fmt.Errorf("backfill task_history to entity_history incomplete: inserted %d of %d unmatched rows", inserted, expected)
	}
	return inserted, nil
}

func reorderAffectedTaskHistories(
	tx *sql.Tx,
	prevMaxEHID int64,
	affectedTasks []int64,
	unmatched []unmatchedTHRef,
	pairedByEH map[int64]int64,
) error {
	newIDs, err := readInsertedEHIDs(tx, prevMaxEHID)
	if err != nil {
		return err
	}
	if len(newIDs) != len(unmatched) {
		return fmt.Errorf("backfill task_history reorder mismatch: expected %d new rows, found %d", len(unmatched), len(newIDs))
	}
	for i, id := range newIDs {
		pairedByEH[id] = unmatched[i].thID
	}
	for _, taskID := range affectedTasks {
		if err := reorderOneTaskHistory(tx, taskID, prevMaxEHID, pairedByEH); err != nil {
			return err
		}
	}
	return nil
}

func readInsertedEHIDs(tx *sql.Tx, prevMaxEHID int64) ([]int64, error) {
	rows, err := tx.Query(`SELECT id FROM entity_history WHERE entity_type = 'task' AND id > ? ORDER BY id ASC`, prevMaxEHID)
	if err != nil {
		return nil, fmt.Errorf("read inserted entity_history ids: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan inserted entity_history id: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate inserted entity_history ids: %w", err)
	}
	return ids, nil
}

func reorderOneTaskHistory(tx *sql.Tx, taskID, prevMaxEHID int64, pairedByEH map[int64]int64) error {
	origRows, err := readTaskHistoryOrderRows(tx, taskID)
	if err != nil {
		return err
	}
	if len(origRows) < 2 {
		return nil
	}
	thByID, byRank, err := readTaskHistoryCausalRanks(tx, taskID)
	if err != nil {
		return err
	}
	taskStatus, hasTaskStatus, err := readCurrentTaskStatusTx(tx, taskID)
	if err != nil {
		return err
	}
	origIDs := make([]int64, len(origRows))
	effByRank := buildCausalRankMillis(causalRankContext{
		rows:          origRows,
		prevMaxEHID:   prevMaxEHID,
		pairedByEH:    pairedByEH,
		thByID:        thByID,
		byRank:        byRank,
		taskStatus:    taskStatus,
		hasTaskStatus: hasTaskStatus,
	})
	assignCausalAnchors(origRows, pairedByEH, thByID, effByRank)
	for i, r := range origRows {
		origIDs[i] = r.id
	}
	sorted := make([]ehOrderRow, len(origRows))
	copy(sorted, origRows)
	sort.SliceStable(sorted, func(i, j int) bool {
		return compareEHOrderRows(sorted[i], sorted[j])
	})
	applyStatusChainTieBreaks(sorted)
	if err := applyIDPermutation(tx, sorted, origIDs); err != nil {
		return err
	}
	return remapTaskRejectionNoteHistoryIDs(tx, taskID, sorted, origIDs)
}

func readCurrentTaskStatusTx(tx *sql.Tx, taskID int64) (string, bool, error) {
	var status string
	err := tx.QueryRow(`SELECT status FROM tasks WHERE id = ?`, taskID).Scan(&status)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("read current status for task %d: %w", taskID, err)
	}
	return status, true, nil
}

func readTaskHistoryCausalRanks(tx *sql.Tx, taskID int64) (map[int64]thRankMeta, []thRankMeta, error) {
	q := `SELECT id, ` + epochSecondsExpr("timestamp") + `, COALESCE(NULLIF(old_status, ''), ''), new_status FROM task_history WHERE task_id = ? ORDER BY id ASC`
	rows, err := tx.Query(q, taskID)
	if err != nil {
		return nil, nil, fmt.Errorf("read task_history causal ranks for task %d: %w", taskID, err)
	}
	defer func() { _ = rows.Close() }()

	var thRows []thRankMeta
	for rows.Next() {
		var r thRankMeta
		if err := rows.Scan(&r.id, &r.sec, &r.normFrom, &r.newStatus); err != nil {
			return nil, nil, fmt.Errorf("scan task_history causal rank row for task %d: %w", taskID, err)
		}
		thRows = append(thRows, r)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, fmt.Errorf("iterate task_history causal rank rows for task %d: %w", taskID, err)
	}
	sortTaskHistoryRankRows(thRows)
	byTHID := make(map[int64]thRankMeta, len(thRows))
	byRank := make([]thRankMeta, len(thRows)+1)
	for i, r := range thRows {
		r.rank = i + 1
		byTHID[r.id] = r
		byRank[r.rank] = r
	}
	return byTHID, byRank, nil
}

// sortTaskHistoryRankRows keeps the task's lowest-id task_history row pinned
// first when normFrom is empty so client clock-ahead skew cannot invert
// creation after a DB-clock transition.
func sortTaskHistoryRankRows(thRows []thRankMeta) {
	if len(thRows) < 2 {
		return
	}
	tail := thRows
	if thRows[0].normFrom == "" {
		tail = thRows[1:]
	}
	sort.SliceStable(tail, func(i, j int) bool {
		if tail[i].sec.Valid != tail[j].sec.Valid {
			return !tail[i].sec.Valid
		}
		if tail[i].sec.Valid && tail[i].sec.Int64 != tail[j].sec.Int64 {
			return tail[i].sec.Int64 < tail[j].sec.Int64
		}
		return tail[i].id < tail[j].id
	})
}

func readTaskHistoryOrderRows(tx *sql.Tx, taskID int64) ([]ehOrderRow, error) {
	q := `SELECT id, ` + epochMillisExpr("changed_at") + `, ` + epochSecondsExpr("changed_at") + `, COALESCE(NULLIF(from_status, ''), ''), to_status FROM entity_history WHERE entity_type = 'task' AND entity_id = ? ORDER BY id ASC`
	rows, err := tx.Query(q, taskID)
	if err != nil {
		return nil, fmt.Errorf("read entity_history order rows for task %d: %w", taskID, err)
	}
	defer func() { _ = rows.Close() }()

	var out []ehOrderRow
	for rows.Next() {
		var r ehOrderRow
		if err := rows.Scan(&r.id, &r.ms, &r.sec, &r.normFrom, &r.toStatus); err != nil {
			return nil, fmt.Errorf("scan entity_history order row for task %d: %w", taskID, err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate entity_history order rows for task %d: %w", taskID, err)
	}
	return out, nil
}

func applyIDPermutation(tx *sql.Tx, sorted []ehOrderRow, origIDs []int64) error {
	var olds, negs, caseArgs []any
	var inPlaceholders, negPlaceholders, caseClauses []string
	for i, r := range sorted {
		if r.id == origIDs[i] {
			continue
		}
		inPlaceholders = append(inPlaceholders, "?")
		olds = append(olds, r.id)
		negPlaceholders = append(negPlaceholders, "?")
		negs = append(negs, -r.id)
		caseClauses = append(caseClauses, "WHEN ? THEN ?")
		caseArgs = append(caseArgs, -r.id, origIDs[i])
	}
	if len(olds) == 0 {
		return nil
	}
	if _, err := tx.Exec(`UPDATE entity_history SET id = -id WHERE id IN (`+strings.Join(inPlaceholders, ",")+`)`, olds...); err != nil {
		return fmt.Errorf("negate entity_history ids for causal reorder: %w", err)
	}
	args := append(caseArgs, negs...)
	updateSQL := `UPDATE entity_history SET id = CASE id ` + strings.Join(caseClauses, " ") + ` END WHERE id IN (` + strings.Join(negPlaceholders, ",") + `)`
	if _, err := tx.Exec(updateSQL, args...); err != nil {
		return fmt.Errorf("reassign entity_history ids for causal reorder: %w", err)
	}
	return nil
}

func verifyTaskHistoryParityTx(tx *sql.Tx) error {
	stillUnmatched, err := hasUnmatchedTaskHistory(tx)
	if err != nil {
		return fmt.Errorf("failed to verify task_history parity: %w", err)
	}
	if stillUnmatched {
		return fmt.Errorf("failed to reconcile task_history: unmatched rows remain")
	}
	return nil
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
