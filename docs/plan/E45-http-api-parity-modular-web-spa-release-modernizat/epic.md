---
epic_key: E45
title: HTTP API Parity, Modular Web SPA & Release Modernization
description: Expose all 9 entity types consistently on /api/v1/ with strict JSON decoding, modularize 8,841-LOC viewer.html into embedded ES modules with strict CSP (no unsafe-inline) and Playwright E2E, and streamline GoReleaser/dependencies. Plan: dev-artifacts/planning/2026-12-20-brownfield-modernization-plan.md (Epic C).
---

# HTTP API Parity, Modular Web SPA & Release Modernization

**Epic Key**: E45

---

## Goal

### Problem
Following the immediate security containment in `TD-284`/`TD-285`/`TD-286` and backend cleanup in `E44`, Shark's HTTP API, web frontend, and release build retain structural debt (`docs/brownfield-docs/reference/api-reference.md`, `analysis/dependency-analysis.md`, `specialized/infrastructure/cicd-pipeline.md`):
- **HTTP API asymmetry:** Only 4 of 9 entities (`epic`, `feature`, `task`, `question`) have `/api/v1/` CRUD routes; `Bug`, `ChangeCard`, `TechDebt`, `Idea`, and `Sprint` are absent despite services existing in `ServiceContainer`. Viewer `PATCH /api/v1/viewer/*` duplicates `/api/v1/*` with divergent schemas, and only `QuestionHandler` enforces strict `DisallowUnknownFields` + trailing-JSON rejection.
- **Monolithic SPA (`internal/viewer/assets/viewer.html`, 8,841 LOC / 314 KB):** Single HTML/CSS/JS file prevents modular testing, forces `'unsafe-inline'` in CSP (preventing CSP from acting as a true second layer against XSS), and lacks automated Playwright E2E coverage in CI (`playwright.config.js` exists but is unwired).
- **Build & dependency bloat:** `spf13/viper` pulls 33 transitive modules solely for 4 `PM_*` env bindings; `pterm` pulls 99 transitive modules; `.goreleaser.yml` enables `CGO_ENABLED=1` on Linux despite pure-Go `modernc.org/sqlite`; and `.github/workflows/release.yml` serializes tests (`-p=1`) with a 10-minute timeout risk.

### Solution
Modernize the HTTP surface, frontend SPA, and release pipeline (`depends_on E44`, `depends_on TD-285`):
1. **Unified `/api/v1/` Entity Parity:** Expose consistent CRUD/transition endpoints for all 9 entity types, converge viewer & core `PATCH` schemas, and apply strict JSON decoding across every handler.
2. **Modular Embedded SPA & Strict CSP:** Decompose `viewer.html` into modular ES files and stylesheets embedded via `//go:embed assets/*` (still 100% offline/zero-CDN), drop `'unsafe-inline'` from `Content-Security-Policy`, and wire Playwright E2E tests (including XSS, file-edit, and transition regressions) into CI.
3. **Release & Dependency Streamlining:** Evaluate removing near-unused `spf13/viper` (33 modules) and heavy `pterm` (99 modules), switch Linux GoReleaser builds to `CGO_ENABLED=0` static binaries, and remove `-p=1` serialization in `release.yml` once shared-DB tests are isolated.

### Impact
- Eliminates the single largest unmaintainable file in the repository (`viewer.html`, 8,841 LOC) and upgrades CSP from defense-in-depth to strict script isolation (`script-src 'self'`).
- Provides one consistent, strictly validated HTTP API across all 9 Shark entity types.
- Produces smaller, static multi-platform release binaries with faster, non-serialized release verification.

---

## Business Value

**Rating**: Medium

Turns the local Web Viewer and HTTP API from an ad-hoc single-file dashboard into a maintainable, full-parity control plane with automated browser regression protection and cleaner releases.

---

## Supporting Research & References

- Brownfield Modernization Plan (Epic C, `dev-artifacts/planning/2026-12-20-brownfield-modernization-plan.md`, gitignored local planning artifact)
- [API Reference](../../brownfield-docs/reference/api-reference.md)
- [Dependency Analysis](../../brownfield-docs/analysis/dependency-analysis.md)
- [CI/CD Pipeline](../../brownfield-docs/specialized/infrastructure/cicd-pipeline.md)
- [Component Migration Order (Wave 6)](../../brownfield-docs/migration/component-order.md)
