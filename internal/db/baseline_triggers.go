package db

import (
	"fmt"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/models"
)

// cascadeEntityDef maps each canonical EntityType to its parent table and the
// entity_type stored in sprint_assignments (empty for sprints, which cascade via FK).
type cascadeEntityDef struct {
	entityType       models.EntityType
	table            string
	sprintEntityType string
}

// polymorphicCascadeEntities is the single compile-time source for all 89
// polymorphic AFTER DELETE triggers in Schema v38.
var polymorphicCascadeEntities = []cascadeEntityDef{
	{models.EntityTypeEpic, "epics", "epic"},
	{models.EntityTypeFeature, "features", "feature"},
	{models.EntityTypeTask, "tasks", "task"},
	{models.EntityTypeBug, "bugs", "bug"},
	{models.EntityTypeChange, "change_cards", "change_card"},
	{models.EntityTypeIdea, "ideas", "idea"},
	{models.EntityTypeTechDebt, "tech_debts", "tech_debt"},
	{models.EntityTypeQuestion, "questions", "question"},
	{models.EntityTypeSprint, "sprints", ""},
}

var updatedAtTables = []string{
	"epics",
	"features",
	"tasks",
	"bugs",
	"change_cards",
	"ideas",
	"tech_debts",
	"questions",
	"sprints",
	"sprint_capacity",
}

func updatedAtTriggerSQL(table string) string {
	return fmt.Sprintf(`CREATE TRIGGER IF NOT EXISTS %s_updated_at
AFTER UPDATE ON %s
FOR EACH ROW
BEGIN
	UPDATE %s SET updated_at = CURRENT_TIMESTAMP WHERE id = NEW.id;
END`, table, table, table)
}

func updatedAtTriggerStatements() []namedSQL {
	stmts := make([]namedSQL, 0, len(updatedAtTables))
	for _, table := range updatedAtTables {
		stmts = append(stmts, namedSQL{
			name: table + "_updated_at",
			sql:  updatedAtTriggerSQL(table),
		})
	}
	return stmts
}

func singleCascadeTrigger(trigName, parentTable, deleteSQL string) namedSQL {
	return namedSQL{
		name: trigName,
		sql: fmt.Sprintf(`CREATE TRIGGER IF NOT EXISTS %s
AFTER DELETE ON %s
FOR EACH ROW BEGIN
	%s
END`, trigName, parentTable, deleteSQL),
	}
}

var cascadeTargetTemplates = []struct {
	table      string
	whereTmpl  string
	doubleType bool
	keyBased   bool
}{
	{"entity_notes", "entity_type = '%s' AND entity_id = OLD.id", false, false},
	{"entity_history", "entity_type = '%s' AND entity_id = OLD.id", false, false},
	{"entity_documents", "entity_type = '%s' AND entity_id = OLD.id", false, false},
	{"entity_relationships", "(from_entity_type = '%s' AND from_entity_id = OLD.id) OR (to_entity_type = '%s' AND to_entity_id = OLD.id)", true, false},
	{"entity_tags", "entity_type = '%s' AND entity_id = OLD.id", false, false},
	{"entity_claims", "", false, true},
	{"work_sessions", "", false, true},
	{"step_runs", "", false, true},
	{"advance_guard_consumptions", "entity_type = '%s' AND entity_id = OLD.id", false, false},
}

// entityKeyCascadePredicate returns a pure SQLite/libSQL predicate matching
// the canonical uppercase key and any unambiguous accepted alias (case-safe
// against lowercase stored OLD.slug, with zero REGEXP).
func entityKeyCascadePredicate(ent cascadeEntityDef) string {
	et := string(ent.entityType)
	if ent.entityType == models.EntityTypeIdea {
		return fmt.Sprintf("entity_type = '%s' AND UPPER(entity_key) = UPPER(OLD.key)", et)
	}
	base := "UPPER(entity_key) = UPPER(OLD.key) OR (COALESCE(OLD.slug, '') != '' AND UPPER(entity_key) = UPPER(OLD.key || '-' || OLD.slug) AND NOT EXISTS (SELECT 1 FROM " + ent.table + " p2 WHERE UPPER(p2.key) = UPPER(entity_key)))"
	switch ent.entityType {
	case models.EntityTypeTask:
		base += " OR (UPPER(OLD.key) LIKE 'T-%' AND (UPPER(entity_key) = UPPER(SUBSTR(OLD.key, 3)) OR (COALESCE(OLD.slug, '') != '' AND UPPER(entity_key) = UPPER(SUBSTR(OLD.key, 3) || '-' || OLD.slug)))" +
			" AND NOT EXISTS (SELECT 1 FROM tasks t2 WHERE UPPER(t2.key) = UPPER(entity_key) OR (COALESCE(t2.slug, '') != '' AND UPPER(t2.key || '-' || t2.slug) = UPPER(entity_key))))"
	case models.EntityTypeFeature:
		// AFTER DELETE runs after OLD is removed from features, so NOT EXISTS
		// deletes shorthand F## / F##-slug only when no sibling epic shares it.
		base += " OR (INSTR(OLD.key, '-') > 0 AND UPPER(entity_key) = UPPER(SUBSTR(OLD.key, INSTR(OLD.key, '-') + 1))" +
			" AND NOT EXISTS (SELECT 1 FROM features f2 WHERE UPPER(SUBSTR(f2.key, INSTR(f2.key, '-') + 1)) = UPPER(SUBSTR(OLD.key, INSTR(OLD.key, '-') + 1))))" +
			" OR (INSTR(OLD.key, '-') > 0 AND COALESCE(OLD.slug, '') != '' AND UPPER(entity_key) = UPPER(SUBSTR(OLD.key, INSTR(OLD.key, '-') + 1) || '-' || OLD.slug)" +
			" AND NOT EXISTS (SELECT 1 FROM features f2 WHERE UPPER(SUBSTR(f2.key, INSTR(f2.key, '-') + 1)) = UPPER(SUBSTR(OLD.key, INSTR(OLD.key, '-') + 1)) AND LOWER(COALESCE(f2.slug, '')) = LOWER(OLD.slug)))" +
			// Match qualified numeric feature compatibility selectors (E##-F##-<digits>, R5-F3).
			" OR (LENGTH(entity_key) > LENGTH(OLD.key) + 1 AND UPPER(SUBSTR(entity_key, 1, LENGTH(OLD.key) + 1)) = UPPER(OLD.key) || '-'" +
			" AND SUBSTR(entity_key, LENGTH(OLD.key) + 2) NOT GLOB '*[^0-9]*'" +
			" AND NOT EXISTS (SELECT 1 FROM features f2 WHERE UPPER(f2.key) = UPPER(entity_key) OR (COALESCE(f2.slug, '') != '' AND UPPER(f2.key || '-' || f2.slug) = UPPER(entity_key))))"
	case models.EntityTypeChange:
		base += " OR (NOT EXISTS (SELECT 1 FROM change_cards c2 WHERE UPPER(c2.key) = UPPER(entity_key) OR (COALESCE(c2.slug, '') != '' AND UPPER(c2.key || '-' || c2.slug) = UPPER(entity_key)))" +
			" AND EXISTS (SELECT 1 FROM (" +
			"SELECT CASE WHEN s GLOB 'CC-[0-9]*' THEN SUBSTR(s, 4) WHEN s GLOB 'CC[0-9]*' THEN SUBSTR(s, 3) WHEN s GLOB 'C-[0-9]*' THEN SUBSTR(s, 3) WHEN s GLOB 'C[0-9]*' THEN SUBSTR(s, 2) ELSE '' END AS d " +
			"FROM (SELECT CASE WHEN COALESCE(OLD.slug, '') != '' AND LENGTH(entity_key) > LENGTH(OLD.slug) + 1 AND SUBSTR(UPPER(entity_key), -LENGTH(OLD.slug) - 1) = '-' || UPPER(OLD.slug) " +
			"THEN SUBSTR(UPPER(entity_key), 1, LENGTH(entity_key) - LENGTH(OLD.slug) - 1) ELSE UPPER(entity_key) END AS s)) " +
			"WHERE d != '' AND d NOT GLOB '*[^0-9]*' AND ('CC-' || CASE WHEN LENGTH(d) = 1 THEN '00' || d WHEN LENGTH(d) = 2 THEN '0' || d ELSE d END) = UPPER(OLD.key)))"
	}
	return fmt.Sprintf("entity_type = '%s' AND (%s)", et, base)
}

// cascadeTriggerStatementsForEntity emits the 9 polymorphic AFTER DELETE triggers
// for a non-sprint entity (8 for sprints, whose sprint_assignments rows cascade
// via SQL FK ON DELETE CASCADE).
func cascadeTriggerStatementsForEntity(ent cascadeEntityDef) []namedSQL {
	et := string(ent.entityType)
	stmts := make([]namedSQL, 0, len(cascadeTargetTemplates)+1)
	for _, tmpl := range cascadeTargetTemplates {
		var where string
		switch {
		case tmpl.keyBased:
			where = entityKeyCascadePredicate(ent)
		case tmpl.doubleType:
			where = fmt.Sprintf(tmpl.whereTmpl, et, et)
		default:
			where = fmt.Sprintf(tmpl.whereTmpl, et)
		}
		stmts = append(stmts, singleCascadeTrigger(
			tmpl.table+"_cascade_delete_"+et,
			ent.table,
			fmt.Sprintf("DELETE FROM %s WHERE %s;", tmpl.table, where),
		))
	}
	if ent.sprintEntityType != "" {
		stmts = append(stmts, singleCascadeTrigger(
			"sprint_assignments_cascade_delete_"+ent.sprintEntityType,
			ent.table,
			fmt.Sprintf("DELETE FROM sprint_assignments WHERE entity_type = '%s' AND entity_id = OLD.id;", ent.sprintEntityType),
		))
	}
	return stmts
}

func baselineCascadeTriggerStatements() []namedSQL {
	stmts := make([]namedSQL, 0, 89)
	for _, ent := range polymorphicCascadeEntities {
		stmts = append(stmts, cascadeTriggerStatementsForEntity(ent)...)
	}
	return stmts
}

func stepRunsCascadeTriggerStatements() []namedSQL {
	all := baselineCascadeTriggerStatements()
	stmts := make([]namedSQL, 0, len(polymorphicCascadeEntities))
	for _, stmt := range all {
		if strings.HasPrefix(stmt.name, "step_runs_cascade_delete_") {
			stmts = append(stmts, stmt)
		}
	}
	return stmts
}

type compatDocViewDef struct {
	viewName   string
	idColumn   string
	entityType string
	linkExpr   string
}

var compatDocumentViews = []compatDocViewDef{
	{"epic_documents", "epic_id", "epic", "'general'"},
	{"feature_documents", "feature_id", "feature", "'general'"},
	{"task_documents", "task_id", "task", "COALESCE(NEW.link_type, 'general')"},
	{"bug_documents", "bug_id", "bug", "'general'"},
	{"change_card_documents", "change_card_id", "change", "'general'"},
}

func baselineCompatTriggerStatements() []namedSQL {
	stmts := make([]namedSQL, 0, len(compatDocumentViews)*2)
	for _, v := range compatDocumentViews {
		stmts = append(stmts,
			namedSQL{
				name: v.viewName + "_insert",
				sql: fmt.Sprintf(`CREATE TRIGGER IF NOT EXISTS %s_insert
INSTEAD OF INSERT ON %s
BEGIN
	INSERT OR IGNORE INTO entity_documents (entity_type, entity_id, document_id, link_type, created_at)
	VALUES ('%s', NEW.%s, NEW.document_id, %s, COALESCE(NEW.created_at, CURRENT_TIMESTAMP));
END`, v.viewName, v.viewName, v.entityType, v.idColumn, v.linkExpr),
			},
			namedSQL{
				name: v.viewName + "_delete",
				sql: fmt.Sprintf(`CREATE TRIGGER IF NOT EXISTS %s_delete
INSTEAD OF DELETE ON %s
BEGIN
	DELETE FROM entity_documents
	WHERE entity_type = '%s' AND entity_id = OLD.%s AND document_id = OLD.document_id;
END`, v.viewName, v.viewName, v.entityType, v.idColumn),
			},
		)
	}
	return stmts
}

func baselineTriggerStatements() []namedSQL {
	stmts := updatedAtTriggerStatements()
	stmts = append(stmts, baselineCascadeTriggerStatements()...)
	return append(stmts, baselineCompatTriggerStatements()...)
}
