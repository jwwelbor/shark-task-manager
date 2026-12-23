package db

import (
	"fmt"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/models"
)

type viewerRelationshipEntity struct {
	entityType models.EntityType
	table      string
}

// viewerTaskRelationshipEntities covers all 9 models.ValidEntityTypes for the
// viewer_task_relationships view (X-17). Kept separate from
// taskDisplayRelationshipEntities (7 linkable types) so existing display-view
// contracts remain unchanged.
var viewerTaskRelationshipEntities = []viewerRelationshipEntity{
	{models.EntityTypeTask, "tasks"},
	{models.EntityTypeFeature, "features"},
	{models.EntityTypeEpic, "epics"},
	{models.EntityTypeBug, "bugs"},
	{models.EntityTypeChange, "change_cards"},
	{models.EntityTypeTechDebt, "tech_debts"},
	{models.EntityTypeQuestion, "questions"},
	{models.EntityTypeIdea, "ideas"},
	{models.EntityTypeSprint, "sprints"},
}

func viewerEntityKeyLookups(idCol, typeCol string) string {
	lines := make([]string, 0, len(viewerTaskRelationshipEntities)+1)
	for _, ent := range viewerTaskRelationshipEntities {
		lines = append(lines, fmt.Sprintf(
			"        (SELECT key FROM %s WHERE id = %s AND %s = '%s'),",
			ent.table, idCol, typeCol, ent.entityType,
		))
	}
	lines = append(lines, "        ''")
	return strings.Join(lines, "\n")
}

// buildViewerTaskRelationshipsViewSQL creates the Schema v37
// viewer_task_relationships view resolving entity_key in both outgoing and
// incoming directions for all 9 canonical EntityTypes (replacing 'change_card'
// with 'change' and adding tech_debt, question, idea, and sprint).
func buildViewerTaskRelationshipsViewSQL() string {
	outgoing := viewerEntityKeyLookups("er.to_entity_id", "er.to_entity_type")
	incoming := viewerEntityKeyLookups("er.from_entity_id", "er.from_entity_type")
	return fmt.Sprintf(`CREATE VIEW IF NOT EXISTS viewer_task_relationships AS
SELECT
  t.id AS task_id,
  (SELECT COALESCE(json_group_array(json_object(
    'direction',         CASE
                           WHEN er.from_entity_type = 'task' AND er.from_entity_id = t.id
                           THEN 'outgoing' ELSE 'incoming'
                         END,
    'relationship_type', er.relationship_type,
    'entity_type',       CASE
                           WHEN er.from_entity_type = 'task' AND er.from_entity_id = t.id
                           THEN er.to_entity_type ELSE er.from_entity_type
                         END,
    'entity_key',        CASE
                           WHEN er.from_entity_type = 'task' AND er.from_entity_id = t.id THEN
                             COALESCE(
%s
                             )
                           ELSE
                             COALESCE(
%s
                             )
                         END
  )), '[]')
  FROM entity_relationships er
  WHERE (er.from_entity_type = 'task' AND er.from_entity_id = t.id)
     OR (er.to_entity_type   = 'task' AND er.to_entity_id   = t.id)
  ) AS relationships_json
FROM tasks t`, outgoing, incoming)
}

var baselineViewerTaskRelationshipsViewSQL = buildViewerTaskRelationshipsViewSQL()

func baselineCompatViewStatements() []namedSQL {
	return []namedSQL{
		{"view epic_documents", `CREATE VIEW IF NOT EXISTS epic_documents AS
SELECT entity_id AS epic_id, document_id, created_at
FROM entity_documents WHERE entity_type = 'epic'`},
		{"view feature_documents", `CREATE VIEW IF NOT EXISTS feature_documents AS
SELECT entity_id AS feature_id, document_id, created_at
FROM entity_documents WHERE entity_type = 'feature'`},
		{"view task_documents", `CREATE VIEW IF NOT EXISTS task_documents AS
SELECT entity_id AS task_id, document_id, link_type, created_at
FROM entity_documents WHERE entity_type = 'task'`},
		{"view bug_documents", `CREATE VIEW IF NOT EXISTS bug_documents AS
SELECT entity_id AS bug_id, document_id, created_at
FROM entity_documents WHERE entity_type = 'bug'`},
		{"view change_card_documents", `CREATE VIEW IF NOT EXISTS change_card_documents AS
SELECT entity_id AS change_card_id, document_id, created_at
FROM entity_documents WHERE entity_type = 'change'`},
	}
}

func baselineViewStatements() []namedSQL {
	stmts := []namedSQL{
		{"view epic_display_data", epicDisplayDataViewSQL},
		{"view feature_display_data", featureDisplayDataViewSQL},
		{"view task_display_data", taskDisplayDataViewSQL},
		{"view viewer_task_relationships", baselineViewerTaskRelationshipsViewSQL},
	}
	return append(stmts, baselineCompatViewStatements()...)
}
