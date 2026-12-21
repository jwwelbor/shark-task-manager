# Shark Task Manager — Brownfield Analysis Documentation

> Part of the Shark Task Manager Brownfield Analysis
> Generated: 2026-12-20T18:10:00-06:00
> **Snapshot Note:** Captured against local `E41` branch commit `c2099442` (unmerged onto `main` at the time of Sprint `S005` delivery). Package/LOC counts and `E41`-specific routing/attestation notes reflect that snapshot rather than `main`.

**Shark Task Manager** (`github.com/jwwelbor/shark-task-manager`) is a Go-based modular monolith CLI, local HTTP API, and embedded single-page web viewer for managing software engineering work across Epics, Features, Tasks, Bugs, Change-Cards, Tech-Debt, Ideas, Questions, and Sprints using route-based YAML workflows, work leases, multi-harness AI agent routing, and dual SQLite/Turso persistence. This fresh comprehensive brownfield documentation suite (41 documents across all 10 analysis areas, including 25 Mermaid diagrams) was verified directly from source code at commit `c2099442` under the **`modernize`** initiative posture.

---

## Quick Reference

| Attribute | Value |
|---|---|
| **Repository Snapshot** | `c2099442` (`2026-12-20`, 1,273 commits, latest tag `v2.0.1`) |
| **Language & Runtime** | Go `1.25.0` (analyzed on `go1.26.0`) + 8,841-line embedded HTML/CSS/ES6+ SPA |
| **Scale (`go list ./...`)** | 93 Go packages · 689 prod files (`156,059` LOC) · 1,065 test files (`333,951` LOC · **2.14x** ratio) |
| **Binaries (`cmd/`)** | `shark` (CLI), `server` (HTTP API + Viewer), `dbdump`, `dbrestore` |
| **Persistence** | Dual backend: `modernc.org/sqlite v1.47.0` (WAL/IMMEDIATE) & Turso `libsql-client-go` · Schema **v36** (25 tables + FTS5 + 9 views) |
| **Build & Release** | `Makefile`, GitHub Actions (`ci.yml`, `release.yml`), GoReleaser v2 (`.deb`, `.rpm`, Homebrew, Scoop), `golangci-lint` v2 |
| **Observability** | OpenTelemetry Go SDK `v1.42.0` (`otlp` / `stdout` / `file_jsonl`) + `log/slog` + `.shark/runs/<id>/run.log` |
| **Debt & Security Summary** | **24 items:** 3 Critical · 8 High · 8 Medium · 5 Low |

---

## Documentation Navigation Hub

### Executive Summaries
- [Project Overview](project-overview.md) — Executive summary, language/LOC breakdown, technology stack, complete module inventory, and workspace hygiene findings
- [Executive Technical Debt Report](technical-debt-report.md) — Non-technical stakeholder summary of business risk, top critical issues, immediate actions, and strategic remediation timeline

### Architecture (`architecture/`)
- [System Overview](architecture/system-overview.md) — Layered modular monolith style, component topology, deployment model, and architectural tensions
- [Components](architecture/components.md) — Deep inventory of all 9 major architectural components, sizes, entry points, interfaces, and dependencies
- [Dependencies](architecture/dependencies.md) — Internal 15-layer package DAG, coupling hotspots, all 22 direct Go modules with live version checks, CDN scripts, and external CLIs
- [Design Patterns](architecture/patterns.md) — 12 verified creational, structural, behavioral, and architectural patterns with exact source file paths

### Code Reference (`reference/`)
- [Program Structure](reference/program-structure.md) — Exhaustive catalog of all 93 Go packages and 689 production files with exact LOC, AST complexity, and exported symbols
- [Interfaces](reference/interfaces.md) — Core domain, polymorphic service, HTTP API, runner, routing, gate persistence, and wire contracts (230 exported interfaces)
- [Data Models](reference/data-models.md) — All 49 structs in `internal/models/` plus execution/routing/gate models grouped by business domain
- [API Reference](reference/api-reference.md) — Complete 40+ HTTP REST, Viewer, Mutation, and Edit endpoint reference plus CLI `--json` / `--field` / exit-code contract

### Behavior (`behavior/`)
- [Business Logic](behavior/business-logic.md) — All 7 business domains, invariants, workflow 2.x rules, claims, sprints, questions, and routing/gates
- [Workflows](behavior/workflows.md) — End-to-end sequence flows for status transitions/cascades, `shark next`, `shark run`, `shark plan`, sprint close/carryover, and questions
- [Decision Logic](behavior/decision-logic.md) — State machines (7-state attempt lifecycle, Question states), 7-level routing precedence, guard/admission trees, and config toggles
- [Error Handling](behavior/error-handling.md) — 4-layer error hierarchy, exit codes `0–4`, recovery/resilience patterns, validation boundaries, and logging/telemetry behavior

### Visual Documentation (`diagrams/`)
- **Structural:** [Component Diagram](diagrams/structural/component-diagram.md) · [Class Diagrams](diagrams/structural/class-diagrams.md) · [Package Dependencies](diagrams/structural/package-dependencies.md)
- **Behavioral:** [Sequence Diagrams](diagrams/behavioral/sequence-diagrams.md) · [Activity Diagrams](diagrams/behavioral/activity-diagrams.md)
- **Data Flow:** [Data & Synchronization Flow](diagrams/data-flow/data-sync-flow.md) · [Request Flow (CLI & HTTP)](diagrams/data-flow/request-flow.md)
- **Architecture:** [Deployment Diagram](diagrams/architecture/deployment-diagram.md) · [CI/CD Pipeline](diagrams/architecture/cicd-pipeline.md) · [Environment Topology](diagrams/architecture/environment-topology.md)

### Technical Debt (`technical-debt/`)
- [Technical Debt Summary](technical-debt/summary.md) — Master catalog of all 24 items (`TD-01`–`TD-24`) by severity and category
- [Outdated Components](technical-debt/outdated-components.md) — Live version comparison for direct/transitive Go modules, frontend CDN scripts, and CI actions
- [Security Vulnerabilities](technical-debt/security-vulnerabilities.md) — 10 evidence-backed security findings (`SEC-01`–`SEC-10`, OWASP/CWE) plus verified strong security controls
- [Maintenance Burden](technical-debt/maintenance-burden.md) — God modules, duplicated parallel paths, boundary leaks, testing gaps, and operational friction
- [Remediation Plan](technical-debt/remediation-plan.md) — 18 prioritized, independently executable action items across Phases 0–4

### Code Quality (`analysis/`)
- [Code Metrics](analysis/code-metrics.md) — Exact LOC by language, package breakdown, test ratios, and zero-test packages
- [Complexity Analysis](analysis/complexity-analysis.md) — Go AST analysis of 5,849 functions: cyclomatic complexity, length, nesting depth, and hotspots
- [Dependency Analysis](analysis/dependency-analysis.md) — Freshness distribution, heavy transitive trees (`pterm` 99, `otel` 91, near-unused `viper` 33), and DAG health
- [Security Patterns](analysis/security-patterns.md) — Cross-cutting audit of authentication, authorization, encryption, validation, audit logging, and secrets management

### Migration & Modernization Readiness (`migration/`)
- [Component Order](migration/component-order.md) — Dependency-ordered 7-wave (`Wave 0`–`Wave 6`) modernization roadmap
- [Test Specifications](migration/test-specifications.md) — Unit, integration, contract, and Playwright E2E test requirements per wave
- [Validation Criteria](migration/validation-criteria.md) — Acceptance criteria, performance targets, SQLite integrity queries, and rollback procedures

### Specialized Documentation (`specialized/`)
- [SQLite & Turso Schema](specialized/database/sqlite-turso-schema.md) — Complete Schema v36 reference (25 tables, FTS5, 9 views, triggers, migrations, dual drivers)
- [CI/CD Pipeline](specialized/infrastructure/cicd-pipeline.md) — GitHub Actions CI/Release jobs, GoReleaser v2 matrix, and local `Makefile` automation
- [Environment Configuration](specialized/infrastructure/environment-configuration.md) — `.sharkconfig.json` schema, environment variable matrix, and OTel/slog observability
- [Search Index, Content Bundle & AI Harnesses](specialized/search-and-content-bundle.md) — FTS5 search, embedded `shark-data` 3-tier overrides, and Claude/Codex/Copilot CLI integrations
