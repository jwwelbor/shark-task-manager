---
feature_key: E45-F01
epic_key: E45
title: Modular Embedded Viewer SPA & Strict script-src 'self' CSP — Specification
last_updated: 2026-12-23
---

# E45-F01 Specification: Modular Embedded Viewer SPA & Strict `script-src 'self'` CSP

## Upstream Context

- **Epic PRD:** [epic.md](../epic.md) §1–§2 (#1–#3, #5), §6 (`UAT-01`, `UAT-02`, `UAT-04`).
- **E45 Architecture:** [architecture.md](../architecture.md) §1, §2 (`ADR-001`–`ADR-003`), §3.1.
- **Research Report:** [research-report.md](research-report.md) (`research_schema: 2`, `rigor: standard`).
- **Schema boundary:** Zero database schema changes or migrations (`CurrentSchemaVersion` remains `37`).
- **Size rationale (`L` / `size: 5`, split-review waiver):** Decomposing `viewer.html` into `6` CSS + `23` ES modules while keeping `CombinedAssetsForTest()` and `script-src 'self'` consistent is one atomic cutover; managed via 3 sequential task checkpoints (`T-E45-F01-001`..`003`).

## Requirements

### Functional Requirements

- **REQ-F-001 (Modular Offline Embedded SPA, `DOMPurify` Hardening & Go Asset Tests — `CONTRACT-F01-001`):**
  1. In `internal/viewer/assets.go`, keep `ViewerHTML` (`//go:embed assets/viewer.html`) and `VendorFS` (`//go:embed assets/vendor/*.js`, excluding `VENDOR.md`) unchanged; add `CSSFS` (`//go:embed assets/css/*.css`) and `JSFS` (`//go:embed assets/js/*.js`).
  2. Shrink `internal/viewer/assets/viewer.html` (`8,862` LOC → `~80`-LOC shell, strictly `<= 120` LOC): preserve all existing shell element IDs (`#app`, `#header`, `#header-left`, `#header-dashboard-btn`, `#header-sprint-btn`, `#header-pills`, `#header-right`, `#header-refresh-btn`, `#header-pick-folder-btn`, `#body-row`, `#sidebar`, `#sidebar-content`, `#sidebar-resizer`, `#content`, `#pick-folder-screen`, `#pick-folder-btn`, `#toast-container`, `#spec-modal`, `#spec-modal-inner`, `#spec-modal-close`, `#spec-modal-body`); remove `<style>`, inline `<script>`, all `5` static shell `style=` attributes, and any `on*=` attributes; link `6` stylesheets (`/assets/css/01-base-layout.css`..`06-markdown-history.css`), `4` classic vendored scripts (`/assets/vendor/*.js`), and `<script type="module" src="/assets/js/app.js"></script>`.
  3. Create `6` CSS stylesheets under `internal/viewer/assets/css/` (each `<= 500` LOC): `01-base-layout.css` (including rules replacing the 5 removed static shell `style=` attributes), `02-sprint.css`, `03-sidebar-badges.css`, `04-dashboard-charts.css`, `05-entity-overview.css`, and `06-markdown-history.css`.
  4. Create `23` native browser ES modules under `internal/viewer/assets/js/` (each `<= 500` LOC) in an acyclic 4-layer DAG anchored by `state.js` exporting mutable `state` and an `actions` callback registry populated once at startup by `app.js`:
     - Layer 0: `utils.js`, `state.js`
     - Layer 1: `api-core.js`, `api-mutations.js`
     - Layer 2/3: `loader.js`, `dashboard-core.js`, `dashboard-charts.js`, `entity-properties.js`, `entity-mutation-forms.js`, `entity-mutation-actions.js`, `markdown-mermaid.js`, `markdown-edit.js`, `overview-data.js`, `overview-pane.js`, `sprint-data.js`, `sprint-plan-report.js`, `sprint-overview.js`, `sprint-mode.js`, `entity-view.js`, `doc-folder-views.js`, `sidebar-nodes.js`, `sidebar.js`
     - Layer 4: `app.js` (uses `if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', initApp); else initApp();`)
     Use column-0 `function` / `async function` declarations with trailing `export { ... };`, explicit `{ appState: state.appState, ... }` object literals (no invalid shorthand), delete duplicate `onclick="selectSprintItem('${key}')"` (`L7309`), and verify every module parses via `node --input-type=module --check`.
  5. Harden `renderMarkdownFromString` in `markdown-mermaid.js` to pass `const sanitizeOpts = { FORBID_TAGS: ['style'], FORBID_ATTR: ['style'], USE_PROFILES: { html: true } };` to `DOMPurify.sanitize` before calling `renderMermaidIn(mdDiv)` (`O-2`). Keep `mermaid.initialize({ securityLevel: 'strict', ... })` intact.
  6. Update `internal/viewer/assets_helpers_test.go` to add `CombinedAssetsForTest()` concatenating ordered `cssFilesInMacroOrder` + `string(viewer.ViewerHTML)` + `jsFilesInMacroOrder` + `\nfunction __eof__() {}\n` (verifying 100% coverage of `CSSFS`/`JSFS`), back `viewerHTMLContent()` with it, and tolerate optional `export ` in `extractJSFunction`. Update the 9 existing `internal/viewer/*_test.go` files minimally (`<= 475` LOC each), including `state` getter shim in `assets_core_test.go` `node -e` test and `TestViewerHTMLEmbedded` / `TestViewerHTMLNoExternalCDNSecurityContract` shell assertions.
  7. Create `internal/viewer/assets_modular_csp_test.go` (`<= 500` LOC) asserting: `<= 500` LOC and valid UTF-8 on every non-vendor asset; zero external CDN/HTTP(S) script or stylesheet URLs; zero `<style>`, inline `<script>`, `style=`, or `on*=` in `viewer.html`; zero inline HTML `on*=` attributes across `assets/js/*.js` (and absence of `onclick="selectSprintItem`); `FORBID_TAGS: ['style']` and `FORBID_ATTR: ['style']` in `markdown-mermaid.js`; complete resolution and acyclicity (DFS) of relative `./` ES module imports; and **Note `8571` (`e-04`)** exhaustive scan of all `fetch(` calls across `assets/js/*.js` proving every non-GET/HEAD request passes `headers: mutationHeaders(...)` (exact count `== 6`).

- **REQ-F-002 (`serveFlatAsset`, Strict `script-src 'self'` `viewerCSP` & `S005` Notes `8564`, `8566`–`8569`, `8573` — `CONTRACT-F01-002`):**
  1. In `internal/viewer/server/server.go`, set `viewerCSP` to exact string:
     `default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self'; connect-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'`
  2. Generalize `serveVendorJS` into `serveFlatAsset(w, r, subFS, name, ext, contentType)` rejecting `name == ""`, `!strings.HasSuffix(name, ext)`, `strings.ContainsAny(name, `/\`)`, `fs.Stat` errors, or `info.IsDir()` with `http.NotFound`, and setting `X-Content-Type-Options: nosniff`, `Cache-Control: no-store`, and `Content-Type`. Mount:
     - `GET /assets/css/{file}` (`".css"`, `"text/css; charset=utf-8"`)
     - `GET /assets/js/{file}` (`".js"`, `"text/javascript; charset=utf-8"`)
     - `GET /assets/vendor/{file}` (`".js"`, `"text/javascript; charset=utf-8"`)
     all behind `WithHostAllowlist`.
  3. Close server test notes **`8564`**, **`8567`**, and **`8573`**:
     - Move internal-only `TestServerSecurityDefaults` to `internal/viewer/server/server_defaults_internal_test.go` (`package server`).
     - Create `internal/viewer/server/test_harness_test.go` (`package server_test`) holding one `csrfMetaTagPattern`, `newTestDB`, `listenRandom`, `startTestViewerServerWithRoot` / `startTestViewerServer` (bounded `Ready` + 5s shutdown), `doGET` using `http.NewRequestWithContext(t.Context(), ...)`, and `fetchCSRFToken`.
     - Migrate `security_headers_test.go`, `server_security_test.go`, and `server_test.go` to `package server_test` reusing `test_harness_test.go`, eliminating all `//nolint:noctx`, reusing bounded `Ready`/shutdown in `TestStartServer_HealthRedactsDatabaseErrors` (`8567`), updating `expectedCSP`, adding `TestStartServer_ModularCSSAndJSAssetsServed` (all embedded CSS/JS + traversal/extension/backslash rejections), and extending `TestStartServer_HostAllowlist` to `/assets/css/01-base-layout.css` and `/assets/js/app.js`.
  4. Close file-scope test notes **`8566`**, **`8568`**, and **`8569`** in `internal/api/viewer/file_scope_test.go`:
     - Nest `root` under `filepath.Join(t.TempDir(), "root")` for `../` escape tests (`8566`).
     - Add a positive-control allowed file (and allowed intra-root symlink) in `TestFileScope_MissingOutsideFolderAndDeniedSymlinks` (`8568`).
     - Add `TestFileScope_FolderFilesSymlinkLoopAndDanglingENOENT` testing mutual symlink cycle (`ELOOP` failing closed) and dangling intra-root symlink (`ENOENT`) alongside a positive-control allowed file (`8569`).

- **REQ-F-003 (Cross-Component `I-01`/`X-18` Integration Suite, Roadmap Note & Live Chromium Smoke Check):**
  1. Create `internal/viewer/server/modular_spa_integration_test.go` (`package server_test`) exercising live `viewerserver.StartServer` + `WireServicesWithConfig` over a temp `ProjectRoot` and seeded SQLite DB:
     - `TestModularSPA_I01_EmbeddedAssetGraphStrictCSPAndCSRF`: verifies `GET /` strict `viewerCSP`, headers, and 64-hex CSRF meta tag, then fetches every linked CSS, vendor JS, and recursively imported ES module over HTTP asserting `200`, exact MIME type, `nosniff`, `Cache-Control: no-store`, and exact embedded bytes.
     - `TestModularSPA_X18_ConsumerMutationsAndScopedFileEdits`: verifies `/api/v1/viewer/summary`, `/api/v1/viewer/hierarchy`, allowed/denied `/api/v1/viewer/file/*`, CSRF-authenticated `PUT /api/v1/edit/file` (`200` allowed, `403` denied leaving disk untouched), and `POST /api/v1/viewer/tasks/<KEY>/transition` (`200` with token, `403` without token).
  2. Update `docs/brownfield-docs/migration/component-order.md` line 45 with a 1-sentence superseding note (`O-6`).
  3. Execute a live headless Chromium smoke check (`O-3`, ephemeral `/var/tmp` script and scratch DB, leaving zero Node files in the repo) verifying Dashboard, entity Markdown with XSS + `<div style="position:fixed;...">` + nested `<div><style>` + fenced Mermaid `10.9.8` `<svg>`, and Sprint view `[data-sprint-item-key]` click with `0` `pageerror`, `0` `console.error`, `0` `securitypolicyviolation`, and `0` failed asset loads.

### Non-Functional Requirements

- **NFR-001 (Modularity & lint):** Every non-vendor embedded file (`viewer.html`, `assets/css/*.css`, `assets/js/*.js`) and every created/modified Go file is `<= 500` LOC; Go lint enforces `funlen <= 50`, `gocyclo <= 10`, nesting `<= 4` (`--whole-files`); `0` new undocumented `//nolint` directives.
- **NFR-002 (Offline & pure-Go):** `0` external CDN URLs; `VENDOR.md` SHA-256 checksums match all 4 vendored libraries and `VENDOR.md` is excluded from `VendorFS`; `go build` and `make test` remain 100% pure-Go with zero Node/npm files added to the repo in `E45-F01`.
- **NFR-003 (Scope discipline):** Zero changes to `internal/db/`, `internal/repository/`, `internal/services/`, `internal/viewer/assets/vendor/*.js`, or `.sharkconfig.json`.
- **NFR-004 (Quality gates):** `make fmt`, `make lint`, `make lint-sqld`, `make lint-bench`, `make check-file-length BASELINE=b7ca682d57120d29639b812774f73b3df91bb1bf`, `-race` viewer/api/services tests, `make test`, `make test-sqld`, and `make test-bench` all pass.

### Acceptance Criteria

- **AC-01 (`REQ-F-001`, `UAT-01`, `UAT-02`):** `viewer.html` shell (`<= 120` LOC), `6` CSS files, and `23` ES modules (all `<= 500` LOC, valid ESM syntax, acyclic import graph, `0` CDN URLs) embedded via `CSSFS`/`JSFS`; `0` `<style>`/inline `<script>`/`style=`/`on*=` in shell; `0` inline HTML `on*=` in JS (`L7309` deleted); `DOMPurify` passes `FORBID_TAGS: ['style'], FORBID_ATTR: ['style']`; all 10 existing `internal/viewer/*_test.go` pass + `assets_modular_csp_test.go` (incl. Note `8571` exhaustive `fetch(` scan proving all 6 mutating fetches attach `mutationHeaders`).
- **AC-02 (`REQ-F-002`, `UAT-01`, `UAT-02`):** `GET /` returns exact strict `viewerCSP` and 64-hex CSRF meta tag; `serveFlatAsset` serves `/assets/{css,js,vendor}/*` with `nosniff`, `Cache-Control: no-store`, exact MIME type, and `404` on traversal/wrong ext/directory/backslash; `Host` allowlist rejects spoofed hosts with `403` on `/assets/{css,js}/*`; Notes `8564`, `8566`, `8567`, `8568`, `8569`, and `8573` all pass automated Go tests with `0` `//nolint:noctx`.
- **AC-03 (`REQ-F-003`, `UAT-01`, `UAT-02`):** `modular_spa_integration_test.go` passes `I-01` and `X-18` end-to-end; `component-order.md` superseding note is present; live headless Chromium smoke check records `0` `pageerror`, `0` `console.error`, `0` `securitypolicyviolation`, `0` failed asset loads, intact Mermaid `<svg>`, `window.__xss === undefined`, and `0` Markdown `<style>`/`[style]` elements.
- **AC-04 (`NFR-001`–`NFR-004`, `UAT-04`):** All repo quality gates (`fmt`, `lint`, `lint-sqld`, `lint-bench`, `check-file-length`, `-race`, `make test`, `make test-sqld`, `make test-bench`) pass with `0` failures and zero Node files committed in the repo.

### Out of Scope

- Playwright npm package, `tests/e2e/*.spec.js`, CI `e2e-viewer` job, `.claude/rules/testing/architecture.md` update, `tests/contracts/e45_x18_consumer_test.go`, and flipping `X-18` to `covered` (`E45-F02`).
- Non-viewer HTTP `/api/v1/` CRUD parity (`I-2026-12-21-01`), release fixes (`TD-290`), `B130` (`ApplySchemaIfNeeded` startup scan).

## Cross-feature interactions

- **Produces**: `I-01` (`live`) — embedded modular SPA HTTP surface (`GET /` with `<meta name="shark-csrf-token">` and strict `script-src 'self'` `viewerCSP`, `GET /assets/css/{file}`, `GET /assets/js/{file}`, `GET /assets/vendor/{file}`), hardened `DOMPurify` (`FORBID_TAGS: ['style'], FORBID_ATTR: ['style']`), ES-module `X-Shark-Token` mutation client, and stable DOM IDs / delegated `[data-sprint-item-key]` hooks; consumer: `E45-F02`; shape source: [architecture.md §3.1 Embedded Modular SPA Asset Routes, Strict CSP Header, and DOM/CSRF Contract](../architecture.md#31-embedded-modular-spa-asset-routes-strict-csp-header-and-domcsrf-contract); contract test: `internal/viewer/server/modular_spa_integration_test.go#TestModularSPA_I01_EmbeddedAssetGraphStrictCSPAndCSRF`.

## Cross-epic integrations

- **Consumes**: `X-18` (`contract-only`, `assigned`) — decomposed `ViewerService` and `SprintService`, shared `file_scope_policy.go`, `projectroot`-aware `viewerserver.StartServer`, and single-load `WireServicesWithConfig`; producer: `E44-F01` (`completed`), `E44-F02` (`completed`); consumer activation owners: `E45-F01` and `E45-F02`; shape source: [E44 architecture.md](../../E44-core-service-cli-runner-decomposition/architecture.md) §3.1, §3.2; CX handoff note: `CX handoff is internal-to-viewer: E44 preserves all existing /api/v1/viewer/* JSON shapes, HTTP status codes, file-edit allowlists, and viewerserver.StartServer behavior so E45's ES-module split, strict CSP ('self'), and Playwright E2E suite see identical HTTP and file-scope semantics with corrected project-root resolution.`; closure key: `X-18-E45-viewer-spa-consumer-coverage`; F01 consumer test: `internal/viewer/server/modular_spa_integration_test.go#TestModularSPA_X18_ConsumerMutationsAndScopedFileEdits` (map flip to `covered` and `tests/contracts/e45_x18_consumer_test.go` owned by `E45-F02` per `docs/product/progress.md`).
