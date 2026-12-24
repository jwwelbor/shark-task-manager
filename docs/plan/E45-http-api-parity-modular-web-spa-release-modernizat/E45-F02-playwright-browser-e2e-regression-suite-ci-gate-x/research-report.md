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

Survey the delivered `E45-F01` modular embedded SPA (`619e0ffa`), `E44` `X-18` server/service seams, `.github/workflows/ci.yml`, `.claude/rules/testing/architecture.md`, `.gitignore`, `Makefile`, `tests/contracts/`, cross-epic maps, and `E45-F01` UAT findings `F1`–`F3` (`uat-20261224-025147-E45-F01.md`) to design the minimal dev-only Playwright Chromium E2E suite, CI `e2e-viewer` gate, Rule 7 testing-rule reconciliation, and `X-18` consumer contract closure.

**Live counterpart statuses verified in Shark:** `E44=completed`, `E44-F01=completed`, `E44-F02=completed`, `E45=active`, `E45-F01=completed`, `E45-F02=research`.

**Shared vocabulary:**
- **`e2e-viewer`:** GitHub Actions job in `.github/workflows/ci.yml` required by `ci-success`.
- **`make test-viewer-e2e`:** Makefile target invoking `npx playwright test` against an ephemeral loopback viewer backed by a temp project root and scratch SQLite DB.
- **`X-18-E45-viewer-spa-consumer-coverage`:** Closure key for cross-epic row `X-18` (`E44 → E45`).
- **`CONTRACT-F02-001`:** Internal `E45-F02` contract (`T-E45-F02-001 → T-E45-F02-002`) fixing `loader.js` `workflowMeta.levels` loading (`F2`/`H2`) and `overview-data.js` `data-notes-remaining` escaping (`F1`/`T9`).

## Research checklist

- [x] `scope_vocabulary` — Evidence: `docs/plan/E45-http-api-parity-modular-web-spa-release-modernizat/{epic,architecture,uat-plan,E45-interaction-map,E45-cross-epic-map}.md`; `E45-F02/feature.md`.
- [x] `affected_implementation_or_contract` — Evidence: `internal/viewer/assets/js/loader.js:134-146` (`meta.statuses` bug `F2`/`H2`); `internal/services/viewer_types.go:299-301` (`WorkflowMetaResponse.Levels`); `internal/viewer/assets/js/utils.js:127-133` (`normalizeToHex`); `internal/viewer/assets/js/overview-data.js:168` (`F1`/`T9` unescaped `data-notes-remaining`).
- [x] `related_work` — Evidence: `tests/contracts/e44_interactions_test.go`; `internal/viewer/server/modular_spa_behavior_test.go`; `internal/viewer/server/modular_spa_integration_test.go`.
- [x] `pattern_contract` — Evidence: `grep -rnE "='\\\$\{" internal/viewer/assets/js/` confirmed `overview-data.js:168` is the only single-quoted attribute interpolation; `entity-mutation-forms.js:19`, `sprint-data.js:143`, and `overview-data.js:35` all expect `state.workflowMeta.levels`.
- [x] `dependency_impact` — Evidence: `.github/workflows/ci.yml:1-214`; `.gitignore:71` (`test-results/`); `Makefile` tail; `.claude/rules/testing/architecture.md:86-98` (`## Viewer HTML Testing`).
- [x] `cross_boundary_risks` — Evidence: Chromium logs `console.error` on `fetch()` `403` responses (`O-1`); `docs/plan/E44-core-service-cli-runner-decomposition/E44-cross-epic-map.md:17` (`O-7`); `E45-F01` UAT `F3` (Tier 1 Go viewer tests invoke host `node` CLI); `F5` (`GET /api/v1/viewer/file/<idea-key>` returns `400`, kept out of scope).
- [x] `alternatives` — Evidence: dev-only `package.json` (`@playwright/test` only, zero runtime deps) vs Go browser wrapper (Playwright is the requested `E45-F02` contract); `page.request.put` with CSRF token for denied `403` probes vs page `fetch()` (keeps `0` `console.error`).

## Capability map

| Capability | Decision | Brownfield evidence and conclusion |
|---|---|---|
| `internal/viewer/assets/js/loader.js` | MODIFY | Fix `F2`/`H2`: check `meta && meta.levels`, store `state.workflowMeta`, and populate missing `STATUS_COLORS` using exported `normalizeToHex` (`utils.js:127-133`). |
| `internal/viewer/assets/js/overview-data.js` | MODIFY | Fix `F1`/`T9`: escape `JSON.stringify(remaining)` inside double-quoted `data-notes-remaining` via `escapeHtml(...)`. |
| `internal/viewer/server/modular_spa_behavior_test.go` | EXTEND | Add Node behavioral assertions + 2 mutants proving `loader.js` `meta.levels` loading and `overview-data.js` apostrophe/`<meta>` escaping across Node `18`/`20`/`22`/`24`. |
| `package.json`, `package-lock.json`, `.gitignore`, `Makefile` | NEW / MODIFY | Add minimal dev-only `@playwright/test` setup (`"private": true`), ignore `node_modules/` and `playwright-report/`, add `test-viewer-e2e` target. |
| `playwright.config.js`, `tests/e2e/*` | NEW | Ephemeral loopback viewer harness over scratch SQLite DB + temp project root and 3 Chromium specs (`<= 500` LOC each): `xss_mermaid.spec.js`, `file_edits_scope.spec.js`, `delegation_transitions.spec.js`. |
| `.github/workflows/ci.yml` | MODIFY | Add `e2e-viewer` job (`setup-go`, `setup-node` Node 20, `npm ci`, `npx playwright install --with-deps chromium`, `make test-viewer-e2e`) and require it in `ci-success`. |
| `.claude/rules/testing/architecture.md`, `uat-plan.md` | MODIFY | Reconcile `## Viewer HTML Testing` per `CLAUDE.md` Rule 7 with two-tier model + Node CLI prerequisite (`F3`), and align `uat-plan.md` `UAT-01` wording. |
| `tests/contracts/e45_x18_consumer_test.go` + 4 `X-18` maps | NEW / MODIFY | Verify `E44` `X-18` consumer seams end-to-end and flip `X-18` to `covered` across `E45-cross-epic-map.md`, `E44-cross-epic-map.md`, `docs/product/cross-epic-integration-map.md`, and `docs/product/progress.md`. |

## Findings

1. **`F2`/`H2` blocks `UAT-03` UI status transitions:** `internal/services/viewer_types.go:299-301` returns `{"levels": map[string]*WorkflowLevelMeta}`, where each level carries `statuses` and `transitions`. All SPA consumers (`entity-mutation-forms.js:19`, `sprint-data.js:143`, `overview-data.js:35`) read `state.workflowMeta.levels`, but `loader.js:137` checks `if (meta && meta.statuses)`, leaving `state.workflowMeta` permanently `null`. Reusing `normalizeToHex` (`utils.js:127-133`) avoids passing named colors (`yellow`, `cyan`, etc.) into `getContrastColor`.
2. **`F1`/`T9` breaks Show More and enables off-origin redirect in untrusted notes:** `overview-data.js:168` interpolates `JSON.stringify(remaining)` inside single-quoted `data-notes-remaining='...'` without `escapeHtml(...)`. A repo-wide `grep` confirmed this is the only single-quoted interpolation left in `assets/js/`. Escaping it inside double quotes prevents both apostrophe breakage and `<meta http-equiv="refresh">` injection.
3. **Zero `console.error` requires careful `403` and `<img onerror>` probes (`O-1`):** Using Playwright `page.request.put(...)` with CSRF token for denied-path probes (`.sharkconfig.json`, `.env`, `cmd/shark/main.go`, `../escape.md`) verifies HTTP `403` and disk immutability with `0` `console.error` events. Using an inline `data:image/gif;base64,...` URI for `<img onerror>` avoids failed-resource console errors while proving `window.__xss === undefined`.
4. **Two-tier testing rule & Node prerequisite (`F3`):** `.claude/rules/testing/architecture.md:86-98` prohibits `package.json`/`playwright`/`node_modules/`. Updating it per `CLAUDE.md` Rule 7 establishes Tier 1 (`go test ./internal/viewer/...` under `make test`, requiring the host `node` CLI for JS syntax and DOM-stub tests, zero `npm install`) and Tier 2 (`make test-viewer-e2e` / `tests/e2e/*.spec.js` via dev-only `@playwright/test` and CI `e2e-viewer`).
5. **Cross-epic `X-18` maps (`O-7`):** Four files track `X-18`: `E45-cross-epic-map.md`, `E44-cross-epic-map.md`, `docs/product/cross-epic-integration-map.md`, and `docs/product/progress.md`. All four must flip consistently to `covered`.
6. **Pure-Go build isolation:** `package.json` with `"private": true` and `@playwright/test` strictly in `devDependencies` keeps `go build` and `make test` npm-free; `.gitignore` already ignores `test-results/` and only needs `node_modules/` and `playwright-report/`.

## Decisions

1. Fix `F2`/`H2` (`loader.js:137` using `meta.levels` + `normalizeToHex`) and `F1`/`T9` (`overview-data.js:168` using `escapeHtml(JSON.stringify(remaining))`) in `T-E45-F02-001` (`CONTRACT-F02-001`) so `UAT-03` tests real UI transitions and adversarial note payloads cleanly.
2. Build temporary `shark` / `cmd/server` binary into a scratch dir for Playwright's ephemeral loopback harness over a scratch SQLite DB and temp project root — never touching `shark-tasks.db` or `.sharkconfig.json`.
3. Keep Playwright config minimal (`playwright.config.js`, `tests/e2e/viewer_harness.js`, and 3 focused spec files each `<= 500` LOC) with zero external network access.
4. Wire `e2e-viewer` in `.github/workflows/ci.yml` (`ubuntu-latest`, `setup-go`, `setup-node` Node 20, `npm ci`, `npx playwright install --with-deps chromium`, `make test-viewer-e2e`) and require it in `ci-success.needs` and the exit check.
5. Close `X-18` (`X-18-E45-viewer-spa-consumer-coverage`) via `tests/contracts/e45_x18_consumer_test.go` and update all 4 map/progress files; leave `F5` (idea 400) and `F6` (`T10`–`T12`, `T14`) out of scope.

## Sources

- `docs/plan/E45-http-api-parity-modular-web-spa-release-modernizat/epic.md`
- `docs/plan/E45-http-api-parity-modular-web-spa-release-modernizat/architecture.md`
- `docs/plan/E45-http-api-parity-modular-web-spa-release-modernizat/uat-plan.md`
- `docs/plan/E45-http-api-parity-modular-web-spa-release-modernizat/E45-cross-epic-map.md`
- `docs/plan/E44-core-service-cli-runner-decomposition/E44-cross-epic-map.md`
- `docs/review/E45-http-api-parity-modular-web-spa-release-modernizat/E45-F01-modular-embedded-viewer-spa-strict-script-src-self/uat-20261224-025147-E45-F01.md`
- `docs/product/cross-epic-integration-map.md`
- `docs/product/progress.md`
- `internal/viewer/assets/js/loader.js`
- `internal/viewer/assets/js/overview-data.js`
- `internal/viewer/assets/js/utils.js`
- `internal/services/viewer_types.go`
- `.github/workflows/ci.yml`
- `.claude/rules/testing/architecture.md`
- `.gitignore`
- `Makefile`
- `tests/contracts/e44_interactions_test.go`
