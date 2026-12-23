---
epic_key: E45
title: Viewer SPA Modularization & Strict CSP
description: Split the 8,862-line viewer.html into embedded ES modules and stylesheets so the viewer CSP can drop 'unsafe-inline' (script-src 'self'), and wire the existing Playwright E2E suite into CI. Re-scoped 2026-12-21: API parity deferred to I-2026-12-21-01, release fixes moved to TD-290.
---

# Viewer SPA Modularization & Strict CSP

**Epic Key**: E45

---

## Goal

### Problem
`internal/viewer/assets/viewer.html` is one 8,862-line HTML/CSS/JS file. Because its scripts and styles are inline, the viewer's Content-Security-Policy must allow `'unsafe-inline'` (`internal/viewer/server/server.go:50`). That leaves CSP doing little against XSS, even though the viewer renders agent-written markdown; DOMPurify (TD-284) is the only real layer. `playwright.config.js` exists but no CI workflow runs it, so viewer regressions are caught only by hand.

### Solution
1. **Modular embedded SPA:** Split `viewer.html` into ES modules and stylesheets embedded via `//go:embed`, still fully offline (no CDN).
2. **Strict CSP:** Remove `'unsafe-inline'` from `script-src` and `style-src` once no inline script or style remains; move inline event handlers to listeners.
3. **Browser regression tests in CI:** Wire Playwright into CI, covering XSS rendering, file edits, and status transitions.

### Out of scope (re-scoped 2026-12-21)
- **HTTP `/api/v1` parity for all entity types:** deferred to idea `I-2026-12-21-01` until a real API consumer exists. Deferral notes NB-13 and NB-20 moved with it.
- **Release fixes** (Linux `CGO_ENABLED=0`, drop `-p=1` in `release.yml`): tech debt `TD-290`.
- **Dropping `viper` / `pterm`:** not scheduled.

### Impact
- CSP becomes a real second layer against XSS (`script-src 'self'`).
- Viewer code becomes testable per module, and browser regressions fail CI.

---

## Business Value

**Rating**: Medium

The viewer renders untrusted agent-written content; strict CSP closes the gap DOMPurify alone leaves, and E2E coverage protects the most hand-tested surface.

---

## Supporting Research & References

- Brownfield Modernization Plan (Epic C, `dev-artifacts/planning/2026-12-20-brownfield-modernization-plan.md`, gitignored local planning artifact)
- [Component Migration Order (Wave 6)](../../brownfield-docs/migration/component-order.md)
