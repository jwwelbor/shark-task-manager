---
feature_key: E45-F02
epic_key: E45
title: E45-F02 Test Plan
last_updated: 2026-12-24
---

# E45-F02 Test Plan

## 1. Test Cases

| ID | Covers | Entrypoint | Assertions |
|---|---|---|---|
| `TC-F02-001` | `REQ-F-001`, `AC-01` | `internal/viewer/server/modular_spa_behavior_test.go` (4-Node matrix) | `loader.js` populates `state.workflowMeta` from `{ levels: { task: { statuses, transitions } } }`, maps named color via `normalizeToHex`; `overview-data.js` escapes `'` and `<meta>` in `data-notes-remaining`. |
| `TC-F02-002` | `REQ-F-002`, `AC-02`, `UAT-03` | `tests/e2e/xss_mermaid.spec.js` (`make test-viewer-e2e`) | `0` CSP violations / `console.error` / `pageerror` / off-origin requests; `window.__xss === undefined`; `body` visible; user `<style>` and `[style]` stripped; fenced Mermaid `10.9.8` `<svg>` rendered; Show more expands note containing `'` and `<meta http-equiv="refresh">` with no redirect. |
| `TC-F02-003` | `REQ-F-002`, `AC-02`, `UAT-03` | `tests/e2e/file_edits_scope.spec.js` (`make test-viewer-e2e`) | Editing allowed `.md` file via UI persists across reload and on disk; `page.request.put` with CSRF token on `.sharkconfig.json`, `.env`, `cmd/shark/main.go`, `../escape.md` returns `403` and leaves disk untouched; `0` `console.error`. |
| `TC-F02-004` | `REQ-F-002`, `AC-02`, `UAT-03` | `tests/e2e/delegation_transitions.spec.js` (`make test-viewer-e2e`) | Click and `Enter` on delegated `[data-sprint-item-key]` select item once; task transition dropdown lists valid transitions (`F2`/`H2`); submitting a valid transition updates UI badge, history, and scratch SQLite DB atomically with `X-Shark-Token`. |
| `TC-F02-005` | `REQ-F-003`, `AC-03`, `UAT-04` | `.github/workflows/ci.yml` + `.claude/rules/testing/architecture.md` | `e2e-viewer` job present with `setup-node`, `npm ci`, Chromium install, `make test-viewer-e2e`, and listed in `ci-success.needs` + status check; testing rule documents Tier 1 (Go + Node CLI prerequisite) and Tier 2 (Playwright). |
| `TC-F02-006` | `REQ-F-003`, `AC-04`, `UAT-04` | `tests/contracts/e45_x18_consumer_test.go` | Verifies `StartServer`, `WireServicesWithConfig`, decomposed `ViewerService`/`SprintService`, `file_scope_policy.go`, strict `viewerCSP`, `/assets/{css,js,vendor}/*`, and asserts `X-18` marked `covered` consistently across all 4 maps/progress files. |

## 2. Caller-Path Contracts
- `TC-F02-001` loads the real HTTP-served ES modules (`loadEmbeddedJSMap`) in Node without stubbing `loader.js` or `overview-data.js`.
- `TC-F02-002`–`004` launch headless Chromium against the real compiled Shark viewer server on an ephemeral loopback port and isolated scratch SQLite DB — zero mocked HTTP routes.
- `TC-F02-006` runs `viewerserver.StartServer` + `WireServicesWithConfig` directly over a scratch SQLite DB and reads the 4 cross-epic map/progress files from disk.

## 3. Environment & Isolation
- Unset all `SHARK_DB_*`, `TURSO_*`, `LIBSQL_*`, `CLAUDE*`, and `ANTHROPIC_*` env vars before running `make test-viewer-e2e` and Go tests.
- Locally reuse cached Chromium from `~/.cache/ms-playwright/` if Playwright's default browser revision isn't installed; in CI run `npx playwright install --with-deps chromium`.
