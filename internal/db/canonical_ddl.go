package db

import (
	"database/sql"
	"fmt"
	"regexp"
	"sort"
	"strings"
)

var (
	canonLineCommentRE      = regexp.MustCompile(`--[^\n]*`)
	canonWhitespaceRE       = regexp.MustCompile(`\s+`)
	canonIfNotExistsRE      = regexp.MustCompile(`(?i)\bIF NOT EXISTS\s+`)
	canonQuotedCreateTblRE  = regexp.MustCompile(`(?i)^CREATE TABLE "([^"]+)"`)
	canonQuotedIndexOnTblRE = regexp.MustCompile(`(?i)\bON "([^"]+)"`)
	canonSpaceBeforeParenRE = regexp.MustCompile(`\s+\(`)
	canonSpaceAfterParenRE  = regexp.MustCompile(`\(\s+`)
	canonSpaceBeforeCloseRE = regexp.MustCompile(`\s+\)`)
	canonSpaceBeforeCommaRE = regexp.MustCompile(`\s+,`)
	canonArtifactOnTblRE    = regexp.MustCompile(`(?i)\bON\s+"?([a-zA-Z0-9_]+)"?`)
)

// normalizeCanonicalMasterSQL canonicalizes sqlite_master SQL formatting for
// strict baseline parity comparison (whitespace, comments, IF NOT EXISTS, and
// SQLite's table-rename identifier quoting only — never column ordering or DDL).
func normalizeCanonicalMasterSQL(raw string) string {
	s := canonLineCommentRE.ReplaceAllString(raw, "")
	s = canonIfNotExistsRE.ReplaceAllString(s, "")
	s = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(s), ";"))
	s = canonWhitespaceRE.ReplaceAllString(s, " ")
	s = canonQuotedCreateTblRE.ReplaceAllString(s, "CREATE TABLE $1")
	s = canonQuotedIndexOnTblRE.ReplaceAllString(s, "ON $1")
	s = canonSpaceBeforeCommaRE.ReplaceAllString(s, ",")
	s = canonSpaceAfterParenRE.ReplaceAllString(s, "(")
	s = canonSpaceBeforeCloseRE.ReplaceAllString(s, ")")
	return canonSpaceBeforeParenRE.ReplaceAllString(s, "(")
}

var knownRetiredHistoricalIndexes = []string{
	"idx_epics_custom_folder_path",
	"idx_features_custom_folder_path",
	"idx_bugs_epic_id",
	"idx_bugs_feature_id",
	"idx_task_documents_link_type",
	"idx_sprints_single_active",
}

func nonFTSBaselineTableSet() map[string]bool {
	stmts := baselineTableStatements()
	out := make(map[string]bool, len(stmts))
	for _, s := range stmts {
		if s.name == "table entity_search_fts" {
			continue
		}
		out[strings.ToLower(strings.TrimPrefix(s.name, "table "))] = true
	}
	return out
}

// ensureAllV37Indexes drops retired historical indexes, non-baseline explicit
// indexes attached to baseline tables, and any baseline index whose normalized
// SQL differs from v37, then ensures all canonical baseline indexes exist.
func ensureAllV37Indexes(exec sqlExecutor) error {
	for _, idx := range knownRetiredHistoricalIndexes {
		if _, err := exec.Exec("DROP INDEX IF EXISTS " + quoteSQLiteIdent(idx)); err != nil {
			return fmt.Errorf("drop retired index %s: %w", idx, err)
		}
	}
	expected := make(map[string]string, len(baselineIndexStatements()))
	for _, stmt := range baselineIndexStatements() {
		name := strings.ToLower(strings.TrimPrefix(stmt.name, "index "))
		expected[name] = normalizeCanonicalMasterSQL(stmt.sql)
	}
	baselineTbls := nonFTSBaselineTableSet()
	if err := dropDriftedOrExtraBaselineIndexes(exec, expected, baselineTbls); err != nil {
		return err
	}
	return execStatements(exec, baselineIndexStatements())
}

func shouldDropIndex(name, tblName, rawSQL string, expected map[string]string, baselineTbls map[string]bool) bool {
	wantSQL, isBaseline := expected[strings.ToLower(name)]
	if isBaseline {
		return normalizeCanonicalMasterSQL(rawSQL) != wantSQL
	}
	return baselineTbls[strings.ToLower(tblName)]
}

func dropDriftedOrExtraBaselineIndexes(exec sqlExecutor, expected map[string]string, baselineTbls map[string]bool) error {
	rows, err := exec.Query(`SELECT name, tbl_name, COALESCE(sql, '') FROM sqlite_master WHERE type = 'index' AND name NOT LIKE 'sqlite_%' AND COALESCE(sql, '') != ''`)
	if err != nil {
		return fmt.Errorf("inspect existing indexes: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var toDrop []string
	for rows.Next() {
		var name, tblName, rawSQL string
		if err := rows.Scan(&name, &tblName, &rawSQL); err != nil {
			return fmt.Errorf("scan existing index: %w", err)
		}
		if shouldDropIndex(name, tblName, rawSQL, expected, baselineTbls) {
			toDrop = append(toDrop, name)
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate existing indexes: %w", err)
	}
	for _, name := range toDrop {
		if _, err := exec.Exec("DROP INDEX IF EXISTS " + quoteSQLiteIdent(name)); err != nil {
			return fmt.Errorf("drop drifted index %s: %w", name, err)
		}
	}
	return nil
}

type masterObjEntry struct {
	tblName string
	sql     string
}

func readLiveMasterObjectsTx(tx *sql.Tx) (map[string]masterObjEntry, error) {
	rows, err := tx.Query(`SELECT type, name, tbl_name, COALESCE(sql, '') FROM sqlite_master WHERE name NOT LIKE 'sqlite_%' AND name NOT LIKE 'entity_search_fts_%'`)
	if err != nil {
		return nil, fmt.Errorf("query sqlite_master for v37 parity: %w", err)
	}
	defer func() { _ = rows.Close() }()

	entries := make(map[string]masterObjEntry)
	for rows.Next() {
		var typ, name, tblName, rawSQL string
		if err := rows.Scan(&typ, &name, &tblName, &rawSQL); err != nil {
			return nil, fmt.Errorf("scan sqlite_master row: %w", err)
		}
		entries[strings.ToLower(typ)+":"+strings.ToLower(name)] = masterObjEntry{
			tblName: strings.ToLower(tblName),
			sql:     normalizeCanonicalMasterSQL(rawSQL),
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate sqlite_master rows: %w", err)
	}
	return entries, nil
}

func expectedBaselineMasterMap() map[string]string {
	out := make(map[string]string)
	for _, s := range baselineTableStatements() {
		out["table:"+strings.ToLower(strings.TrimPrefix(s.name, "table "))] = normalizeCanonicalMasterSQL(s.sql)
	}
	for _, s := range baselineIndexStatements() {
		out["index:"+strings.ToLower(strings.TrimPrefix(s.name, "index "))] = normalizeCanonicalMasterSQL(s.sql)
	}
	for _, s := range baselineViewStatements() {
		out["view:"+strings.ToLower(strings.TrimPrefix(s.name, "view "))] = normalizeCanonicalMasterSQL(s.sql)
	}
	for _, s := range baselineTriggerStatements() {
		out["trigger:"+strings.ToLower(s.name)] = normalizeCanonicalMasterSQL(s.sql)
	}
	return out
}

func collectBaselineParityDiffs(live map[string]masterObjEntry, expected map[string]string) []string {
	var diffs []string
	for key, wantSQL := range expected {
		got, ok := live[key]
		if !ok {
			diffs = append(diffs, "missing "+key)
		} else if got.sql != wantSQL {
			diffs = append(diffs, "drifted "+key)
		}
	}
	for _, tbl := range append(append([]string(nil), legacyV36TablesToDrop...), "task_search_fts") {
		if _, exists := live["table:"+strings.ToLower(tbl)]; exists {
			diffs = append(diffs, "retired legacy table still present: "+tbl)
		}
	}
	return diffs
}

func collectUnexpectedBaselineObjects(live map[string]masterObjEntry, expected map[string]string) []string {
	baselineTbls := nonFTSBaselineTableSet()
	var diffs []string
	for key, entry := range live {
		if _, isBaseline := expected[key]; isBaseline {
			continue
		}
		if (strings.HasPrefix(key, "index:") || strings.HasPrefix(key, "trigger:")) && baselineTbls[entry.tblName] {
			diffs = append(diffs, "unexpected non-baseline object on "+entry.tblName+": "+key)
		}
	}
	return diffs
}

// verifyAllBaselineMasterParityTx asserts that every baseline table, index,
// view, and trigger matches canonical Schema v37 DDL, no retired legacy v36
// table remains, and no stray index or trigger is attached to any non-FTS
// baseline table. Unrelated non-baseline user tables are tolerated.
func verifyAllBaselineMasterParityTx(tx *sql.Tx) error {
	live, err := readLiveMasterObjectsTx(tx)
	if err != nil {
		return err
	}
	expected := expectedBaselineMasterMap()
	diffs := append(collectBaselineParityDiffs(live, expected), collectUnexpectedBaselineObjects(live, expected)...)
	if len(diffs) > 0 {
		sort.Strings(diffs)
		return fmt.Errorf("canonical v37 schema parity failed (%d issue(s)): %s", len(diffs), strings.Join(diffs, ", "))
	}
	return nil
}

func expectedBaselineArtifactTables() map[string]string {
	out := make(map[string]string, len(baselineIndexStatements())+len(baselineTriggerStatements()))
	for _, s := range baselineIndexStatements() {
		name := strings.ToLower(strings.TrimPrefix(s.name, "index "))
		if m := canonArtifactOnTblRE.FindStringSubmatch(s.sql); len(m) == 2 {
			out["index:"+name] = strings.ToLower(m[1])
		}
	}
	for _, s := range baselineTriggerStatements() {
		name := strings.ToLower(s.name)
		if m := canonArtifactOnTblRE.FindStringSubmatch(s.sql); len(m) == 2 {
			out["trigger:"+name] = strings.ToLower(m[1])
		}
	}
	return out
}

func readExistingTablesAndArtifactsTx(tx *sql.Tx) (map[string]bool, map[string]masterObjEntry, error) {
	rows, err := tx.Query(`SELECT type, name, tbl_name, COALESCE(sql, '') FROM sqlite_master WHERE type IN ('table', 'index', 'trigger') AND name NOT LIKE 'sqlite_%'`)
	if err != nil {
		return nil, nil, fmt.Errorf("inspect sqlite_master for renamed baseline artifacts: %w", err)
	}
	defer func() { _ = rows.Close() }()

	tables := make(map[string]bool)
	artifacts := make(map[string]masterObjEntry)
	for rows.Next() {
		var typ, name, tblName, rawSQL string
		if err := rows.Scan(&typ, &name, &tblName, &rawSQL); err != nil {
			return nil, nil, fmt.Errorf("scan sqlite_master artifact row: %w", err)
		}
		lTyp := strings.ToLower(typ)
		lName := strings.ToLower(name)
		if lTyp == "table" {
			tables[lName] = true
			continue
		}
		artifacts[lTyp+":"+lName] = masterObjEntry{
			tblName: strings.ToLower(tblName),
			sql:     normalizeCanonicalMasterSQL(rawSQL),
		}
	}
	if err := rows.Err(); err != nil {
		return nil, nil, fmt.Errorf("iterate sqlite_master artifact rows: %w", err)
	}
	return tables, artifacts, nil
}

// verifyNoRenamedBaselineArtifactsTx fails closed when an existing baseline
// index or trigger has been reparented onto another table (e.g. via ALTER
// TABLE <tbl> RENAME TO <other>), or when a missing baseline polymorphic target
// table is still referenced under a rewritten name in its cascade trigger.
func verifyNoRenamedBaselineArtifactsTx(tx *sql.Tx) error {
	existingTables, artifacts, err := readExistingTablesAndArtifactsTx(tx)
	if err != nil {
		return err
	}
	wantTables := expectedBaselineArtifactTables()
	for key, entry := range artifacts {
		wantTbl, isBaseline := wantTables[key]
		if isBaseline && entry.tblName != wantTbl {
			return fmt.Errorf("baseline %s is attached to %s instead of %s", key, entry.tblName, wantTbl)
		}
	}
	expectedMaster := expectedBaselineMasterMap()
	for tbl := range nonFTSBaselineTableSet() {
		if existingTables[tbl] {
			continue
		}
		trigKey := "trigger:" + tbl + "_cascade_delete_epic"
		wantSQL, hasTrig := expectedMaster[trigKey]
		got, exists := artifacts[trigKey]
		if hasTrig && exists && got.sql != wantSQL {
			return fmt.Errorf("missing baseline table %s appears renamed in %s", tbl, trigKey)
		}
	}
	return nil
}
