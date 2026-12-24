---
research_schema: 2
rigor: standard
categories:
  - frontend
  - backend
  - api
  - documentation
related_work: true
---

# E45-F01 Research Report: Modular Embedded Viewer SPA & Strict `script-src 'self'` CSP

## Scope

Survey `internal/viewer/assets.go`, `internal/viewer/assets/viewer.html` (`8,862` lines), all `10` `internal/viewer/*_test.go` files, `internal/viewer/server/server.go`, `internal/viewer/server/{security_headers_test,server_security_test,server_test}.go`, and `internal/api/viewer/file_scope_test.go` + `internal/services/viewer_file_scope.go` to prepare the zero-build embedded modular SPA decomposition, strict `script-src 'self'` CSP hardening, `DOMPurify` `<style>`/`style=` defense, and closure of all `7` in-scope `S005` deferred notes (`8564`, `8566`–`8569`, `8571`, `8573`).

**Live counterpart statuses verified in Shark:** `E44=completed`, `E44-F01=completed`, `E44-F02=completed`, `E45=active`, `E45-F01=draft` (advancing to `research`), `E45-F02=draft`.

**Shared vocabulary:**
- **`viewerCSP`:** `default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self'; connect-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'`.
- **`CSSFS` / `JSFS` / `VendorFS`:** `embed.FS` globals in `internal/viewer/assets.go` embedding `assets/css/*.css`, `assets/js/*.js`, and `assets/vendor/*.js` (`VENDOR.md` excluded).
- **`serveFlatAsset`:** Hardened single-segment static asset handler in `internal/viewer/server/server.go` setting `X-Content-Type-Options: nosniff`, `Cache-Control: no-store`, and explicit `Content-Type` behind `WithHostAllowlist`.
- **`CombinedAssetsForTest()`:** Test helper in `internal/viewer/assets_helpers_test.go` concatenating `CSS → HTML → JS` in macro order plus `\nfunction __eof__() {}\n` sentinel so all 10 existing `internal/viewer/*_test.go` files pass unchanged in behavior.
- **`actions` callback registry:** Exported mutable object in `internal/viewer/assets/js/state.js` populated once in `app.js` to keep the 23-module ES import graph strictly acyclic.

## Research checklist

- [x] `scope_vocabulary` — Evidence: `docs/plan/E45-http-api-parity-modular-web-spa-release-modernizat/{epic,architecture,uat-plan,E45-interaction-map,E45-cross-epic-map}.md`; `docs/plan/E45-http-api-parity-modular-web-spa-release-modernizat/E45-F01-modular-embedded-viewer-spa-strict-script-src-self/feature.md`
- [x] `affected_implementation_or_contract` — Evidence: `internal/viewer/assets.go:1-13`; `internal/viewer/assets/viewer.html:1-8862`; `internal/viewer/server/server.go:48-51,211-247`; `internal/services/viewer_file_scope.go:129-143`
- [x] `related_work` — Evidence: `internal/viewer/{assets_helpers,assets_core,assets_entity_markdown,assets_filters_collapse,assets_layout_nav,assets_overview_breadcrumb,assets_regression_tabs,assets_sidebar_dashboard,assets_storage,vendor}_test.go`; `internal/viewer/server/{security_headers_test,server_security_test,server_test}.go`; `internal/api/viewer/file_scope_test.go`
- [x] `pattern_contract` — Evidence: `internal/viewer/assets/viewer.html:2225,2265-2268` (5 static shell `style=` attributes); `viewer.html:5828-5873` (`renderMarkdownFromString`); `viewer.html:7309` (duplicate `onclick="selectSprintItem(...)"`); `viewer.html:2788,2822,2856,2893,2930,5951` (6 mutating `fetch(` calls)
- [x] `dependency_impact` — Evidence: `grep` for `viewer.ViewerHTML` and `extractJSFunction` across `internal/viewer/*_test.go`; `grep` for `exec.Command`/`\nfunction ` slicing; `marked@15.0.12` GFM table alignment check emitting `align="center"`/`align="right"` rather than `style=`
- [x] `cross_boundary_risks` — Evidence: `mermaid@10.9.8` runtime `document.createElement("style")` requiring `style-src 'self' 'unsafe-inline'`; `assets_core_test.go:260,288-327` (`hierarchyData.questions`, `TERMINAL_STATUSES`..`/** Prefix for synthetic folder keys`, `node -e` state shim); `assets_entity_markdown_test.go:239,244` (`appState === 'entity_view' || appState === 'doc_view'`); `assets_filters_collapse_test.go:298` (`let showCompleted` doc comment); `assets_storage_test.go:32,88` (IIFE localStorage read); `docs/brownfield-docs/migration/component-order.md:45`
- [x] `alternatives` — Evidence: zero-build `//go:embed` + native ES modules vs bundler (zero Node needed for `go build`); `FORBID_TAGS: ['style'], FORBID_ATTR: ['style']` vs `FORBID_TAGS` alone (`O-2` closes `<div style="position:fixed;...">` UI-redressing without affecting Mermaid SVG rendered after sanitization); live Chromium smoke check (`O-3`) via ephemeral Python Playwright rather than committing Node files in `F01`

## Capability map

| Capability | Decision | Brownfield evidence and conclusion |
|---|---|---|
| `internal/viewer/assets.go` | EXTEND | Add `CSSFS` (`assets/css/*.css`) and `JSFS` (`assets/js/*.js`) alongside unchanged `ViewerHTML` and `VendorFS` (`VENDOR.md` excluded). |
| `internal/viewer/assets/viewer.html` (`8,862` LOC) | SPLIT | Shrink to `~80`-LOC shell linking `6` CSS + `4` vendor classic scripts + `<script type="module" src="/assets/js/app.js">`; remove all `<style>`, inline `<script>`, 5 static shell `style=` attributes (`L2225, L2265-2268`), and `L7309` `onclick`. |
| `internal/viewer/assets/css/*.css` | NEW | `6` stylesheets (`01-base-layout.css`..`06-markdown-history.css`), each `<= 500` LOC, including exact CSS replacements for the 5 removed shell `style=` attributes (`#header-pick-folder-btn`, `#spec-modal*`). |
| `internal/viewer/assets/js/*.js` | NEW | `23` native ES modules in an acyclic 4-layer DAG (`state.js` exporting `state` + `actions`), each `<= 500` LOC; column-0 `function`/`async function` declarations with trailing `export { ... };`; `document.readyState === 'loading'` guard in `app.js`. |
| `DOMPurify` hardening (`O-2`) | MODIFY | `renderMarkdownFromString` (`viewer.html:5853`) sets `sanitizeOpts = { FORBID_TAGS: ['style'], FORBID_ATTR: ['style'], USE_PROFILES: { html: true } }` before `renderMermaidIn(mdDiv)`. Verified `marked@15.0.12` emits `align="..."`, not `style="..."`, on GFM tables. |
| `internal/viewer/server/server.go` | MODIFY | Generalize `serveVendorJS` → `serveFlatAsset` for `/assets/css/{file}`, `/assets/js/{file}`, and `/assets/vendor/{file}` (`nosniff`, `Cache-Control: no-store`, exact ext, reject `/` and `\`); tighten `viewerCSP` to drop `'unsafe-inline'` from `script-src` and add `font-src 'self'; form-action 'none'`. |
| `internal/viewer/*_test.go` + `assets_modular_csp_test.go` | MODIFY / NEW | Keep 9 existing `assets_*_test.go` / `vendor_test.go` files `<= 475` LOC via `CombinedAssetsForTest()`; put `<= 500`-LOC cap, shell CSP, zero-`on*=`, acyclic import graph, and Note `8571` exhaustive non-GET/HEAD `fetch` CSRF scan in new `assets_modular_csp_test.go`. |
| `S005` server & file-scope notes (`8564`, `8566`–`8569`, `8573`) | MODIFY / NEW | Extract `server_defaults_internal_test.go` (`package server`) and `test_harness_test.go` (`package server_test`) so `security_headers_test.go`, `server_security_test.go`, and `server_test.go` share one CSRF regex, one server bootstrap, and `http.NewRequestWithContext` (`0` `//nolint:noctx`). Update `file_scope_test.go` for nested temp root, positive control, `ELOOP`, and dangling `ENOENT` symlink tests. |
| `I-01`/`X-18` HTTP integration suite + `O-3` browser smoke | NEW | Add `internal/viewer/server/modular_spa_integration_test.go` verifying recursive HTTP loading of the full asset DAG, strict CSP/CSRF, `X-18` viewer mutations, and scoped file edits; run ephemeral Python Playwright headless Chromium smoke check against a `/var/tmp` scratch DB. |

## Findings

1. **Exact `viewer.html` shell & JS extraction facts:**
   - Shell static `style=` attributes exist at `L2225` (`#header-pick-folder-btn`) and `L2265–2268` (`#spec-modal`, `#spec-modal-inner`, `#spec-modal-close`, `#spec-modal-body`).
   - Only `1` inline HTML event handler exists in the entire 8,862-line file: `L7309` (`onclick="selectSprintItem('${key}')"`), already handled by delegated `[data-sprint-item-key]` click/keydown listeners at `L7595–7605`.
   - Exactly `6` mutating `fetch(` calls exist: `L2788` (`apiPatchViewerEntity`), `L2822` (`apiTransitionViewerEntity`), `L2856` (`apiCreateViewerNote`), `L2893` (`apiCreateViewerRelationship`), `L2930` (`apiDeleteViewerRelationship`), and `L5951` (`saveEdit`). Every other `fetch(` call (`16` read calls) is a `GET`.
   - All 4 mutation-form submit handlers (`L5313–5350`) call `e.preventDefault()`, so `form-action 'none'` breaks nothing.
2. **Existing Go test invariants (`internal/viewer/*_test.go`):**
   - `assets_core_test.go:260` checks exact substring `['question',    hierarchyData.questions]` inside `findEntityByKey`.
   - `assets_core_test.go:288-327` slices from `const TERMINAL_STATUSES` to `/** Prefix for synthetic folder keys` and runs `buildFlatSectionBodyHtml` via `node -e` with `let selectedKey = null;` and `let showCompleted = false/true;` — adding a `state` getter shim keeps the behavioral test intact.
   - `assets_entity_markdown_test.go:239,244` asserts `"appState === 'entity_view' || appState === 'doc_view'"` and `"appState = 'dashboard'"` — destructuring `const { appState, entityViewTab, editMode } = state;` in the `Escape` handler keeps both substrings valid while mutating `state.appState = 'dashboard'`.
   - `assets_filters_collapse_test.go:298` and `assets_storage_test.go:32,88` require `let showCompleted` initialized by an IIFE wrapping `localStorage.getItem('shark.viewer.showAllItems')` in `try/catch` with a preceding terminal-status comment.
   - `assets_core_test.go:202`, `assets_filters_collapse_test.go:20,42`, and `assets_layout_nav_test.go:357,389,412,442` slice bodies up to `\nfunction ` — appending `\nfunction __eof__() {}\n` at the end of `CombinedAssetsForTest()` ensures the last function in `jsFilesInMacroOrder` terminates cleanly.
   - `assets_core_test.go:383` asserts `"=== API CLIENT ==="`.
   - `vendor_test.go:41` asserts `"USE_PROFILES: { html: true }"` inside `renderMarkdownFromString`.
3. **Existing server & file-scope test structure:**
   - `security_headers_test.go` (`142` LOC, `package server_test`), `server_test.go` (`358` LOC, `package server_test`), and `server_security_test.go` (`262` LOC, `package server`) duplicate `shark-csrf-token` regex, `StartServer` bootstrap, and `client.Get` / `http.Get` (`//nolint:noctx`). Moving internal-only `TestServerSecurityDefaults` to `server_defaults_internal_test.go` (`package server`) unifies all three HTTP test files under `package server_test` with shared `test_harness_test.go`.
   - `internal/api/viewer/file_scope_test.go` (`284` LOC) puts `root := t.TempDir()` directly at `/tmp/...`, omits a positive-control allowed file in `TestFileScope_MissingOutsideFolderAndDeniedSymlinks`, and does not test `ELOOP` / dangling `ENOENT` branches of `isSymlinkToDeniedPath` (`internal/services/viewer_file_scope.go:129-143`).
4. **No DB/schema impact:** `E45-F01` performs zero changes to `internal/db/`, `internal/repository/`, or `internal/services/`.

## Decisions

1. **Zero-build `//go:embed` + native ES modules (`CSSFS`/`JSFS`)** so `go build` and `make test` stay 100% pure-Go with zero Node/npm files committed in `E45-F01`.
2. **Strict `script-src 'self'` CSP with scoped `style-src 'self' 'unsafe-inline'` for `mermaid@10.9.8`** and `DOMPurify` `{ FORBID_TAGS: ['style'], FORBID_ATTR: ['style'], USE_PROFILES: { html: true } }` (`O-2`; `marked@15.0.12` emits `align="..."` on tables and Mermaid runs post-sanitization).
3. **Preserve all 10 existing `internal/viewer/*_test.go` files via `CombinedAssetsForTest()`** (`CSS → HTML → JS` macro order + `\nfunction __eof__() {}\n`, column-0 declarations with trailing `export { ... };`, `state` shim in `assets_core_test.go`) and place new CSP/size/cycle/Note-`8571` tests in `internal/viewer/assets_modular_csp_test.go`.
4. **Split `TestServerSecurityDefaults` into `server_defaults_internal_test.go` (`package server`)** so all HTTP server tests share `test_harness_test.go` (`package server_test`) with `http.NewRequestWithContext` (`0` `//nolint:noctx`), closing Notes `8564`, `8567`, and `8573`.
5. **Run an ephemeral Python Playwright headless Chromium smoke check (`O-3`)** against a `/var/tmp` scratch DB before `code_review` to catch any real ESM import/init/CSP/Mermaid runtime error in `E45-F01`.

## Sources

- `docs/plan/E45-http-api-parity-modular-web-spa-release-modernizat/epic.md`
- `docs/plan/E45-http-api-parity-modular-web-spa-release-modernizat/architecture.md`
- `docs/plan/E45-http-api-parity-modular-web-spa-release-modernizat/uat-plan.md`
- `docs/review/E45-http-api-parity-modular-web-spa-release-modernizat/E45-feature-review.md`
- `internal/viewer/assets.go`
- `internal/viewer/assets/viewer.html`
- `internal/viewer/assets/vendor/VENDOR.md`
- `internal/viewer/server/server.go`
- `internal/viewer/server/{security_headers_test,server_security_test,server_test}.go`
- `internal/api/viewer/file_scope_test.go`
- `internal/services/viewer_file_scope.go`
- `docs/brownfield-docs/migration/component-order.md`
