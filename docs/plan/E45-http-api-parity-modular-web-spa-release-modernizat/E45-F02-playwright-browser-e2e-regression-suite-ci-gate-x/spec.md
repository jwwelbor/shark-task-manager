---
feature_key: E45-F02
epic_key: E45
title: Playwright Browser E2E Regression Suite, CI Gate & X-18 Consumer Closure
last_updated: 2026-12-24
---

# E45-F02 Specification: Playwright Browser E2E Regression Suite, CI Gate & X-18 Consumer Closure

## 1. Requirements

### REQ-F-001 — Viewer `workflowMeta` (`F2`/`H2`) & Escaped Notes Attribute (`F1`/`T9`) Fixes
- `internal/viewer/assets/js/loader.js`: check `if (meta && meta.levels)`, assign `state.workflowMeta = meta`, iterate `Object.values(meta.levels)` and each `level.statuses` entry, and populate missing `STATUS_COLORS[s.name]` using `normalizeToHex(s.color)` imported from `./utils.js`.
- `internal/viewer/assets/js/overview-data.js:168`: escape `JSON.stringify(remaining)` inside a double-quoted attribute (`data-notes-remaining="${escapeHtml(JSON.stringify(remaining))}"`) so apostrophes never break "Show more" and crafted note text cannot inject `<meta http-equiv="refresh">` or redirect the viewer off-origin.
- Add regression assertions in `internal/viewer/server/modular_spa_behavior_test.go` covering `loader.js` `workflowMeta.levels` population and `overview-data.js` apostrophe/HTML-injection attribute escaping (keeping the file `<= 500` LOC).

### REQ-F-002 — Dev-Only Playwright Setup, Ephemeral Loopback Harness & Chromium E2E Specs (`UAT-03`)
- `package.json` (`"private": true`, `@playwright/test` in `devDependencies` only, zero runtime dependencies) + committed `package-lock.json`.
- `.gitignore`: add `node_modules/` and `playwright-report/` (`test-results/` is already ignored).
- `Makefile`: add `test-viewer-e2e` target running `npx playwright test` (unsetting `SHARK_DB_*`/`TURSO_*`/`LIBSQL_*` so Playwright never touches a live DB).
- `playwright.config.js` + `tests/e2e/viewer_harness.js`: build a temporary `shark` binary (or `cmd/server` binary) into a temp dir, initialize a scratch project root + scratch SQLite DB with seeded epic/feature/task (with `>= 6` notes including apostrophe + `<meta http-equiv="refresh">`), active sprint with backlog/blocked items, allowed `.md` files (including adversarial XSS + nested `<style>` + inline `style=` + fenced `mermaid@10.9.8` diagram), and denied sentinel files (`.env`, `.sharkconfig.json`, `cmd/shark/main.go`). Start the viewer on an ephemeral `127.0.0.1` port and tear down cleanly after tests.
- `tests/e2e/*.spec.js` (`<= 500` LOC each), each enforcing **`0` `securitypolicyviolation`**, **`0` `console.error`**, **`0` `pageerror`**, and **`0` off-origin requests**:
  1. `tests/e2e/xss_mermaid.spec.js`: renders Markdown containing `<script>`, `<img src="data:image/gif;base64,R0lGODlhAQABAIAAAAAAAP///yH5BAEAAAAALAAAAAABAAEAAAIBRAA7" onerror="window.__xss=1">`, `<svg onload="window.__xss=2">`, `javascript:` links, and `<div><style>body{display:none}</style></div>` + `style="display:none"`; asserts `window.__xss === undefined`, `body` remains visible, `<style>`/`[style]` removed outside `.mermaid-viewer`/`.frontmatter-block`, and fenced Mermaid diagram renders an `<svg>`; also opens task with `>= 6` notes including apostrophe and `<meta http-equiv="refresh">` behind "Show more", asserts no redirect and clicking "Show more" expands cleanly.
  2. `tests/e2e/file_edits_scope.spec.js`: edits an allowed `.md` file in the UI, saves via CSRF-authenticated `PUT /api/v1/edit/file`, reloads and asserts persistence on disk and in UI; uses `page.request.put(...)` with CSRF token for denied paths (`.sharkconfig.json`, `.env`, `cmd/shark/main.go`, `../escape.md`) asserting HTTP `403`, unchanged disk bytes, and `0` `console.error`.
  3. `tests/e2e/delegation_transitions.spec.js`: clicks and presses `Enter` on delegated `[data-sprint-item-key]` items verifying single selection (no double invocation), opens a seeded task, verifies valid workflow transitions appear (proving `F2`/`H2` fix), submits a valid transition with `X-Shark-Token`, and verifies UI badge, history, and scratch SQLite DB state update atomically.

### REQ-F-003 — CI `e2e-viewer` Gate, Rule 7 Testing-Rule Reconciliation & `X-18` Closure (`UAT-04`)
- `.github/workflows/ci.yml`: add `e2e-viewer` job (`ubuntu-latest`, `timeout-minutes: 15`, `actions/checkout@v4`, `actions/setup-go@v5` with `go-version-file: go.mod`, `actions/setup-node@v4` Node `20` with `cache: 'npm'`, `npm ci`, `npx playwright install --with-deps chromium`, `make test-viewer-e2e`), add `e2e-viewer` to `ci-success.needs`, and include `needs.e2e-viewer.result` in the `ci-success` exit check.
- `.claude/rules/testing/architecture.md`: replace the stale June 2026 `## Viewer HTML Testing` prohibition per `CLAUDE.md` Rule 7 with the two-tier model: Tier 1 pure-Go `internal/viewer/*_test.go` + `internal/viewer/server/*_test.go` (noting `node` CLI is required for embedded JS syntax and DOM-stub behavior tests, addressing `F3`) and Tier 2 headless Chromium Playwright E2E (`tests/e2e/*.spec.js`, `make test-viewer-e2e`, CI `e2e-viewer`).
- `tests/contracts/e45_x18_consumer_test.go` (`<= 500` LOC): contract test exercising `E44` `X-18` seams consumed by `E45` (`viewerserver.StartServer`, `viewerserver.WireServicesWithConfig`, decomposed `ViewerService`/`SprintService`, `file_scope_policy.go`, strict `viewerCSP` + `/assets/{css,js,vendor}/*`, and asserting `X-18` status consistency across `E45-cross-epic-map.md`, `E44-cross-epic-map.md`, `docs/product/cross-epic-integration-map.md`, and `docs/product/progress.md`).
- Flip `X-18` (`X-18-E45-viewer-spa-consumer-coverage`) from `assigned` to `covered` across all 4 files (`E45-cross-epic-map.md`, `E44-cross-epic-map.md`, `docs/product/cross-epic-integration-map.md`, `docs/product/progress.md`).

## 2. Non-Functional Requirements
- **NFR-001 (File length & quality):** Every new/modified Go, JS, CSS, and `.spec.js` file is `<= 500` LOC (`funlen <= 50`, `gocyclo <= 10`, `0` new undocumented `//nolint`).
- **NFR-002 (Isolation):** Zero edits to `.sharkconfig.json`, `shark-tasks.db`, or vendor assets; `go build` and `make test` remain npm-free (`package.json` is dev-only for Playwright).
- **NFR-003 (Offline viewer):** `0` off-origin requests during Playwright E2E runs.

## 3. Acceptance Criteria
- **AC-01:** `F2`/`H2` (`loader.js`) and `F1`/`T9` (`overview-data.js`) fixed and covered by Go behavioral regression tests passing on Node 18/20/22/24.
- **AC-02:** `make test-viewer-e2e` passes all 3 Playwright specs in headless Chromium with `0` `securitypolicyviolation`, `0` `console.error`, `0` `pageerror`, and `0` off-origin requests.
- **AC-03:** `.github/workflows/ci.yml` defines `e2e-viewer` and requires it in `ci-success`; `.claude/rules/testing/architecture.md` documents the two-tier model + Node prerequisite (`F3`).
- **AC-04:** `tests/contracts/e45_x18_consumer_test.go` passes; `X-18` is marked `covered` across all 4 map/progress files.
- **AC-05:** `make fmt`, `make lint`, `make lint-sqld`, `make lint-bench`, `make check-file-length BASELINE=b7ca682d57120d29639b812774f73b3df91bb1bf`, `make test`, `make test-sqld`, `make test-bench`, and `make test-viewer-e2e` all pass.

## 4. Interactions & Contracts
- **Consumes `I-01`:** shape source [architecture.md §3.1](../architecture.md#31-embedded-modular-spa-asset-routes-strict-csp-header-and-domcsrf-contract) (producer `E45-F01` `completed`).
- **Consumes `X-18`:** shape source [E44 architecture.md](../../E44-core-service-cli-runner-decomposition/architecture.md) §3.1, §3.2; closure key `X-18-E45-viewer-spa-consumer-coverage`.
