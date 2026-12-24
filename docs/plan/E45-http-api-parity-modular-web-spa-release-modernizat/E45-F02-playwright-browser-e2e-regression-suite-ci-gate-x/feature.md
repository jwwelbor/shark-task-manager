---
feature_key: E45-F02
epic_key: E45
title: Playwright Browser E2E Regression Suite, CI Gate & X-18 Consumer Closure
order: 2
size: 2
description: Add minimal dev-only package.json/package-lock.json (@playwright/test), .gitignore entries (node_modules/, playwright-report/), Makefile test-viewer-e2e target, and Chromium E2E specs in tests/e2e/*.spec.js (<= 500 LOC each) running against an ephemeral loopback viewer on a scratch SQLite DB with 0 securitypolicyviolation/console.error/pageerror/off-origin requests (XSS + nested <style> + Mermaid 10.9.8 SVG, CSRF file edits + 403 denylist, delegated handlers + status transitions), wire e2e-viewer into .github/workflows/ci.yml required by ci-success, update .claude/rules/testing/architecture.md per CLAUDE.md Rule 7, add tests/contracts/e45_x18_consumer_test.go, and mark X-18 covered (closing X-18-E45-viewer-spa-consumer-coverage).
---

# Playwright Browser E2E Regression Suite, CI Gate & X-18 Consumer Closure

Triggered by running `make test-viewer-e2e` / `npx playwright test`, every `push` and `pull_request` run of `.github/workflows/ci.yml` (`e2e-viewer` job required by `ci-success`), and `go test ./tests/contracts/...` along `package.json`, `package-lock.json`, `playwright.config.js`, `tests/e2e/**`, `.gitignore`, `Makefile`, `.github/workflows/ci.yml`, `.claude/rules/testing/architecture.md`, `tests/contracts/e45_x18_consumer_test.go`, and the cross-epic maps, this feature delivers a minimal dev-only Playwright setup (`@playwright/test` in `devDependencies` only, keeping `go build` and `make test` 100% pure-Go), ignores `node_modules/` and `playwright-report/` (`test-results/` already ignored), adds Chromium E2E specs (`<= 500` LOC each) over an ephemeral loopback viewer backed by an isolated temp project root and scratch SQLite DB asserting `0` `securitypolicyviolation`, `0` `console.error`, `0` `pageerror`, and `0` off-origin requests across adversarial Markdown XSS + nested `<div><style>` payloads + fenced Mermaid `10.9.8` SVG rendering, CSRF-authenticated `.md` file edits (`PUT /api/v1/edit/file`) + `403` denylist rejections leaving disk untouched, and delegated click/keyboard handlers (incl. `selectSprintItem`) + workflow status transitions updating UI and SQLite state atomically, wires the `e2e-viewer` job into `.github/workflows/ci.yml` and `ci-success.needs`, supersedes the stale June 2026 `## Viewer HTML Testing` prohibition in `.claude/rules/testing/architecture.md` per `CLAUDE.md` Rule 7 to document the two-tier testing model, adds `tests/contracts/e45_x18_consumer_test.go`, and flips `X-18` to `covered` across `E45-cross-epic-map.md`, `docs/product/cross-epic-integration-map.md`, and `docs/product/progress.md` (closing `X-18-E45-viewer-spa-consumer-coverage`). Execution order: 2. Prerequisites: `E44` `X-18` delivered; `E45-F01` (`I-01`). Complete UAT: `UAT-03`, `UAT-04`. Outputs for consumers: CI-gated Chromium browser E2E regression suite, reconciled testing rule, and closed `X-18` cross-epic contract. Produces: none. Consumes: I-01 (shape source: `architecture.md §3.1 Embedded Modular SPA Asset Routes, Strict CSP Header, and DOM/CSRF Contract`), X-18 (shape source: `E44 architecture.md §3.1, §3.2`; closure key: `X-18-E45-viewer-spa-consumer-coverage`).

- **Epic PRD**: [epic.md](../epic.md)
- **E45 Architecture**: [architecture.md](../architecture.md)
- **Interaction Map**: [E45-interaction-map.md](../E45-interaction-map.md)
- **Cross-Epic Map**: [E45-cross-epic-map.md](../E45-cross-epic-map.md)
- **Producer Architecture (`X-18`)**: [E44 architecture.md](../../E44-core-service-cli-runner-decomposition/architecture.md)
- **Global Cross-Epic Map**: [cross-epic-integration-map.md](../../../product/cross-epic-integration-map.md)
