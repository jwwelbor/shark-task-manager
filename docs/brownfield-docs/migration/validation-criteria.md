# Modernization Validation & Acceptance Criteria

> Part of the Shark Task Manager Brownfield Analysis
> Generated: 2026-12-20T18:05:00-06:00

Every modernization wave in [Component Migration Order](component-order.md) must satisfy explicit functional, security, performance, data-integrity, and rollback gates before merging.

---

## 1. Universal Quality Gate (All Waves)

Per `CLAUDE.md` and `.github/workflows/ci.yml`, no Go change is accepted unless all of the following pass with zero skipped tests or suppressed errors:
1. `make fmt && make lint && make test` (zero warnings across `.golangci.yml`, `.golangci-limits.yml --whole-files`, and `scripts/lint-positional-selection.sh`).
2. `make test-bench` (`go test -v -tags=benchcontracts ./tests/contracts/...` — protects all E40/E41 cross-epic contracts `X-07` through `X-16`).
3. `make check-file-length BASELINE=<base>` (every changed production Go file `<= 500` LOC).
4. Cross-platform build verification (`linux/amd64`, `darwin/amd64`, `windows/amd64`) and `govulncheck ./...` (once added in Wave 0).

---

## 2. Functional Acceptance Criteria by Wave

| Wave | Acceptance Criteria |
|---|---|
| **Wave 0 (Security & Telemetry)** | (1) Viewer renders markdown with `<script>`/`<img onerror>` neutralized by DOMPurify and zero external network requests (offline-capable, CSP header present). (2) `PUT /api/v1/edit/file` and `GET /api/v1/viewer/file/` return `403` for `.git/*`, `.shark/*`, `.env*`, `*.db*`, `.sharkconfig.json`. (3) Cross-origin `POST` (`Content-Type: text/plain`, foreign `Origin`) returns `403` on every `/api/v1/*` and `/api/v1/viewer/*` route. (4) CLI error invocations flush OTel spans and close DB via `cli.Execute()`. (5) `./shark.log` rotates automatically at configured cap. |
| **Wave 1 (Primitives & Leaf Bugs)** | (1) Zero `"unsafe"` imports remain in `internal/cli/*_global.go` (`go test -race ./internal/cli/...` passes). (2) `TaskService` produces identical `TaskHistoryService` wiring regardless of `SetHistoryRepo`/`SetSessionRepo` order. (3) `fileops.EntityFileWriter` rejects paths escaping `ProjectRoot`. (4) `keys.KeyService.Parse` recognizes all 9 entity key formats including `TD-###` and `I-YYYY-MM-DD-##`. |
| **Wave 2 (Persistence & Schema v37+)** | (1) Fresh DB creation and upgrade-from-v36 produce identical `sqlite_master` tables, indexes, triggers, and views (zero `task_notes_backup` or legacy `task_relationships` on fresh DB). (2) Deleting any entity type leaves `0` orphan rows in `sprint_assignments`, `entity_relationships`, `entity_claims`, `work_sessions`, `entity_documents`, `entity_history`, `entity_notes`, `entity_tags`. (3) `sprint/analytics.go` computes cycle time for tasks, bugs, change-cards, and tech-debt via `entity_history`. (4) `internal/db/` has zero files > 500 LOC and zero functions with `C > 10`. |
| **Wave 3 (Core Services)** | (1) `SprintService` and `ViewerService` decomposed into `<= 500` LOC files with `C <= 10`. (2) Custom non-standard workflow test passes end-to-end with zero hardcoded `"completed"`/`"ready_for_review"` references. (3) Fault-injection tests prove atomic rollback on sprint shift, sprint close carryover, force-claim, and tech-debt create. (4) Single parent-reopen path (`AggregateMutationCoordinator`) and single child-enumeration path (`PlanHierarchyService`) remain. |
| **Wave 4 (Runner & Shark-Data)** | (1) `internal/sharkdata/` decomposed below 500 LOC/file with `shark admin validate-data` passing identically. (2) `FrozenPlanBundle` SHA-256 verification and `make test-bench` pass 100% unchanged. |
| **Wave 5 (CLI & HTTP Parity)** | (1) Zero `os.Exit` calls inside `internal/cli/commands/` (exit codes flow exclusively through `cmd/shark/main.go:handleExecuteError`). (2) All 9 entity types have consistent `/api/v1/` endpoints with strict JSON decoding and 2 MiB body limits. (3) `cmd/server` launched from a subdirectory discovers project root and writes `file_jsonl` spans identically to `shark web`. |
| **Wave 6 (Web Viewer SPA)** | (1) `viewer.html` replaced by modular embedded ES modules (`<= 500` LOC per module) served via `//go:embed`. (2) Playwright E2E suite passes 100% against loopback server with zero console errors. |

---

## 3. Performance Benchmarks to Maintain

| Operation | Baseline / Target | Verification Method |
|---|---|---|
| Local SQLite CLI read (`shark get`, `shark list`, `shark next`) | Startup + query `< 100 ms` warm (no full migration replay when `schema_version == current`) | Benchmark `ApplySchemaIfNeeded` (1–2 queries vs. 36-version replay) |
| Turso Cloud CLI startup (`skip_migrations: true`) | `<= 2` schema/health round trips on warm DB | Mock/instrumented DB query counter test in `internal/dbinit/` |
| Child hierarchy enumeration (`shark next` / `shark plan`) | `O(1)` SQL queries via `PlanHierarchyService.DescribeChildren` (eliminating `CascadeService`'s N+1 task dependency queries) | Query-count assertion in `plan_hierarchy_service_test.go` |
| FTS5 full-text search (`shark search`) | Single `MATCH ?` query over `entity_search_fts` with no full-table scans | `EXPLAIN QUERY PLAN` check in `internal/repository/search/` |
| Full Go unit/integration test suite | Parallel execution without `-p=1` serialization in `release.yml` (target `< 3 min` on CI runner) | `go test ./...` timing in `.github/workflows/ci.yml` & `release.yml` |

---

## 4. Data Integrity Checks (Pre- and Post-Migration)

Before and after any schema migration (Wave 2), run the following SQLite verification checks against a **copy** of `shark-tasks.db`:

```sql
PRAGMA integrity_check;            -- Must return 'ok'
PRAGMA foreign_key_check;          -- Must return 0 rows
SELECT MAX(version) FROM schema_version;  -- Must equal target CurrentSchemaVersion
-- Verify zero orphan polymorphic sprint assignments:
SELECT sa.id, sa.entity_type, sa.entity_id FROM sprint_assignments sa
WHERE sa.removed_at IS NULL AND (
  (sa.entity_type = 'task' AND NOT EXISTS (SELECT 1 FROM tasks t WHERE t.id = sa.entity_id)) OR
  (sa.entity_type = 'feature' AND NOT EXISTS (SELECT 1 FROM features f WHERE f.id = sa.entity_id)) OR
  (sa.entity_type = 'epic' AND NOT EXISTS (SELECT 1 FROM epics e WHERE e.id = sa.entity_id))
);
-- Verify entity_history parity before retiring task_history:
SELECT COUNT(*) FROM task_history th
WHERE NOT EXISTS (
  SELECT 1 FROM entity_history eh
  WHERE eh.entity_type = 'task' AND eh.entity_id = th.task_id
    AND eh.to_status = th.new_status AND eh.changed_at = th.timestamp
);
```

---

## 5. Rollback Procedures

1. **Database Rollback (Local SQLite):** Shark maintains daily `.db`/WAL/SHM snapshots under `.shark-backups/<db>/<YYYY-MM-DD>/` (`internal/dbinit/backup.go`). Before running any schema-bumping wave against a live workspace, create an explicit pre-migration backup (`sqlite3 shark-tasks.db ".backup shark-tasks.pre-v37.db"`). Never delete `shark-tasks.db` directly; restore atomically by stopping any `shark web`/`cmd/server` processes and replacing the `.db` (clearing stale `-wal`/`-shm` files of the failed version).
2. **Database Rollback (Turso Cloud):** Run `cmd/dbdump` to capture a full local SQLite snapshot before upgrading; restore with `cmd/dbrestore` or Turso point-in-time recovery (PITR) if a schema migration fails.
3. **Binary & Code Rollback:** Because all waves are strictly scoped PRs gated by `ci-success` and `make test-bench`, any non-schema wave (Waves 0, 1, 3, 4, 5, 6) rolls back cleanly via `git revert` and rebuilding `make install-shark`. Schema Wave 2 ships additive triggers/backfill first (backward-compatible) before dropping `task_history` in a separate follow-up release so binary rollbacks remain safe across N-1 versions.

---

## Related Documents

- [Component Migration Order](component-order.md)
- [Test Specifications](test-specifications.md)
- [SQLite / Turso Schema](../specialized/database/sqlite-turso-schema.md)
