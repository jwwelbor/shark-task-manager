package db

import "fmt"

// baselineChangeCardsTableSQL defines Schema v37 change_cards with ON DELETE SET NULL
// on epic_id, feature_id, and related_task_id. Reused by migration_v37.go.
const baselineChangeCardsTableSQL = `CREATE TABLE IF NOT EXISTS change_cards (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	key TEXT NOT NULL UNIQUE,
	title TEXT NOT NULL,
	description TEXT,
	status TEXT NOT NULL DEFAULT 'proposed',
	priority INTEGER CHECK (priority >= 1 AND priority <= 10) DEFAULT 5,
	requested_by TEXT,
	assigned_to TEXT,
	epic_id INTEGER REFERENCES epics(id) ON DELETE SET NULL,
	feature_id INTEGER REFERENCES features(id) ON DELETE SET NULL,
	related_task_id INTEGER REFERENCES tasks(id) ON DELETE SET NULL,
	justification TEXT,
	impact_analysis TEXT,
	rollback_plan TEXT,
	slug TEXT,
	file_path TEXT,
	created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
	updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
	context_data TEXT,
	size INTEGER NULL
)`

const taskHistoryTableSQL = `CREATE TABLE IF NOT EXISTS task_history (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	task_id INTEGER NOT NULL,
	old_status TEXT,
	new_status TEXT NOT NULL,
	agent TEXT,
	notes TEXT,
	forced BOOLEAN DEFAULT FALSE,
	rejection_reason TEXT,
	timestamp TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
	FOREIGN KEY (task_id) REFERENCES tasks(id) ON DELETE CASCADE
)`

const baselineFeaturesTableSQL = `CREATE TABLE IF NOT EXISTS features (
		id INTEGER PRIMARY KEY AUTOINCREMENT, epic_id INTEGER NOT NULL, key TEXT NOT NULL UNIQUE,
		title TEXT NOT NULL, description TEXT, status TEXT NOT NULL,
		progress_pct REAL NOT NULL DEFAULT 0.0 CHECK (progress_pct >= 0.0 AND progress_pct <= 100.0),
		execution_order INTEGER NULL, file_path TEXT,
		created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
		updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
		slug TEXT, status_override BOOLEAN DEFAULT 0, context_data TEXT, size INTEGER NULL,
		FOREIGN KEY (epic_id) REFERENCES epics(id) ON DELETE CASCADE
	)`

const baselineTasksTableSQL = `CREATE TABLE IF NOT EXISTS tasks (
		id INTEGER PRIMARY KEY AUTOINCREMENT, feature_id INTEGER NOT NULL, key TEXT NOT NULL UNIQUE,
		title TEXT NOT NULL, description TEXT, status TEXT NOT NULL, agent_type TEXT,
		priority INTEGER NOT NULL DEFAULT 5 CHECK (priority >= 1 AND priority <= 10),
		depends_on TEXT, assigned_agent TEXT, file_path TEXT, blocked_reason TEXT,
		execution_order INTEGER NULL, created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
		started_at TIMESTAMP, completed_at TIMESTAMP, blocked_at TIMESTAMP,
		updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
		slug TEXT, completed_by TEXT, completion_notes TEXT, files_changed TEXT,
		tests_passed BOOLEAN DEFAULT 0,
		verification_status TEXT CHECK(verification_status IN ('pending', 'verified', 'needs_rework')) DEFAULT 'pending',
		time_spent_minutes INTEGER, context_data TEXT, size INTEGER NULL,
		FOREIGN KEY (feature_id) REFERENCES features(id) ON DELETE CASCADE
	)`

const baselineWorkSessionsTableSQL = `CREATE TABLE IF NOT EXISTS work_sessions (
		id INTEGER PRIMARY KEY AUTOINCREMENT, entity_type TEXT NOT NULL DEFAULT 'task',
		entity_key TEXT, task_id INTEGER, agent_id TEXT, session_id TEXT,
		started_at TIMESTAMP NOT NULL, ended_at TIMESTAMP, outcome TEXT,
		session_notes TEXT, context_snapshot TEXT,
		created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
		FOREIGN KEY (task_id) REFERENCES tasks(id) ON DELETE CASCADE
	)`

const baselineStepRunsTableSQL = `CREATE TABLE IF NOT EXISTS step_runs (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		entity_type TEXT NOT NULL,
		entity_key TEXT NOT NULL,
		step TEXT NOT NULL,
		attempt INTEGER NOT NULL,
		launcher TEXT NOT NULL,
		requested_model TEXT NOT NULL DEFAULT '',
		reported_model TEXT NOT NULL DEFAULT '',
		model_class TEXT NOT NULL DEFAULT '',
		route_source TEXT NOT NULL,
		recorded_by TEXT NOT NULL,
		session_id TEXT NOT NULL DEFAULT '',
		run_id TEXT NOT NULL DEFAULT '',
		result TEXT NOT NULL DEFAULT 'running' CHECK(result IN ('running','succeeded','prework_failed','partway_failed')),
		failure_class TEXT NOT NULL DEFAULT '',
		output_tokens INTEGER,
		independence TEXT NOT NULL DEFAULT 'not_required',
		override_reason TEXT NOT NULL DEFAULT '',
		started_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
		ended_at TIMESTAMP
	)`

func stepRunsIndexStatements() []namedSQL {
	return []namedSQL{
		{"index idx_step_runs_entity_step", `CREATE INDEX IF NOT EXISTS idx_step_runs_entity_step ON step_runs(entity_type, entity_key, step)`},
		{"index idx_step_runs_running_session", `CREATE INDEX IF NOT EXISTS idx_step_runs_running_session ON step_runs(session_id) WHERE result = 'running'`},
	}
}

func baselineChangeCardsIndexStatements() []namedSQL {
	return []namedSQL{
		{"index idx_change_cards_key", `CREATE UNIQUE INDEX IF NOT EXISTS idx_change_cards_key ON change_cards(key)`},
		{"index idx_change_cards_status", `CREATE INDEX IF NOT EXISTS idx_change_cards_status ON change_cards(status)`},
		{"index idx_change_cards_epic_id", `CREATE INDEX IF NOT EXISTS idx_change_cards_epic_id ON change_cards(epic_id)`},
		{"index idx_change_cards_feature_id", `CREATE INDEX IF NOT EXISTS idx_change_cards_feature_id ON change_cards(feature_id)`},
		{"index idx_change_cards_slug", `CREATE INDEX IF NOT EXISTS idx_change_cards_slug ON change_cards(slug)`},
	}
}

// taskHistoryIndexStatements returns all three v36 task_history indexes.
func taskHistoryIndexStatements() []namedSQL {
	return []namedSQL{
		{"index idx_task_history_task_id", `CREATE INDEX IF NOT EXISTS idx_task_history_task_id ON task_history(task_id)`},
		{"index idx_task_history_timestamp", `CREATE INDEX IF NOT EXISTS idx_task_history_timestamp ON task_history(timestamp DESC)`},
		{"index idx_task_history_rejection_reason", `CREATE INDEX IF NOT EXISTS idx_task_history_rejection_reason ON task_history(rejection_reason) WHERE rejection_reason IS NOT NULL`},
	}
}

var baselineCoreTables = []namedSQL{
	{"table epics", `CREATE TABLE IF NOT EXISTS epics (
		id INTEGER PRIMARY KEY AUTOINCREMENT, key TEXT NOT NULL UNIQUE, title TEXT NOT NULL,
		description TEXT, status TEXT NOT NULL,
		priority TEXT NOT NULL CHECK (priority IN ('high', 'medium', 'low')),
		business_value TEXT CHECK (business_value IN ('high', 'medium', 'low')),
		file_path TEXT, created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
		updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
		slug TEXT, context_data TEXT, size INTEGER NULL
	)`},
	{"table features", baselineFeaturesTableSQL},
	{"table tasks", baselineTasksTableSQL},
	{"table bugs", `CREATE TABLE IF NOT EXISTS bugs (
		id INTEGER PRIMARY KEY AUTOINCREMENT, key TEXT NOT NULL UNIQUE, title TEXT NOT NULL,
		slug TEXT, description TEXT, status TEXT NOT NULL DEFAULT 'reported',
		severity TEXT NOT NULL CHECK (severity IN ('critical', 'high', 'medium', 'low')) DEFAULT 'medium',
		linked_entity_type TEXT, linked_entity_key TEXT, context_data TEXT, file_path TEXT,
		created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
		updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP, size INTEGER NULL
	)`},
	{"table change_cards", baselineChangeCardsTableSQL},
	{"table ideas", `CREATE TABLE IF NOT EXISTS ideas (
		id INTEGER PRIMARY KEY AUTOINCREMENT, key TEXT NOT NULL UNIQUE, title TEXT NOT NULL,
		description TEXT, created_date TIMESTAMP NOT NULL,
		priority INTEGER CHECK (priority >= 1 AND priority <= 10), display_order INTEGER,
		notes TEXT, related_docs TEXT, dependencies TEXT,
		status TEXT NOT NULL CHECK (status IN ('new', 'on_hold', 'converted', 'archived')) DEFAULT 'new',
		created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
		updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
		converted_to_type TEXT CHECK (converted_to_type IN ('epic', 'feature', 'task')),
		converted_to_key TEXT, converted_at TIMESTAMP, size INTEGER NULL
	)`},
	{"table tech_debts", `CREATE TABLE IF NOT EXISTS tech_debts (
		id INTEGER PRIMARY KEY AUTOINCREMENT, key TEXT NOT NULL UNIQUE, title TEXT NOT NULL,
		slug TEXT, description TEXT, status TEXT NOT NULL DEFAULT 'identified',
		category TEXT NOT NULL CHECK (category IN ('code-quality', 'architecture', 'dependency', 'testing', 'performance', 'documentation')) DEFAULT 'code-quality',
		severity TEXT NOT NULL CHECK (severity IN ('critical', 'high', 'medium', 'low')) DEFAULT 'medium',
		effort_estimate TEXT, context_data TEXT, file_path TEXT,
		created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
		updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP, size INTEGER NULL
	)`},
	{"table questions", `CREATE TABLE IF NOT EXISTS questions (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		key TEXT NOT NULL UNIQUE CHECK (key GLOB 'Q[0-9][0-9][0-9]' AND key <> 'Q000'),
		title TEXT NOT NULL, slug TEXT, description TEXT, status TEXT NOT NULL,
		summary TEXT NOT NULL, blocking INTEGER NOT NULL DEFAULT 0 CHECK (blocking IN (0, 1)),
		requester TEXT NOT NULL, context_data TEXT, file_path TEXT, size INTEGER,
		created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
		updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
	)`},
}

var baselineSprintTables = []namedSQL{
	{"table sprints", `CREATE TABLE IF NOT EXISTS sprints (
		id INTEGER PRIMARY KEY AUTOINCREMENT, key TEXT NOT NULL UNIQUE, name TEXT NOT NULL,
		goal TEXT, start_date DATE NOT NULL, end_date DATE NOT NULL,
		status TEXT NOT NULL DEFAULT 'planning', slug TEXT, file_path TEXT,
		created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
		updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
		CHECK (start_date < end_date)
	)`},
	{"table sprint_assignments", `CREATE TABLE IF NOT EXISTS sprint_assignments (
		id INTEGER PRIMARY KEY AUTOINCREMENT, sprint_id INTEGER NOT NULL,
		entity_type TEXT NOT NULL, entity_id INTEGER NOT NULL,
		assigned_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
		removed_at TIMESTAMP, sprint_order INTEGER,
		FOREIGN KEY (sprint_id) REFERENCES sprints(id) ON DELETE CASCADE
	)`},
	{"table sprint_capacity", `CREATE TABLE IF NOT EXISTS sprint_capacity (
		id INTEGER PRIMARY KEY AUTOINCREMENT, sprint_id INTEGER NOT NULL,
		agent_type TEXT NOT NULL, capacity_points REAL NOT NULL DEFAULT 0,
		allocated_points REAL, created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
		updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
		FOREIGN KEY (sprint_id) REFERENCES sprints(id) ON DELETE CASCADE,
		UNIQUE (sprint_id, agent_type)
	)`},
	{"table sprint_completions", `CREATE TABLE IF NOT EXISTS sprint_completions (
		id INTEGER PRIMARY KEY AUTOINCREMENT, sprint_id INTEGER NOT NULL UNIQUE,
		completed_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
		planned_entity_count INTEGER NOT NULL DEFAULT 0,
		completed_entity_count INTEGER NOT NULL DEFAULT 0,
		carried_over_count INTEGER NOT NULL DEFAULT 0,
		dropped_count INTEGER NOT NULL DEFAULT 0,
		planned_size_sum REAL, completed_size_sum REAL, carryover_mode TEXT NOT NULL,
		next_sprint_id INTEGER,
		FOREIGN KEY (sprint_id) REFERENCES sprints(id) ON DELETE CASCADE,
		FOREIGN KEY (next_sprint_id) REFERENCES sprints(id)
	)`},
	{"table sprint_admission_overrides", `CREATE TABLE IF NOT EXISTS sprint_admission_overrides (
		id INTEGER PRIMARY KEY AUTOINCREMENT, sprint_id INTEGER NOT NULL,
		entity_type TEXT NOT NULL, entity_id INTEGER NOT NULL,
		reason TEXT NOT NULL, requested_by TEXT NOT NULL, reason_code TEXT NOT NULL,
		created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
		FOREIGN KEY (sprint_id) REFERENCES sprints(id) ON DELETE CASCADE,
		UNIQUE (sprint_id, entity_type, entity_id)
	)`},
	{"table sprint_goal_reviews", `CREATE TABLE IF NOT EXISTS sprint_goal_reviews (
		id INTEGER PRIMARY KEY AUTOINCREMENT, sprint_id INTEGER NOT NULL,
		goal TEXT NOT NULL, before_result TEXT NOT NULL, after_result TEXT NOT NULL,
		reviewer TEXT NOT NULL,
		outcome TEXT NOT NULL CHECK (outcome IN ('accepted', 'rejected')),
		reviewed_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
		FOREIGN KEY (sprint_id) REFERENCES sprints(id) ON DELETE CASCADE
	)`},
}

var baselinePolymorphicTables = []namedSQL{
	{"table documents", `CREATE TABLE IF NOT EXISTS documents (
		id INTEGER PRIMARY KEY AUTOINCREMENT, title TEXT NOT NULL, file_path TEXT NOT NULL,
		created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
		UNIQUE(title, file_path)
	)`},
	{"table entity_documents", `CREATE TABLE IF NOT EXISTS entity_documents (
		id INTEGER PRIMARY KEY AUTOINCREMENT, entity_type TEXT NOT NULL,
		entity_id INTEGER NOT NULL,
		document_id INTEGER NOT NULL REFERENCES documents(id) ON DELETE CASCADE,
		link_type TEXT DEFAULT 'general',
		created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
		UNIQUE(entity_type, entity_id, document_id)
	)`},
	{"table entity_notes", `CREATE TABLE IF NOT EXISTS entity_notes (
		id INTEGER PRIMARY KEY AUTOINCREMENT, entity_type TEXT NOT NULL,
		entity_id INTEGER NOT NULL, note_type TEXT NOT NULL, content TEXT NOT NULL,
		created_by TEXT, created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
		metadata TEXT
	)`},
	{"table entity_relationships", `CREATE TABLE IF NOT EXISTS entity_relationships (
		id INTEGER PRIMARY KEY AUTOINCREMENT, from_entity_type TEXT NOT NULL,
		from_entity_id INTEGER NOT NULL, to_entity_type TEXT NOT NULL,
		to_entity_id INTEGER NOT NULL,
		relationship_type TEXT NOT NULL CHECK(relationship_type IN (
			'depends_on','blocks','related_to','follows',
			'spawned_from','duplicates','references','linked_to','question_blocks'
		)),
		created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
		UNIQUE(from_entity_type, from_entity_id, to_entity_type, to_entity_id, relationship_type)
	)`},
	{"table entity_history", `CREATE TABLE IF NOT EXISTS entity_history (
		id INTEGER PRIMARY KEY AUTOINCREMENT, entity_type TEXT NOT NULL,
		entity_id INTEGER NOT NULL, from_status TEXT, to_status TEXT NOT NULL,
		changed_by TEXT, notes TEXT, forced INTEGER NOT NULL DEFAULT 0,
		rejection_reason TEXT, changed_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
	)`},
	{"table task_history", taskHistoryTableSQL},
	{"table tags", `CREATE TABLE IF NOT EXISTS tags (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL UNIQUE COLLATE NOCASE,
		created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
		updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
	)`},
	{"table entity_tags", `CREATE TABLE IF NOT EXISTS entity_tags (
		id INTEGER PRIMARY KEY AUTOINCREMENT, entity_type TEXT NOT NULL,
		entity_id INTEGER NOT NULL,
		tag_id INTEGER NOT NULL REFERENCES tags(id) ON DELETE CASCADE,
		created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
		UNIQUE(entity_type, entity_id, tag_id)
	)`},
	{"table entity_claims", `CREATE TABLE IF NOT EXISTS entity_claims (
		id INTEGER PRIMARY KEY AUTOINCREMENT, entity_type TEXT NOT NULL,
		entity_key TEXT NOT NULL, claimed_by TEXT NOT NULL, session_id TEXT NOT NULL,
		claimed_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
		last_heartbeat TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
		progress REAL, note TEXT, harness TEXT, harness_version TEXT, harness_model TEXT,
		UNIQUE(entity_type, entity_key)
	)`},
	{"table work_sessions", baselineWorkSessionsTableSQL},
	{"table step_runs", baselineStepRunsTableSQL},
	{"table advance_guard_consumptions", `CREATE TABLE IF NOT EXISTS advance_guard_consumptions (
		id INTEGER PRIMARY KEY AUTOINCREMENT, entity_type TEXT NOT NULL,
		entity_id INTEGER NOT NULL, session_id TEXT NOT NULL,
		from_status TEXT NOT NULL, outcome TEXT NOT NULL,
		consumed_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
		UNIQUE(entity_type, entity_id, session_id, from_status, outcome)
	)`},
	{"table entity_search_fts", `CREATE VIRTUAL TABLE IF NOT EXISTS entity_search_fts USING fts5(
		entity_type UNINDEXED, entity_id UNINDEXED, key, title, body,
		note_text, metadata_text, status UNINDEXED, severity UNINDEXED,
		tokenize='porter unicode61'
	)`},
	{"table schema_version", `CREATE TABLE IF NOT EXISTS schema_version (
		version INTEGER NOT NULL,
		applied_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
	)`},
}

func baselineTableStatements() []namedSQL {
	total := len(baselineCoreTables) + len(baselineSprintTables) + len(baselinePolymorphicTables)
	stmts := make([]namedSQL, 0, total)
	stmts = append(stmts, baselineCoreTables...)
	stmts = append(stmts, baselineSprintTables...)
	return append(stmts, baselinePolymorphicTables...)
}

func baselineCoreIndexStatements() []namedSQL {
	stmts := []namedSQL{
		{"index idx_epics_key", `CREATE UNIQUE INDEX IF NOT EXISTS idx_epics_key ON epics(key)`},
		{"index idx_epics_status", `CREATE INDEX IF NOT EXISTS idx_epics_status ON epics(status)`},
		{"index idx_epics_slug", `CREATE INDEX IF NOT EXISTS idx_epics_slug ON epics(slug)`},
		{"index idx_epics_file_path", `CREATE INDEX IF NOT EXISTS idx_epics_file_path ON epics(file_path)`},
		{"index idx_features_key", `CREATE UNIQUE INDEX IF NOT EXISTS idx_features_key ON features(key)`},
		{"index idx_features_epic_id", `CREATE INDEX IF NOT EXISTS idx_features_epic_id ON features(epic_id)`},
		{"index idx_features_status", `CREATE INDEX IF NOT EXISTS idx_features_status ON features(status)`},
		{"index idx_features_slug", `CREATE INDEX IF NOT EXISTS idx_features_slug ON features(slug)`},
		{"index idx_features_file_path", `CREATE INDEX IF NOT EXISTS idx_features_file_path ON features(file_path)`},
		{"index idx_features_status_override", `CREATE INDEX IF NOT EXISTS idx_features_status_override ON features(status_override)`},
		{"index idx_tasks_key", `CREATE UNIQUE INDEX IF NOT EXISTS idx_tasks_key ON tasks(key)`},
		{"index idx_tasks_feature_id", `CREATE INDEX IF NOT EXISTS idx_tasks_feature_id ON tasks(feature_id)`},
		{"index idx_tasks_status", `CREATE INDEX IF NOT EXISTS idx_tasks_status ON tasks(status)`},
		{"index idx_tasks_agent_type", `CREATE INDEX IF NOT EXISTS idx_tasks_agent_type ON tasks(agent_type)`},
		{"index idx_tasks_status_priority", `CREATE INDEX IF NOT EXISTS idx_tasks_status_priority ON tasks(status, priority)`},
		{"index idx_tasks_priority", `CREATE INDEX IF NOT EXISTS idx_tasks_priority ON tasks(priority)`},
		{"index idx_tasks_file_path", `CREATE INDEX IF NOT EXISTS idx_tasks_file_path ON tasks(file_path)`},
		{"index idx_tasks_slug", `CREATE INDEX IF NOT EXISTS idx_tasks_slug ON tasks(slug)`},
		{"index idx_tasks_completed_by", `CREATE INDEX IF NOT EXISTS idx_tasks_completed_by ON tasks(completed_by)`},
		{"index idx_tasks_verification_status", `CREATE INDEX IF NOT EXISTS idx_tasks_verification_status ON tasks(verification_status)`},
		{"index idx_bugs_key", `CREATE UNIQUE INDEX IF NOT EXISTS idx_bugs_key ON bugs(key)`},
		{"index idx_bugs_status", `CREATE INDEX IF NOT EXISTS idx_bugs_status ON bugs(status)`},
		{"index idx_bugs_severity", `CREATE INDEX IF NOT EXISTS idx_bugs_severity ON bugs(severity)`},
		{"index idx_bugs_linked_entity_type", `CREATE INDEX IF NOT EXISTS idx_bugs_linked_entity_type ON bugs(linked_entity_type)`},
		{"index idx_bugs_slug", `CREATE INDEX IF NOT EXISTS idx_bugs_slug ON bugs(slug)`},
		{"index idx_ideas_key", `CREATE UNIQUE INDEX IF NOT EXISTS idx_ideas_key ON ideas(key)`},
		{"index idx_ideas_status", `CREATE INDEX IF NOT EXISTS idx_ideas_status ON ideas(status)`},
		{"index idx_ideas_created_date", `CREATE INDEX IF NOT EXISTS idx_ideas_created_date ON ideas(created_date DESC)`},
		{"index idx_ideas_priority", `CREATE INDEX IF NOT EXISTS idx_ideas_priority ON ideas(priority)`},
		{"index idx_tech_debts_key", `CREATE UNIQUE INDEX IF NOT EXISTS idx_tech_debts_key ON tech_debts(key)`},
		{"index idx_tech_debts_status", `CREATE INDEX IF NOT EXISTS idx_tech_debts_status ON tech_debts(status)`},
		{"index idx_tech_debts_category", `CREATE INDEX IF NOT EXISTS idx_tech_debts_category ON tech_debts(category)`},
		{"index idx_tech_debts_severity", `CREATE INDEX IF NOT EXISTS idx_tech_debts_severity ON tech_debts(severity)`},
		{"index idx_tech_debts_slug", `CREATE INDEX IF NOT EXISTS idx_tech_debts_slug ON tech_debts(slug)`},
		{"index idx_questions_key_unique", `CREATE UNIQUE INDEX IF NOT EXISTS idx_questions_key_unique ON questions(key)`},
		{"index idx_questions_key_lookup", `CREATE INDEX IF NOT EXISTS idx_questions_key_lookup ON questions(key)`},
		{"index idx_questions_status_requester_blocking_key", `CREATE INDEX IF NOT EXISTS idx_questions_status_requester_blocking_key ON questions(status, requester, blocking, key)`},
	}
	return append(stmts, baselineChangeCardsIndexStatements()...)
}

func baselineSprintAndPolyIndexStatements() []namedSQL {
	stmts := []namedSQL{
		{"index idx_sprints_key", `CREATE UNIQUE INDEX IF NOT EXISTS idx_sprints_key ON sprints(key)`},
		{"index idx_sprints_status", `CREATE INDEX IF NOT EXISTS idx_sprints_status ON sprints(status)`},
		{"index idx_sprints_slug", `CREATE INDEX IF NOT EXISTS idx_sprints_slug ON sprints(slug)`},
		{"index idx_sprint_assignments_sprint", `CREATE INDEX IF NOT EXISTS idx_sprint_assignments_sprint ON sprint_assignments(sprint_id)`},
		{"index idx_sprint_assignments_entity", `CREATE INDEX IF NOT EXISTS idx_sprint_assignments_entity ON sprint_assignments(entity_type, entity_id)`},
		{"index idx_sprint_assignments_active_one", `CREATE UNIQUE INDEX IF NOT EXISTS idx_sprint_assignments_active_one ON sprint_assignments(entity_type, entity_id) WHERE removed_at IS NULL`},
		{"index idx_sprint_assignments_order_unique", `CREATE UNIQUE INDEX IF NOT EXISTS idx_sprint_assignments_order_unique ON sprint_assignments(sprint_id, sprint_order) WHERE sprint_order IS NOT NULL AND removed_at IS NULL`},
		{"index idx_sprint_capacity_sprint", `CREATE INDEX IF NOT EXISTS idx_sprint_capacity_sprint ON sprint_capacity(sprint_id)`},
		{"index idx_sprint_completions_sprint", `CREATE INDEX IF NOT EXISTS idx_sprint_completions_sprint ON sprint_completions(sprint_id)`},
		{"index idx_sprint_goal_reviews_latest", `CREATE INDEX IF NOT EXISTS idx_sprint_goal_reviews_latest ON sprint_goal_reviews(sprint_id, reviewed_at DESC, id DESC)`},
		{"index idx_documents_title", `CREATE INDEX IF NOT EXISTS idx_documents_title ON documents(title)`},
		{"index idx_documents_file_path", `CREATE INDEX IF NOT EXISTS idx_documents_file_path ON documents(file_path)`},
		{"index idx_entity_documents_lookup", `CREATE INDEX IF NOT EXISTS idx_entity_documents_lookup ON entity_documents(entity_type, entity_id)`},
		{"index idx_entity_documents_document", `CREATE INDEX IF NOT EXISTS idx_entity_documents_document ON entity_documents(document_id)`},
		{"index idx_entity_notes_entity_type", `CREATE INDEX IF NOT EXISTS idx_entity_notes_entity_type ON entity_notes(entity_type, entity_id, note_type)`},
		{"index idx_entity_notes_type", `CREATE INDEX IF NOT EXISTS idx_entity_notes_type ON entity_notes(note_type)`},
		{"index idx_entity_notes_created_at", `CREATE INDEX IF NOT EXISTS idx_entity_notes_created_at ON entity_notes(created_at)`},
		{"index idx_entity_notes_type_entity", `CREATE INDEX IF NOT EXISTS idx_entity_notes_type_entity ON entity_notes(note_type, entity_type, entity_id)`},
		{"index idx_er_from", `CREATE INDEX IF NOT EXISTS idx_er_from ON entity_relationships(from_entity_type, from_entity_id)`},
		{"index idx_er_to", `CREATE INDEX IF NOT EXISTS idx_er_to ON entity_relationships(to_entity_type, to_entity_id)`},
		{"index idx_er_type", `CREATE INDEX IF NOT EXISTS idx_er_type ON entity_relationships(relationship_type)`},
		{"index idx_entity_history_lookup", `CREATE INDEX IF NOT EXISTS idx_entity_history_lookup ON entity_history(entity_type, entity_id)`},
		{"index idx_entity_history_time", `CREATE INDEX IF NOT EXISTS idx_entity_history_time ON entity_history(changed_at)`},
		{"index idx_entity_history_entity_time", `CREATE INDEX IF NOT EXISTS idx_entity_history_entity_time ON entity_history(entity_type, entity_id, changed_at)`},
		{"index idx_tags_name", `CREATE UNIQUE INDEX IF NOT EXISTS idx_tags_name ON tags(name)`},
		{"index idx_tags_created_at", `CREATE INDEX IF NOT EXISTS idx_tags_created_at ON tags(created_at)`},
		{"index idx_entity_tags_entity", `CREATE INDEX IF NOT EXISTS idx_entity_tags_entity ON entity_tags(entity_type, entity_id)`},
		{"index idx_entity_tags_tag", `CREATE INDEX IF NOT EXISTS idx_entity_tags_tag ON entity_tags(tag_id)`},
		{"index idx_entity_tags_tag_entity", `CREATE INDEX IF NOT EXISTS idx_entity_tags_tag_entity ON entity_tags(tag_id, entity_type)`},
		{"index idx_entity_claims_heartbeat", `CREATE INDEX IF NOT EXISTS idx_entity_claims_heartbeat ON entity_claims(last_heartbeat)`},
		{"index idx_entity_claims_key", `CREATE INDEX IF NOT EXISTS idx_entity_claims_key ON entity_claims(entity_type, entity_key)`},
		{"index idx_work_sessions_entity", `CREATE INDEX IF NOT EXISTS idx_work_sessions_entity ON work_sessions(entity_type, entity_key)`},
		{"index idx_work_sessions_task_id", `CREATE INDEX IF NOT EXISTS idx_work_sessions_task_id ON work_sessions(task_id)`},
		{"index idx_work_sessions_agent_id", `CREATE INDEX IF NOT EXISTS idx_work_sessions_agent_id ON work_sessions(agent_id)`},
		{"index idx_work_sessions_started_at", `CREATE INDEX IF NOT EXISTS idx_work_sessions_started_at ON work_sessions(started_at)`},
		{"index idx_work_sessions_active", `CREATE INDEX IF NOT EXISTS idx_work_sessions_active ON work_sessions(entity_type, entity_key, ended_at) WHERE ended_at IS NULL`},
		{"index idx_advance_guard_lookup", `CREATE INDEX IF NOT EXISTS idx_advance_guard_lookup ON advance_guard_consumptions(entity_type, entity_id, session_id, from_status, outcome)`},
	}
	stmts = append(stmts, stepRunsIndexStatements()...)
	return append(stmts, taskHistoryIndexStatements()...)
}

func baselineIndexStatements() []namedSQL {
	return append(baselineCoreIndexStatements(), baselineSprintAndPolyIndexStatements()...)
}

// applyBaselineV37Schema installs tables, indexes, views, and triggers in
// dependency order as individual statements (libSQL/Turso safe).
func applyBaselineV37Schema(exec sqlExecutor) error {
	phases := []struct {
		label string
		stmts []namedSQL
	}{
		{"baseline tables", baselineTableStatements()},
		{"baseline indexes", baselineIndexStatements()},
		{"baseline views", baselineViewStatements()},
		{"baseline triggers", baselineTriggerStatements()},
	}
	for _, phase := range phases {
		if err := execStatements(exec, phase.stmts); err != nil {
			return fmt.Errorf("apply %s: %w", phase.label, err)
		}
	}
	return nil
}
