---
type: cross-epic-integration-map
epic_key: E44
last_updated: 2026-12-24
updated_by: E45 integration_review R1 doc sync
---

# E44 Cross-Epic Integration Map

This file mirrors the global `X-##` rows in [docs/product/cross-epic-integration-map.md](../../product/cross-epic-integration-map.md) that involve `E44`. Per-epic cross-feature interactions live separately in [E44-interaction-map.md](E44-interaction-map.md).

## Integration Rows

| ID | Producer epic | Consumer epic(s) | Integration purpose | Contract / shape source | UX / CX handoff notes | Owning feature | Status | Test coverage pointer |
|----|---------------|------------------|---------------------|-------------------------|-----------------------|----------------|--------|-----------------------|
| X-15 | E43 — Persistence & Schema v37+ Modernization | E44 — Core Service, CLI & Runner Decomposition | Supply the decomposed `internal/db/` + `internal/dbinit/` persistence layer, Schema v37 polymorphic integrity, `entity_history` consolidation (active `task_history` readers/writers retired), unified backend/config loader, and `repoerr`-standardized repositories required before `E44` decomposes `SprintService`/`ViewerService`, removes raw SQL from `taskcreation/creator.go`, and cleans up CLI/runner paths | E43 [architecture.md](../E43-persistence-schema-v37-modernization/architecture.md) §1, §3.1–§3.3, §4.1–§4.2 | CX handoff is not applicable: this is an internal persistence-to-service refactor with no user-facing workflow copy changes. Operators receive equivalent CLI/JSON/HTTP contracts plus safer deletes and explicit fast-fail errors on `embedded_replica: true`. | Producer: E43-F01, E43-F02, E43-F03, E43-F04 (all `completed`); consumer activation owners: E44-F01 (CLI/server init & shared config loader), E44-F02 (SprintService & ViewerService decomposition), E44-F03 (taskcreation & legacy path retirement) (all `completed` under E44) | covered | Producer: E43 uat-plan.md UAT-01–UAT-06 (delivered, PR #343 & #345); consumer: E44 uat-plan.md UAT-01, UAT-02, UAT-03, UAT-05 — `tests/contracts/e44_f01_x15_consumer_test.go` (`TestX15_F01_CLIServerDBInitAndConfigLoader`), `tests/contracts/e44_f01_x15_sqld_test.go` (`TestSQLD_X15_F01_TursoServerConfigAndTimeoutClassification`), `tests/contracts/e44_f02_x15_consumer_test.go` (`TestX15_F02_SprintViewerServicesOverV37`), `tests/contracts/e44_f02_x15_sqld_test.go` (`TestSQLD_X15_F02_SprintViewerOverSQLD`), `tests/contracts/e44_f03_x15_consumer_test.go` (`TestX15_F03_TaskCreationAndAggregateOverV37`), `tests/contracts/e44_f03_x15_sqld_test.go` (`TestSQLD_X15_F03_TaskCreationAndAggregateOverSQLD`) (closure key X-15-E44-persistence-consumer-contract-coverage, closed in docs/product/progress.md) |
| X-18 | E44 — Core Service, CLI & Runner Decomposition | E45 — Viewer SPA Modularization & Strict CSP | Supply decomposed, interface-injected ViewerService and SprintService contracts (<= 500 LOC per file), shared file_scope_policy.go read/edit containment, projectroot-aware cmd/server + viewerserver.StartServer wiring, and WireServicesWithConfig with single config.Manager.Load() and dbinit.ParseDatabaseConfig in internal/viewer/server/wire.go so E45 modularizes viewer.html into embedded ES modules/stylesheets, enforces strict CSP (dropping 'unsafe-inline'), and wires Playwright CI against stable server/service seams | E44 [architecture.md](architecture.md) §3.1, §3.2 | CX handoff is internal-to-viewer: E44 preserves all existing /api/v1/viewer/* JSON shapes, HTTP status codes, file-edit allowlists, and viewerserver.StartServer behavior so E45's ES-module split, strict CSP ('self'), and Playwright E2E suite see identical HTTP and file-scope semantics with corrected project-root resolution. | Producer: E44-F01 (`completed`), E44-F02 (`completed`); consumer activation owners: E45-F01 (`completed`), E45-F02 (`completed`: Playwright Chromium E2E & Go X-18 consumer contract closure) | covered | Producer: E44 uat-plan.md UAT-01, UAT-02 — `tests/contracts/e44_interactions_test.go` (`TestTC_I01_CLITypedExitSingletonsAndServerWiring`, `TestTC_I03_DecomposedSprintViewerAndFileScopeSeams`); consumer: E45 uat-plan.md UAT-01–UAT-04 — `internal/viewer/server/modular_spa_integration_test.go`, `tests/contracts/e45_x18_consumer_test.go` (`TestX18_E45ViewerSPAConsumerCoverage`), and `tests/e2e/{xss_mermaid,file_edits_scope,delegation_transitions}.spec.js` (closure key X-18-E45-viewer-spa-consumer-coverage, closed in docs/product/progress.md) |

## Staged-Integration Readiness (`X-15`, `X-18`)

### `X-15` (`E43` → `E44`, consumer activation)
- **Review status:** **Closed (`covered`).** Both producer (`E43-F01`–`E43-F04`, PR #343 `60b1137c` & hotfix PR #345 `33020015`) and consumer (`E44-F01`–`E44-F03`) are **`completed`**.
- **Owner decision:** Close `X-15` consumer obligations inside `E44-F01` (CLI/server init & `dbinit.LoadDatabaseConfig`), `E44-F02` (`SprintService` / `ViewerService` over `v37` / `entity_history` / `repoerr`), and `E44-F03` (`taskcreation` `EntityHistoryRepository.CreateTx` / `MaxKeyByPrefixTx` & legacy path retirement).
- **Open conditions:** None — all 6 dual-backend SQLite + `sqld 0.24.32` consumer contract tests pass with `0` skips.
- **Gate mode:** `contract-only` (cross-epic staged handoff; `E43` shipped independently).
- **Activation owners:** `E44-F01`, `E44-F02`, `E44-F03` (all `completed`).
- **Closure key:** `X-15-E44-persistence-consumer-contract-coverage` (**closed**).
- **Counterpart status:** `E43` `completed` (`E43-F01`–`E43-F04` `completed`); `E44-F01`–`E44-F03` `completed` (verified live in Shark).
- **Shared-contract evidence:** E43 [architecture.md](../E43-persistence-schema-v37-modernization/architecture.md) §1, §3.1–§3.3, §4.1–§4.2.
- **Review basis:** `E43` `integration_review` R1, `E44` `research-report.md`, `E44-F01`–`E44-F03` `code_review`/`qa`/`uat` PASS reports, and `E44` `uat-plan.md` (`UAT-01`, `UAT-02`, `UAT-03`, `UAT-05`).
- **Demonstrability disposition:** **Delivered & verified (SQLite + `sqld 0.24.32`, `0` skips).**

### `X-18` (`E44` → `E45`, closed)
- **Review status:** **Closed (`covered`).** Both producer (`E44-F01`, `E44-F02`) and consumer (`E45-F01` `completed`, `E45-F02` Playwright E2E + `tests/contracts/e45_x18_consumer_test.go`) are delivered and passing.
- **Owner decision:** Establish stable server/viewer/service seams in `E44-F01` and `E44-F02` ahead of `E45` ("Viewer SPA Modularization & Strict CSP"); close consumer coverage inside `E45-F01` and `E45-F02`.
- **Open conditions:** None — `X-18-E45-viewer-spa-consumer-coverage` is closed in `docs/product/progress.md`.
- **Gate mode:** `contract-only` (cross-epic staged handoff; `E44` shipped independently on `main`, `E45` consumes and closes it).
- **Activation owners:** Producer: `E44-F01` (`completed`), `E44-F02` (`completed`); consumer: `E45-F01` (`completed`), `E45-F02` (`completed`).
- **Closure key:** `X-18-E45-viewer-spa-consumer-coverage` (**closed**).
- **Counterpart status:** `E44` `completed` (`E44-F01` `completed`, `E44-F02` `completed`); `E45` `active` (`E45-F01` `completed`, `E45-F02` `completed`, closed `X-18`).
- **Shared-contract evidence:** E44 [architecture.md](architecture.md) §3.1, §3.2.
- **Review basis:** `E44` `architecture.md` §3.1–§3.2, `E44` `uat-plan.md` `UAT-01`/`UAT-02`, `E44-F01`/`E44-F02` UAT PASS reports, `E45-F01` `code_review` R4 PASS + UAT APPROVED (`619e0ffa`), `E45-F02` `make test-viewer-e2e`, and `tests/contracts/e45_x18_consumer_test.go`.
- **Demonstrability disposition:** **Delivered & verified** (`TestTC_I01_CLITypedExitSingletonsAndServerWiring`, `TestTC_I03_DecomposedSprintViewerAndFileScopeSeams`, `TestX18_E45ViewerSPAConsumerCoverage`, and `make test-viewer-e2e`).

## Preserved Existing Contracts (No New X-## Seam)

- **`X-06`–`X-14` (`E22` / `E32` / `E34` / `E36` / `E38` / `E39` / `E40`):** `E44` preserves CLI stdout/stderr envelopes (incl. `X-08` `--json` stdout purity), `shark run` lifecycle/liveness contracts, `shark-data` bundle identity, and Question lifecycle semantics. Non-regression is verified via `make test-bench` (`E44 uat-plan.md UAT-05`).
- **`X-16` (`E43-F02` → `E19-F04`, `covered`):** Preserved sprint analytics contract; re-verified unchanged in `E44-F02` via `tests/contracts/e43_f02_analytics_test.go`.
- **`X-17` (`E43-F01` → `E07-F39` / `E27-F02`, `covered`):** Preserved `FeatureTasks()` viewer relationship contract; re-verified unchanged in `E44-F02` via `tests/contracts/e43_interactions_test.go`.

## UX / CX Handoff Review

- Reviewed from CX perspective: `E44` introduces no new UI screens, prompt workflows, or status vocabulary. Operator-visible improvements are strictly accuracy fixes: (1) DB/timeout errors emit exit code `2` instead of false `"does not exist"` / exit `1` messages (live `runEpicGet` cutover finding), (2) `cmd/server` writes observability logs to the real `projectroot` rather than skipping writes, and (3) invalid `Effort` values fail pre-claim in `DispatchPreflighter` with redacted diagnostics. Downstream `E45` receives identical HTTP/JSON/file-scope semantics for its SPA modularization and strict CSP migration.
