---
type: interaction-map
epic_key: E45
last_updated: 2026-12-23
updated_by: E45 decomposition
---

# E45 Interaction Map (Cross-Feature Wiring)

Per-epic `I-##` interactions across `E45`'s two feature boundaries. Cross-epic integrations live separately in [E45-cross-epic-map.md](E45-cross-epic-map.md). All rows use `live` gate mode (no `contract-only` staged edges inside `E45`).

## Intended Feature Boundaries (Inputs to Decomposition)

| Feature | Real Trigger | Observable Result | Production Path | Complete UAT | Prerequisites | Outputs for Consumers |
|---|---|---|---|---|---|---|
| **E45-F01 — Modular Embedded Viewer SPA & Strict script-src 'self' CSP** | Browser/HTTP requests to `GET /`, `GET /assets/css/{file}`, `GET /assets/js/{file}`, `GET /assets/vendor/{file}` on `viewerserver.StartServer`, plus SPA calls to `/api/v1/viewer/*` and `PUT /api/v1/edit/file` | `viewer.html` (`8,862` LOC) split into `~80`-LOC shell + `6` CSS + `23` acyclic ES modules (each `<= 500` LOC, zero CDN, `VENDOR.md` excluded); `0` inline `<script>` / `<style>` / static `style=` in `viewer.html` and `0` `on*=` attributes in HTML/JS; `viewerCSP` enforces `script-src 'self'` (+ `font-src 'self'; form-action 'none'`, scoped `style-src 'self' 'unsafe-inline'` for `mermaid@10.9.8` & runtime styles); `DOMPurify` adds `FORBID_TAGS: ['style'], FORBID_ATTR: ['style']`; all 10 `internal/viewer/*_test.go` pass + `assets_modular_csp_test.go`; all 7 `S005` notes (`8564`, `8566`–`8569`, `8571`, `8573`) closed | `internal/viewer/assets.go`, `internal/viewer/assets/viewer.html`, `internal/viewer/assets/css/*.css`, `internal/viewer/assets/js/*.js`, `internal/viewer/server/server.go`, `internal/viewer/*_test.go`, `internal/viewer/server/*_test.go`, `internal/api/viewer/file_scope_test.go` | UAT-01, UAT-02, UAT-04 (repo quality gates) | `E44` `X-18` delivered (`E44-F01`, `E44-F02` `completed`) | Embedded modular SPA HTTP surface (`/` + `/assets/{css,js,vendor}/*`), strict `viewerCSP` header, `<meta name="shark-csrf-token">` + `X-Shark-Token` ES-module mutation client, and stable delegated DOM selectors (`I-01`) |
| **E45-F02 — Playwright Browser E2E Regression Suite, CI Gate & X-18 Consumer Closure** | Running `make test-viewer-e2e` / `npx playwright test`, every `push`/`pull_request` run of `.github/workflows/ci.yml` (`e2e-viewer` required by `ci-success`), and `go test ./tests/contracts/...` | Minimal dev-only `package.json` + `package-lock.json` (`@playwright/test`), `.gitignore` updates (`node_modules/`, `playwright-report/`), `tests/e2e/*.spec.js` (`<= 500` LOC each) passing on scratch SQLite DB with `0` `securitypolicyviolation` / `console.error` / `pageerror` / off-origin requests (XSS + Mermaid `10.9.8`, file edits + `403` denylist, delegated handlers + status transitions); `e2e-viewer` wired into `ci-success`; `.claude/rules/testing/architecture.md` updated per Rule 7; `tests/contracts/e45_x18_consumer_test.go` green; `X-18` marked `covered` across all maps | `package.json`, `package-lock.json`, `playwright.config.js`, `tests/e2e/**`, `.gitignore`, `Makefile`, `.github/workflows/ci.yml`, `.claude/rules/testing/architecture.md`, `tests/contracts/e45_x18_consumer_test.go` | UAT-03, UAT-04 | `E44` `X-18` delivered; `E45-F01` (`I-01`) | CI-gated Chromium browser E2E suite, reconciled testing rule, and closed `X-18` (`X-18-E45-viewer-spa-consumer-coverage`) |

## Interactions

| ID | Producer feature | Consumer feature(s) | Shape | Payload | Style |
|---|---|---|---|---|---|
| I-01 | E45-F01 — Modular Embedded Viewer SPA & Strict script-src 'self' CSP | E45-F02 — Playwright Browser E2E Regression Suite, CI Gate & X-18 Consumer Closure | [architecture.md §3.1 Embedded Modular SPA Asset Routes, Strict CSP Header, and DOM/CSRF Contract](architecture.md#31-embedded-modular-spa-asset-routes-strict-csp-header-and-domcsrf-contract) | Loopback `viewerserver.StartServer` serving `GET /` (with `<meta name="shark-csrf-token">` and strict `script-src 'self'` `viewerCSP`), `GET /assets/css/{file}`, `GET /assets/js/{file}`, and `GET /assets/vendor/{file}` from `//go:embed`, hardened `DOMPurify` (`FORBID_TAGS: ['style'], FORBID_ATTR: ['style']`), ES-module `X-Shark-Token` mutation client, and stable DOM IDs / delegated `[data-sprint-item-key]` hooks exercised by Playwright E2E | HTTP / Browser DOM contract |

## Readiness Notes

- **Gate mode:** `I-01` uses `live` gate mode; `E45-F01` and `E45-F02` execute sequentially inside `E45` with zero file overlap and zero cycles.
- **Anchor symmetry:** `I-01` resolves to the exact `### 3.1` heading in [architecture.md](architecture.md); both feature declarations cite the exact matching shape source.
