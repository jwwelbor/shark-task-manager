package db

import (
	"fmt"
	"strings"
)

// epicDisplayDataViewSQL is the canonical CREATE VIEW statement for
// epic_display_data. Reused by baseline v37 DDL and legacy rebuild migrations.
const epicDisplayDataViewSQL = `
CREATE VIEW IF NOT EXISTS epic_display_data AS
SELECT
  e.*,
  (SELECT COALESCE(json_group_array(json_object(
    'id', f.id, 'key', f.key, 'title', f.title, 'slug', f.slug,
    'description', f.description,
    'status', f.status, 'status_override', COALESCE(f.status_override, 0),
    'progress_pct', f.progress_pct, 'execution_order', f.execution_order,
    'file_path', f.file_path, 'context_data', f.context_data,
    'created_at', f.created_at, 'updated_at', f.updated_at
  )), '[]') FROM features f WHERE f.epic_id = e.id
  ) AS features_json,
  (SELECT COALESCE(json_group_array(json_object(
    'feature_id', sub.feature_id, 'status', sub.status, 'cnt', sub.cnt
  )), '[]') FROM (
    SELECT t.feature_id, t.status, COUNT(*) as cnt
    FROM tasks t JOIN features f2 ON t.feature_id = f2.id
    WHERE f2.epic_id = e.id
    GROUP BY t.feature_id, t.status
  ) sub
  ) AS task_breakdown_json,
  (SELECT COALESCE(json_group_array(json_object(
    'id', t.id, 'feature_id', t.feature_id, 'key', t.key, 'title', t.title,
    'status', t.status, 'blocked_reason', t.blocked_reason,
    'blocked_at', t.blocked_at
  )), '[]') FROM tasks t JOIN features f3 ON t.feature_id = f3.id
  WHERE f3.epic_id = e.id AND t.status = 'blocked'
  ) AS blocked_tasks_json,
  (SELECT COALESCE(json_group_array(json_object(
    'id', d.id, 'title', d.title, 'file_path', d.file_path
  )), '[]') FROM documents d JOIN entity_documents ed ON d.id = ed.document_id
  WHERE ed.entity_type = 'epic' AND ed.entity_id = e.id
  ) AS documents_json,
  (SELECT COALESCE(json_group_array(json_object(
    'id', n.id, 'note_type', n.note_type, 'content', n.content,
    'created_by', n.created_by, 'metadata', n.metadata, 'created_at', n.created_at
  )), '[]') FROM entity_notes n
  WHERE n.entity_type = 'epic' AND n.entity_id = e.id
  ) AS notes_json
FROM epics e;
`

func migrateEpicDisplayDataView(exec sqlExecutor) error {
	_, err := exec.Exec(epicDisplayDataViewSQL)
	return err
}

// featureDisplayDataViewSQL is the canonical CREATE VIEW statement for
// feature_display_data. Reused by baseline v37 DDL and legacy rebuild migrations.
const featureDisplayDataViewSQL = `
CREATE VIEW IF NOT EXISTS feature_display_data AS
SELECT
  f.*,
  (SELECT COALESCE(json_group_array(json_object(
    'id', t.id, 'key', t.key, 'title', t.title, 'slug', t.slug,
    'description', t.description,
    'status', t.status, 'agent_type', t.agent_type,
    'priority', t.priority, 'execution_order', t.execution_order,
    'file_path', t.file_path, 'context_data', t.context_data,
    'blocked_reason', t.blocked_reason, 'blocked_at', t.blocked_at,
    'created_at', t.created_at, 'updated_at', t.updated_at
  )), '[]') FROM tasks t WHERE t.feature_id = f.id
  ) AS tasks_json,
  (SELECT COALESCE(json_group_array(json_object(
    'status', sub.status, 'cnt', sub.cnt
  )), '[]') FROM (
    SELECT t.status, COUNT(*) as cnt
    FROM tasks t
    WHERE t.feature_id = f.id
    GROUP BY t.status
  ) sub
  ) AS task_breakdown_json,
  (SELECT COALESCE(json_group_array(json_object(
    'id', d.id, 'title', d.title, 'file_path', d.file_path
  )), '[]') FROM documents d JOIN entity_documents ed ON d.id = ed.document_id
  WHERE ed.entity_type = 'feature' AND ed.entity_id = f.id
  ) AS documents_json,
  (SELECT COALESCE(json_group_array(json_object(
    'id', n.id, 'note_type', n.note_type, 'content', n.content,
    'created_by', n.created_by, 'metadata', n.metadata, 'created_at', n.created_at
  )), '[]') FROM entity_notes n
  WHERE n.entity_type = 'feature' AND n.entity_id = f.id
  ) AS notes_json
FROM features f;
`

func migrateFeatureDisplayDataView(exec sqlExecutor) error {
	if _, err := exec.Exec(`DROP VIEW IF EXISTS feature_display_data`); err != nil {
		return fmt.Errorf("failed to drop old feature_display_data view: %w", err)
	}
	_, err := exec.Exec(featureDisplayDataViewSQL)
	return err
}

// taskDisplayRelationshipEntities lists the 7 linkable entity types surfaced
// by task_display_data (B049). Kept separate from viewerTaskRelationshipEntities
// (all 9 EntityTypes) so existing display-view contracts stay unchanged.
var taskDisplayRelationshipEntities = []struct {
	entityType string
	table      string
}{
	{"task", "tasks"},
	{"feature", "features"},
	{"epic", "epics"},
	{"bug", "bugs"},
	{"change", "change_cards"},
	{"tech_debt", "tech_debts"},
	{"question", "questions"},
}

func taskRelationshipUnionSQL(taskSide, relType string) string {
	taskSideType, taskSideID, otherSideType, otherSideID, direction := "from_entity_type", "from_entity_id", "to_entity_type", "to_entity_id", "outgoing"
	if taskSide == "to" {
		taskSideType, taskSideID, otherSideType, otherSideID, direction = "to_entity_type", "to_entity_id", "from_entity_type", "from_entity_id", "incoming"
	}
	relTypeSelect, relTypeFilter := "er.relationship_type", ""
	if relType != "" {
		relTypeSelect = fmt.Sprintf("'%s'", relType)
		relTypeFilter = fmt.Sprintf(" AND er.relationship_type = '%s'", relType)
	}
	branches := make([]string, 0, len(taskDisplayRelationshipEntities))
	for _, ent := range taskDisplayRelationshipEntities {
		branches = append(branches, fmt.Sprintf(`SELECT %s AS rt, '%s' AS dir,
      e2.key AS ekey, e2.title AS etitle, e2.status AS estatus, '%s' AS etype
    FROM entity_relationships er JOIN %s e2 ON e2.id = er.%s
    WHERE er.%s = 'task' AND er.%s = t.id
      AND er.%s = '%s'%s`,
			relTypeSelect, direction, ent.entityType, ent.table, otherSideID,
			taskSideType, taskSideID, otherSideType, ent.entityType, relTypeFilter))
	}
	return strings.Join(branches, "\nUNION ALL\n")
}

// taskDisplayDataViewSQL is the canonical CREATE VIEW statement for task_display_data.
var taskDisplayDataViewSQL = fmt.Sprintf(`
CREATE VIEW IF NOT EXISTS task_display_data AS
SELECT
  t.*,
  (SELECT COALESCE(json_group_array(json_object(
    'relationship_type', sub.rt, 'direction', sub.dir,
    'task_key', sub.ekey, 'task_title', sub.etitle, 'task_status', sub.estatus,
    'entity_type', sub.etype
  )), '[]') FROM (
%s
  ) sub
  ) AS blocked_by_json,
  (SELECT COALESCE(json_group_array(json_object(
    'relationship_type', sub.rt, 'direction', sub.dir,
    'task_key', sub.ekey, 'task_title', sub.etitle, 'task_status', sub.estatus,
    'entity_type', sub.etype
  )), '[]') FROM (
%s
UNION ALL
%s
  ) sub
  ) AS blocks_json,
  (SELECT COALESCE(json_group_array(json_object(
    'relationship_type', sub.rt, 'direction', sub.dir,
    'task_key', sub.ekey, 'task_title', sub.etitle, 'task_status', sub.estatus,
    'entity_type', sub.etype
  )), '[]') FROM (
%s
UNION ALL
%s
  ) sub
  ) AS relationships_json,
  (SELECT COALESCE(json_group_array(json_object(
    'key', sub2.key, 'title', sub2.title, 'status', sub2.status
  )), '[]') FROM (
    SELECT DISTINCT t2.key, t2.title, t2.status
    FROM entity_relationships er
    JOIN tasks t2 ON er.to_entity_id = t2.id
    WHERE er.from_entity_type = 'task' AND er.from_entity_id = t.id
      AND er.to_entity_type = 'task' AND er.relationship_type = 'depends_on'
  ) sub2
  ) AS dependencies_json,
  (SELECT COALESCE(json_group_array(json_object(
    'id', d.id, 'title', d.title, 'file_path', d.file_path
  )), '[]') FROM documents d JOIN entity_documents ed ON d.id = ed.document_id
  WHERE ed.entity_type = 'task' AND ed.entity_id = t.id
  ) AS documents_json,
  (SELECT COALESCE(json_group_array(json_object(
    'id', n.id, 'note_type', n.note_type, 'content', n.content,
    'created_by', n.created_by, 'metadata', n.metadata, 'created_at', n.created_at
  )), '[]') FROM entity_notes n
  WHERE n.entity_type = 'task' AND n.entity_id = t.id
  ) AS notes_json
FROM tasks t;
`,
	taskRelationshipUnionSQL("from", "depends_on"),
	taskRelationshipUnionSQL("to", "depends_on"),
	taskRelationshipUnionSQL("from", "blocks"),
	taskRelationshipUnionSQL("from", ""),
	taskRelationshipUnionSQL("to", ""),
)

func migrateTaskDisplayDataView(exec sqlExecutor) error {
	if _, err := exec.Exec(`DROP VIEW IF EXISTS task_display_data`); err != nil {
		return fmt.Errorf("failed to drop old task_display_data view: %w", err)
	}
	_, err := exec.Exec(taskDisplayDataViewSQL)
	return err
}

// viewerTaskRelationshipsViewSQL points legacy rebuild migrations at the
// canonical 9-type Schema v37 view definition (see baseline_views.go).
var viewerTaskRelationshipsViewSQL = baselineViewerTaskRelationshipsViewSQL

func migrateViewerTaskRelationshipsView(exec sqlExecutor) error {
	if _, err := exec.Exec(viewerTaskRelationshipsViewSQL); err != nil {
		return fmt.Errorf("failed to create viewer_task_relationships view: %w", err)
	}
	return nil
}
