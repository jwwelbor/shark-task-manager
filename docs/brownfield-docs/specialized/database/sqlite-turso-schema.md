# SQLite & Turso (libSQL) Database Schema

> Part of the Shark Task Manager Brownfield Analysis
> Generated: 2026-12-20T18:08:00-06:00

Shark persists all operational state in a dual-backend relational SQLite schema (**`CurrentSchemaVersion = 36`**, `internal/db/db.go:490`), supporting local pure-Go SQLite (`modernc.org/sqlite v1.47.0`) and remote Turso cloud (`github.com/tursodatabase/libsql-client-go`).

---

## 1. Schema Overview & Entity-Relationship Diagram

```mermaid
erDiagram
    epics ||--o{ features : "epic_id (CASCADE)"
    features ||--o{ tasks : "feature_id (CASCADE)"
    epics ||--o{ change_cards : "epic_id (no ON DELETE)"
    features ||--o{ change_cards : "feature_id (no ON DELETE)"
    tasks ||--o{ change_cards : "related_task_id (no ON DELETE)"
    tasks ||--o{ task_history : "task_id (legacy)"
    tasks ||--o{ work_sessions : "task_id (nullable, CASCADE)"
    sprints ||--o{ sprint_assignments : "sprint_id (CASCADE)"
    sprints ||--o{ sprint_capacity : "sprint_id (CASCADE)"
    sprints ||--o| sprint_completions : "sprint_id (UNIQUE, CASCADE)"
    sprints ||--o{ sprint_admission_overrides : "sprint_id (CASCADE)"
    sprints ||--o{ sprint_goal_reviews : "sprint_id (CASCADE)"
    documents ||--o{ entity_documents : "document_id (CASCADE)"
    tags ||--o{ entity_tags : "tag_id (CASCADE)"
```

*Polymorphic tables (`entity_notes`, `entity_history`, `entity_relationships`, `entity_documents`, `entity_tags`, `entity_claims`, `work_sessions`, `advance_guard_consumptions`, `sprint_assignments`, `entity_search_fts`) reference entities by `(entity_type, entity_id)` or `(entity_type, entity_key)` without SQL foreign keys.*

---

## 2. Complete Active Table Inventory (25 Tables + 1 FTS5 Virtual Table)

### Core Work Entities

| Table | PK / FKs | Key Constraints | Indexes & Triggers | Source |
|---|---|---|---|---|
| `epics` | PK `id` | `key UNIQUE`; `priority IN ('high','medium','low')`; `business_value IN ('high','medium','low')` | `idx_epics_{key,status,file_path,slug}`; `epics_updated_at` | `db.go:113` |
| `features` | PK `id`; FK `epic_id → epics(id) ON DELETE CASCADE` | `key UNIQUE`; `0.0 <= progress_pct <= 100.0` | `idx_features_{key,epic_id,status,file_path,slug,status_override}`; `features_updated_at` | `db.go:137` |
| `tasks` | PK `id`; FK `feature_id → features(id) ON DELETE CASCADE` | `key UNIQUE`; `1 <= priority <= 10`; `verification_status IN ('pending','verified','needs_rework')` | 10 indexes (`key`, `feature_id`, `status`, `agent_type`, `status_priority`, `priority`, `file_path`, `slug`, `completed_by`, `verification_status`); `tasks_updated_at` | `db.go:164,1875` |
| `bugs` | PK `id` | `key UNIQUE`; `severity IN ('critical','high','medium','low')` | `idx_bugs_{key,status,severity,linked_entity_type,slug}`; `bugs_updated_at` | `db.go:3108` |
| `change_cards` | PK `id`; optional FKs `epic_id`, `feature_id`, `related_task_id` *(missing `ON DELETE`!)* | `key UNIQUE`; `1 <= priority <= 10` | `idx_change_cards_{key,status,epic_id,feature_id,slug}`; `change_cards_updated_at` | `db.go:3152` |
| `ideas` | PK `id` | `key UNIQUE`; `1 <= priority <= 10`; `status IN ('new','on_hold','converted','archived')`; `converted_to_type IN ('epic','feature','task')` | `idx_ideas_{key,status,created_date DESC,priority}`; `ideas_updated_at` | `db.go:380` |
| `tech_debts` | PK `id` | `key UNIQUE`; `category IN (6 vals)`; `severity IN (4 vals)` | `idx_tech_debts_{key,status,severity,category,slug}`; `tech_debts_updated_at` | `db.go:4203` |
| `questions` | PK `id` | `key UNIQUE CHECK (key GLOB 'Q[0-9][0-9][0-9]' AND key <> 'Q000')`; `blocking IN (0,1)` | `idx_questions_key_unique`, `key_lookup`, `status_requester_blocking_key`; `questions_updated_at` + 8 cascade-delete triggers | `db.go:1299` |

### Polymorphic Cross-Cutting Tables

| Table | Key Columns & Constraints | Indexes & Cascade Triggers | Source |
|---|---|---|---|
| `documents` | PK `id`; `UNIQUE(title, file_path)` | `idx_documents_{title,file_path}` | `db.go:356` |
| `entity_documents` | PK `id`; `entity_type`, `entity_id`, FK `document_id → documents(id) ON DELETE CASCADE`; `UNIQUE(entity_type, entity_id, document_id)` | `idx_entity_documents_{lookup,document}` *(cascade trigger for `questions` only)* | `db.go:369` |
| `entity_history` | PK `id`; `entity_type`, `entity_id`, `from_status`, `to_status`, `changed_by`, `notes`, `forced`, `rejection_reason`, `changed_at` | `idx_entity_history_{lookup,time,entity_time}` *(cascade trigger for `questions` only)* | `db.go:262` |
| `entity_notes` | PK `id`; `entity_type`, `entity_id`, `note_type`, `content`, `created_by`, `created_at`, `metadata` *(all CHECKs dropped in v17/v27)* | 4 indexes + 8 `entity_notes_cascade_delete_*` triggers | `db.go:1475,2548` |
| `entity_relationships` | PK `id`; `UNIQUE(from_entity_type, from_entity_id, to_entity_type, to_entity_id, relationship_type)`; `relationship_type IN (9 values incl. question_blocks)` | `idx_er_{from,to,type}` *(cascade trigger for `questions` only)* | `db.go:3960,5302` |
| `tags` & `entity_tags` | `tags.name UNIQUE COLLATE NOCASE`; `entity_tags` FK `tag_id → tags(id) ON DELETE CASCADE` + `UNIQUE(entity_type, entity_id, tag_id)` | 5 indexes + 8 `entity_tags_cascade_delete_*` triggers | `db.go:4724,4741` |
| `entity_claims` | PK `id`; `UNIQUE(entity_type, entity_key)`; `claimed_by`, `session_id`, `claimed_at`, `last_heartbeat`, `progress`, `note`, `harness`, `harness_version`, `harness_model` | `idx_entity_claims_{key,heartbeat}` *(cascade trigger for `questions` only)* | `db.go:1583,1645` |
| `work_sessions` | PK `id`; `entity_type`, `entity_key`, nullable FK `task_id → tasks(id) ON DELETE CASCADE`, `agent_id`, `session_id`, `started_at`, `ended_at`, `outcome`, `session_notes`, `context_snapshot` | 4 indexes + partial `idx_work_sessions_active WHERE ended_at IS NULL` | `db.go:1423` |
| `advance_guard_consumptions` | PK `id`; `UNIQUE(entity_type, entity_id, session_id, from_status, outcome)`, `consumed_at` | `idx_advance_guard_lookup` | `db.go:281,1273` |
| `entity_search_fts` *(FTS5)* | Virtual table (`tokenize='porter unicode61'`): `entity_type`, `entity_id`, `key`, `title`, `body`, `note_text`, `metadata_text`, `status`, `severity` | Covers 8 entity types (excludes `Question.ContextData`) | `internal/searchindex/sql.go:18` |
| `schema_version` | `version INTEGER NOT NULL`, `applied_at TIMESTAMP` (append-only log, no PK) | None | `db.go:614` |

### Sprint Tables (v18–v35)

| Table | FKs & Constraints | Key Indexes & Triggers | Source |
|---|---|---|---|
| `sprints` | `key UNIQUE`; `start_date < end_date` | `idx_sprints_{key,status,slug}`; `sprints_updated_at` | `db.go:4280` |
| `sprint_assignments` | FK `sprint_id → sprints(id) ON DELETE CASCADE`; partial UNIQUE `(entity_type, entity_id) WHERE removed_at IS NULL`; partial UNIQUE `(sprint_id, sprint_order) WHERE sprint_order IS NOT NULL AND removed_at IS NULL` | 4 cascade triggers (`task`, `bug`, `change_card`, `tech_debt` — **missing `epic`/`feature`**) | `db.go:4345,4625` |
| `sprint_capacity` | FK `sprint_id → sprints(id) ON DELETE CASCADE`; `UNIQUE(sprint_id, agent_type)` | `idx_sprint_capacity_sprint`; `sprint_capacity_updated_at` | `db.go:4441` |
| `sprint_completions` | FK `sprint_id UNIQUE`, FK `next_sprint_id` | `idx_sprint_completions_sprint` | `db.go:4530` |
| `sprint_admission_overrides` | FK `sprint_id`; `UNIQUE(sprint_id, entity_type, entity_id)` | — | `db.go:4570` |
| `sprint_goal_reviews` | FK `sprint_id`; `outcome IN ('accepted','rejected')` | `idx_sprint_goal_reviews_latest(sprint_id, reviewed_at DESC, id DESC)` | `db.go:4582` |

### SQL Views (9) & Legacy Tables (3)
- **JSON Aggregation Views:** `epic_display_data` (`db.go:2790`), `feature_display_data` (`db.go:2858`), `task_display_data` (`db.go:2979`), `viewer_task_relationships` (`db.go:1693` — *omits `tech_debt`, `question`, `idea`*).
- **Compatibility Views (5):** `epic_documents`, `feature_documents`, `task_documents`, `bug_documents`, `change_card_documents` with `INSTEAD OF INSERT/DELETE` triggers writing through to `entity_documents` (`db.go:3864-3954`).
- **Legacy Tables:** `task_history` (still actively written/read alongside `entity_history`), `task_notes_backup` (created empty on every fresh DB via `task_notes` → `RENAME TO`), and `task_relationships` (created by `createSchema` then dropped by `runMigrations`).

---

## 3. Migration History & Evolution Architecture

- **Mechanism (`internal/db/db.go`, `internal/db/migrate.go`, `migrate_slug_backfill.go`):**
  - `ApplySchemaIfNeeded(db)` checks `MAX(version) >= 36` + 5 structural invariants (`schemaHealthQuery`). If repair or upgrade is needed, `ApplySchemaAndMigrations(db)` temporarily uncaps `MaxOpenConns(0)` to avoid pool deadlocks and runs `createSchema` → `createPolymorphicCompatibilityTriggers` → `runMigrations` (sequentially replaying v1–v36 via `runPreQuestionMigrations` [C=81, 416 LOC] + v29–v36 tail) → `setSchemaVersion(db, 36)`.
  - SQLite constraint changes rely on full table rebuilds (`*_new` in `db.go`; `*_old` in `migrate.go`), explicitly dropping and recreating all 4 display views inside the same transaction to satisfy SQLite's `ALTER TABLE RENAME` view revalidation.
- **Turso `skip_migrations` Flag:** Only honored on Turso (`internal/dbinit/init.go:225-236`): `false` (default) replays full DDL on every CLI startup; `true` uses the 1–2 query `ApplySchemaIfNeeded` fast path.

---

## 4. Dual Backend Configuration & Data Access Patterns

| Property | Local SQLite (`SQLiteDriver`) | Turso Cloud (`TursoDriver`) |
|---|---|---|
| Driver | `modernc.org/sqlite v1.47.0` (pure Go) | `github.com/tursodatabase/libsql-client-go` |
| DSN & Locking | `SQLiteImmediateDSN`: `_foreign_keys=on`, `_txlock=immediate`, `_time_format=sqlite`, `_pragma=busy_timeout(5000)`, `_pragma=foreign_keys(1)` | `libsql://` or `https://` + `?authToken=` (`auth_token_file` or `TURSO_AUTH_TOKEN`) |
| PRAGMAs | `WAL`, `busy_timeout=5000`, `synchronous=NORMAL`, `cache_size=-64000` (64 MB), `temp_store=MEMORY`, `mmap_size=30GB` | Managed server-side |
| Pool Tuning | `MaxOpenConns(25)`, `MaxIdleConns(25)`, `ConnMaxLifetime(0)` | Default Go `database/sql` pool *(no tuning)* |
| Backups | Automatic daily snapshot (`.db`/WAL/SHM) in `.shark-backups/` keeping `backup_files` (default 7) | Manual via `cmd/dbdump` & `cmd/dbrestore` |

- **Data Access Patterns:** 100% raw `database/sql` across 25 repository subpackages behind `*dbconn.DB` (`QueryExecutor` interface for shared TX/non-TX SQL), UTC `dbconn.FormatTime`, SQL CAS via `dbconn.ConditionalStatusUpdateTx`, and caller-owned `*sql.Tx` methods (`*Tx` / `*WithTx`) for multi-repository atomic aggregates.

---

## Related Documents

- [Data Models](../../reference/data-models.md)
- [Technical Debt Summary](../../technical-debt/summary.md)
- [Validation Criteria](../../migration/validation-criteria.md)
