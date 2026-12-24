---
type: cross-epic-integration-map
epic_key: E45
last_updated: 2026-12-24
updated_by: E45 integration_review R1 doc sync
---

# E45 Cross-Epic Integration Map

This file mirrors the global `X-##` row in [docs/product/cross-epic-integration-map.md](../../product/cross-epic-integration-map.md) that involves `E45`. Per-epic cross-feature interactions live separately in [E45-interaction-map.md](E45-interaction-map.md).

## Integration Rows

| ID | Producer epic | Consumer epic(s) | Integration purpose | Contract / shape source | UX / CX handoff notes | Owning feature | Status | Test coverage pointer |
|----|---------------|------------------|---------------------|-------------------------|-----------------------|----------------|--------|-----------------------|
| X-18 | E44 — Core Service, CLI & Runner Decomposition | E45 — Viewer SPA Modularization & Strict CSP | Supply decomposed, interface-injected ViewerService and SprintService contracts (<= 500 LOC per file), shared file_scope_policy.go read/edit containment, projectroot-aware cmd/server + viewerserver.StartServer wiring, and WireServicesWithConfig with single config.Manager.Load() and dbinit.ParseDatabaseConfig in internal/viewer/server/wire.go so E45 modularizes viewer.html into embedded ES modules/stylesheets, enforces strict CSP (dropping 'unsafe-inline'), and wires Playwright CI against stable server/service seams | E44 [architecture.md](../E44-core-service-cli-runner-decomposition/architecture.md) §3.1, §3.2 | CX handoff is internal-to-viewer: E44 preserves all existing /api/v1/viewer/* JSON shapes, HTTP status codes, file-edit allowlists, and viewerserver.StartServer behavior so E45's ES-module split, strict CSP ('self'), and Playwright E2E suite see identical HTTP and file-scope semantics with corrected project-root resolution. | Producer: E44-F01 (`completed`), E44-F02 (`completed`); consumer activation owners: E45-F01 (`completed`: modular embedded SPA & strict CSP over StartServer/WireServicesWithConfig/ViewerService/SprintService/file_scope_policy.go), E45-F02 (`completed`: Playwright Chromium E2E & Go X-18 consumer contract closure) | covered | Producer: E44 uat-plan.md UAT-01, UAT-02 — `tests/contracts/e44_interactions_test.go` (`TestTC_I01_CLITypedExitSingletonsAndServerWiring`, `TestTC_I03_DecomposedSprintViewerAndFileScopeSeams`); consumer: E45 uat-plan.md UAT-01–UAT-04 — `internal/viewer/server/modular_spa_integration_test.go`, `tests/contracts/e45_x18_consumer_test.go` (`TestX18_E45ViewerSPAConsumerCoverage`), and `tests/e2e/{xss_mermaid,file_edits_scope,delegation_transitions}.spec.js` (closure key X-18-E45-viewer-spa-consumer-coverage, closed in docs/product/progress.md) |

## Staged-Integration Readiness (`X-18`)

### `X-18` (`E44` → `E45`, consumer activation)
- **Assessor verdict:** **Closed (`covered`).** Both producer (`E44-F01`, `E44-F02`, PR `#346` `b7ca682d`) and consumer verification (`E45-F01` `completed`, `E45-F02` Playwright E2E + `tests/contracts/e45_x18_consumer_test.go`) are delivered and passing.
- **Owner decision:** Assign consumer activation to `E45-F01` (`completed`) and `E45-F02` (`TestX18_E45ViewerSPAConsumerCoverage` + `tests/e2e/*.spec.js`).
- **Open conditions:** None — `X-18-E45-viewer-spa-consumer-coverage` is closed in `docs/product/progress.md`.
- **Gate mode:** `contract-only` (cross-epic staged handoff; `E44` shipped independently on `main`, `E45` consumes and closes it).
- **Activation owner:** `E45-F01` and `E45-F02` (consumer side; `E44-F01` and `E44-F02` delivered producer side).
- **Closure key:** `X-18-E45-viewer-spa-consumer-coverage` (**closed**).
- **Counterpart status:** `E44` `completed` (`E44-F01` `completed`, `E44-F02` `completed`); `E45` `active` (`E45-F01` `completed`, `E45-F02` `completed`, closed `X-18`) — verified live in Shark.
- **Shared-contract evidence:** E44 [architecture.md](../E44-core-service-cli-runner-decomposition/architecture.md) §3.1, §3.2.
- **Review basis:** `E44` `integration_review` R1 PASS (`7a55d862`, merged as `b7ca682d`), `E45-F01` `code_review` R4 PASS + UAT APPROVED (`619e0ffa`), `E45-F02` `make test-viewer-e2e` (3/3 Playwright Chromium specs), and `tests/contracts/e45_x18_consumer_test.go`.
- **Demonstrability disposition:** **Delivered & verified** (producer seams + consumer HTTP/contract/Playwright E2E tests passing).

## UX / CX Handoff Review

- Reviewed from CX perspective: `E45` preserves all existing dashboard, sprint, entity, doc, and folder-browse layouts, colors, Mermaid diagrams, and workflow actions while closing script-XSS and nested `<style>` exposure and removing the duplicate `selectSprintItem` invocation (`L7309`). Automated Chromium E2E verifies zero CSP violations and zero console errors across core user journeys.
