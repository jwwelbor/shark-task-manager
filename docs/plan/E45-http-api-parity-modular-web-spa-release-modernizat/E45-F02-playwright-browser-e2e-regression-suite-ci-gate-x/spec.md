---
feature_key: E45-F02
epic_key: E45
title: Playwright Browser E2E Regression Suite, CI Gate & X-18 Consumer Closure — Specification
last_updated: 2026-12-24
---

# E45-F02 Specification: Playwright Browser E2E Regression Suite, CI Gate & X-18 Consumer Closure

## Upstream Context

- **Epic PRD:** [epic.md](../epic.md) §1–§2 (#3–#5), §6 (`UAT-03`, `UAT-04`).
- **E45 Architecture:** [architecture.md](../architecture.md) §3.1.
- **Research Report:** [research-report.md](research-report.md) (`research_schema: 2`, `rigor: standard`).
- **UAT Carry-Over (`E45-F01`):** Restated inline in `REQ-F-001` (`loader.js:137` `meta.levels` bug, `overview-data.js:43` `progress_weight` `0–1` vs `0–100` scale bug, `overview-data.js:168` unescaped `data-notes-remaining` attribute allowing apostrophe breakage and `<meta http-equiv="refresh">` off-origin redirect) and `REQ-F-003` (`F3`: Tier 1 Go viewer tests invoke the host `node` CLI while requiring zero `npm install`).
- **Schema boundary:** Zero database schema changes or migrations (`CurrentSchemaVersion` remains `37`).

## Requirements

### Functional Requirements

- **REQ-F-001 (Viewer `workflowMeta` `F2`/`H2` & Escaped Notes Attribute `F1`/`T9` Fixes — `CONTRACT-F02-001`):**
  1. In `internal/viewer/assets/js/loader.js`: import `normalizeToHex` from `./utils.js`, check `if (meta && meta.levels && typeof meta.levels === 'object')`, assign `state.workflowMeta = meta`, iterate `Object.values(meta.levels)` -> `level.statuses`, and populate missing `STATUS_COLORS[info.name]` using `normalizeToHex(info.color)`.
  2. In `internal/viewer/assets/js/overview-data.js:43-51`: scale `weightedProgress` by `100` (`Math.round((acc / total) * 100)`) because `WorkflowStatusMeta.progress_weight` is `0–1` (e.g., `1.0` for `completed` must render `100%`, not `1%`).
  3. In `internal/viewer/assets/js/overview-data.js:168`: replace single-quoted unescaped `data-notes-remaining='${JSON.stringify(remaining)}'` with double-quoted escaped `data-notes-remaining="${escapeHtml(JSON.stringify(remaining))}"` so apostrophes never break "Show more" and crafted note text cannot inject `<meta http-equiv="refresh">` or redirect off-origin.
  4. Extend `internal/viewer/server/modular_spa_behavior_test.go` (`<= 500` LOC) with behavioral checks and 3 mutants covering `loader.js` `meta.levels` loading (plus named-color hex mapping and `mutationTargetsForEntity`), `weightedProgress` (`1.0` → `100`, `0.2` → `20`), and `overview-data.js` apostrophe/`<meta>` attribute escaping.

- **REQ-F-002 (Dev-Only Playwright Setup, Ephemeral Loopback Harness & Chromium E2E Specs — `UAT-03`):**
  1. Add `package.json` (`"private": true`, `@playwright/test` in `devDependencies` only, zero runtime dependencies) and `package-lock.json`; add `node_modules/` and `playwright-report/` to `.gitignore` (`test-results/` already ignored); add `test-viewer-e2e` target to `Makefile` that builds temp `shark` and `server` binaries (`./cmd/shark`, `./cmd/server`) into a scratch dir, unsets `SHARK_DB_*`/`TURSO_*`/`LIBSQL_*`, and runs `npx playwright test`.
  2. Add `playwright.config.js` (`<= 100` LOC) and `tests/e2e/viewer_harness.js` (`<= 280` LOC) that picks a free ephemeral TCP port on `127.0.0.1`, launches the compiled `server` binary with `PORT=<free>` and `cwd: <tempRoot>` (or `shark web --port <free> --no-open`) over a seeded scratch SQLite DB and temp project root (never touching `shark-tasks.db` or `.sharkconfig.json`).
  3. Add 3 Chromium E2E specs (`<= 500` LOC each) enforcing `0` `securitypolicyviolation`, `0` `console.error`, `0` `pageerror`, and `0` off-origin requests:
     - `tests/e2e/xss_mermaid.spec.js`: renders Markdown with `<script>`, `<img src="data:image/gif;base64,INVALID" onerror="window.__xss='img'">`, `<svg onload="window.__xss='svg'">`, `javascript:` links, `<div><style>body{display:none!important}</style></div>`, `<div style="position:fixed;inset:0">overlay</div>`, and a fenced `mermaid@10.9.8` flowchart; asserts `window.__xss === undefined`, zero `on*` attributes (`[onerror], [onload], [onclick], [onmouseover]`) survive in rendered Markdown DOM, `body` visible, user `<style>`/`[style]` removed outside `.mermaid-viewer`/`.frontmatter-block`, Mermaid `<svg>` rendered, and clicking `.notes-show-more` expands notes containing `'` and `<meta http-equiv="refresh">` with no redirect.
     - `tests/e2e/file_edits_scope.spec.js`: edits an allowed `.md` file via UI, saves via CSRF-authenticated `PUT /api/v1/edit/file`, reloads and confirms persistence on disk and UI; seeds `.sharkconfig.json`, `.env`, `cmd/shark/main.go`, and sibling `../escape.md` outside `projectRoot`; runs a positive control (`page.request.put` with same client and CSRF token against allowed `docs/plan/editable.md` returning `200`), then sends `page.request.put` with CSRF token for each denied path asserting HTTP `403` with scope-rejection error body (not CSRF error), unchanged disk bytes, and `0` `console.error`.
     - `tests/e2e/delegation_transitions.spec.js`: clicks and presses `Enter` on delegated `[data-sprint-item-key]` items verifying single selection (no double `/api/v1/viewer/history/*` firing), opens seeded task, verifies valid workflow transition targets appear (`F2`/`H2`), submits a valid transition with `X-Shark-Token`, and verifies UI badge, history, and scratch SQLite DB state update atomically.

- **REQ-F-003 (CI `e2e-viewer` Gate, Rule 7 + `F3` Reconciliation & `X-18` Closure — `UAT-04`):**
  1. In `.github/workflows/ci.yml`: add `e2e-viewer` job (`ubuntu-latest`, `timeout-minutes: 15`, `actions/checkout@v4`, `actions/setup-go@v5` with `go-version-file: go.mod`, `actions/setup-node@v4` Node `20` with `cache: 'npm'`, `npm ci`, `npx playwright install --with-deps chromium`, `make test-viewer-e2e`), add `e2e-viewer` to `ci-success.needs`, and check `needs.e2e-viewer.result` in `ci-success`.
  2. In `.claude/rules/testing/architecture.md` (`## Viewer HTML Testing`, per `CLAUDE.md` Rule 7): document the two-tier model — Tier 1 pure-Go `internal/viewer/*_test.go` + `internal/viewer/server/*_test.go` under `make test` (requiring the host `node` CLI on `PATH`, zero `npm install`) and Tier 2 headless Chromium Playwright E2E (`tests/e2e/*.spec.js`, `make test-viewer-e2e`, CI `e2e-viewer`). Update `docs/plan/E45-http-api-parity-modular-web-spa-release-modernizat/uat-plan.md` `UAT-01` wording (`F3`: "zero npm/package-install requirement for `go build` or `make test`; Tier 1 embedded JS syntax/behavior tests invoke the host `node` CLI").
  3. Add `tests/contracts/e45_x18_consumer_test.go` (`<= 300` LOC) verifying `viewerserver.StartServer`, `WireServicesWithConfig`, decomposed `ViewerService`/`SprintService`, `file_scope_policy.go`, strict `viewerCSP`, `/assets/{css,js,vendor}/*`, CSRF edits/transitions, and asserting `X-18` is marked `covered` in `E45-cross-epic-map.md`, `E44-cross-epic-map.md`, and `docs/product/cross-epic-integration-map.md` plus a new dated closure row appended to `docs/product/progress.md` (preserving historical rows).
  4. Flip `X-18` (`X-18-E45-viewer-spa-consumer-coverage`) from `assigned` to `covered` in `E45-cross-epic-map.md` (also refreshing its `Counterpart status` line for `E45-F01` `completed`), `E44-cross-epic-map.md`, and `docs/product/cross-epic-integration-map.md`, and append a dated closure row to `docs/product/progress.md`.

### Non-Functional Requirements

- **NFR-001 (File length & lint):** Every new/modified Go, JS, CSS, and `.spec.js` file is `<= 500` LOC (`funlen <= 50`, `gocyclo <= 10`, `0` new undocumented `//nolint`).
- **NFR-002 (Isolation):** Zero edits to `.sharkconfig.json`, `shark-tasks.db`, or vendor assets; `go build` and `make test` remain npm-free (`package.json` is dev-only for Playwright).
- **NFR-003 (Offline viewer):** `0` off-origin requests during Playwright E2E runs.

### Acceptance Criteria

- **AC-01:** `F2`/`H2` (`loader.js`) and `F1`/`T9` (`overview-data.js`) fixed and covered by Go/Node behavioral tests passing on Node `18`/`20`/`22`/`24`.
- **AC-02:** `make test-viewer-e2e` passes all 3 Playwright specs in headless Chromium with `0` `securitypolicyviolation`, `0` `console.error`, `0` `pageerror`, and `0` off-origin requests.
- **AC-03:** `.github/workflows/ci.yml` defines `e2e-viewer` and requires it in `ci-success`; `.claude/rules/testing/architecture.md` and `uat-plan.md` document the two-tier model + Tier 1 Node CLI prerequisite (`F3`).
- **AC-04:** `tests/contracts/e45_x18_consumer_test.go` passes; `X-18` is marked `covered` across all 4 map/progress files.
- **AC-05:** `make fmt`, `make lint`, `make lint-sqld`, `make lint-bench`, `make check-file-length BASELINE=b7ca682d57120d29639b812774f73b3df91bb1bf`, `make test`, `make test-sqld`, `make test-bench`, and `make test-viewer-e2e` all pass.

### Out of Scope

- `F5` (`GET /api/v1/viewer/file/<idea-key>` returning `400` on idea views) and `F6` (`T10`–`T12`, `T14` recorded as review-finding notes `9799`–`9801`, `9803` on `E45-F01`).
- HTTP `/api/v1` parity (`I-2026-12-21-01`), release fixes (`TD-290`), `B130` (`ApplySchemaIfNeeded` startup scan).

## Cross-feature interactions

- **Consumes**: `I-01` (`live`) — embedded modular SPA HTTP surface (`GET /` with `<meta name="shark-csrf-token">` and strict `script-src 'self'` `viewerCSP`, `GET /assets/css/{file}`, `GET /assets/js/{file}`, `GET /assets/vendor/{file}`), hardened `DOMPurify`, ES-module `X-Shark-Token` mutation client, and stable DOM IDs / delegated `[data-sprint-item-key]` hooks; producer: `E45-F01` (`completed`); shape source: [architecture.md §3.1 Embedded Modular SPA Asset Routes, Strict CSP Header, and DOM/CSRF Contract](../architecture.md#31-embedded-modular-spa-asset-routes-strict-csp-header-and-domcsrf-contract); contract test: `tests/e2e/{xss_mermaid,file_edits_scope,delegation_transitions}.spec.js`.

## Cross-epic integrations

- **Consumes**: `X-18` (`contract-only`, transitioning `assigned` → `covered`) — decomposed `ViewerService` and `SprintService`, shared `file_scope_policy.go`, `projectroot`-aware `viewerserver.StartServer`, and single-load `WireServicesWithConfig`; producer: `E44-F01` (`completed`), `E44-F02` (`completed`); consumer activation owners: `E45-F01` (`completed`) and `E45-F02`; shape source: [E44 architecture.md](../../E44-core-service-cli-runner-decomposition/architecture.md) §3.1, §3.2; CX handoff note: `CX handoff is internal-to-viewer: E44 preserves all existing /api/v1/viewer/* JSON shapes, HTTP status codes, file-edit allowlists, and viewerserver.StartServer behavior so E45's ES-module split, strict CSP ('self'), and Playwright E2E suite see identical HTTP and file-scope semantics with corrected project-root resolution.`; closure key: `X-18-E45-viewer-spa-consumer-coverage`; consumer contract test: `tests/contracts/e45_x18_consumer_test.go`.
