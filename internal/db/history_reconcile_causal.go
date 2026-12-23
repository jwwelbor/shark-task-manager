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
	propagateCausalWatermark(ctx.byRank, effByRank)
	return effByRank
}

func propagateCausalWatermark(byRank []thRankMeta, effByRank []sql.NullInt64) {
	maxRank := len(byRank) - 1
	startRank := 1
	if maxRank >= 1 && byRank[1].normFrom == "" {
		// Creation rows stay first via isCreation; do not let client-clock
		// skew on rank 1 inflate subsequent DB-clock transition timestamps.
		startRank = 2
	}
	var hw sql.NullInt64
	for rk := startRank; rk <= maxRank; rk++ {
		effByRank[rk] = maxNullMillis(effByRank[rk], hw)
		hw = effByRank[rk]
	}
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
		assignUnpairedAnchor(&rows[i], i == 0, anchor, effByRank[anchor])
	}
}

func assignUnpairedAnchor(r *ehOrderRow, isFirst bool, anchor int, anchorMS sql.NullInt64) {
	if isFirst && r.normFrom == "" {
		r.isCreation = true
		r.anchorRank = 0
		r.sortMS = ehTailOrderMS(*r)
		r.subEHID = r.id
		return
	}
	r.anchorRank = anchor
	r.sortMS = maxNullMillis(r.ms, anchorMS)
	r.isCreation = false
	r.subEHID = r.id
}

func compareEHOrderRows(a, b ehOrderRow) bool {
	if a.isCreation != b.isCreation {
		return a.isCreation
	}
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

// applyStatusChainTieBreaks orders equal-sortMS non-creation buckets by a
// unique from_status -> to_status linear chain when unambiguous, falling back
// to the pre-sorted (anchorRank, subEHID) order otherwise.
func applyStatusChainTieBreaks(sorted []ehOrderRow) {
	for start := 0; start < len(sorted); {
		end := start + 1
		for end < len(sorted) && sameCausalBucket(sorted[start], sorted[end]) {
			end++
		}
		if end-start > 1 && !sorted[start].isCreation {
			orderEqualBucketByChain(sorted[start:end])
		}
		start = end
	}
}

func sameCausalBucket(a, b ehOrderRow) bool {
	return a.isCreation == b.isCreation &&
		a.sortMS.Valid == b.sortMS.Valid &&
		(!a.sortMS.Valid || a.sortMS.Int64 == b.sortMS.Int64)
}

func orderEqualBucketByChain(bucket []ehOrderRow) {
	byFrom, inCount, ok := indexUniqueStatusEdges(bucket)
	if !ok {
		return
	}
	headIdx, ok := findUniqueChainHead(bucket, inCount)
	if !ok {
		return
	}
	ordered := walkUniqueStatusChain(bucket, byFrom, headIdx)
	if len(ordered) != len(bucket) {
		return
	}
	copy(bucket, ordered)
}

func indexUniqueStatusEdges(bucket []ehOrderRow) (map[string]int, map[string]int, bool) {
	byFrom := make(map[string]int, len(bucket))
	toSeen := make(map[string]bool, len(bucket))
	inCount := make(map[string]int, len(bucket))
	for i, r := range bucket {
		if r.normFrom == "" || r.toStatus == "" {
			return nil, nil, false
		}
		if _, dup := byFrom[r.normFrom]; dup {
			return nil, nil, false
		}
		if toSeen[r.toStatus] {
			return nil, nil, false
		}
		byFrom[r.normFrom] = i
		toSeen[r.toStatus] = true
		inCount[r.toStatus]++
	}
	return byFrom, inCount, true
}

func findUniqueChainHead(bucket []ehOrderRow, inCount map[string]int) (int, bool) {
	headIdx := -1
	for i, r := range bucket {
		if inCount[r.normFrom] != 0 {
			continue
		}
		if headIdx != -1 {
			return -1, false
		}
		headIdx = i
	}
	return headIdx, headIdx != -1
}

func walkUniqueStatusChain(bucket []ehOrderRow, byFrom map[string]int, headIdx int) []ehOrderRow {
	ordered := make([]ehOrderRow, 0, len(bucket))
	cur := headIdx
	for {
		ordered = append(ordered, bucket[cur])
		if len(ordered) == len(bucket) {
			return ordered
		}
		next, ok := byFrom[bucket[cur].toStatus]
		if !ok {
			return nil
		}
		cur = next
	}
}
