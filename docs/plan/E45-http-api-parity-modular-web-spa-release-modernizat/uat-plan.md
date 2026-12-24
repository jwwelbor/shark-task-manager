---
epic_key: E45
title: Viewer SPA Modularization & Strict CSP — UAT Plan
last_updated: 2026-12-23
---

# E45 UAT Plan: Viewer SPA Modularization & Strict CSP

## 1. Traceability to Epic Success Criteria

| UAT ID | Epic PRD Success Criterion (`epic.md` §2 & §6) | Primary Feature Owner | Verification Level |
|---|---|---|---|
| UAT-01 | #1 Modular offline embedded SPA (`<= 500` LOC per file), static asset routes, and pure-Go test continuity | E45-F01 | Unit + HTTP integration (`I-01`, `X-18`) |
| UAT-02 | #2 Strict `script-src 'self'` CSP, `0` inline code/handlers, `DOMPurify` `FORBID_TAGS: ['style'], FORBID_ATTR: ['style']`, and 7 `S005` notes | E45-F01 | Static asset guard + HTTP security + unit (`I-01`, `X-18`) |
| UAT-03 | #3 Playwright Chromium E2E regression suite (XSS + Mermaid `10.9.8`, file edits, delegated handlers & status transitions) | E45-F02 | Live browser E2E (`I-01`, `X-18`) |
| UAT-04 | #4 & #5 CI `e2e-viewer` gate, Rule 7 testing-rule update, `X-18` consumer closure, and repo quality gates | E45-F01, E45-F02 | CI + contract + repo-wide quality gates |

## 2. Acceptance Scenarios (What to Verify)

### UAT-01 — Modular Offline Embedded SPA & Pure-Go Test Continuity (`E45-F01`)
- **Verify:**
  - Every non-vendor embedded asset (`internal/viewer/assets/viewer.html`, `assets/css/*.css`, `assets/js/*.js`) is `<= 500` lines.
  - Zero external CDN URLs exist in `ViewerHTML`, `CSSFS`, or `JSFS`; `VendorFS` embeds all 4 pinned vendor scripts matching `VENDOR.md` SHA-256 checksums (`marked@15.0.12`, `dompurify@3.5.2`, `mermaid@10.9.8`, `svg-pan-zoom@3.6.2`) and excludes `VENDOR.md`.
  - `GET /assets/css/{file}` and `GET /assets/js/{file}` return `200` with explicit `Content-Type` (`text/css; charset=utf-8` / `text/javascript; charset=utf-8`), `X-Content-Type-Options: nosniff`, and `Cache-Control: no-store`.
  - Traversal attempts, directory listings, missing files, backslash separators, and wrong extensions return `404`/`400`; spoofed `Host` headers return `403` on `/`, `/assets/css/*`, `/assets/js/*`, and `/assets/vendor/*`.
  - All 10 existing `internal/viewer/*_test.go` files pass under `make test` with zero npm/package-install requirement for `go build` or `make test`; Tier 1 embedded JS syntax/behavior tests invoke the host `node` CLI (Node 18/20/22/24).
  - Live headless Chromium smoke check confirms the modular 6-CSS / 23-ES-module DAG, Markdown + Mermaid `10.9.8` rendering, and Sprint view load cleanly with `0` `pageerror`, `0` `console.error`, and `0` `securitypolicyviolation` events.

### UAT-02 — Strict `script-src 'self'` CSP, Zero Inline Code/Handlers & `S005` Notes (`E45-F01`)
- **Verify:**
  - `internal/viewer/assets/viewer.html` contains `0` inline `<script>` blocks, `0` `<style>` blocks, and `0` static `style=` attributes.
  - `viewer.html` and all `assets/js/*.js` files contain `0` inline `on*=` HTML event-handler attributes (including removed `onclick="selectSprintItem('${key}')"`).
  - `GET /` returns exact `Content-Security-Policy`:
    `default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self'; connect-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'`
    and injects a 64-hex `<meta name="shark-csrf-token">`.
  - `renderMarkdownFromString` passes `FORBID_TAGS: ['style'], FORBID_ATTR: ['style']` alongside `USE_PROFILES: { html: true }` to `DOMPurify.sanitize`.
  - Exhaustive static scan of all non-GET/HEAD `fetch(` calls across `assets/js/*.js` confirms every mutating request passes `headers: mutationHeaders(...)` (`8571`).
  - Notes `8564`, `8566`, `8567`, `8568`, `8569` (incl. `ELOOP` and dangling `ENOENT` symlink tests + positive control), `8571`, and `8573` (`http.NewRequestWithContext`, no undocumented `//nolint:noctx`) all pass automated Go tests.

### UAT-03 — Playwright Chromium E2E Regression Suite (`E45-F02`)
- **Given** a live loopback viewer started against an isolated temp project root and seeded scratch SQLite DB.
- **Verify** across all `tests/e2e/*.spec.js` specs with **`0` `securitypolicyviolation` events**, **`0` `console.error` / `pageerror` events**, and **`0` off-origin requests**:
  - **XSS + Mermaid `10.9.8`:** Rendering Markdown containing `<script>`, `<img onerror>`, `<svg onload>`, `javascript:` links, and nested `<div><style>body{display:none}</style></div>` executes zero JS (`window.__xss === undefined`) and leaves page styles intact, while fenced Mermaid diagrams render `<svg>` elements cleanly without console errors.
  - **File edits & scope enforcement:** Editing an allowed `.md` file in the UI persists via CSRF-authenticated `PUT /api/v1/edit/file` and survives reload; denied paths/extensions (`.sharkconfig.json`, `.env`, `.go`, `../escape.md`) return `403` and do not modify disk.
  - **Delegated handlers & status transitions:** Clicking a sprint/blocked item (exercising delegated `[data-sprint-item-key]` → `selectSprintItem` once, not twice) and submitting a valid workflow status transition updates UI badge, history, and SQLite state atomically with `X-Shark-Token`.

### UAT-04 — CI `e2e-viewer` Gate, Rule 7 Update, `X-18` Closure & Quality Gates (`E45-F01`, `E45-F02`)
- **Verify:**
  - `.github/workflows/ci.yml` defines `e2e-viewer` (`ubuntu-latest`, Go + Node + `npm ci` + Chromium) and requires it in `ci-success.needs` and its exit check.
  - `.claude/rules/testing/architecture.md` reconciles `## Viewer HTML Testing` per `CLAUDE.md` Rule 7.
  - `tests/contracts/e45_x18_consumer_test.go` passes and `X-18` (`X-18-E45-viewer-spa-consumer-coverage`) is marked `covered` consistently across `E45-cross-epic-map.md`, `docs/product/cross-epic-integration-map.md`, and `docs/product/progress.md`.
  - `make fmt && make lint && make lint-sqld && make test && make test-bench`, `make check-file-length BASELINE=<base>`, and `make test-viewer-e2e` pass with `0` failures and `0` new undocumented `//nolint` directives.

## 3. Cross-Feature Integration Scenarios

- **I-01 (`E45-F01` → `E45-F02`):** Playwright Chromium loads `GET /` from the embedded modular SPA (`E45-F01`), fetches all `6` `/assets/css/*.css` stylesheets, `23` `/assets/js/*.js` ES modules, and `4` `/assets/vendor/*.js` classic scripts over loopback, verifies exact `viewerCSP` enforcement and `<meta name="shark-csrf-token">` injection, renders Mermaid `10.9.8` + sanitized Markdown, executes delegated UI handlers, edits a scoped `.md` file via `PUT /api/v1/edit/file`, and transitions an entity via `/api/v1/viewer/*` (`X-18`).

## 4. Performance and Security Considerations

- **Security:** `script-src 'self'` eliminates inline script and handler execution; `DOMPurify` `FORBID_TAGS: ['style']` prevents nested `<style>` UI-redressing in untrusted Markdown; `default-src 'self'; img-src 'self' data: blob:; font-src 'self'; connect-src 'self'; form-action 'none'` blocks external CSS exfiltration; `serveFlatAsset` blocks path traversal, wrong MIME types, and directory listings; `file_scope_policy.go` + `ELOOP` tests guarantee read/write containment.
- **Performance & Isolation:** `go build` and `make test` stay 100% pure-Go with zero Node overhead; `Cache-Control: no-store` prevents stale cached ES modules across binary rebuilds; Playwright runs headless Chromium with isolated scratch SQLite DBs and never touches `shark-tasks.db` or `.sharkconfig.json`.
