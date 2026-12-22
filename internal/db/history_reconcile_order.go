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
	sortMS     sql.NullInt64
	anchorRank int
	subEHID    int64
}

type thRankRow struct {
	id int64
	ms sql.NullInt64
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
		if err := reorderOneTaskHistory(tx, taskID, pairedByEH); err != nil {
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

func reorderOneTaskHistory(tx *sql.Tx, taskID int64, pairedByEH map[int64]int64) error {
	origRows, err := readTaskHistoryOrderRows(tx, taskID)
	if err != nil {
		return err
	}
	if len(origRows) < 2 {
		return nil
	}
	thRankByID, maxRank, err := readTaskHistoryCausalRanks(tx, taskID)
	if err != nil {
		return err
	}
	origIDs := make([]int64, len(origRows))
	effByRank := buildMonotonicRankMillis(origRows, pairedByEH, thRankByID, maxRank)
	assignCausalAnchors(origRows, pairedByEH, thRankByID, effByRank)
	for i, r := range origRows {
		origIDs[i] = r.id
	}
	sorted := make([]ehOrderRow, len(origRows))
	copy(sorted, origRows)
	sort.SliceStable(sorted, func(i, j int) bool {
		return compareEHOrderRows(sorted[i], sorted[j])
	})
	return applyIDPermutation(tx, sorted, origIDs)
}

func readTaskHistoryCausalRanks(tx *sql.Tx, taskID int64) (map[int64]int, int, error) {
	q := `SELECT id, ` + epochMillisExpr("timestamp") + ` FROM task_history WHERE task_id = ? ORDER BY id ASC`
	rows, err := tx.Query(q, taskID)
	if err != nil {
		return nil, 0, fmt.Errorf("read task_history causal ranks for task %d: %w", taskID, err)
	}
	defer func() { _ = rows.Close() }()

	var thRows []thRankRow
	for rows.Next() {
		var r thRankRow
		if err := rows.Scan(&r.id, &r.ms); err != nil {
			return nil, 0, fmt.Errorf("scan task_history causal rank row for task %d: %w", taskID, err)
		}
		thRows = append(thRows, r)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("iterate task_history causal rank rows for task %d: %w", taskID, err)
	}
	sort.SliceStable(thRows, func(i, j int) bool {
		if thRows[i].ms.Valid != thRows[j].ms.Valid {
			return !thRows[i].ms.Valid
		}
		if thRows[i].ms.Valid && thRows[i].ms.Int64 != thRows[j].ms.Int64 {
			return thRows[i].ms.Int64 < thRows[j].ms.Int64
		}
		return thRows[i].id < thRows[j].id
	})
	ranks := make(map[int64]int, len(thRows))
	for i, r := range thRows {
		ranks[r.id] = i + 1
	}
	return ranks, len(thRows), nil
}

func maxNullMillis(a, b sql.NullInt64) sql.NullInt64 {
	if !a.Valid {
		return b
	}
	if !b.Valid || a.Int64 >= b.Int64 {
		return a
	}
	return b
}

func buildMonotonicRankMillis(
	rows []ehOrderRow,
	pairedByEH map[int64]int64,
	thRankByID map[int64]int,
	maxRank int,
) []sql.NullInt64 {
	effByRank := make([]sql.NullInt64, maxRank+1)
	for _, r := range rows {
		thID, ok := pairedByEH[r.id]
		if !ok {
			continue
		}
		rank := thRankByID[thID]
		if rank > 0 && rank <= maxRank {
			effByRank[rank] = r.ms
		}
	}
	var hw sql.NullInt64
	for rank := 1; rank <= maxRank; rank++ {
		effByRank[rank] = maxNullMillis(effByRank[rank], hw)
		hw = effByRank[rank]
	}
	return effByRank
}

func readTaskHistoryOrderRows(tx *sql.Tx, taskID int64) ([]ehOrderRow, error) {
	q := `SELECT id, ` + epochMillisExpr("changed_at") + ` FROM entity_history WHERE entity_type = 'task' AND entity_id = ? ORDER BY id ASC`
	rows, err := tx.Query(q, taskID)
	if err != nil {
		return nil, fmt.Errorf("read entity_history order rows for task %d: %w", taskID, err)
	}
	defer func() { _ = rows.Close() }()

	var out []ehOrderRow
	for rows.Next() {
		var r ehOrderRow
		if err := rows.Scan(&r.id, &r.ms); err != nil {
			return nil, fmt.Errorf("scan entity_history order row for task %d: %w", taskID, err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate entity_history order rows for task %d: %w", taskID, err)
	}
	return out, nil
}

func assignCausalAnchors(
	rows []ehOrderRow,
	pairedByEH map[int64]int64,
	thRankByID map[int64]int,
	effByRank []sql.NullInt64,
) {
	type msKey struct {
		valid bool
		ms    int64
	}
	maxRankAtMS := make(map[msKey]int)
	for i := range rows {
		k := msKey{valid: rows[i].ms.Valid, ms: rows[i].ms.Int64}
		if thID, ok := pairedByEH[rows[i].id]; ok {
			rank := thRankByID[thID]
			rows[i].sortMS = effByRank[rank]
			rows[i].anchorRank = rank
			rows[i].subEHID = 0
			if rank > maxRankAtMS[k] {
				maxRankAtMS[k] = rank
			}
			continue
		}
		anchor := maxRankAtMS[k]
		rows[i].anchorRank = anchor
		rows[i].sortMS = maxNullMillis(rows[i].ms, effByRank[anchor])
		rows[i].subEHID = rows[i].id
	}
}

func compareEHOrderRows(a, b ehOrderRow) bool {
	if a.sortMS.Valid != b.sortMS.Valid {
		return !a.sortMS.Valid
	}
	if a.sortMS.Valid && a.sortMS.Int64 != b.sortMS.Int64 {
		return a.sortMS.Int64 < b.sortMS.Int64
	}
	if a.anchorRank != b.anchorRank {
		return a.anchorRank < b.anchorRank
	}
	return a.subEHID < b.subEHID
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
