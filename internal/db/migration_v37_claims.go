package db

import (
	"database/sql"
	"fmt"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/keys"
)

type parentKeyEntry struct {
	id   int64
	key  string
	slug string
}

type claimRowMeta struct {
	id            int64
	entityType    string
	entityKey     string
	lastHeartbeat string
	claimedAt     string
}

type sessionRowMeta struct {
	id         int64
	entityType string
	entityKey  string
	taskID     sql.NullInt64
}

type parentKeyIndex struct {
	exact     map[string]parentKeyEntry
	bySlug    map[string]parentKeyEntry
	shortFeat map[string][]parentKeyEntry
	featSlug  map[string][]parentKeyEntry
}

func canonicalizePersistedClaimAndSessionKeysTx(tx *sql.Tx) error {
	indices, err := loadParentKeyIndicesTx(tx)
	if err != nil {
		return err
	}
	if err := canonicalizeEntityClaimsTx(tx, indices); err != nil {
		return err
	}
	return canonicalizeWorkSessionsTx(tx, indices)
}

func loadParentKeyIndicesTx(tx *sql.Tx) (map[string]*parentKeyIndex, error) {
	out := make(map[string]*parentKeyIndex, len(polymorphicCascadeEntities))
	for _, ent := range polymorphicCascadeEntities {
		exists, err := tableExists(tx, ent.table)
		if err != nil {
			return nil, fmt.Errorf("check %s for claim canonicalization: %w", ent.table, err)
		}
		if !exists {
			continue
		}
		hasSlug := ent.table != "ideas"
		idx, err := readParentKeyIndex(tx, ent.table, hasSlug)
		if err != nil {
			return nil, err
		}
		out[string(ent.entityType)] = idx
	}
	return out, nil
}

func readParentKeyIndex(tx *sql.Tx, table string, hasSlug bool) (*parentKeyIndex, error) {
	q := `SELECT id, key, '' FROM ` + quoteSQLiteIdent(table)
	if hasSlug {
		q = `SELECT id, key, COALESCE(slug, '') FROM ` + quoteSQLiteIdent(table)
	}
	rows, err := tx.Query(q)
	if err != nil {
		return nil, fmt.Errorf("read %s keys for canonicalization: %w", table, err)
	}
	defer func() { _ = rows.Close() }()

	idx := &parentKeyIndex{
		exact:     make(map[string]parentKeyEntry),
		bySlug:    make(map[string]parentKeyEntry),
		shortFeat: make(map[string][]parentKeyEntry),
		featSlug:  make(map[string][]parentKeyEntry),
	}
	for rows.Next() {
		var e parentKeyEntry
		if err := rows.Scan(&e.id, &e.key, &e.slug); err != nil {
			return nil, fmt.Errorf("scan %s key: %w", table, err)
		}
		e.key = strings.ToUpper(strings.TrimSpace(e.key))
		e.slug = strings.ToLower(strings.TrimSpace(e.slug))
		idx.exact[e.key] = e
		if e.slug != "" {
			idx.bySlug[e.key+"-"+strings.ToUpper(e.slug)] = e
		}
		if table == "features" {
			if pos := strings.IndexByte(e.key, '-'); pos >= 0 && pos+1 < len(e.key) {
				suf := e.key[pos+1:]
				idx.shortFeat[suf] = append(idx.shortFeat[suf], e)
				if e.slug != "" {
					idx.featSlug[suf+"-"+strings.ToUpper(e.slug)] = append(idx.featSlug[suf+"-"+strings.ToUpper(e.slug)], e)
				}
			}
		}
	}
	return idx, rows.Err()
}

func resolveFromParentIndex(entityType, rawKey string, idx *parentKeyIndex) (parentKeyEntry, bool) {
	if idx == nil {
		return parentKeyEntry{}, false
	}
	upper := strings.ToUpper(strings.TrimSpace(rawKey))
	if upper == "" {
		return parentKeyEntry{}, false
	}
	if e, ok := idx.exact[upper]; ok {
		return e, true
	}
	if e, ok := idx.bySlug[upper]; ok {
		return e, true
	}
	return resolveTypedAliasFromIndex(entityType, upper, idx)
}

func isAllDigitsDB(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func isPrefixedDigitsDB(s, prefix string) bool {
	return strings.HasPrefix(s, prefix) && isAllDigitsDB(s[len(prefix):])
}

func parseQualifiedNumericFeatureAlias(upper string) (string, bool) {
	parts := strings.Split(upper, "-")
	if len(parts) < 3 || !isPrefixedDigitsDB(parts[0], "E") || !isPrefixedDigitsDB(parts[1], "F") {
		return "", false
	}
	rest := strings.Join(parts[2:], "-")
	if !isAllDigitsDB(rest) {
		return "", false
	}
	return parts[0] + "-" + parts[1], true
}

func resolveTypedAliasFromIndex(entityType, upper string, idx *parentKeyIndex) (parentKeyEntry, bool) {
	switch entityType {
	case "task":
		return resolveTaskFromIndex(upper, idx)
	case "feature":
		if baseKey, ok := parseQualifiedNumericFeatureAlias(upper); ok {
			if e, found := idx.exact[baseKey]; found {
				return e, true
			}
		}
		if matches := idx.shortFeat[upper]; len(matches) == 1 {
			return matches[0], true
		}
		if matches := idx.featSlug[upper]; len(matches) == 1 {
			return matches[0], true
		}
		return parentKeyEntry{}, false
	case "change":
		return resolveChangeFromIndex(upper, idx)
	default:
		return parentKeyEntry{}, false
	}
}

func isShortTaskPrefix(parts []string) bool {
	return len(parts) >= 3 && isPrefixedDigitsDB(parts[0], "E") && isPrefixedDigitsDB(parts[1], "F") && isAllDigitsDB(parts[2])
}

func resolveTaskFromIndex(upper string, idx *parentKeyIndex) (parentKeyEntry, bool) {
	if norm, err := keys.NormalizeTaskKey(upper); err == nil {
		if e, ok := idx.exact[norm]; ok {
			return e, true
		}
		if e, ok := idx.bySlug[norm]; ok {
			return e, true
		}
	}
	parts := strings.Split(upper, "-")
	if !isShortTaskPrefix(parts) {
		return parentKeyEntry{}, false
	}
	if len(parts) == 3 {
		e, ok := idx.exact["T-"+upper]
		return e, ok
	}
	e, ok := idx.bySlug["T-"+upper]
	return e, ok
}

func resolveChangeFromIndex(upper string, idx *parentKeyIndex) (parentKeyEntry, bool) {
	if norm, err := keys.NormalizeChangeKey(upper); err == nil {
		e, ok := idx.exact[norm]
		return e, ok
	}
	for i := 1; i < len(upper); i++ {
		if upper[i] != '-' || i+1 >= len(upper) {
			continue
		}
		norm, err := keys.NormalizeChangeKey(upper[:i])
		if err != nil {
			continue
		}
		e, ok := idx.bySlug[norm+"-"+upper[i+1:]]
		return e, ok
	}
	return parentKeyEntry{}, false
}

func readClaimRowsForCanonicalizationTx(tx *sql.Tx) ([]claimRowMeta, error) {
	rows, err := tx.Query(`SELECT id, entity_type, entity_key, COALESCE(CAST(last_heartbeat AS TEXT), ''), COALESCE(CAST(claimed_at AS TEXT), '') FROM entity_claims ORDER BY COALESCE(unixepoch(last_heartbeat), unixepoch(substr(last_heartbeat, 1, 19))) DESC, COALESCE(unixepoch(claimed_at), unixepoch(substr(claimed_at, 1, 19))) DESC, last_heartbeat DESC, claimed_at DESC, id DESC`)
	if err != nil {
		return nil, fmt.Errorf("read entity_claims for canonicalization: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var claims []claimRowMeta
	for rows.Next() {
		var c claimRowMeta
		if err := rows.Scan(&c.id, &c.entityType, &c.entityKey, &c.lastHeartbeat, &c.claimedAt); err != nil {
			return nil, fmt.Errorf("scan entity_claims row: %w", err)
		}
		claims = append(claims, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate entity_claims rows: %w", err)
	}
	return claims, nil
}

func canonicalizeEntityClaimsTx(tx *sql.Tx, indices map[string]*parentKeyIndex) error {
	exists, err := tableExists(tx, "entity_claims")
	if err != nil || !exists {
		return err
	}
	claims, err := readClaimRowsForCanonicalizationTx(tx)
	if err != nil {
		return err
	}
	deleteIDs, updates := planClaimCanonicalization(claims, indices)
	for _, id := range deleteIDs {
		if _, err := tx.Exec(`DELETE FROM entity_claims WHERE id = ?`, id); err != nil {
			return fmt.Errorf("delete superseded duplicate entity_claims row %d: %w", id, err)
		}
	}
	for _, u := range updates {
		if _, err := tx.Exec(`UPDATE entity_claims SET entity_key = ? WHERE id = ?`, u.key, u.id); err != nil {
			return fmt.Errorf("canonicalize entity_claims row %d: %w", u.id, err)
		}
	}
	return nil
}

type claimKeyUpdate struct {
	id  int64
	key string
}

// planClaimCanonicalization walks claims ordered winner-first
// (last_heartbeat DESC, claimed_at DESC, id DESC) so superseded alias
// duplicates are deleted before winners update (avoiding UNIQUE violations).
func planClaimCanonicalization(claims []claimRowMeta, indices map[string]*parentKeyIndex) ([]int64, []claimKeyUpdate) {
	seen := make(map[string]bool, len(claims))
	var deleteIDs []int64
	var updates []claimKeyUpdate
	for _, c := range claims {
		target, ok := resolveFromParentIndex(c.entityType, c.entityKey, indices[c.entityType])
		if !ok {
			continue
		}
		dedupKey := c.entityType + "\x00" + target.key
		if seen[dedupKey] {
			deleteIDs = append(deleteIDs, c.id)
			continue
		}
		seen[dedupKey] = true
		if c.entityKey != target.key {
			updates = append(updates, claimKeyUpdate{id: c.id, key: target.key})
		}
	}
	return deleteIDs, updates
}

func readWorkSessionsForCanonicalizationTx(tx *sql.Tx) ([]sessionRowMeta, error) {
	rows, err := tx.Query(`SELECT id, entity_type, entity_key, task_id FROM work_sessions WHERE entity_key IS NOT NULL AND entity_key != ''`)
	if err != nil {
		return nil, fmt.Errorf("read work_sessions for canonicalization: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var sessions []sessionRowMeta
	for rows.Next() {
		var s sessionRowMeta
		if err := rows.Scan(&s.id, &s.entityType, &s.entityKey, &s.taskID); err != nil {
			return nil, fmt.Errorf("scan work_sessions row: %w", err)
		}
		sessions = append(sessions, s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate work_sessions rows: %w", err)
	}
	return sessions, nil
}

func applyWorkSessionCanonicalUpdateTx(tx *sql.Tx, s sessionRowMeta, target parentKeyEntry) error {
	needKey := s.entityKey != target.key
	needTaskID := s.entityType == "task" && !s.taskID.Valid
	if !needKey && !needTaskID {
		return nil
	}
	if needTaskID {
		if _, err := tx.Exec(`UPDATE work_sessions SET entity_key = ?, task_id = ? WHERE id = ?`, target.key, target.id, s.id); err != nil {
			return fmt.Errorf("canonicalize work_sessions row %d: %w", s.id, err)
		}
		return nil
	}
	if _, err := tx.Exec(`UPDATE work_sessions SET entity_key = ? WHERE id = ?`, target.key, s.id); err != nil {
		return fmt.Errorf("canonicalize work_sessions row %d: %w", s.id, err)
	}
	return nil
}

func canonicalizeWorkSessionsTx(tx *sql.Tx, indices map[string]*parentKeyIndex) error {
	exists, err := tableExists(tx, "work_sessions")
	if err != nil || !exists {
		return err
	}
	hasEntityKey, err := columnExists(tx, "work_sessions", "entity_key")
	if err != nil || !hasEntityKey {
		return err
	}
	sessions, err := readWorkSessionsForCanonicalizationTx(tx)
	if err != nil {
		return err
	}
	for _, s := range sessions {
		target, ok := resolveFromParentIndex(s.entityType, s.entityKey, indices[s.entityType])
		if !ok {
			continue
		}
		if err := applyWorkSessionCanonicalUpdateTx(tx, s, target); err != nil {
			return err
		}
	}
	return nil
}
