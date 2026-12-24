---
research_schema: 2
rigor: complex
categories:
  - frontend
  - backend
  - api
  - workflow_operations
  - documentation
related_work: true
---

# E45 Research Report: Viewer SPA Modularization & Strict CSP

## Scope

Survey Shark's embedded web viewer (`internal/viewer/assets.go`, `internal/viewer/assets/viewer.html`, `internal/viewer/assets/vendor/`), HTTP server (`internal/viewer/server/`), viewer API tests (`internal/api/viewer/file_scope_test.go`), Go asset tests (`internal/viewer/*_test.go`), Playwright scaffold (`playwright.config.js`), CI workflow (`.github/workflows/ci.yml`), and repo testing rules (`.claude/rules/testing/architecture.md`) to inform `E45` design and decomposition. Primary scope: [epic.md](epic.md).

**Shared vocabulary:**
- **Zero-build embedded SPA:** HTML, CSS, native browser ES modules (`<script type="module">`), and vendored classic scripts embedded via `//go:embed` with zero Node/npm build step and zero runtime CDN requests.
- **Strict `script-src 'self'` CSP:** Content-Security-Policy header dropping `'unsafe-inline'` from `script-src`, eliminating inline `<script>` / `<style>` / static `style=` from `viewer.html` and inline `on*=` attributes from all HTML and JS templates, while retaining `style-src 'self' 'unsafe-inline'` solely for vendored `mermaid.min.js` (`10.9.8`), `svg-pan-zoom.min.js` (`3.6.2`), and runtime data-driven styles.
- **Acyclic 4-layer ES module DAG:** Module layout where `state.js` (Layer 0) exports mutable `state` and an `actions` callback registry populated once by `app.js` (Layer 4), eliminating ES module live-binding assignment errors and circular imports.
- **Two-tier viewer testing:** Tier 1 pure-Go `make test` (fast embedded asset, header, API, and service tests with zero Node dependency) + Tier 2 `make test-viewer-e2e` / CI `e2e-viewer` job (Playwright Chromium against an ephemeral loopback viewer over a scratch SQLite DB).
- **`X-18` consumer coverage:** `X-18-E45-viewer-spa-consumer-coverage` consuming `E44`'s delivered `StartServer`, `WireServicesWithConfig`, `ViewerService`, `SprintService`, and `file_scope_policy.go` seams.

## Research checklist

- [x] `scope_vocabulary` — Evidence: docs/plan/E45-http-api-parity-modular-web-spa-release-modernizat/epic.md; docs/plan/E44-core-service-cli-runner-decomposition/E44-cross-epic-map.md; docs/product/cross-epic-integration-map.md
- [x] `affected_implementation_or_contract` — Evidence: internal/viewer/assets.go; internal/viewer/assets/viewer.html; internal/viewer/assets/vendor/VENDOR.md; internal/viewer/server/server.go; internal/viewer/server/security_headers_test.go; internal/viewer/server/server_security_test.go; internal/viewer/server/server_test.go; internal/api/viewer/file_scope_test.go
- [x] `related_work` — Evidence: docs/plan/E44-core-service-cli-runner-decomposition/architecture.md; docs/plan/tech-debt/TD-284.md; docs/plan/tech-debt/TD-285.md; docs/plan/tech-debt/TD-286.md; docs/brownfield-docs/migration/component-order.md; docs/brownfield-docs/migration/validation-criteria.md
- [x] `pattern_contract` — Evidence: internal/viewer/assets_helpers_test.go; internal/viewer/vendor_test.go; internal/viewer/assets_core_test.go; internal/viewer/assets_entity_markdown_test.go; internal/viewer/assets_filters_collapse_test.go; internal/viewer/assets_layout_nav_test.go; internal/viewer/assets_overview_breadcrumb_test.go; internal/viewer/assets_regression_tabs_test.go; internal/viewer/assets_sidebar_dashboard_test.go; internal/viewer/assets_storage_test.go
- [x] `dependency_impact` — Evidence: internal/viewer/assets/vendor/mermaid.min.js; internal/viewer/assets/vendor/purify.min.js; internal/viewer/assets/vendor/svg-pan-zoom.min.js; internal/viewer/assets/vendor/marked.min.js; playwright.config.js; .github/workflows/ci.yml
- [x] `cross_boundary_risks` — Evidence: internal/viewer/server/server.go; internal/services/viewer_file_scope.go; internal/services/file_scope_policy.go; .claude/rules/testing/architecture.md; .gitignore; Makefile
- [x] `alternatives` — Evidence: internal/viewer/assets/vendor/VENDOR.md; internal/viewer/assets/viewer.html; docs/brownfield-docs/migration/test-specifications.md

## Capability map

| Capability | Decision | Brownfield evidence and conclusion |
|---|---|---|
| Embedded asset pipeline (`internal/viewer/assets.go`) | EXTEND | `ViewerHTML` (`//go:embed assets/viewer.html`) and `VendorFS` (`//go:embed assets/vendor/*.js`, excluding `VENDOR.md`) already ship offline. Add `CSSFS` (`//go:embed assets/css/*.css`) and `JSFS` (`//go:embed assets/js/*.js`) with zero bundler. |
| Static asset HTTP routes (`internal/viewer/server/server.go`) | EXTEND | `serveVendorJS` (`server.go:228-239`) already validates single-segment `.js` paths and sets `nosniff`. Generalize into `serveFlatAsset` covering `/assets/css/{file}`, `/assets/js/{file}`, and `/assets/vendor/{file}` with `Cache-Control: no-store`. |
| Content-Security-Policy header (`viewerCSP`) | EXTEND | `server.go:50` sets `script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'`. Drop `'unsafe-inline'` from `script-src` and add `font-src 'self'; form-action 'none'`; retain `style-src 'self' 'unsafe-inline'` strictly for vendored `mermaid@10.9.8` `<style>`/SVG injection and runtime data-driven styles. |
| Markdown XSS sanitization (`renderMarkdownFromString`) | EXTEND | `purify.min.js` (`3.5.2`) with `USE_PROFILES: { html: true }` allows `<style>` inside wrapper elements (`<div><style>...</style></div>`). Add `FORBID_TAGS: ['style']` while keeping `"USE_PROFILES: { html: true }"` substring for `vendor_test.go:40`. |
| Inline event handlers (`viewer.html:7309`) | REUSE | Line `7309` emits `onclick="selectSprintItem('${key}')"`, which duplicates the already-wired delegated `[data-sprint-item-key]` click/keydown listeners at `L7595`. Delete the inline attribute rather than inventing a new listener. |
| Vendored libraries (`assets/vendor/*.js`) | REUSE | `VENDOR.md` pins `marked@15.0.12`, `dompurify@3.5.2`, `mermaid@10.9.8`, `svg-pan-zoom@3.6.2` with SHA-256 verification (`TestVendorMetadataChecksums`). Do not patch `mermaid.min.js`. |
| Go static asset tests (`internal/viewer/*_test.go`) | EXTEND | Keep `viewer.ViewerHTML` as `assets/viewer.html` (`security_headers_test.go:88`), back `viewerHTMLContent()` with `CombinedAssetsForTest()` in `CSS → HTML → JS` macro order, and add `assets_modular_csp_test.go` for shell CSP and `<= 500`-LOC asset checks. |
| Playwright E2E harness (`playwright.config.js`, `ci.yml`) | NEW | `playwright.config.js` exists (`testDir: './tests/e2e'`), while `package.json`, `package-lock.json`, and `tests/e2e/` were removed in `d29e9ff9`. Recreate minimal dev-only `@playwright/test` config, specs, `make test-viewer-e2e`, and CI `e2e-viewer` job. |
| Viewer testing rule (`.claude/rules/testing/architecture.md:86-103`) | CONTRADICTS | June 17, 2026 (`d29e9ff9`) prohibited `package.json`/Playwright specs before CI existed. Superseded by `E45` Dec 21–22, 2026 charter and Wave 6 validation criteria (`CLAUDE.md` Rule 7); update to document the two-tier model. |
| `E44` server/service seams (`X-18`) | REUSE | `E44` (PR `#346`, `b7ca682d`) delivered `StartServer`, `WireServicesWithConfig`, decomposed `ViewerService` / `SprintService`, and shared `file_scope_policy.go`. Consume directly with Go + Playwright coverage. |

## Findings

### 1. `internal/viewer/assets/viewer.html` Anatomy (Baseline `b7ca682d`, `8,862` LOC)
- **Lines `1–10`:** `<head>` loading `/assets/vendor/{marked,purify,mermaid,svg-pan-zoom}.min.js`.
- **Lines `11–2207` (`2,197` LOC):** single inline `<style>` block spanning 20 CSS sections (tokens, layout, header, sprint, sidebar, badges, pick-folder, dashboard, charts, entity view, markdown/mermaid, history drawer, toast, scrollbars, utilities, error banner, edit toolbar, loading indicator, tag chips/filters).
- **Lines `2208–2274` (`67` LOC):** HTML shell with **`5` static `style=` attributes** (`#header-pick-folder-btn` at `L2225`; `#spec-modal`, `#spec-modal-inner`, `#spec-modal-close`, `#spec-modal-body` at `L2265–2268`). `injectCSRFToken` (`internal/viewer/server/server.go:177`) inserts `<meta name="shark-csrf-token" content="...">` right before `</head>`.
- **Lines `2275–8860` (`6,586` LOC):** single inline `<script>` block with `298` top-level declarations, ~`38–40` mutable `let` state variables, **`1` inline HTML `onclick=` attribute** (`L7309`: `onclick="selectSprintItem('${key}')"`, already duplicated by delegated listener at `L7595`), **`117` JS lines (`118` attributes)** generating dynamic inline `style=` strings (workflow hex badge colors, progress bar widths, legend dots), and **`11` `.style.` / `setProperty` assignments**.
- **`fetch(` inventory:** `22` `fetch(` call sites total (`6` mutating: `apiPatchViewerEntity` `PATCH`, `apiTransitionViewerEntity` `POST`, `apiCreateViewerNote` `POST`, `apiCreateViewerRelationship` `POST`, `apiDeleteViewerRelationship` `DELETE`, and `saveEdit` `PUT /api/v1/edit/file`; `16` read-only `GET`). Note `vendor_test.go` currently uses only `strings.Count(..., "headers: mutationHeaders(") >= 6` (deferred note `8571`).

### 2. Empirical Headless Chromium CSP Probe (`mermaid@10.9.8`, `dompurify@3.5.2`, `svg-pan-zoom@3.6.2`)
Running the exact vendored bundles from `internal/viewer/assets/vendor/` in headless Chromium against three candidate CSP headers established:
- **`script-src 'self'` (zero `'unsafe-inline'`, zero `'unsafe-eval'`):** `0` script violations, `window.__xss === null`, ES module startup works cleanly.
- **`style-src 'self'`:** **FAILS** — `mermaid.min.js` (`10.9.8`, per `VENDOR.md`) calls `document.createElement("style")` at two internal sites (diagram-scoped `#mmd-<random>` rules + container positioning) with zero nonce config option and injects inline SVG `style=` attributes, emitting 40+ `securitypolicyviolation` errors and blacking out diagram nodes (`fill: rgb(0, 0, 0)`).
- **`style-src-elem 'self'; style-src-attr 'unsafe-inline'`:** **FAILS** — `style-src-elem 'self'` still blocks both un-nonced `createElement("style")` calls (`5` `securitypolicyviolation` console errors, `nodeFill: rgb(0, 0, 0)`).
- **`style-src 'self' 'unsafe-inline'` (paired with `script-src 'self'` and `default-src 'self'; img-src 'self' data: blob:; font-src 'self'; connect-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'`):** **PASSES** — `0` CSP violations, `nodeFill: rgb(236, 236, 255)`, `barWidth: 84px`, `xss: null`.
- **DOMPurify `3.5.2` finding:** `DOMPurify.sanitize('<div><style>body{display:none}</style></div>', { USE_PROFILES: { html: true } })` permits nested `<style>` tags. Adding `FORBID_TAGS: ['style']` strips untrusted Markdown `<style>` tags while leaving Mermaid's post-sanitization `<svg><style>` intact.

### 3. Existing Go Viewer Test Couplings & 4 Migration Landmines (`internal/viewer/*_test.go`)
- `viewer.ViewerHTML` is referenced directly **140 times** across 10 test files (`assets_core_test.go` [456 LOC, 14 `extractJSFunction`], `assets_entity_markdown_test.go` [468 LOC], `assets_filters_collapse_test.go` [452 LOC], `assets_helpers_test.go` [110 LOC], `assets_layout_nav_test.go` [454 LOC], `assets_overview_breadcrumb_test.go` [459 LOC], `assets_regression_tabs_test.go` [455 LOC, 2 `extractJSFunction`], `assets_sidebar_dashboard_test.go` [451 LOC], `assets_storage_test.go` [90 LOC], `vendor_test.go` [121 LOC, 5 `extractJSFunction`]), plus `internal/viewer/server/security_headers_test.go:88` comparing `GET /` response directly to `viewerassets.ViewerHTML`.
- **Four concrete migration landmines to avoid:**
  1. `assets_filters_collapse_test.go:341-348` asserts `strings.Index(content, "sidebar-section-header")` (CSS) `< strings.Index(content, "collapse-all-btn")` (JS) → `CombinedAssetsForTest()` must concatenate in **`CSS → HTML → JS` macro order**.
  2. Seven tests (`assets_core_test.go:202`, `assets_filters_collapse_test.go:20,42`, `assets_layout_nav_test.go:357,389,412,442`) slice functions using `strings.Index(funcBody, "\nfunction ")` → declare module functions at column 0 with trailing `export { ... };` at module bottom and append `\nfunction __eof__() {}\n` in `CombinedAssetsForTest()` (while also extending `extractJSFunction` to accept `export `).
  3. `assets_core_test.go:305-327` (`TestViewerHTMLQuestionTerminalVisibilityBehavior`) runs `buildFlatSectionBodyHtml` via `node -e` with local `let selectedKey = null; let showCompleted = false;` → add `const state = { get selectedKey() { return selectedKey; }, get showCompleted() { return showCompleted; } };` shim.
  4. `assets_filters_collapse_test.go:298` checks `strings.Index(content, "let showCompleted")` → initialize `let showCompleted = ...` (with its terminal-status doc comment) right above `const state = { ..., showCompleted, ... }` in `state.js`.

### 4. Playwright History, Runtime & Rule 7 Conflict
- `git log` confirms `d29e9ff9` (June 17, 2026, PR `#88`) deleted `package.json` (`@playwright/test: ^1.60.0`), `package-lock.json`, and 3 files under `tests/e2e/` while leaving `playwright.config.js` at repo root and adding the no-`package.json`/Playwright section in `.claude/rules/testing/architecture.md:86-103`.
- Host runtime already has Node `v20.20.0`, npm `10.8.2`, Chromium cache under `~/.cache/ms-playwright`, and `@playwright/test@1.60.0` cached locally.
- `.gitignore` already ignores `test-results/` (`L71`), but does **not** yet ignore `node_modules/` or `playwright-report/`.
- `internal/filelength/checker.go` enforces the 500-LOC cap only on `.go` files, so a dedicated Go test must enforce `<= 500` LOC on all embedded `.html`, `.css`, and `.js` assets.

### 5. In-Scope `S005` Deferred Notes on `E45` (`7` Notes)
- `8564` (`NB-19`): duplicated `shark-csrf-token` regex and `StartServer` test harness across `internal/viewer/server/{server_security_test,security_headers_test,server_test}.go`.
- `8566` (`a-01`): `internal/api/viewer/file_scope_test.go` probes `../` inside shared `os.TempDir()` instead of nested `filepath.Join(t.TempDir(), "root")`.
- `8567` (`d-01, e-05`): `TestStartServer_HealthRedactsDatabaseErrors` (`server_security_test.go`) duplicates bootstrap without 2s ready/done select or deferred shutdown.
- `8568` (`e-01`): symlink exclusion test in `file_scope_test.go` lacks a positive-control allowed file.
- `8569` (`e-02`): `file_scope_test.go` lacks `ELOOP` and dangling `ENOENT` symlink tests covering `!os.IsNotExist(err)` in `isSymlinkToDeniedPath`.
- `8571` (`e-04`): `vendor_test.go` uses `>= 6` count floor instead of scanning all non-GET/HEAD `fetch(` calls.
- `8573` (`f-02`): `TestStartServer_HealthRedactsDatabaseErrors` uses `http.Client.Get //nolint:noctx` instead of `http.NewRequestWithContext`.
- *(Out of scope: `8563` & `8565` moved to `I-2026-12-21-01`; `8574` resolved by `TD-289` / note `8587`.)*

## Decisions

1. **Enforce strict `script-src 'self'`, retain scoped `style-src 'self' 'unsafe-inline'` for `mermaid@10.9.8` + runtime data-driven styles, and add `FORBID_TAGS: ['style']` to `DOMPurify.sanitize`.** Rejected: `style-src` nonce (breaks Mermaid under CSP Level 2/3), patching `mermaid.min.js` (breaks `VENDOR.md` SHA-256 verification), monkey-patching `Document.prototype.createElement` (brittle, redundant under `script-src 'self'`).
2. **Use zero-build `//go:embed` (`CSSFS`, `JSFS`) with an acyclic 4-layer ES module DAG (`state.js` exporting `state` + `actions`).** Rejected: Vite/esbuild/webpack bundling (adds Node build step to `go build`) and circular module imports (live-binding `TypeError` risk).
3. **Decompose `E45` into 2 sequential, zero-file-overlap features (`E45-F01` modular SPA + strict CSP + Go tests + 7 `S005` notes; `E45-F02` Playwright E2E + CI `e2e-viewer` + Rule 7 update + `X-18` closure).** Rejected: 3-feature split leaving an unrunnable intermediate `viewer.html` or a test-only filler feature.
4. **Supersede `.claude/rules/testing/architecture.md:86-103` via `CLAUDE.md` Rule 7** with a two-tier model (`make test` remains 100% pure Go; CI `e2e-viewer` / `make test-viewer-e2e` runs Chromium E2E).

## Sources

- `docs/plan/E45-http-api-parity-modular-web-spa-release-modernizat/epic.md`
- `internal/viewer/assets.go`
- `internal/viewer/assets/viewer.html`
- `internal/viewer/assets/vendor/VENDOR.md`
- `internal/viewer/assets/vendor/mermaid.min.js` (`10.9.8`)
- `internal/viewer/assets/vendor/purify.min.js` (`3.5.2`)
- `internal/viewer/server/server.go`
- `internal/viewer/server/security_headers_test.go`
- `internal/viewer/server/server_security_test.go`
- `internal/viewer/server/server_test.go`
- `internal/viewer/assets_helpers_test.go`
- `internal/viewer/vendor_test.go`
- `internal/api/viewer/file_scope_test.go`
- `playwright.config.js`
- `.github/workflows/ci.yml`
- `.claude/rules/testing/architecture.md`
- `docs/brownfield-docs/migration/component-order.md`
- `docs/brownfield-docs/migration/validation-criteria.md`
- `docs/brownfield-docs/migration/test-specifications.md`
- `docs/product/cross-epic-integration-map.md`
- Git commit `d29e9ff936c8eb7913d86937fb73103863ead139`
