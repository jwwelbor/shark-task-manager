# Executive Technical Debt Report

> Part of the Shark Task Manager Brownfield Analysis
> Generated: 2026-12-20T18:10:00-06:00

## Top Transformation Recommendation

**Immediately harden the local Web Viewer & HTTP API security boundary (2–3 days), then systematically retire the repository's 4 legacy monoliths (`db.go`, `sprint_service.go`, `viewer_service.go`, `viewer.html`) and dual legacy/modern code paths.**

Shark Task Manager has an exceptionally strong architectural foundation — an acyclic 93-package Go codebase, a **2.14x test-to-production code ratio**, strong SQL/subprocess security hygiene, and >95% of its 5,849 functions already complying with strict length and complexity limits. Its risk and engineering drag are **not systemic**; they are concentrated in **three immediately exploitable local web-viewer security gaps** and **a handful of grandfathered monolith files** accumulated across rapid feature expansion (E07–E42).

---

## Debt Summary by Severity

| Severity | Count | Business & Operational Exposure |
|---|---:|---|
| **Critical** | **3** | Local Remote Code Execution chain via Web Viewer markdown rendering + unrestricted file overwrite; silent cross-origin web attacks against running `shark web` / `server` instances |
| **High** | **8** | Slow/risky database evolution, silent orphan data records, lost error telemetry, runaway 145 MB+ log files, non-atomic sprint/claim writes, and fragile god modules slowing feature velocity |
| **Medium** | **8** | Double/triple maintenance of overlapping legacy and modern paths, outdated core SQLite/telemetry libraries, incomplete HTTP API parity, and hardcoded workflow status assumptions |
| **Low** | **5** | Retracted `TD-11` setter note, test helpers in production `idea.go`, heavy unused/deprecated transitive dependencies, dead config flags, and ~243 MB of stray build binaries in the workspace root |
| **Total** | **24** | See [Technical Debt Summary](technical-debt/summary.md) for all item IDs (`TD-01`–`TD-24`) |

---

## Top Critical & High-Impact Issues

### 1. Local Code Execution Chain in Web Viewer (**Critical** — `TD-01`, `TD-03`, `TD-10`)
- **What is wrong:** The embedded Status Viewer renders markdown specs directly into the page without HTML sanitization, loads unpinned third-party scripts from a public CDN without integrity checks, and connects to a file-editing endpoint that allows overwriting **any** file inside the repository (including `.git/hooks/*`, `.sharkconfig.json`, and `shark-tasks.db`).
- **Business impact:** Opening a malicious or untrusted markdown file (e.g., from a cloned repository or external PR) while `shark web` is running can silently execute JavaScript that overwrites Git hooks or configuration files on the developer's workstation.
- **Immediate fix (1 day):** Vendor the 3 frontend scripts locally into the binary, sanitize rendered markdown with DOMPurify + Content-Security-Policy, and restrict file read/write endpoints strictly to documentation directories and `.md`/`.yaml` files.

### 2. Cross-Origin Attacks on Unauthenticated Local API (**Critical** — `TD-02`)
- **What is wrong:** The local HTTP server requires no authentication, passes foreign-origin requests through its CORS wrapper, and accepts `POST` mutations without checking `Content-Type: application/json`.
- **Business impact:** Any malicious webpage open in the developer's browser can silently transition tasks, add notes, or modify relationships in Shark while `shark web` or `server` is running.
- **Immediate fix (1–1.5 days):** Reject non-matching `Origin` headers, enforce `Content-Type: application/json`, inject a per-session random API/CSRF token on startup, and default server binding to loopback (`127.0.0.1`).

### 3. Database Schema Monolith & Silent Orphan Data (**High** — `TD-04`, `TD-05`, `TD-09`)
- **What is wrong:** Nearly 6,900 lines of inline schema migrations (`internal/db/db.go` + `migrate.go`) replay 36 historical versions sequentially; old `task_history` and new `entity_history` tables operate in parallel; deleting epics/features/bugs/tasks leaves orphaned rows in `sprint_assignments`, `entity_relationships`, `entity_claims`, and `work_sessions`; and four multi-step mutations in sprints, claims, and tech-debt are not atomic.
- **Business impact:** Every schema feature carries elevated regression risk, Turso cloud startups pay heavy migration latency when `skip_migrations` is off, non-task sprint analytics remain incomplete, and interrupted operations can corrupt ordering or leave orphan records.

### 4. Operational Blind Spots: Error Telemetry Leak & Unbounded 145 MB Log File (**High** — `TD-06`, `TD-07`)
- **What is wrong:** The CLI entry point (`cmd/shark/main.go`) bypasses its own cleanup wrapper (`cli.Execute()`), skipping telemetry flush and DB closure whenever a command returns an error. Separately, `./shark.log` has no log rotation and grew to **145.9 MB** (98% debug stage-start events from runaway loops).
- **Business impact:** Production errors are invisible in OpenTelemetry dashboards, and long-running agent loops quietly consume workstation disk space.

### 5. Concentrated Maintainability Bottlenecks (**High** — `TD-08`, `TD-12`)
- **What is wrong:** Four grandfathered monoliths (`viewer.html` 8,841 LOC, `db.go` 5,379 LOC, `sprint_service.go` 3,941 LOC, `viewer_service.go` 2,867 LOC) and 60+ direct `os.Exit` calls in CLI commands create recurring change friction and block clean in-process testing. (`TD-11` was retracted on review to Low — not a bug.)

---

## Recommended Immediate Actions (Next 10 Business Days)

1. **Ship Security Containment Patch (Days 1–3):** Close all 3 Critical vulnerabilities (`TD-01`, `TD-02`, `TD-03`) and vendor CDN scripts (`TD-10`). Add Playwright XSS and Go CSRF regression tests.
2. **Fix Active Reliability & Hygiene Leaks (Days 4–7):** Route `cmd/shark/main.go` through `cli.Execute()` (`TD-06`), add bounded log rotation (`TD-07`), wrap non-atomic sprint/claim/tech-debt writes in transactions (`TD-09`), and remove ~388 MB of stray root binaries & debug logs (`TD-24`).
3. **Refresh Dependencies & CI Guardrails (Days 8–10):** Bump `modernc.org/sqlite` (`v1.47 → v1.64`), `go.opentelemetry.io/otel` (`v1.42 → v1.48`), and `libsql-client-go` (`TD-14`), add `govulncheck` to CI, and archive or replace stale `docs/architecture/` docs with this verified baseline.

---

## Strategic Modernization Timeline (15-Week Incremental Roadmap)

| Phase | Target Window | Focus | Key Outcome |
|---|---|---|---|
| **Phase 0: Security Containment** | Week 1 | Web Viewer XSS/CDN, file-edit allowlist, HTTP CSRF/token/timeouts | Zero Critical vulnerabilities |
| **Phase 1: Reliability & Deps** | Weeks 2–3 | CLI cleanup leak, log rotation, atomic mutations, Go dep upgrades + `govulncheck` | Zero active data-loss/log-bloat defects; fresh dependencies |
| **Phase 2: Persistence & Schema v37+** | Weeks 4–6 | Polymorphic cascade triggers, retire `task_history`, split `db.go`/`migrate.go` into baseline + versioned migrations | Clean schema evolution, zero orphan rows, unified analytics |
| **Phase 3: Core Services & CLI** | Weeks 7–11 | Split `SprintService` & `ViewerService`, remove 60+ `os.Exit` & 4 `"unsafe"` singletons, consolidate parallel legacy paths, modularize `sharkdata/embed.go` | Zero >1,000-LOC Go monoliths; 100% testable CLI handlers |
| **Phase 4: API Parity & Modular SPA** | Weeks 12–15 | Complete `/api/v1/` CRUD for all 9 entities, modularize 8,841-line `viewer.html` with Playwright E2E, polish GoReleaser (`CGO_ENABLED=0`) | Unified API contract and maintainable frontend |

---

## Supporting Analysis

- [Detailed Remediation Plan](technical-debt/remediation-plan.md)
- [Component Modernization Sequence](migration/component-order.md)
- [Security Vulnerabilities](technical-debt/security-vulnerabilities.md)
- [Validation & Rollback Criteria](migration/validation-criteria.md)
