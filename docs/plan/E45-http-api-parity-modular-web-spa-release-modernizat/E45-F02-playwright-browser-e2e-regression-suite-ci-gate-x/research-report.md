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

# E45-F02 Research Report: Playwright Browser E2E Regression Suite, CI Gate & X-18 Consumer Closure

## Scope

Survey the delivered `E45-F01` modular embedded SPA (`619e0ffa`), `E44` `X-18` server/service seams, `.github/workflows/ci.yml`, `.claude/rules/testing/architecture.md`, `.gitignore`, `Makefile`, `tests/contracts/`, cross-epic maps, and UAT findings `F1`–`F3` from `E45-F01` (`uat-20261224-025147-E45-F01.md`) to design the minimal dev-only Playwright Chromium E2E suite, CI `e2e-viewer` gate, Rule 7 testing-rule reconciliation, and `X-18` consumer contract closure.

**Live counterpart statuses verified in Shark:** `E44=completed`, `E44-F01=completed`, `E44-F02=completed`, `E45=active`, `E45-F01=completed`, `E45-F02=draft`.

**Shared vocabulary:**
- **`e2e-viewer`:** GitHub Actions job in `.github/workflows/ci.yml` required by `ci-success`.
- **`make test-viewer-e2e`:** Makefile target invoking `npx playwright test` against an ephemeral loopback viewer backed by a temp project root and scratch SQLite DB.
- **`X-18-E45-viewer-spa-consumer-coverage`:** Closure key for cross-epic row `X-18` (`E44 → E45`).

## Research checklist

- [x] `scope_vocabulary` — Evidence: `docs/plan/E45-http-api-parity-modular-web-spa-release-modernizat/{uat-plan,E45-interaction-map,E45-cross-epic-map}.md`; `E45-F02/feature.md`.
- [x] `affected_implementation_or_contract` — Evidence: `internal/viewer/assets/js/loader.js:134-146` (`meta.statuses` bug `F2`/`H2`); `internal/services/viewer_types.go:299-301` (`WorkflowMetaResponse.Levels`); `internal/viewer/assets/js/utils.js:127-133` (`normalizeToHex`); `internal/viewer/assets/js/overview-data.js:168` (`F1`/`T9` unescaped `data-notes-remaining`).
- [x] `ci_and_tooling` — Evidence: `.github/workflows/ci.yml:1-214`; `.gitignore:71` (`test-results/`); `Makefile` tail; local host Node `v20.20.0`, npm `10.8.2`, cached Chromium under `~/.cache/ms-playwright/`.
- [x] `rules_and_maps` — Evidence: `.claude/rules/testing/architecture.md:86-98` (`## Viewer HTML Testing`); `docs/plan/E44-core-service-cli-runner-decomposition/E44-cross-epic-map.md:17`; `docs/product/cross-epic-integration-map.md`; `docs/product/progress.md:72`.

## Findings

1. **`F2`/`H2` blocks `UAT-03` UI status transitions:** `internal/services/viewer_types.go:299-301` returns `{"levels": map[string]*WorkflowLevelMeta}`, where each level contains `statuses: []WorkflowStatusMeta` and `transitions: []WorkflowTransitionMeta`. All consumers (`entity-mutation-forms.js:19`, `sprint-data.js:143`, `overview-data.js:35`) read `state.workflowMeta.levels`, but `internal/viewer/assets/js/loader.js:137` checks `if (meta && meta.statuses)`, leaving `state.workflowMeta` permanently `null`. Reusing `normalizeToHex` (already exported by `utils.js:127-133`) avoids passing named colors (`yellow`, `cyan`, etc.) into `getContrastColor`.
2. **`F1`/`T9` causes broken Show More and off-origin redirect in untrusted notes:** `internal/viewer/assets/js/overview-data.js:168` interpolates `JSON.stringify(remaining)` inside a single-quoted `data-notes-remaining='...'` attribute without `escapeHtml(...)`. A `grep -rnE "='\\\$\{" internal/viewer/assets/js/` sweep confirmed this is the only single-quoted interpolation left in `assets/js/`. Replacing it with double-quoted `data-notes-remaining="${escapeHtml(JSON.stringify(remaining))}"` fixes both apostrophe breakage and `<meta http-equiv="refresh">` injection.
3. **Zero `console.error` requires careful `403` and `<img onerror>` probes (`O-1`):** Chromium logs a console error whenever a page `fetch()` receives HTTP `403`. Using Playwright `page.request.put(...)` with CSRF token for denied-path probes (`.sharkconfig.json`, `.env`, `cmd/shark/main.go`, `../escape.md`) verifies HTTP `403` and disk immutability with `0` `console.error` events. For `<img onerror>`, `data:` URIs / stripped `onerror` attribute assertions avoid failed-resource console errors while proving `window.__xss === undefined`.
4. **Two-tier testing rule & Node prerequisite (`F3`):** `.claude/rules/testing/architecture.md:86-98` currently prohibits `package.json`/`playwright`/`node_modules/`. Updating it per `CLAUDE.md` Rule 7 establishes Tier 1 (`go test ./internal/viewer/...` under `make test`, noting `node` CLI is required for the embedded JS syntax & DOM-stub behavior tests) and Tier 2 (`make test-viewer-e2e` / `tests/e2e/*.spec.js` via dev-only `@playwright/test` in `package.json` + CI `e2e-viewer`).
5. **Cross-epic `X-18` maps (`O-7`):** Four files reference `X-18`: `E45-cross-epic-map.md`, `docs/product/cross-epic-integration-map.md`, `docs/product/progress.md`, and `docs/plan/E44-core-service-cli-runner-decomposition/E44-cross-epic-map.md`. Updating all four keeps producer and consumer maps consistent.
6. **Clean pure-Go build isolation:** `package.json` with `"private": true` and `"devDependencies": { "@playwright/test": ... }` only (zero runtime dependencies) keeps `go build` and `make test` completely npm-free; `.gitignore` already ignores `test-results/` and needs `node_modules/` and `playwright-report/`.

## Decisions

1. Fix `F2`/`H2` (`loader.js:137` using `meta.levels` + `normalizeToHex`) and `F1`/`T9` (`overview-data.js:168` using `escapeHtml(JSON.stringify(remaining))`) inside `E45-F02` as part of `T-E45-F02-001` so `UAT-03` exercises real UI transitions and adversarial note payloads cleanly.
2. Add a small Go test-seed/serve helper invoked by Playwright's ephemeral loopback harness (building a temporary `shark` server binary into `t`/temp dir or `go run ./cmd/server` on an ephemeral `127.0.0.1:<port>` with scratch SQLite DB and temp project root — never touching `shark-tasks.db` or `.sharkconfig.json`).
3. Keep Playwright config minimal (`playwright.config.js`, `tests/e2e/viewer_harness.js`, and focused spec files each `<= 500` LOC) with `actionTimeout`/`expect` bounds, `retries: process.env.CI ? 1 : 0`, and zero external network access.
4. Wire `e2e-viewer` in `.github/workflows/ci.yml` (`ubuntu-latest`, `actions/setup-go@v5`, `actions/setup-node@v4` Node 20 with `cache: 'npm'`, `npm ci`, `npx playwright install --with-deps chromium`, `make test-viewer-e2e`) and require it in `ci-success.needs` and the exit check.
5. Close `X-18` (`X-18-E45-viewer-spa-consumer-coverage`) with `tests/contracts/e45_x18_consumer_test.go` and flip status from `assigned` to `covered` across all 4 maps (`E45-cross-epic-map.md`, `E44-cross-epic-map.md`, `docs/product/cross-epic-integration-map.md`, `docs/product/progress.md`).
6. Leave `F5` (`GET /api/v1/viewer/file/<idea-key>` returning 400) and `F6` (`T10`–`T12`, `T14`) out of scope for `E45-F02` (logged as pre-existing low items on `E45-F01` notes `9799`–`9801`, `9803`).
