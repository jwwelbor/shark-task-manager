---
type: cross-epic-integration-map
epic_key: E45
last_updated: 2026-12-23
updated_by: E45 decomposition
---

# E45 Cross-Epic Integration Map

This file mirrors the global `X-##` row in [docs/product/cross-epic-integration-map.md](../../product/cross-epic-integration-map.md) that involves `E45`. Per-epic cross-feature interactions live separately in [E45-interaction-map.md](E45-interaction-map.md).

## Integration Rows

| ID | Producer epic | Consumer epic(s) | Integration purpose | Contract / shape source | UX / CX handoff notes | Owning feature | Status | Test coverage pointer |
|----|---------------|------------------|---------------------|-------------------------|-----------------------|----------------|--------|-----------------------|
| X-18 | E44 — Core Service, CLI & Runner Decomposition | E45 — Viewer SPA Modularization & Strict CSP | Supply decomposed, interface-injected ViewerService and SprintService contracts (<= 500 LOC per file), shared file_scope_policy.go read/edit containment, projectroot-aware cmd/server + viewerserver.StartServer wiring, and WireServicesWithConfig with single config.Manager.Load() and dbinit.ParseDatabaseConfig in internal/viewer/server/wire.go so E45 modularizes viewer.html into embedded ES modules/stylesheets, enforces strict CSP (dropping 'unsafe-inline'), and wires Playwright CI against stable server/service seams | E44 [architecture.md](../E44-core-service-cli-runner-decomposition/architecture.md) §3.1, §3.2 | CX handoff is internal-to-viewer: E44 preserves all existing /api/v1/viewer/* JSON shapes, HTTP status codes, file-edit allowlists, and viewerserver.StartServer behavior so E45's ES-module split, strict CSP ('self'), and Playwright E2E suite see identical HTTP and file-scope semantics with corrected project-root resolution. | Producer: E44-F01 (`completed`), E44-F02 (`completed`); consumer activation owners: E45-F01 (modular embedded SPA & strict CSP over StartServer/WireServicesWithConfig/ViewerService/SprintService/file_scope_policy.go), E45-F02 (Playwright Chromium E2E & Go X-18 consumer contract closure) (both `draft` under E45) | assigned | Producer: E44 uat-plan.md UAT-01, UAT-02 — `tests/contracts/e44_interactions_test.go` (`TestTC_I01_CLITypedExitSingletonsAndServerWiring`, `TestTC_I03_DecomposedSprintViewerAndFileScopeSeams`); consumer: E45 uat-plan.md UAT-01–UAT-04 (planned under E45-F01 and E45-F02: `internal/viewer/server/*_test.go`, `tests/contracts/e45_x18_consumer_test.go`, and `tests/e2e/*.spec.js`; closure key X-18-E45-viewer-spa-consumer-coverage, logged in docs/product/progress.md) |

## Staged-Integration Readiness (`X-18`)

### `X-18` (`E44` → `E45`, consumer activation)
- **Assessor verdict:** Ready for `E45` consumer execution; producer side (`E44-F01`, `E44-F02`) is delivered and merged on `main` (PR `#346`, `b7ca682d`).
- **Owner decision:** Assign consumer activation to `E45-F01` (modular embedded SPA & strict `script-src 'self'` CSP over `StartServer`, `WireServicesWithConfig`, `ViewerService`, `SprintService`, and `file_scope_policy.go`) and `E45-F02` (Playwright Chromium E2E verification, `tests/contracts/e45_x18_consumer_test.go`, and map closure).
- **Open conditions:** `E45-F01` and `E45-F02` must execute and pass consumer contract + Playwright E2E tests before flipping `X-18` from `assigned` to `covered`.
- **Gate mode:** `contract-only` (cross-epic staged handoff; `E44` shipped independently on `main`, `E45` consumes it now).
- **Activation owner:** `E45-F01` and `E45-F02` (consumer side; `E44-F01` and `E44-F02` delivered producer side).
- **Closure key:** `X-18-E45-viewer-spa-consumer-coverage`.
- **Counterpart status:** `E44` `completed` (`E44-F01` `completed`, `E44-F02` `completed`); `E45` `decomposition` (`E45-F01` `draft`, `E45-F02` `draft`) — verified live in Shark.
- **Shared-contract evidence:** E44 [architecture.md](../E44-core-service-cli-runner-decomposition/architecture.md) §3.1, §3.2.
- **Review basis:** `E44` `integration_review` R1 PASS (`7a55d862`, merged as `b7ca682d`), `E45` `research-report.md`, `E45` `architecture.md`, and `E45` `uat-plan.md` (`UAT-01`–`UAT-04`).
- **Demonstrability disposition:** Producer seams **delivered & verified** (`TestTC_I01_CLITypedExitSingletonsAndServerWiring`, `TestTC_I03_DecomposedSprintViewerAndFileScopeSeams`); consumer coverage **planned** under `E45-F01` and `E45-F02`.

## UX / CX Handoff Review

- Reviewed from CX perspective: `E45` preserves all existing dashboard, sprint, entity, doc, and folder-browse layouts, colors, Mermaid diagrams, and workflow actions while closing script-XSS and nested `<style>` exposure and removing the duplicate `selectSprintItem` invocation (`L7309`). Automated Chromium E2E verifies zero CSP violations and zero console errors across core user journeys.
