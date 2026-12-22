package db

import (
	"database/sql"
	"strings"
)

type causalRankContext struct {
	rows          []ehOrderRow
	prevMaxEHID   int64
	pairedByEH    map[int64]int64
	thByID        map[int64]thRankMeta
	byRank        []thRankMeta
	taskStatus    string
	hasTaskStatus bool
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

func buildCausalRankMillis(ctx causalRankContext) []sql.NullInt64 {
	maxRank := len(ctx.byRank) - 1
	effByRank := make([]sql.NullInt64, maxRank+1)
	ehIDForRank := make([]int64, maxRank+1)
	for _, r := range ctx.rows {
		thID, ok := ctx.pairedByEH[r.id]
		if !ok {
			continue
		}
		meta := ctx.thByID[thID]
		if meta.rank <= 0 || meta.rank > maxRank {
			continue
		}
		ehIDForRank[meta.rank] = r.id
		if meta.rank == 1 && meta.normFrom == "" && meta.sec.Valid {
			effByRank[1] = sql.NullInt64{Int64: meta.sec.Int64 * 1000, Valid: true}
			continue
		}
		effByRank[meta.rank] = r.ms
	}
	bumpRollbackTailMillis(ctx, ehIDForRank, effByRank)
	var hw sql.NullInt64
	for rk := 1; rk <= maxRank; rk++ {
		effByRank[rk] = maxNullMillis(effByRank[rk], hw)
		hw = effByRank[rk]
	}
	return effByRank
}

func findLastPreExistingEH(rows []ehOrderRow, prevMaxEHID int64) (ehOrderRow, bool) {
	var last ehOrderRow
	found := false
	for _, r := range rows {
		if r.id > prevMaxEHID {
			continue
		}
		if !found || ehRowAfter(r, last) {
			last = r
			found = true
		}
	}
	return last, found
}

func ehTailOrderMS(r ehOrderRow) sql.NullInt64 {
	if r.normFrom == "" && r.sec.Valid {
		return sql.NullInt64{Int64: r.sec.Int64 * 1000, Valid: true}
	}
	return r.ms
}

func ehRowAfter(a, b ehOrderRow) bool {
	am, bm := ehTailOrderMS(a), ehTailOrderMS(b)
	if am.Valid != bm.Valid {
		return am.Valid
	}
	if am.Valid && am.Int64 != bm.Int64 {
		return am.Int64 > bm.Int64
	}
	aTx, bTx := a.normFrom != "", b.normFrom != ""
	if aTx != bTx {
		return aTx
	}
	return a.id > b.id
}

func bumpRollbackTailMillis(ctx causalRankContext, ehIDForRank []int64, effByRank []sql.NullInt64) {
	maxRank := len(ctx.byRank) - 1
	if !ctx.hasTaskStatus || maxRank < 1 {
		return
	}
	lastPreEH, hasPreEH := findLastPreExistingEH(ctx.rows, ctx.prevMaxEHID)
	if !hasPreEH {
		return
	}
	tailTH := ctx.byRank[maxRank]
	if !shouldBumpRollbackTail(tailTH, ehIDForRank[maxRank], ctx.prevMaxEHID, lastPreEH, ctx.taskStatus) {
		return
	}
	for rk := maxRank; rk >= 1; rk-- {
		meta := ctx.byRank[rk]
		if ehIDForRank[rk] <= ctx.prevMaxEHID || meta.normFrom == "" || !meta.sec.Valid || meta.sec.Int64 != tailTH.sec.Int64 {
			break
		}
		effByRank[rk] = maxNullMillis(effByRank[rk], lastPreEH.ms)
	}
}

func shouldBumpRollbackTail(tailTH thRankMeta, tailEHID, prevMaxEHID int64, lastPreEH ehOrderRow, taskStatus string) bool {
	if tailEHID <= prevMaxEHID || tailTH.normFrom == "" {
		return false
	}
	if !tailTH.sec.Valid || !lastPreEH.sec.Valid || tailTH.sec.Int64 != lastPreEH.sec.Int64 {
		return false
	}
	return strings.EqualFold(taskStatus, tailTH.newStatus) && !strings.EqualFold(taskStatus, lastPreEH.toStatus)
}

func assignCausalAnchors(
	rows []ehOrderRow,
	pairedByEH map[int64]int64,
	thByID map[int64]thRankMeta,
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
			meta := thByID[thID]
			rows[i].sortMS = effByRank[meta.rank]
			rows[i].isCreation = meta.rank == 1 && meta.normFrom == ""
			rows[i].anchorRank = meta.rank
			rows[i].subEHID = 0
			if meta.rank > maxRankAtMS[k] {
				maxRankAtMS[k] = meta.rank
			}
			continue
		}
		anchor := maxRankAtMS[k]
		rows[i].anchorRank = anchor
		rows[i].sortMS = maxNullMillis(rows[i].ms, effByRank[anchor])
		rows[i].isCreation = false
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
	if a.isCreation != b.isCreation {
		return a.isCreation
	}
	if a.anchorRank != b.anchorRank {
		return a.anchorRank < b.anchorRank
	}
	return a.subEHID < b.subEHID
}
