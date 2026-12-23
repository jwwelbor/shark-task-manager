---
type: cross-epic-integration-map
epic_key: E44
last_updated: 2026-12-23
updated_by: E44 decomposition
---

# E44 Cross-Epic Integration Map

This file mirrors the global `X-##` rows in [docs/product/cross-epic-integration-map.md](../../product/cross-epic-integration-map.md) that involve `E44`. Per-epic cross-feature interactions live separately in [E44-interaction-map.md](E44-interaction-map.md).

## Integration Rows

| ID | Producer epic | Consumer epic(s) | Integration purpose | Contract / shape source | UX / CX handoff notes | Owning feature | Status | Test coverage pointer |
|----|---------------|------------------|---------------------|-------------------------|-----------------------|----------------|--------|-----------------------|
| X-15 | E43 — Persistence & Schema v37+ Modernization | E44 — Core Service, CLI & Runner Decomposition | Supply the decomposed `internal/db/` + `internal/dbinit/` persistence layer, Schema v37 polymorphic integrity, `entity_history` consolidation (active `task_history` readers/writers retired), unified backend/config loader, and `repoerr`-standardized repositories required before `E44` decomposes `SprintService`/`ViewerService`, removes raw SQL from `taskcreation/creator.go`, and cleans up CLI/runner paths | E43 [architecture.md](../E43-persistence-schema-v37-modernization/architecture.md) §1, §3.1–§3.3, §4.1–§4.2 | CX handoff is not applicable: this is an internal persistence-to-service refactor with no user-facing workflow copy changes. Operators receive equivalent CLI/JSON/HTTP contracts plus safer deletes and explicit fast-fail errors on `embedded_replica: true`. | Producer: E43-F01, E43-F02, E43-F03, E43-F04 (all `completed`); consumer activation owners: E44-F01 (CLI/server init & shared config loader), E44-F02 (SprintService & ViewerService decomposition), E44-F03 (taskcreation & legacy path retirement) (all `draft` under E44) | assigned | Producer: E43 uat-plan.md UAT-01–UAT-06 (delivered, PR #343 & #345); consumer: E44 uat-plan.md UAT-01, UAT-02, UAT-03, UAT-05 — feature test cases assigned during E44-F01, E44-F02, E44-F03 test planning (closure key X-15-E44-persistence-consumer-contract-coverage, logged in docs/product/progress.md) |
| X-18 | E44 — Core Service, CLI & Runner Decomposition | E45 — Viewer SPA Modularization & Strict CSP | Supply decomposed, interface-injected ViewerService and SprintService contracts (<= 500 LOC per file), shared file_scope_policy.go read/edit containment, projectroot-aware cmd/server + viewerserver.StartServer wiring, and WireServicesWithConfig with single config.Manager.Load() and dbinit.ParseDatabaseConfig in internal/viewer/server/wire.go so E45 modularizes viewer.html into embedded ES modules/stylesheets, enforces strict CSP (dropping 'unsafe-inline'), and wires Playwright CI against stable server/service seams | E44 [architecture.md](architecture.md) §3.1, §3.2 | CX handoff is internal-to-viewer: E44 preserves all existing /api/v1/viewer/* JSON shapes, HTTP status codes, file-edit allowlists, and viewerserver.StartServer behavior so E45's ES-module split, strict CSP ('self'), and Playwright E2E suite see identical HTTP and file-scope semantics with corrected project-root resolution. | Producer: E44-F01 (cmd/server projectroot & wire.go single config load), E44-F02 (ViewerService & SprintService decomposition and shared file_scope_policy.go); consumer: deferred to E45 decomposition (E45 is draft with 0 features, verified live via shark feature list E45 --json) | assigned | Producer: E44 uat-plan.md UAT-01, UAT-02; consumer: deferred to E45 decomposition (closure key X-18-E45-viewer-spa-consumer-coverage, logged in docs/product/progress.md) |

## Staged-Integration Readiness (`X-15`, `X-18`)

### `X-15` (`E43` → `E44`, consumer activation)
- **Review status:** Producer side (`E43-F01`–`E43-F04`) is **`completed`** and merged on `main` (PR #343 `60b1137c`, Turso Cloud Hrana v2 hotfix PR #345 `33020015`). Consumer side (`E44-F01`–`E44-F03`) awaits execution in `E44`.
- **Owner decision:** Close `X-15` consumer obligations inside `E44-F01` (CLI/server init & `dbinit.LoadDatabaseConfig`), `E44-F02` (`SprintService` / `ViewerService` over `v37` / `entity_history` / `repoerr`), and `E44-F03` (`taskcreation` `EntityHistoryRepository.CreateTx` / `MaxKeyByPrefixTx` & legacy path retirement).
- **Open conditions:** Add live dual-backend (SQLite + `sqld 0.24.32`) consumer contract tests during `E44-F01`–`E44-F03` test planning before marking `X-15` `covered`.
- **Gate mode:** `contract-only` (cross-epic staged handoff; `E43` already shipped independently).
- **Activation owners:** `E44-F01`, `E44-F02`, `E44-F03`.
- **Closure key:** `X-15-E44-persistence-consumer-contract-coverage`.
- **Counterpart status:** `E43` `completed` (`E43-F01`–`E43-F04` `completed`); `E44-F01`–`E44-F03` `draft` (verified live in Shark).
- **Shared-contract evidence:** E43 [architecture.md](../E43-persistence-schema-v37-modernization/architecture.md) §1, §3.1–§3.3, §4.1–§4.2.
- **Review basis:** `E43` `integration_review` R1, `E44` `research-report.md`, and `E44` `architecture.md` / `uat-plan.md` (`UAT-01`, `UAT-02`, `UAT-03`, `UAT-05`).
- **Demonstrability disposition:** Producer paths **delivered and verified live** (including live Turso Cloud at `schema_version = 37`); consumer verification `Planned` in `E44-F01`–`E44-F03`.

### `X-18` (`E44` → `E45`, producer readiness)
- **Review status:** Newly declared during `E44` design/decomposition; pending `E44` `feature_review`.
- **Owner decision:** Establish stable server/viewer/service seams in `E44-F01` and `E44-F02` ahead of `E45` ("Viewer SPA Modularization & Strict CSP"). Defer consumer feature ownership and consumer test coverage until `E45` decomposes (currently `draft` with `0` features, verified live via `shark feature list E45 --json`).
- **Open conditions:** `E45` decomposition must assign consumer feature ownership and add consumer coverage pointing to `X-18-E45-viewer-spa-consumer-coverage`.
- **Gate mode:** `contract-only` (cross-epic staged handoff to undecomposed `draft` future epic).
- **Activation owners:** Producer: `E44-F01`, `E44-F02`; consumer activation deferred to `E45` decomposition.
- **Closure key:** `X-18-E45-viewer-spa-consumer-coverage`.
- **Counterpart status:** `E45` `draft`, `0` features (verified live via `shark get E45 --json` and `shark feature list E45 --json`).
- **Shared-contract evidence:** E44 [architecture.md](architecture.md) §3.1, §3.2.
- **Review basis:** `E44` `architecture.md` §3.1–§3.2, `E44` `uat-plan.md` `UAT-01`/`UAT-02`, and `E45` `epic.md`.
- **Demonstrability disposition:** `Planned` for `E44-F01`–`E44-F02` producer verification; consumer coverage deferred to `E45` decomposition.

## Preserved Existing Contracts (No New X-## Seam)

- **`X-06`–`X-14` (`E22` / `E32` / `E34` / `E36` / `E38` / `E39` / `E40`):** `E44` preserves CLI stdout/stderr envelopes (incl. `X-08` `--json` stdout purity), `shark run` lifecycle/liveness contracts, `shark-data` bundle identity, and Question lifecycle semantics. Non-regression is verified via `make test-bench` (`E44 uat-plan.md UAT-05`).
- **`X-16` (`E43-F02` → `E19-F04`, `covered`):** Preserved sprint analytics contract; re-verified unchanged in `E44-F02` via `tests/contracts/e43_f02_analytics_test.go`.
- **`X-17` (`E43-F01` → `E07-F39` / `E27-F02`, `covered`):** Preserved `FeatureTasks()` viewer relationship contract; re-verified unchanged in `E44-F02` via `tests/contracts/e43_interactions_test.go`.

## UX / CX Handoff Review

- Reviewed from CX perspective: `E44` introduces no new UI screens, prompt workflows, or status vocabulary. Operator-visible improvements are strictly accuracy fixes: (1) DB/timeout errors emit exit code `2` instead of false `"does not exist"` / exit `1` messages (live `runEpicGet` cutover finding), (2) `cmd/server` writes observability logs to the real `projectroot` rather than skipping writes, and (3) invalid `Effort` values fail pre-claim in `DispatchPreflighter` with redacted diagnostics. Downstream `E45` receives identical HTTP/JSON/file-scope semantics for its SPA modularization and strict CSP migration.
