package db

import (
	"fmt"

	"github.com/jwwelbor/shark-task-manager/internal/models"
)

// cascadeEntityDef maps each canonical EntityType to its parent table and the
// entity_type stored in sprint_assignments (empty for sprints, which cascade via FK).
type cascadeEntityDef struct {
	entityType       models.EntityType
	table            string
	sprintEntityType string
}

// polymorphicCascadeEntities is the single compile-time source for all 80
// polymorphic AFTER DELETE triggers in Schema v37.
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
}{
	{"entity_notes", "entity_type = '%s' AND entity_id = OLD.id", false},
	{"entity_history", "entity_type = '%s' AND entity_id = OLD.id", false},
	{"entity_documents", "entity_type = '%s' AND entity_id = OLD.id", false},
	{"entity_relationships", "(from_entity_type = '%s' AND from_entity_id = OLD.id) OR (to_entity_type = '%s' AND to_entity_id = OLD.id)", true},
	{"entity_tags", "entity_type = '%s' AND entity_id = OLD.id", false},
	{"entity_claims", "entity_type = '%s' AND entity_key = OLD.key", false},
	{"work_sessions", "entity_type = '%s' AND entity_key = OLD.key", false},
	{"advance_guard_consumptions", "entity_type = '%s' AND entity_id = OLD.id", false},
}

// cascadeTriggerStatementsForEntity emits the 9 polymorphic AFTER DELETE triggers
// for a non-sprint entity (8 for sprints, whose sprint_assignments rows cascade
// via SQL FK ON DELETE CASCADE).
func cascadeTriggerStatementsForEntity(ent cascadeEntityDef) []namedSQL {
	et := string(ent.entityType)
	stmts := make([]namedSQL, 0, len(cascadeTargetTemplates)+1)
	for _, tmpl := range cascadeTargetTemplates {
		where := fmt.Sprintf(tmpl.whereTmpl, et)
		if tmpl.doubleType {
			where = fmt.Sprintf(tmpl.whereTmpl, et, et)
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
	stmts := make([]namedSQL, 0, 80)
	for _, ent := range polymorphicCascadeEntities {
		stmts = append(stmts, cascadeTriggerStatementsForEntity(ent)...)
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
