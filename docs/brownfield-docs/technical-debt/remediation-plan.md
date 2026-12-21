# Technical Debt Remediation Plan

> Part of the Shark Task Manager Brownfield Analysis
> Generated: 2026-12-20T17:58:00-06:00

This prioritized, dependency-ordered remediation roadmap translates the 24 debt and security items in [Technical Debt Summary](summary.md) into independently executable workstreams tailored to the **`modernize`** initiative posture.

---

## Priority Phases & Recommended Execution Sequence

### Phase 0 — Immediate Security Containment (Week 1 · Effort: 2–3 Days)
*Eliminate all 3 Critical vulnerabilities and the High supply-chain risk before any other modernization work.*

| Rank | Action Item | Debt IDs | Risk Reduced | Effort | Dependencies |
|---:|---|---|---|---|---|
| **1** | **Vendor `marked`, `mermaid`, `svg-pan-zoom` + add DOMPurify sanitization & strict CSP** in `internal/viewer/assets/viewer.html` (`mdDiv.innerHTML = DOMPurify.sanitize(...)`) and `internal/viewer/server/server.go` (`GET /{$}`) | TD-01, TD-10 | Closes Critical Stored XSS → local RCE chain and eliminates CDN supply-chain / offline failure | Small (0.5d) | None |
| **2** | **Lock down `PUT /api/v1/edit/file` and `GET /api/v1/viewer/file/{path...}` scope inside `projectRoot`** — enforce documentation path/extension allowlist and explicitly block `.git/`, `.shark/`, `.env*`, `*.db*`, `.sharkconfig.json` | TD-03 | Prevents arbitrary repo/config/hook overwrite or secret file disclosure | Small (0.5d) | None |
| **3** | **Harden HTTP CSRF, CORS, Auth Token & Server Defaults** — reject non-matching `Origin` headers (do not pass through), enforce `Content-Type: application/json`, inject per-session random CSRF/API token on `shark web`/`cmd/server`, default `StartServer` `Addr` to `127.0.0.1:8080`, add `ReadHeaderTimeout`/`ReadTimeout`/`WriteTimeout` and `MaxBytesReader` on `/api/v1/*` | TD-02, TD-17 | Closes Critical cross-origin CSRF and any-port localhost abuse across all 40+ HTTP endpoints | Medium (1–1.5d) | None |

---

### Phase 1 — Correctness, Reliability & Operational Hygiene (Weeks 2–3 · Effort: 4–5 Days)
*Stop active data-loss/leak bugs, log bloat, and non-atomic writes.*

| Rank | Action Item | Debt IDs | Risk Reduced | Effort | Dependencies |
|---:|---|---|---|---|---|
| **4** | **Fix `cmd/shark/main.go:110` to invoke `cli.Execute()`** (or unify error-path telemetry flush + `CloseDB()`) | TD-06 | Stops dropped OTel spans/metrics and unclosed DB handles on every CLI error | Small (0.5d) | None |
| **5** | **Add bounded log rotation** (e.g., max 10 MB × 3 backups) to `internal/observability/logger.go` and `file_jsonl_exporter.go`; change default `.sharkconfig.json` `log_level` from `debug` to `info` and clear empty `otlp` exporter warning; add TLS option (opt-in insecure) for remote OTLP gRPC | TD-07, TD-14 | Prevents 145 MB+ runaway log growth and plaintext remote OTLP export | Small (1d) | None |
| **6** | **Fix `TaskService` setter ordering bug (`task_service.go:257-281`) and `fileops.EntityFileWriter` containment (`fileops/writer.go`)** | TD-11, TD-20 | Eliminates silent repo drop in `TaskHistoryService` and closes `..`/absolute path gap in `fileops` | Small (0.5d) | None |
| **7** | **Make multi-step mutations atomic** — wrap `SprintService.AddEntityToSprint` shift + renumber and `nextPlanningSprint` auto-creation in TX; make `ClaimService.Claim(Force:true)` atomic SQL upsert/CAS; invert `TechDebtService.Create` to DB-first with `rollbackPublication` | TD-09 | Prevents orphaned `sprint_order=NULL` rows, orphan sprints on rollback, claim steal races, and orphan markdown files | Medium (1.5d) | None |
| **8** | **Upgrade direct Go dependencies & add `govulncheck` CI job** — bump `modernc.org/sqlite` (`v1.47→v1.64`), `go.opentelemetry.io/otel*` (`v1.42→v1.48`), `otelhttp`, `libsql-client-go`, `golang.org/x/*`, migrate `gopkg.in/yaml.v3 → go.yaml.in/yaml/v3`, bump `codecov-action@v4`, and clean root stray binaries/backups | TD-14, TD-22, TD-24 | Clears 2 deprecated transitive modules, closes dependency drift, reclaims ~388 MB disk space | Small (1d) | None |

---

### Phase 2 — Persistence & Schema Modernization (Weeks 4–6 · Effort: 2–3 Weeks)
*Break the `db.go` monolith and resolve polymorphic schema integrity gaps.*

| Rank | Action Item | Debt IDs | Risk Reduced | Effort | Dependencies |
|---:|---|---|---|---|---|
| **9** | **Add missing polymorphic cascade-delete triggers & FK clauses (Schema v37)** — add `sprint_assignments` triggers for `epic`/`feature`, add `entity_relationships`/`entity_claims`/`work_sessions`/`entity_documents`/`entity_history` triggers for all entity types, add `ON DELETE SET NULL` to `change_cards` FKs, update `viewer_task_relationships` for `tech_debt`/`question`/`idea`, stop creating `task_notes_backup` on fresh DBs | TD-05 | Eliminates silent orphan rows and FK delete errors across all 9 entities | Medium (3d) | Phase 1 |
| **10** | **Retire `task_history` split-brain** — migrate remaining readers/writers (`task`, `epic`, `feature`, `templateenrich`, `sprint/analytics`) onto `entity_history`, enabling non-task sprint cycle-time analytics | TD-05 | Unifies audit trail and removes dual-table maintenance | Large (4–5d) | Rank 9 |
| **11** | **Split `internal/db/db.go` (5,379 LOC) & `migrate.go` (1,493 LOC) into baseline Schema v37 DDL + ordered versioned migrations** — fresh DBs apply one clean baseline DDL without creating/dropping obsolete tables; existing DBs run only versions `> current_version`; unify `dbinit` & `cli/db_helper` config loaders, fix `"local"` backend registration, remove dead `EmbeddedReplica` or implement it | TD-04, TD-23 | Cuts startup/migration replay cost (especially on Turso) and eliminates the C=81 migration god function | Large (5–7d) | Rank 9–10 |

---

### Phase 3 — Service, CLI & Runner Decomposition (Weeks 7–11 · Effort: 3–4 Weeks)
*Eliminate god modules, legacy parallel paths, and CLI architectural leaks.*

| Rank | Action Item | Debt IDs | Risk Reduced | Effort | Dependencies |
|---:|---|---|---|---|---|
| **12** | **Eliminate 60+ `os.Exit` calls, migrate 4 `unsafe.Pointer` containers to `atomic.Pointer[T]`, extract `epic_helpers.go` / `helpers.go` / `idea.go`** — return typed errors to `cmd/shark/main.go`, move file/DB backup logic out of `epic_helpers.go` into `EpicService`, remove production test helpers from `idea.go`, align `cmd/server` with `InitProviderWithRoot` | TD-12, TD-16, TD-19, TD-21 | Full CLI unit testability, consistent JSON error handling, zero `"unsafe"` in CLI | Medium (4–5d) | Rank 4 |
| **13** | **Decompose `SprintService` (3,941 LOC) & `ViewerService` (2,867 LOC)** — split `SprintService` into `SprintCRUDService`, `SprintAssignmentService`, `SprintReadinessService`, `SprintCloseService` (removing direct `repository.NewTaskRepository(s.db)`); split `ViewerService` into hierarchy, file-browser, and sprint-view services | TD-08, TD-19 | Brings the two largest services under the 500-LOC / C<=10 quality gate | Large (5–6d) | Rank 7 |
| **14** | **Consolidate parallel service & workflow paths** — remove `legacyTaskTransition` and 2 duplicate parent-reopen paths (keep `AggregateMutationCoordinator` only); replace N+1 `CascadeService` with `PlanHierarchyService`; replace hardcoded `"completed"`/`"ready_for_review"` literals with `workflow.Service` queries; add `TD-###`/`I-*` to `keys.KeyService.Parse`; remove raw SQL from `taskcreation/creator.go` | TD-13, TD-18, TD-19 | Eliminates triple-maintenance bugs and workflow-config drift | Large (5d) | Rank 10 |
| **15** | **Modularize `internal/sharkdata/embed.go` (1,553 LOC) & `internal/runner/` legacy path** — split `embed.go` into `embed.go`, `lifecycle.go`, `validators_*.go`; extract shared byte/pattern constants to break duplication; type `HarnessDescriptor.Permissions`/`VersionConstraints`; plan deprecation of legacy text outcome parsing once all workflows use `gate_result_v1` | TD-13, TD-15 | Simplifies the 59-file runner and 1,553-LOC bundle validator | Medium (4–5d) | None |

---

### Phase 4 — API Parity & Frontend Modernization (Weeks 12–15 · Effort: 2–3 Weeks)
*Modernize the HTTP surface and decompose the 8,841-line single-file SPA.*

| Rank | Action Item | Debt IDs | Risk Reduced | Effort | Dependencies |
|---:|---|---|---|---|---|
| **16** | **Unify HTTP REST & Viewer Mutation APIs** — expose `Bug`, `ChangeCard`, `TechDebt`, `Idea`, `Sprint` on `/api/v1/`; converge `PATCH /api/v1/...` and `PATCH /api/v1/viewer/...` schemas; apply `QuestionHandler`'s strict JSON decoding (`DisallowUnknownFields` + trailing-JSON rejection) across all handlers | TD-17 | Single consistent API contract for web UI and external integrations | Medium (4d) | Rank 3 |
| **17** | **Modularize `internal/viewer/assets/viewer.html` (8,841 LOC)** — split into ES modules + stylesheets embedded via `//go:embed assets/*` (still zero-runtime-CDN, optional lightweight bundler/typecheck) and add Playwright E2E coverage for edit/transition/XSS regression | TD-08 | Eliminates the single largest unmaintainable file in the repository | Large (5–7d) | Rank 1, 16 |
| **18** | **Close remaining testing & build polish items** — add subpackage unit tests for `worksession`, `document`, `searchindex`, `progress`; fix `worksession` `MedianDuration` TODO; set `CGO_ENABLED=0` for Linux in `.goreleaser.yml` (pure-Go SQLite); remove `-p=1` bottleneck in `release.yml` once shared-DB tests are isolated | TD-21, TD-23 | Faster releases, complete test isolation, portable static Linux binaries | Small–Medium (2–3d) | Phase 2 |

---

## Related Documents

- [Technical Debt Summary](summary.md)
- [Component Migration Order](../migration/component-order.md)
- [Validation Criteria](../migration/validation-criteria.md)
- [Executive Technical Debt Report](../technical-debt-report.md)
