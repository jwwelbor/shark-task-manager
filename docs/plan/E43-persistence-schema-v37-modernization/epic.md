---
epic_key: E43
title: Persistence & Schema v37+ Modernization
description: Add missing polymorphic cascade-delete triggers and change_cards FK ON DELETE, retire task_history split-brain, split db.go (5,379 LOC) and migrate.go (1,493 LOC) into baseline DDL + versioned migrations, and close persistence test/analytics gaps. Plan: dev-artifacts/planning/2026-12-20-brownfield-modernization-plan.md (Epic A).
---

# Persistence & Schema v37+ Modernization

**Epic Key**: E43

---

## Goal

### Problem
Shark's SQLite/Turso persistence layer has accumulated severe structural and data-integrity debt across 36 schema revisions (`docs/brownfield-docs/specialized/database/sqlite-turso-schema.md`):
- `internal/db/db.go` (5,379 LOC, `runPreQuestionMigrations` C=81 / 416 LOC) and `internal/db/migrate.go` (1,493 LOC) replay all 36 historical migrations sequentially on every migration pass, and `createSchema()` still creates obsolete tables (`task_notes`, `task_relationships`) that `runMigrations()` immediately renames (`task_notes_backup`) or drops.
- `task_history` and `entity_history` operate in a split-brain state, preventing `sprint/analytics.go` from computing cycle times for bugs, change-cards, and tech-debt.
- Polymorphic cascade-delete triggers are missing for `sprint_assignments` (`epic`, `feature`) and for `entity_relationships`, `entity_claims`, `work_sessions`, `entity_documents`, and `entity_history` on non-question entities; `change_cards` FKs lack `ON DELETE`; and `viewer_task_relationships` view omits `tech_debt`, `question`, and `idea`.
- `internal/repository/worksession` (615 LOC, hardcoded `MedianDuration = AverageDuration`), `document`, `searchindex`, and `progress` lack co-located unit tests, and `dbinit`/`cli/db_helper` duplicate database config parsing (`"local"` backend mismatch, dead `EmbeddedReplica`, untuned `TursoDriver` pool).

### Solution
Modernize the persistence layer incrementally through Shark's workflow (`depends_on TD-287`):
1. **Schema v37 Polymorphic Integrity & View Parity:** Add missing cascade-delete triggers, `change_cards` `ON DELETE SET NULL`, complete `viewer_task_relationships`, and eliminate empty `task_notes_backup` on fresh DBs.
2. **Retire `task_history` Split-Brain:** Migrate all remaining `task_history` readers/writers (`task`, `epic`, `feature`, `templateenrich`, `sprint/analytics`) onto `entity_history` with data-parity checks (retiring the table in an N+1 release for rollback safety).
3. **Decompose `db.go` & `migrate.go`:** Split into a clean baseline Schema v37+ DDL for fresh databases plus ordered versioned migrations (executing only `version > current`), unify `dbinit` & `cli/db_helper`, fix `"local"` backend registration, tune `TursoDriver` pooling, remove/resolve dead `EmbeddedReplica`, and unify legacy `db.InitDB` callers onto `SQLiteImmediateDSN` / `InitImmediateDB` (already backing `SQLiteDriver`, `dbinit`, and `internal/test` via `TD-289`).
4. **Persistence Tests & `repoerr` Uniformity:** Add co-located unit tests for `worksession`, `document`, `searchindex`, `progress`, fix `worksession` median duration & non-task analytics, and adopt `repoerr` uniformly across older repositories.

### Impact
- Eliminates silent orphan rows and FK delete failures across all 9 entity types (`PRAGMA foreign_key_check` = 0).
- Eliminates the single highest-complexity function in the repo (`runPreQuestionMigrations`, C=81) and brings `internal/db/` under the 500-LOC / C<=10 quality gate.
- Enables unified sprint cycle-time analytics across tasks, bugs, change-cards, and tech-debt, and reduces Turso startup round trips.

---

## Business Value

**Rating**: High

Every future Shark feature depends on schema evolution and reliable relational/polymorphic integrity. Cleaning up the persistence core unblocks `E44` (Core Service Decomposition) and prevents silent data corruption across local SQLite and Turso cloud deployments.

---

## Supporting Research & References

- Brownfield Modernization Plan (Epic A, `dev-artifacts/planning/2026-12-20-brownfield-modernization-plan.md`, gitignored local planning artifact)
- [SQLite & Turso Schema v36](../../brownfield-docs/specialized/database/sqlite-turso-schema.md)
- [Technical Debt Summary (`TD-04`, `TD-05`, `TD-21`, `TD-23`)](../../brownfield-docs/technical-debt/summary.md)
- [Component Migration Order (Wave 2)](../../brownfield-docs/migration/component-order.md)
- [Validation & Rollback Criteria](../../brownfield-docs/migration/validation-criteria.md)
