package db

import (
	"fmt"
	"strings"
)

type tableColumnSig struct {
	table string
	sig   string
}

// baselineTableColumnSignatures holds the exact cid:lower_name:notnull:pk
// column-order signature for every non-FTS table in baselineTableStatements().
// Exhaustiveness is enforced by TestSchemaV37_ExhaustivenessGuards.
var baselineTableColumnSignatures = []tableColumnSig{
	{"epics", "0:id:0:1,1:key:1:0,2:title:1:0,3:description:0:0,4:status:1:0,5:priority:1:0,6:business_value:0:0,7:file_path:0:0,8:created_at:1:0,9:updated_at:1:0,10:slug:0:0,11:context_data:0:0,12:size:0:0"},
	{"features", "0:id:0:1,1:epic_id:1:0,2:key:1:0,3:title:1:0,4:description:0:0,5:status:1:0,6:progress_pct:1:0,7:execution_order:0:0,8:file_path:0:0,9:created_at:1:0,10:updated_at:1:0,11:slug:0:0,12:status_override:0:0,13:context_data:0:0,14:size:0:0"},
	{"tasks", "0:id:0:1,1:feature_id:1:0,2:key:1:0,3:title:1:0,4:description:0:0,5:status:1:0,6:agent_type:0:0,7:priority:1:0,8:depends_on:0:0,9:assigned_agent:0:0,10:file_path:0:0,11:blocked_reason:0:0,12:execution_order:0:0,13:created_at:1:0,14:started_at:0:0,15:completed_at:0:0,16:blocked_at:0:0,17:updated_at:1:0,18:slug:0:0,19:completed_by:0:0,20:completion_notes:0:0,21:files_changed:0:0,22:tests_passed:0:0,23:verification_status:0:0,24:time_spent_minutes:0:0,25:context_data:0:0,26:size:0:0"},
	{"bugs", "0:id:0:1,1:key:1:0,2:title:1:0,3:slug:0:0,4:description:0:0,5:status:1:0,6:severity:1:0,7:linked_entity_type:0:0,8:linked_entity_key:0:0,9:context_data:0:0,10:file_path:0:0,11:created_at:1:0,12:updated_at:1:0,13:size:0:0"},
	{"change_cards", "0:id:0:1,1:key:1:0,2:title:1:0,3:description:0:0,4:status:1:0,5:priority:0:0,6:requested_by:0:0,7:assigned_to:0:0,8:epic_id:0:0,9:feature_id:0:0,10:related_task_id:0:0,11:justification:0:0,12:impact_analysis:0:0,13:rollback_plan:0:0,14:slug:0:0,15:file_path:0:0,16:created_at:1:0,17:updated_at:1:0,18:context_data:0:0,19:size:0:0"},
	{"ideas", "0:id:0:1,1:key:1:0,2:title:1:0,3:description:0:0,4:created_date:1:0,5:priority:0:0,6:display_order:0:0,7:notes:0:0,8:related_docs:0:0,9:dependencies:0:0,10:status:1:0,11:created_at:1:0,12:updated_at:1:0,13:converted_to_type:0:0,14:converted_to_key:0:0,15:converted_at:0:0,16:size:0:0"},
	{"tech_debts", "0:id:0:1,1:key:1:0,2:title:1:0,3:slug:0:0,4:description:0:0,5:status:1:0,6:category:1:0,7:severity:1:0,8:effort_estimate:0:0,9:context_data:0:0,10:file_path:0:0,11:created_at:1:0,12:updated_at:1:0,13:size:0:0"},
	{"questions", "0:id:0:1,1:key:1:0,2:title:1:0,3:slug:0:0,4:description:0:0,5:status:1:0,6:summary:1:0,7:blocking:1:0,8:requester:1:0,9:context_data:0:0,10:file_path:0:0,11:size:0:0,12:created_at:1:0,13:updated_at:1:0"},
	{"sprints", "0:id:0:1,1:key:1:0,2:name:1:0,3:goal:0:0,4:start_date:1:0,5:end_date:1:0,6:status:1:0,7:slug:0:0,8:file_path:0:0,9:created_at:1:0,10:updated_at:1:0"},
	{"sprint_assignments", "0:id:0:1,1:sprint_id:1:0,2:entity_type:1:0,3:entity_id:1:0,4:assigned_at:1:0,5:removed_at:0:0,6:sprint_order:0:0"},
	{"sprint_capacity", "0:id:0:1,1:sprint_id:1:0,2:agent_type:1:0,3:capacity_points:1:0,4:allocated_points:0:0,5:created_at:1:0,6:updated_at:1:0"},
	{"sprint_completions", "0:id:0:1,1:sprint_id:1:0,2:completed_at:1:0,3:planned_entity_count:1:0,4:completed_entity_count:1:0,5:carried_over_count:1:0,6:dropped_count:1:0,7:planned_size_sum:0:0,8:completed_size_sum:0:0,9:carryover_mode:1:0,10:next_sprint_id:0:0"},
	{"sprint_admission_overrides", "0:id:0:1,1:sprint_id:1:0,2:entity_type:1:0,3:entity_id:1:0,4:reason:1:0,5:requested_by:1:0,6:reason_code:1:0,7:created_at:1:0"},
	{"sprint_goal_reviews", "0:id:0:1,1:sprint_id:1:0,2:goal:1:0,3:before_result:1:0,4:after_result:1:0,5:reviewer:1:0,6:outcome:1:0,7:reviewed_at:1:0"},
	{"documents", "0:id:0:1,1:title:1:0,2:file_path:1:0,3:created_at:1:0"},
	{"entity_documents", "0:id:0:1,1:entity_type:1:0,2:entity_id:1:0,3:document_id:1:0,4:link_type:0:0,5:created_at:1:0"},
	{"entity_notes", "0:id:0:1,1:entity_type:1:0,2:entity_id:1:0,3:note_type:1:0,4:content:1:0,5:created_by:0:0,6:created_at:1:0,7:metadata:0:0"},
	{"entity_relationships", "0:id:0:1,1:from_entity_type:1:0,2:from_entity_id:1:0,3:to_entity_type:1:0,4:to_entity_id:1:0,5:relationship_type:1:0,6:created_at:1:0"},
	{"entity_history", "0:id:0:1,1:entity_type:1:0,2:entity_id:1:0,3:from_status:0:0,4:to_status:1:0,5:changed_by:0:0,6:notes:0:0,7:forced:1:0,8:rejection_reason:0:0,9:changed_at:1:0"},
	{"task_history", "0:id:0:1,1:task_id:1:0,2:old_status:0:0,3:new_status:1:0,4:agent:0:0,5:notes:0:0,6:forced:0:0,7:rejection_reason:0:0,8:timestamp:1:0"},
	{"tags", "0:id:0:1,1:name:1:0,2:created_at:1:0,3:updated_at:1:0"},
	{"entity_tags", "0:id:0:1,1:entity_type:1:0,2:entity_id:1:0,3:tag_id:1:0,4:created_at:1:0"},
	{"entity_claims", "0:id:0:1,1:entity_type:1:0,2:entity_key:1:0,3:claimed_by:1:0,4:session_id:1:0,5:claimed_at:1:0,6:last_heartbeat:1:0,7:progress:0:0,8:note:0:0,9:harness:0:0,10:harness_version:0:0,11:harness_model:0:0"},
	{"work_sessions", "0:id:0:1,1:entity_type:1:0,2:entity_key:0:0,3:task_id:0:0,4:agent_id:0:0,5:session_id:0:0,6:started_at:1:0,7:ended_at:0:0,8:outcome:0:0,9:session_notes:0:0,10:context_snapshot:0:0,11:created_at:0:0"},
	{"step_runs", "0:id:0:1,1:entity_type:1:0,2:entity_key:1:0,3:step:1:0,4:attempt:1:0,5:launcher:1:0,6:requested_model:1:0,7:reported_model:1:0,8:model_class:1:0,9:route_source:1:0,10:recorded_by:1:0,11:session_id:1:0,12:run_id:1:0,13:result:1:0,14:failure_class:1:0,15:output_tokens:0:0,16:independence:1:0,17:override_reason:1:0,18:started_at:1:0,19:ended_at:0:0"},
	{"advance_guard_consumptions", "0:id:0:1,1:entity_type:1:0,2:entity_id:1:0,3:session_id:1:0,4:from_status:1:0,5:outcome:1:0,6:consumed_at:1:0"},
	{"schema_version", "0:version:1:0,1:applied_at:1:0"},
}

func sigColumnSQLLists(table, sig string) (baseInList string, baseCount int, allowedInList string) {
	parts := strings.Split(sig, ",")
	baseQuoted := make([]string, 0, len(parts))
	allowedQuoted := make([]string, 0, len(parts)+len(knownRetiredColumnsByTable[table]))
	seen := make(map[string]bool, len(parts))
	for _, part := range parts {
		fields := strings.Split(part, ":")
		if len(fields) < 2 {
			continue
		}
		name := strings.ToLower(fields[1])
		q := "'" + strings.ReplaceAll(name, "'", "''") + "'"
		baseQuoted = append(baseQuoted, q)
		allowedQuoted = append(allowedQuoted, q)
		seen[name] = true
	}
	for _, retired := range knownRetiredColumnsByTable[table] {
		name := strings.ToLower(retired)
		if !seen[name] {
			allowedQuoted = append(allowedQuoted, "'"+strings.ReplaceAll(name, "'", "''")+"'")
		}
	}
	return strings.Join(baseQuoted, ","), len(baseQuoted), strings.Join(allowedQuoted, ",")
}

func baselineTableShapeArmSQL(ts tableColumnSig) string {
	baseInList, baseCount, allowedInList := sigColumnSQLLists(ts.table, ts.sig)
	requiredCheck := fmt.Sprintf(
		`(SELECT COUNT(*) FROM pragma_table_info('%s') WHERE LOWER(name) IN (%s)) = %d`,
		ts.table, baseInList, baseCount,
	)
	if ts.table == "ideas" {
		requiredCheck = fmt.Sprintf(
			`((SELECT COUNT(*) FROM pragma_table_info('ideas') WHERE LOWER(name) IN (%s)) = %d OR ((SELECT COUNT(*) FROM pragma_table_info('ideas') WHERE LOWER(name) IN (%s)) = %d AND EXISTS (SELECT 1 FROM pragma_table_info('ideas') WHERE LOWER(name)='order')))`,
			baseInList, baseCount, baseInList, baseCount-1,
		)
	}
	return fmt.Sprintf(`
	UNION ALL
	SELECT 'drifted_table_ddl', '%s'
	WHERE EXISTS (SELECT 1 FROM sqlite_master WHERE type='table' AND name='%s')
	  AND NOT EXISTS (SELECT 1 FROM pragma_table_xinfo('%s') WHERE hidden != 1 AND (hidden != 0 OR LOWER(name) NOT IN (%s)))
	  AND %s
	  AND COALESCE((SELECT group_concat(cid || ':' || LOWER(name) || ':' || "notnull" || ':' || pk, ',') FROM (SELECT cid, name, "notnull", pk FROM pragma_table_info('%s') ORDER BY cid)), '') <> '%s'`,
		ts.table, ts.table, ts.table, allowedInList, requiredCheck, ts.table, ts.sig,
	)
}

func baselineHealthTableNamesSQL() string {
	quoted := make([]string, len(baselineTableColumnSignatures))
	for i, ts := range baselineTableColumnSignatures {
		quoted[i] = "'" + strings.ReplaceAll(ts.table, "'", "''") + "'"
	}
	return strings.Join(quoted, ", ")
}

// baselineTableShapeHealthSQL appends UNION ALL arms to schemaHealthQuery so
// warm opens detect known column-order/nullability/PK drift across existing
// non-FTS baseline tables (without triggering on missing tables or unknown /
// renamed columns like TestB079/TestB100) plus FK drift on change_cards,
// features, tasks, task_history, and work_sessions within the single health
// round trip (<= 2 queries).
func baselineTableShapeHealthSQL() string {
	var b strings.Builder
	for _, ts := range baselineTableColumnSignatures {
		b.WriteString(baselineTableShapeArmSQL(ts))
	}
	b.WriteString(`
	UNION ALL
	SELECT 'drifted_table_ddl', 'change_cards_fks'
	WHERE EXISTS (SELECT 1 FROM sqlite_master WHERE type='table' AND name='change_cards')
	  AND (SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name IN ('epics','features','tasks')) = 3
	  AND NOT EXISTS (SELECT 1 FROM pragma_foreign_key_list('change_cards')
	       WHERE LOWER("table") NOT IN ('epics','features','tasks')
	         AND LOWER("table") NOT LIKE '%\_old' ESCAPE '\')
	  AND (SELECT COUNT(*) FROM pragma_foreign_key_list('change_cards')
	       WHERE ((LOWER("from")='epic_id' AND LOWER("table")='epics')
	           OR (LOWER("from")='feature_id' AND LOWER("table")='features')
	           OR (LOWER("from")='related_task_id' AND LOWER("table")='tasks'))
	         AND LOWER(on_delete)='set null') <> 3`)
	for _, fk := range []struct{ table, col, parent string }{
		{"features", "epic_id", "epics"},
		{"tasks", "feature_id", "features"},
		{"task_history", "task_id", "tasks"},
		{"work_sessions", "task_id", "tasks"},
	} {
		b.WriteString(fmt.Sprintf(`
	UNION ALL
	SELECT 'drifted_table_ddl', '%s_fk'
	WHERE EXISTS (SELECT 1 FROM sqlite_master WHERE type='table' AND name='%s')
	  AND EXISTS (SELECT 1 FROM sqlite_master WHERE type='table' AND name='%s')
	  AND NOT EXISTS (SELECT 1 FROM pragma_foreign_key_list('%s')
	       WHERE LOWER("table") <> '%s'
	         AND LOWER("table") NOT LIKE '%%\_old' ESCAPE '\')
	  AND NOT EXISTS (SELECT 1 FROM pragma_foreign_key_list('%s')
	       WHERE LOWER("from")='%s' AND LOWER("table")='%s' AND LOWER(on_delete)='cascade')`,
			fk.table, fk.table, fk.parent, fk.table, fk.parent, fk.table, fk.col, fk.parent,
		))
	}
	return b.String()
}
