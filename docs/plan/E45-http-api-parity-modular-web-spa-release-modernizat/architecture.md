---
epic_key: E45
title: Viewer SPA Modularization & Strict CSP — Architecture
last_updated: 2026-12-23
---

# E45 Architecture: Viewer SPA Modularization & Strict CSP

## 1. Component Overview: What Changes and What Stays

`E45` splits Shark's last >1,000-LOC monolith (`internal/viewer/assets/viewer.html`, `8,862` lines) into an embedded, zero-build, offline SPA (`viewer.html` shell + `6` CSS stylesheets + `23` acyclic ES modules, each `<= 500` LOC), removes `'unsafe-inline'` from `script-src` (`script-src 'self'`), hardens `DOMPurify` against nested `<style>` tags, closes all 7 in-scope `S005` deferred notes, adds a CI-gated Playwright Chromium E2E suite, updates `.claude/rules/testing/architecture.md` per `CLAUDE.md` Rule 7, and closes `X-18` (`E44 → E45`).

```mermaid
flowchart TB
    Browser["Chromium / Browser"] -->|"GET /"| Server["internal/viewer/server/server.go (StartServer + viewerCSP)"]
    Browser -->|"GET /assets/css/*.css"| Static["serveFlatAsset (nosniff, no-store, single-segment allowlist)"]
    Browser -->|"GET /assets/js/*.js"| Static
    Browser -->|"GET /assets/vendor/*.js"| Static
    Server --> Embed["internal/viewer/assets.go (ViewerHTML, CSSFS, JSFS, VendorFS)"]
    Static --> Embed
    Browser -->|"POST/PATCH/PUT/DELETE + X-Shark-Token"| API["/api/v1/* (E44 X-18: WireServicesWithConfig, ViewerService, SprintService, file_scope_policy.go)"]
    CI["GitHub Actions ci.yml (e2e-viewer)"] --> PW["tests/e2e/*.spec.js (Playwright Chromium, scratch SQLite DB)"]
    PW --> Server
```

| Component | Status | Summary of Change |
|---|---|---|
| `internal/viewer/assets.go` | Changed | Keep `ViewerHTML` and `VendorFS` unchanged; add `CSSFS` (`//go:embed assets/css/*.css`) and `JSFS` (`//go:embed assets/js/*.js`). |
| `internal/viewer/assets/viewer.html` | Changed | Shrink `8,862` LOC → `~80`-LOC HTML shell with `0` `<style>`, `0` inline `<script>`, `0` static `style=`, and `0` `on*=` attributes; link `6` CSS files, `4` vendored scripts, and `<script type="module" src="/assets/js/app.js">`. |
| `internal/viewer/assets/css/*.css` | Added | `6` embedded stylesheets (`01-base-layout.css`..`06-markdown-history.css`), each `<= 500` LOC (incl. rules replacing the `5` removed static shell `style=` attributes). |
| `internal/viewer/assets/js/*.js` | Added | `23` embedded ES modules across an acyclic 4-layer DAG (`state.js` exporting mutable `state` + `actions` callback registry), each `<= 500` LOC; removes duplicate `onclick="selectSprintItem(...)"` (`L7309`); adds `FORBID_TAGS: ['style']` to `DOMPurify.sanitize`. |
| `internal/viewer/server/server.go` | Changed | Generalize `serveVendorJS` → `serveFlatAsset`; mount `/assets/css/{file}`, `/assets/js/{file}`, `/assets/vendor/{file}`; tighten `viewerCSP` to drop `'unsafe-inline'` from `script-src` and add `font-src 'self'; form-action 'none'`. |
| `internal/viewer/*_test.go`, `internal/viewer/assets_modular_csp_test.go` | Changed / Added | Back `viewerHTMLContent()` with `CombinedAssetsForTest()` (`CSS → HTML → JS` macro order + `\nfunction __eof__() {}\n`); extend `extractJSFunction` for `export `; add `state` shim in `assets_core_test.go`; replace `>= 6` count floor with exhaustive non-GET/HEAD `fetch(` scan (note `8571`); enforce `<= 500` LOC + shell CSP invariants in `assets_modular_csp_test.go`. |
| `internal/viewer/server/*_test.go`, `internal/api/viewer/file_scope_test.go` | Changed | Update `expectedCSP` + extend `TestStartServer_HostAllowlist` to `/assets/css/*` & `/assets/js/*`; close `S005` notes `8564`, `8566`, `8567`, `8568`, `8569`, and `8573`. |
| `package.json`, `package-lock.json`, `playwright.config.js`, `tests/e2e/**`, `.gitignore`, `Makefile`, `.github/workflows/ci.yml` | Added / Changed | Minimal dev-only `@playwright/test` setup (`node_modules/`, `playwright-report/` ignored), `make test-viewer-e2e`, Chromium specs (`<= 500` LOC each) on scratch SQLite DB, and `e2e-viewer` job required by `ci-success`. |
| `.claude/rules/testing/architecture.md` | Changed | Supersede June 2026 `## Viewer HTML Testing` prohibition per `CLAUDE.md` Rule 7, documenting the two-tier Go + Playwright model. |
| `tests/contracts/e45_x18_consumer_test.go` | Added | Go consumer contract test verifying `E44` `X-18` seams (`StartServer`, `WireServicesWithConfig`, `ViewerService`, `SprintService`, `file_scope_policy.go`) with modular assets and strict `viewerCSP`. |
| `internal/viewer/assets/vendor/*.js`, `internal/db/`, `internal/services/` | Unchanged | Vendored libraries (`marked@15.0.12`, `dompurify@3.5.2`, `mermaid@10.9.8`, `svg-pan-zoom@3.6.2`), Schema `v37`, and `E44` services consumed as-is. |

## 2. Key Technical Decisions (ADRs)

**ADR-001 — Strict `script-src 'self'` CSP, Scoped `style-src 'self' 'unsafe-inline'` for `mermaid@10.9.8`, and `DOMPurify` `FORBID_TAGS: ['style']`**
- **Status:** Accepted.
- **Context:** `viewerCSP` (`internal/viewer/server/server.go:50`) currently allows `'unsafe-inline'` in both `script-src` and `style-src`. Empirical headless Chromium testing against vendored `internal/viewer/assets/vendor/mermaid.min.js` (`10.9.8`, pinned in `VENDOR.md`) proved `mermaid@10.9.8` calls `document.createElement("style")` twice (`#mmd-<random>` diagram styles and container positioning) with no CSP nonce option and generates SVG inline `style=` attributes. Under `style-src 'self'` or `style-src-elem 'self'`, Chromium fires 40+ `securitypolicyviolation` errors and blacks out Mermaid diagram nodes (`fill: rgb(0, 0, 0)`). Under CSP Level 2/3, adding `'nonce-...'` to `style-src` disables `'unsafe-inline'` and still breaks Mermaid; patching `mermaid.min.js` violates `VENDOR.md` SHA-256 verification (`TestVendorMetadataChecksums`); monkey-patching `Document.prototype.createElement` is brittle and redundant once `script-src 'self'` prevents unauthorized JS execution. Additionally, `purify.min.js` (`3.5.2`) with `USE_PROFILES: { html: true }` allows nested `<div><style>...</style></div>` in untrusted Markdown.
- **Decision:** Enforce exact header:
  ```text
  default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self'; connect-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'
  ```
  Eliminate 100% of inline `<script>`, inline `<style>`, and static `style=` attributes from `viewer.html`, and 100% of `on*=` attributes from `viewer.html` and `/assets/js/*.js` (deleting `L7309` `onclick="selectSprintItem('${key}')"`, already duplicated by `L7595`). Retain `style-src 'self' 'unsafe-inline'` strictly for vendored `mermaid@10.9.8`, `svg-pan-zoom@3.6.2`, and `117` JS lines of runtime data-driven styles (workflow hex badge colors, progress bar widths), while egress directives block external CSS exfiltration. Harden `renderMarkdownFromString` to `{ FORBID_TAGS: ['style'], FORBID_ATTR: ['style'], USE_PROFILES: { html: true } }` (verified that `marked@15.0.12` emits `align="..."` rather than `style="..."` on GFM tables, and `renderMermaidIn(mdDiv)` runs after `DOMPurify.sanitize`).
- **Rationale:** Delivers 100% of `E45`'s script-XSS security goal with zero console errors, intact Mermaid rendering, and intact `VENDOR.md` SHA-256 verification.

**ADR-002 — Zero-Build `//go:embed` Assets, `serveFlatAsset` Hardening, and Acyclic 4-Layer ES Module DAG**
- **Status:** Accepted.
- **Context:** Shark ships as a single self-contained offline Go binary. Splitting `6,586` lines of JS into ES modules with naive cross-imports causes circular imports and read-only live-binding `TypeError`s on shared mutable state.
- **Decision:** Keep `ViewerHTML` and `VendorFS` intact; add `CSSFS` (`//go:embed assets/css/*.css`) and `JSFS` (`//go:embed assets/js/*.js`). Mount `GET /assets/css/{file}`, `GET /assets/js/{file}`, and `GET /assets/vendor/{file}` through one `serveFlatAsset(w, r, subFS, name, ext, contentType)` helper enforcing exact extension match, rejecting empty names / `/` / `\` / missing files / directories with `404`, and setting `X-Content-Type-Options: nosniff`, `Cache-Control: no-store`, and explicit `Content-Type` behind `WithHostAllowlist`. Split CSS into `6` files (`<= 500` LOC) and JS into `23` native ES modules (`<= 500` LOC) in a strictly acyclic 4-layer DAG anchored by `state.js` exporting mutable `state` and an `actions` callback registry populated once at startup by `app.js` (with a `document.readyState === 'loading'` guard for deferred module scripts).
- **Rationale:** Zero Node/bundler requirement for `go build`, zero import cycles, zero stale cached modules across rebuilds, and strict `<= 500` LOC modularity.

**ADR-003 — Go Asset Test Continuity & 7-Note `S005` Hardening Closure**
- **Status:** Accepted.
- **Context:** Ten `internal/viewer/*_test.go` files hold 140 `viewer.ViewerHTML` refs and 21 `extractJSFunction` calls, including positional ordering checks, `\nfunction ` body slicing, a `node -e` harness, and `let showCompleted` ordering. Seven `S005` deferred notes (`8564`, `8566`–`8569`, `8571`, `8573`) touch viewer/server/file-scope tests.
- **Decision:** Keep `viewer.ViewerHTML` as `assets/viewer.html` (`security_headers_test.go:88`). Back `viewerHTMLContent()` with `CombinedAssetsForTest()` concatenating `CSS → HTML → JS` plus `\nfunction __eof__() {}\n`. Use column-0 `function` / `async function` declarations with trailing `export { ... };` at module bottom (and extend `extractJSFunction` to accept `export `). Keep `let showCompleted = ...` above `const state = ...` in `state.js`, add the `state` getter shim to `assets_core_test.go`'s `node -e` snippet, and place new CSP/size-cap/exhaustive-CSRF tests in `internal/viewer/assets_modular_csp_test.go` (`<= 500` LOC). Close all 7 `S005` notes in `E45-F01` (exact mapping in `§3.1`).
- **Rationale:** Preserves every existing Go regression guard without churning 451–468 LOC test files over the 500-LOC limit.

**ADR-004 — Two-Tier Viewer Testing Architecture & `CLAUDE.md` Rule 7 Supersession**
- **Status:** Accepted.
- **Context:** `.claude/rules/testing/architecture.md:86-103` (June 17, 2026, `d29e9ff9`) prohibits `package.json`/Playwright specs, directly contradicting `E45/epic.md` (Dec 21–22, 2026) and Wave 6 validation criteria.
- **Decision:** Per `CLAUDE.md` Rule 7, supersede lines `86–103` in `E45-F02` with a two-tier model: Tier 1 pure-Go `make test` (`0` Node dependency for `go build` / `make test`) + Tier 2 `make test-viewer-e2e` / CI `e2e-viewer` job (`@playwright/test` devDependency only, `tests/e2e/*.spec.js` `<= 500` LOC each against an ephemeral loopback viewer on a scratch SQLite DB).
- **Rationale:** Reconciles the documented rule conflict directly while keeping Go development fast and self-contained.

## 3. Subsystem & Contract Specifications

### 3.1 Embedded Modular SPA Asset Routes, Strict CSP Header, and DOM/CSRF Contract

- **HTTP static & SPA routes (`internal/viewer/server/server.go`):**
  - `GET /{$}`: serves `injectCSRFToken(viewerassets.ViewerHTML, sessionToken)` with `Content-Type: text/html; charset=utf-8`, `Content-Security-Policy: <viewerCSP>`, `X-Content-Type-Options: nosniff`, `Referrer-Policy: no-referrer`, `Cache-Control: no-store`.
  - `GET /assets/css/{file}`: `serveFlatAsset(..., cssSub, file, ".css", "text/css; charset=utf-8")`.
  - `GET /assets/js/{file}`: `serveFlatAsset(..., jsSub, file, ".js", "text/javascript; charset=utf-8")`.
  - `GET /assets/vendor/{file}`: `serveFlatAsset(..., vendorSub, file, ".js", "text/javascript; charset=utf-8")`.
  - `serveFlatAsset` rejects `name == ""`, `!strings.HasSuffix(name, ext)`, `strings.ContainsAny(name, `/\`)`, `fs.Stat` errors, or `info.IsDir()` with `http.NotFound`; sets `X-Content-Type-Options: nosniff`, `Cache-Control: no-store`, and `Content-Type`. All routes sit behind `WithHostAllowlist`.
- **Target `viewerCSP`:**
  ```text
  default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self'; connect-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'
  ```
- **DOM/CSRF & sanitization contracts:**
  - `<meta name="shark-csrf-token" content="<64-hex>">` injected before `</head>` in `viewer.html`.
  - All 6 mutating `fetch(` calls (`PATCH`, `POST` x3, `DELETE`, `PUT /api/v1/edit/file`) attach `headers: mutationHeaders(...)` sending `X-Shark-Token`.
  - `renderMarkdownFromString` sanitizes with `{ FORBID_TAGS: ['style'], FORBID_ATTR: ['style'], USE_PROFILES: { html: true } }` before invoking `renderMermaidIn(mdDiv)`.
  - `viewer.html` shell contains `0` `<style>`, `0` inline `<script>`, `0` static `style=`, and `0` `on*=` attributes; `/assets/js/*.js` contain `0` `on*=` attributes (`selectSprintItem` runs solely via the delegated `[data-sprint-item-key]` listeners).
- **Embedded asset inventory (every non-vendor file `<= 500` LOC):**
  - **HTML (`assets/viewer.html`, ~80 LOC):** 3-panel shell, modal skeleton, `<link>` tags, 4 classic vendor `<script>` tags, `<script type="module" src="/assets/js/app.js">`.
  - **CSS (`assets/css/`, 6 files):** `01-base-layout.css`, `02-sprint.css`, `03-sidebar-badges.css`, `04-dashboard-charts.css`, `05-entity-overview.css`, `06-markdown-history.css`.
  - **JS (`assets/js/`, 23 modules, acyclic 4-layer DAG):**
    - Layer 0: `utils.js`, `state.js` (`state` + `actions` + `let showCompleted` + localStorage/UI feedback helpers).
    - Layer 1: `api-core.js` (`// === API CLIENT ===`, CSRF helpers, read/hydrate), `api-mutations.js`.
    - Layer 2/3: `loader.js`, `dashboard-core.js`, `dashboard-charts.js`, `entity-properties.js`, `entity-mutation-forms.js`, `entity-mutation-actions.js`, `markdown-mermaid.js`, `markdown-edit.js`, `overview-data.js`, `overview-pane.js`, `sprint-data.js`, `sprint-plan-report.js`, `sprint-overview.js`, `sprint-mode.js`, `entity-view.js`, `doc-folder-views.js`, `sidebar-nodes.js`, `sidebar.js`.
    - Layer 4: `app.js` (populates `actions`, wires global listeners with `document.readyState === 'loading'` guard, starts initial load).
- **7-row `S005` deferred note traceability (`E45-F01`):**

| Note ID | Ref | Target File(s) | Required Fix |
|---|---|---|---|
| `8564` | `NB-19` | `internal/viewer/server/{server_security_test,security_headers_test,server_test}.go` | Deduplicate `shark-csrf-token` regex and `StartServer` test harness into one shared helper file. |
| `8566` | `a-01` | `internal/api/viewer/file_scope_test.go` | Nest `root` under `filepath.Join(t.TempDir(), "root")` for `../` escape tests. |
| `8567` | `d-01, e-05` | `internal/viewer/server/server_security_test.go` | Reuse shared server bootstrap helper with bounded `Ready`/shutdown in `TestStartServer_HealthRedactsDatabaseErrors`. |
| `8568` | `e-01` | `internal/api/viewer/file_scope_test.go` | Add a positive-control allowed file in `TestFileScope_MissingOutsideFolderAndDeniedSymlinks`. |
| `8569` | `e-02` | `internal/api/viewer/file_scope_test.go` | Add `ELOOP` and dangling `ENOENT` symlink tests covering `!os.IsNotExist(err)` in `isSymlinkToDeniedPath`. |
| `8571` | `e-04` | `internal/viewer/vendor_test.go` (or `assets_modular_csp_test.go`) | Replace `>= 6` count floor with exhaustive scan of all non-GET/HEAD `fetch(` calls across `assets/js/*.js` requiring `mutationHeaders(`. |
| `8573` | `f-02` | `internal/viewer/server/server_security_test.go` | Replace `http.Client.Get //nolint:noctx` with `http.NewRequestWithContext` (and eliminate undocumented `//nolint:noctx` in shared helper). |

### 3.2 Playwright E2E Harness, CI Gate, Testing Rule Supersession, and `X-18` Consumer Closure

- **Node/Playwright setup (`E45-F02`):** Root `package.json` + `package-lock.json` pinning `@playwright/test` (`devDependencies` only); `.gitignore` adds `node_modules/` and `playwright-report/` (`test-results/` already ignored); `Makefile` adds `test-viewer-e2e`.
- **Ephemeral test server fixture:** Specs under `tests/e2e/*.spec.js` (`<= 500` LOC each) run against an ephemeral loopback viewer binary launched over a temp project root + scratch SQLite DB (never `shark-tasks.db` or `.sharkconfig.json`).
- **Required browser assertions:** `0` `securitypolicyviolation`, `0` `pageerror`, `0` `console.error`, and `0` off-origin requests across:
  1. Markdown XSS payloads (`<script>`, `<img onerror>`, `<svg onload>`, `javascript:` link, nested `<div><style>`) executing zero JS (`window.__xss === undefined`) + fenced Mermaid `10.9.8` rendering `<svg>` cleanly.
  2. CSRF-authenticated allowed `.md` edit saving to disk + reload persistence, and `403` denylist rejection (`.sharkconfig.json`, `.env`, `.go`, `../escape.md`) leaving disk untouched.
  3. Delegated click/keyboard navigation (incl. `selectSprintItem`) and CSRF-authenticated workflow status transition updating badge, history, and SQLite state atomically.
- **CI integration (`.github/workflows/ci.yml`):** Add `e2e-viewer` job (`ubuntu-latest`, Go + Node + `npm ci` + `npx playwright install --with-deps chromium`), add `e2e-viewer` to `ci-success.needs`, and assert `needs.e2e-viewer.result == "success"`.
- **Rule 7 doc update & `X-18` closure:** Update `.claude/rules/testing/architecture.md:86-103` to document Tier 1 (pure-Go `make test`) + Tier 2 (Playwright `make test-viewer-e2e` / CI `e2e-viewer`). Add `tests/contracts/e45_x18_consumer_test.go` and mark `X-18` `covered` (`X-18-E45-viewer-spa-consumer-coverage`) across `E45-cross-epic-map.md`, `docs/product/cross-epic-integration-map.md`, and `docs/product/progress.md`.

## 4. Data Model Changes

None. `E45` consumes `E43`'s Schema `v37` and `E44`'s service/HTTP layer unchanged.

## 5. Integration Approach & Migration Strategy

Sequential, zero-file-overlap execution:
1. **`E45-F01`:** Splits `viewer.html` into `6` CSS + `23` ES modules, adds `serveFlatAsset` + strict `viewerCSP`, hardens `DOMPurify`, migrates Go asset tests + adds `assets_modular_csp_test.go`, and closes all `7` `S005` notes (`8564`, `8566`–`8569`, `8571`, `8573`). `shark web` and `make test` remain 100% green and pure-Go at the end of `E45-F01`.
2. **`E45-F02`:** Adds Playwright E2E specs, `make test-viewer-e2e`, CI `e2e-viewer` job, `.claude/rules/testing/architecture.md` Rule 7 update, `tests/contracts/e45_x18_consumer_test.go`, and closes `X-18`.
