---
feature_key: E45-F01
epic_key: E45
title: Modular Embedded Viewer SPA & Strict script-src 'self' CSP — Test Plan
last_updated: 2026-12-23
---

# E45-F01 Test Plan: Modular Embedded Viewer SPA & Strict `script-src 'self'` CSP

## 1. AC Test Matrix

| TC ID | AC / REQ | Technique | Test File & Function | Expected Behavior |
|---|---|---|---|---|
| TC-F01-001 | AC-01 / REQ-F-001 | Static / Embed | `internal/viewer/assets_modular_csp_test.go#TestModularAssets_SizeCapOfflineAndAcyclicImports` | Every file in `viewer.html`, `CSSFS`, and `JSFS` is valid UTF-8 and `<= 500` LOC; `0` CDN or external HTTP(S) script/stylesheet URLs; `cssFilesInMacroOrder` and `jsFilesInMacroOrder` cover 100% of `CSSFS`/`JSFS`; relative `./` import graph resolves completely and has `0` cycles; `VENDOR.md` excluded and checksums match. |
| TC-F01-002 | AC-01 / REQ-F-001 | Static / Security | `internal/viewer/assets_modular_csp_test.go#TestModularAssets_ZeroInlineAndExhaustiveCSRFFetchScan` | `viewer.html` shell (`<= 120` LOC) has `0` `<style`, `0` inline `<script>`, `0` `style=`, `0` `on*=`. All `assets/js/*.js` have `0` inline HTML `on*=` attributes (no `onclick="selectSprintItem`). Exhaustive scan of every `fetch(` call across `assets/js/*.js` proves all non-GET/HEAD requests (`== 6`) attach `headers: mutationHeaders(...)` (Note `8571`). |
| TC-F01-003 | AC-01 / REQ-F-001 | Static / Security | `internal/viewer/vendor_test.go#TestViewerHTMLSanitizationWiring` + `internal/viewer/assets_modular_csp_test.go#TestModularAssets_DOMPurifyForbidsStyleTagsAndAttrs` | `renderMarkdownFromString` passes `FORBID_TAGS: ['style']`, `FORBID_ATTR: ['style']`, and `USE_PROFILES: { html: true }` to `DOMPurify.sanitize` before `renderMermaidIn(mdDiv)`; fails closed when `DOMPurify` is absent; `initMermaid` uses `securityLevel: 'strict'`. |
| TC-F01-004 | AC-01 / REQ-F-001 | Regression + Node harness | Existing `internal/viewer/{assets_core,assets_entity_markdown,assets_filters_collapse,assets_layout_nav,assets_overview_breadcrumb,assets_regression_tabs,assets_sidebar_dashboard,assets_storage,vendor}_test.go` | All 10 existing `internal/viewer/*_test.go` files pass via `CombinedAssetsForTest()` (`CSS → HTML → JS` macro order + `\nfunction __eof__() {}\n`), including `node -e` tests for Question terminal visibility (with `state` getter shim) and feature tasks normalization; every JS module passes `node --input-type=module --check`. |
| TC-F01-005 | AC-02 / REQ-F-002 | HTTP Integration | `internal/viewer/server/security_headers_test.go#TestStartServer_RootSecurityHeaders` & `#TestStartServer_ModularCSSAndJSAssetsServed` & `#TestStartServer_VendorAssetsRejectsDisallowedPaths` | `GET /` returns exact strict `viewerCSP` (`script-src 'self'`, `font-src 'self'`, `form-action 'none'`), `nosniff`, `no-referrer`, `no-store`, and 64-hex CSRF meta tag. Every CSS/JS asset returns `200`, exact MIME type, `nosniff`, and `no-store`. Directory listings, wrong extensions, missing files, `%2e%2e`, and `\` backslashes return `404`/`400`. |
| TC-F01-006 | AC-02 / REQ-F-002 | HTTP Security | `internal/viewer/server/server_security_test.go#TestStartServer_HostAllowlist`, `#TestStartServer_ExactOriginCSRFAndContentType`, `#TestStartServer_HealthRedactsDatabaseErrors` + `internal/viewer/server/server_test.go` | Shared `test_harness_test.go` (`package server_test`) removes duplicate CSRF regex/bootstrap (`8564`), uses bounded `Ready`/shutdown (`8567`), and uses `http.NewRequestWithContext` with `0` `//nolint:noctx` (`8573`). Spoofed `Host` returns `403` on `/`, `/health`, `/assets/css/01-base-layout.css`, `/assets/js/app.js`, `/assets/vendor/marked.min.js`, and `/api/v1/*`. |
| TC-F01-007 | AC-02 / REQ-F-002 | Unit / File-Scope | `internal/api/viewer/file_scope_test.go#TestFileScope_GetFile`, `#TestFileScope_MissingOutsideFolderAndDeniedSymlinks`, `#TestFileScope_FolderFilesSymlinkLoopAndDanglingENOENT` | Nested `filepath.Join(t.TempDir(), "root")` isolates `../` checks (`8566`); positive-control allowed file and intra-root symlink appear while denied/escaping symlinks are omitted (`8568`); mutual symlink cycle (`ELOOP`) fails closed and dangling symlink (`ENOENT`) yields deterministic `200` folder listing alongside positive control (`8569`). |
| TC-F01-008 | AC-03 / REQ-F-003 | Cross-Component (`I-01`) | `internal/viewer/server/modular_spa_integration_test.go#TestModularSPA_I01_EmbeddedAssetGraphStrictCSPAndCSRF` | Live `StartServer` serves `GET /` with strict `viewerCSP` and CSRF meta tag; walking every linked stylesheet, vendor script, and recursively imported `./*.js` module over HTTP returns `200`, exact MIME type, `nosniff`, `Cache-Control: no-store`, and embedded bytes matching `viewer.{CSSFS,JSFS,VendorFS}`. |
| TC-F01-009 | AC-03 / REQ-F-003 | Cross-Component (`X-18`) | `internal/viewer/server/modular_spa_integration_test.go#TestModularSPA_X18_ConsumerMutationsAndScopedFileEdits` | Live `StartServer` + `WireServicesWithConfig` over seeded SQLite DB + temp root serves `/api/v1/viewer/summary`, `/hierarchy`, allowed/denied `/file/*`, CSRF-authenticated `PUT /api/v1/edit/file` (`200` allowed, `403` denied untouched), and `POST /api/v1/viewer/tasks/<KEY>/transition` (`200` with token, `403` without). |
| TC-F01-010 | AC-03, AC-04 / REQ-F-003 | Live Browser Smoke (`O-3`) + Quality Gates (`UAT-04`) | Ephemeral `/var/tmp/e45_f01_smoke.py` (Python Playwright headless Chromium) + repo quality gates | Loads `/`, entity Markdown with XSS + `<div style="position:fixed;...">` + nested `<div><style>` + fenced Mermaid `10.9.8` `<svg>`, and Sprint `[data-sprint-item-key]` click: `0` `pageerror`, `0` `console.error`, `0` `securitypolicyviolation`, `0` failed asset loads, `window.__xss === undefined`, `0` Markdown `<style>`/`[style]` elements. All repo gates pass (`fmt`, `lint`, `lint-sqld`, `lint-bench`, `check-file-length`, `-race`, `make test`, `make test-sqld`, `make test-bench`). |

## 2. Caller-Path Contracts

| TC ID | Production Entrypoint | Lowest Allowed Mock Seam | Forbidden Mocks | Counter-Factual |
|---|---|---|---|---|
| TC-F01-001, TC-F01-002, TC-F01-003, TC-F01-004 | Static embedded assets (`viewer.ViewerHTML`, `viewer.CSSFS`, `viewer.JSFS`, `viewer.VendorFS`) | Justification: static structural/embed/CSP invariants inspect real embedded bytes directly (plus `node -e` for JS helpers) | Copying asset strings into test fixtures | Catches oversized files, CDN links, inline `<script>`/`<style>`/`style=`/`on*=`, import cycles, missing `FORBID_TAGS`/`FORBID_ATTR`, or unauthenticated mutating `fetch(` calls |
| TC-F01-005, TC-F01-006 | `viewerserver.StartServer` over live loopback `net.Listener` | `:memory:` SQLite `*repository.DB` + `t.TempDir()` `ProjectRoot` | Bypassing `WithHostAllowlist` / `buildMux` to invoke `serveFlatAsset` directly | Catches route-registration mismatches, missing CSP/MIME/no-store headers, traversal bypasses, or spoofed `Host` leaks |
| TC-F01-007 | `ViewerHandler.File` / `ViewerHandler.FolderFiles` + real `services.ViewerService` | Stub repositories only (`scopeStub*Repo`); real filesystem under nested `filepath.Join(t.TempDir(), "root")` | Mocking `file_scope_policy.go` or `isSymlinkToDeniedPath` | Catches `/tmp` leakage, false-empty folder-listing regressions, or `ELOOP` fail-open bugs |
| TC-F01-008, TC-F01-009 | `viewerserver.StartServer` + `WireServicesWithConfig` over live loopback `net.Listener` | Real `:memory:` / temp-file SQLite DB with seeded rows + temp `ProjectRoot` | Mocking `ViewerService`, `EditService`, or `WithAPISecurity` | Catches broken module import URLs, CSRF token mismatches, or `X-18` service wiring drift |
| TC-F01-010 | Compiled `shark web` / `cmd/server` binary in headless Chromium | Ephemeral `/var/tmp` project root + scratch SQLite DB | Stubbing browser fetch responses or disabling CSP | Catches real ES module export/init errors, Mermaid `10.9.8` CSP regressions, or `FORBID_ATTR` breakages |

## 3. Integration Scenarios

- **`I-01` (`E45-F01` → `E45-F02`):** `modular_spa_integration_test.go#TestModularSPA_I01_EmbeddedAssetGraphStrictCSPAndCSRF` proves the producer contract over HTTP; `E45-F02` consumes it in Playwright Chromium E2E.
- **`X-18` (`E44` → `E45`):** `modular_spa_integration_test.go#TestModularSPA_X18_ConsumerMutationsAndScopedFileEdits` verifies `E45-F01`'s consumption of `E44-F01`/`E44-F02` seams.

## 4. Test Infrastructure

- Reuse `internal/viewer/assets_helpers_test.go`, `internal/viewer/server/test_harness_test.go` (shared across `security_headers_test.go`, `server_security_test.go`, `server_test.go`, `modular_spa_integration_test.go`), `internal/db.InitDB(":memory:")`, and installed Python `playwright.sync_api` for the ephemeral `O-3` smoke check.
- Zero Node/npm packages added to the repository in `E45-F01` (`node` CLI used only for existing `assets_*_test.go` harnesses and `node --input-type=module --check`).

## 5. Cross-feature contract tests (I-##)

- **`I-01` (`live`, producer: `E45-F01`, consumer: `E45-F02`):** `internal/viewer/server/modular_spa_integration_test.go#TestModularSPA_I01_EmbeddedAssetGraphStrictCSPAndCSRF` — shape source: `architecture.md §3.1 Embedded Modular SPA Asset Routes, Strict CSP Header, and DOM/CSRF Contract`.

## 6. Cross-epic integration tests (X-##)

- **`X-18` (`contract-only`, `assigned`, producer: `E44-F01`/`E44-F02` `completed`, consumer activation owners: `E45-F01` and `E45-F02`, closure key: `X-18-E45-viewer-spa-consumer-coverage`):** `internal/viewer/server/modular_spa_integration_test.go#TestModularSPA_X18_ConsumerMutationsAndScopedFileEdits` (F01 consumer integration proof; `tests/contracts/e45_x18_consumer_test.go` and map flip to `covered` owned by `E45-F02`).
