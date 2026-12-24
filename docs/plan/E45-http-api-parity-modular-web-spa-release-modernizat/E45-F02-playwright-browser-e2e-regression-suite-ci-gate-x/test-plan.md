---
feature_key: E45-F02
epic_key: E45
title: Playwright Browser E2E Regression Suite, CI Gate & X-18 Consumer Closure — Test Plan
last_updated: 2026-12-24
---

# E45-F02 Test Plan

## 1. AC Test Matrix

| TC ID | AC / REQ | Technique | Test File & Function | Expected Behavior |
|---|---|---|---|---|
| `TC-F02-001` | `AC-01` / `REQ-F-001` | Behavioral (4-Node matrix) | `internal/viewer/server/modular_spa_behavior_test.go` | `loader.js` populates `state.workflowMeta` from `{ levels: { task: { statuses, transitions } } }`, maps named color via `normalizeToHex`, enables `mutationTargetsForEntity`; `weightedProgress` scales `0–1` weights to `0–100` (`1.0` → `100`, `0.2` → `20`); `overview-data.js` escapes `'` and `<meta>` in `data-notes-remaining`; all 3 mutants killed with exact `ASSERT FAIL:` text. |
| `TC-F02-002` | `AC-02` / `REQ-F-002` / `UAT-03` | Live Browser E2E | `tests/e2e/xss_mermaid.spec.js` (`make test-viewer-e2e`) | `0` CSP violations / `console.error` / `pageerror` / off-origin requests; `window.__xss === undefined`; zero `on*` attributes survive in rendered Markdown DOM; `body` visible; user `<style>` and `[style]` stripped; Mermaid `10.9.8` `<svg>` rendered; Show more expands `'` + `<meta http-equiv="refresh">` note without redirect. |
| `TC-F02-003` | `AC-02` / `REQ-F-002` / `UAT-03` | Live Browser E2E | `tests/e2e/file_edits_scope.spec.js` (`make test-viewer-e2e`) | Allowed `.md` edit via UI persists across reload and on disk; positive control (`page.request.put` with CSRF token on allowed `.md`) returns `200`; `page.request.put` with same client/token on seeded `.sharkconfig.json`, `.env`, `cmd/shark/main.go`, and sibling `../escape.md` returns `403` with scope-rejection error body, leaves disk untouched, `0` `console.error`. |
| `TC-F02-004` | `AC-02` / `REQ-F-002` / `UAT-03` | Live Browser E2E | `tests/e2e/delegation_transitions.spec.js` (`make test-viewer-e2e`) | Click and `Enter` on delegated `[data-sprint-item-key]` select item once (single history fetch); task transition dropdown offers valid targets (`F2`/`H2`); submitting updates badge, history, and scratch SQLite DB atomically with `X-Shark-Token`. |
| `TC-F02-005` | `AC-03` / `REQ-F-003` / `UAT-04` | Static / CI Config | `.github/workflows/ci.yml` + `.claude/rules/testing/architecture.md` + `uat-plan.md` | `e2e-viewer` job runs `setup-go`, `setup-node`, `npm ci`, Chromium install, `make test-viewer-e2e`, and gates `ci-success`; testing rule & `uat-plan.md` document two-tier model and Tier 1 Node CLI prerequisite (`F3`). |
| `TC-F02-006` | `AC-04` / `REQ-F-003` / `UAT-04` | Cross-Epic Contract (`X-18`) | `tests/contracts/e45_x18_consumer_test.go#TestX18_E45ViewerSPAConsumerCoverage` | Live `StartServer` + `WireServicesWithConfig` over scratch SQLite DB verifies modular routes, strict `viewerCSP`, `ViewerService`/`SprintService`, `file_scope_policy.go`, CSRF edits/transitions, `X-18` `covered` in the 3 maps, and the appended closure row in `docs/product/progress.md`. |

## 2. Caller-Path Contracts

| TC ID | Production Entrypoint | Lowest Allowed Mock Seam | Forbidden Mocks | Counter-Factual |
|---|---|---|---|---|
| `TC-F02-001` | Real HTTP-served ES modules (`loader.js`, `overview-data.js`, `entity-mutation-forms.js`) | Node DOM-stub (`driver.mjs`) | Stubbing `loader.js`, `overview-data.js`, or `normalizeToHex` | Fails if `meta.statuses` returns or `escapeHtml` is removed from `data-notes-remaining` |
| `TC-F02-002` | Compiled Shark viewer server + headless Chromium | Temp project root + scratch SQLite DB | Stubbing `fetch` responses or disabling CSP | Fails if XSS executes, `<style>` hides `body`, Mermaid fails, or note redirects off-origin |
| `TC-F02-003` | Compiled Shark viewer server + headless Chromium | Temp project root + scratch SQLite DB | Bypassing `WithAPISecurity` or `file_scope_policy.go` | Fails if allowed `.md` edit drops on reload or denied path returns non-`403` / modifies disk |
| `TC-F02-004` | Compiled Shark viewer server + headless Chromium | Temp project root + scratch SQLite DB | Mocking `/api/v1/viewer/workflow-meta` or transition POST | Fails if click double-fires, transition dropdown is empty, or DB state lags UI |
| `TC-F02-005` | `.github/workflows/ci.yml` + `.claude/rules/testing/architecture.md` + `uat-plan.md` | Direct file inspection (CI executes `e2e-viewer` on PR) | Skipping `e2e-viewer` from `ci-success.needs` | Fails if CI omits `e2e-viewer` or testing rule keeps stale Playwright ban |
| `TC-F02-006` | `viewerserver.StartServer` + `WireServicesWithConfig` | Temp project root + scratch SQLite DB | Mocking `ViewerService`, `EditService`, or `file_scope_policy.go` | Fails if `X-18` server seam drifts or any of the 4 maps disagrees on `covered` |

## 3. Integration Scenarios

- **`I-01` (`E45-F01` → `E45-F02`):** Playwright Chromium loads the embedded modular SPA (`E45-F01`) over loopback with strict `viewerCSP`, renders Mermaid `10.9.8` + sanitized Markdown, executes delegated handlers, saves allowed `.md` edits, and runs workflow transitions.
- **`X-18` (`E44` → `E45`):** `tests/contracts/e45_x18_consumer_test.go` exercises `E44-F01`/`E44-F02` seams end-to-end and asserts closure key `X-18-E45-viewer-spa-consumer-coverage` is `covered` across all 4 maps.

## 4. Test Infrastructure

- Dev-only `package.json` + `package-lock.json` (`@playwright/test` only); `make test-viewer-e2e` unsets all `SHARK_DB_*`/`TURSO_*`/`LIBSQL_*` vars before running `npx playwright test`.
- Locally reuse cached Chromium under `~/.cache/ms-playwright/` when available; CI installs Chromium via `npx playwright install --with-deps chromium`.

## 5. Cross-feature contract tests (I-##)

- **`I-01` (`live`, producer: `E45-F01`, consumer: `E45-F02`):** `tests/e2e/xss_mermaid.spec.js`, `tests/e2e/file_edits_scope.spec.js`, `tests/e2e/delegation_transitions.spec.js` — shape source: `architecture.md §3.1 Embedded Modular SPA Asset Routes, Strict CSP Header, and DOM/CSRF Contract`.

## 6. Cross-epic integration tests (X-##)

- **`X-18` (`contract-only`, `assigned` → `covered`, producer: `E44-F01`/`E44-F02` `completed`, consumer: `E45-F01`/`E45-F02`, closure key: `X-18-E45-viewer-spa-consumer-coverage`):** `tests/contracts/e45_x18_consumer_test.go#TestX18_E45ViewerSPAConsumerCoverage`.
