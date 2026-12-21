# Shark Task Manager — Project Overview

> Part of the Shark Task Manager Brownfield Analysis
> Generated: 2026-12-20T17:35:00-06:00

## Executive Summary

**Shark Task Manager** (`github.com/jwwelbor/shark-task-manager`) is a Go-based CLI, local HTTP API, and embedded single-page web viewer for managing software engineering work with AI-driven, route-based development workflows. It models a hierarchical work breakdown (**Epics → Features → Tasks**) alongside standalone operational entities (**Bugs**, **Change-Cards**, **Tech-Debt**, **Ideas**, **Questions**, and **Sprints**), persists state in local SQLite or Turso/libSQL cloud databases, and orchestrates AI coding agents through YAML-defined per-entity workflows, work leases (claims), multi-harness model routing, quality gates, and an embedded `shark-data` bundle.

- **Repository Snapshot:** commit `c2099442` (`2026-12-20`, 1,273 commits, latest tag `v2.0.1`)
- **Project Type:** **Modular Monolith** (single Go module compiling 4 binaries — `shark`, `server`, `dbdump`, `dbrestore` — plus an embedded 8,841-line HTML/CSS/JS viewer SPA, an embedded `shark-data` workflow/skill/agent bundle, host-side `skills/` definitions, and an E40 benchmark harness under `bench/`)
- **Initiative Posture:** `modernize` (`estate: brownfield`, `brownfield_depth: comprehensive`)
- **Codebase Scale:** 93 Go packages · 689 Go production files (156,059 LOC) · 1,065 Go test files (333,951 LOC) · **2.14x test-to-production LOC ratio**

---

## Key Statistics

### Language Breakdown (Active Repository Workspace)

*Excludes `.git`, `.claude`, `.worktrees`, `.shark-run-worktrees`, `dev-artifacts`, `graphify-out`, `bin`, `tmp`, and `.shark`.*

| Language | Files | Lines of Code | Notes |
|---|---:|---:|---|
| Markdown | 6,129 | 1,002,651 | Planning specs (`docs/plan/`), guides, embedded `shark-data` skills/agents, `skills/` |
| Go (total) | 1,800 | 501,239 | 705 prod files (156,805 LOC) + 1,095 test files (344,434 LOC) across all dirs |
| Go (module `./...`) | 1,754 | 490,010 | 93 packages: 689 prod files (156,059 LOC) + 1,065 test files (333,951 LOC) |
| Shell (`.sh`) | 180 | 81,277 | Benchmark scripts (`bench/`), release/lint/migration helper scripts (`scripts/`) |
| JSON | 414 | 31,293 | `.sharkconfig.json`, benchmark fixtures/profiles/manifests, test fixtures |
| Python | 87 | 19,764 | Benchmark evaluation/replay harnesses (`bench/`), migration helpers (`scripts/`) |
| HTML | 2 | 9,563 | Embedded SPA (`internal/viewer/assets/viewer.html`, 8,841 LOC / 314 KB) |
| YAML (`.yaml`/`.yml`) | 104 | 7,412 | Per-entity workflow configs, GitHub Actions, `.goreleaser.yml`, `.golangci*.yml`, bench registries |
| PowerShell (`.ps1`) | 2 | 741 | Windows Scoop/release verification (`scripts/test-scoop.ps1`, `scripts/verify-release.ps1`) |
| TOML / SQL / JS | 6 | 159 | `.air.toml`, `playwright.config.js`, SQL fixtures |

### Go Codebase Health Snapshot

| Metric | Value | Source |
|---|---:|---|
| Go toolchain requirement | `go 1.25.0` (built/analyzed on `go1.26.0`) | `go.mod` |
| Total Go packages (`go list ./...`) | 93 | `go list -json ./...` |
| Direct / indirect Go modules | 22 direct / 100 indirect (122 total) | `go.mod`, `go list -m all` |
| Exported Go interfaces | 230 | AST/source scan of `internal/` |
| Domain model structs (`internal/models`) | 49 | `internal/models/*.go` |
| CLI Cobra commands | 205 | `internal/cli/**/*.go` |
| HTTP endpoints (REST + Viewer) | 40+ | `internal/api/`, `internal/api/viewer/`, `internal/viewer/server/` |
| Production functions analyzed | 5,849 | Go AST analysis (`cmd/`, `internal/`, `scripts/`) |
| Average production file size | 226.5 LOC | `go list -json ./...` |
| Production files > 500 LOC / > 1,000 LOC | 32 / 8 | Max: `internal/db/db.go` (5,379 LOC) |
| Functions with cyclomatic complexity > 10 / > 20 | 211 / 48 | Max: `runPreQuestionMigrations` (C=81, 416 LOC) |

---

## Technology Stack

| Layer | Technology | Version (`go.mod` / repo) | Evidence |
|---|---|---|---|
| **Language & Runtime** | Go | `1.25.0` | `go.mod` line 3 |
| **CLI Framework** | Cobra + Viper + pterm | `cobra v1.10.2`, `viper v1.21.0`, `pterm v0.12.82` | `go.mod` lines 8–10 |
| **HTTP Server** | Go stdlib `net/http` (`http.ServeMux` Go 1.22+ method routing) | stdlib | `internal/viewer/server/server.go`, `internal/api/*_handler.go` |
| **Web Frontend** | Single-file vanilla HTML/CSS/JS SPA + CDN (`marked`, `mermaid@10`, `svg-pan-zoom@3.6.2`) | Embedded (`//go:embed`) | `internal/viewer/assets/viewer.html` (8,841 LOC) |
| **Local Database** | Pure-Go SQLite (`modernc.org/sqlite`) | `v1.47.0` | `go.mod` line 27, `internal/db/sqlite_driver.go` |
| **Cloud Database** | Turso / libSQL (`github.com/tursodatabase/libsql-client-go`) | `v0.0.0-20251219100830-236aa1ff8acc` | `go.mod` line 12, `internal/db/turso_driver.go` |
| **Observability** | OpenTelemetry Go SDK (`otel`, `otelhttp`, OTLP gRPC, stdout) + `log/slog` | `otel v1.42.0`, `otelhttp v0.67.0` | `go.mod` lines 13–22, `internal/observability/` |
| **Config & Serialization** | `gopkg.in/yaml.v3`, stdlib `encoding/json` | `yaml.v3 v3.0.1` | `go.mod` line 26, `internal/config/` |
| **Testing** | Go `testing` + `github.com/stretchr/testify` + Playwright config | `testify v1.11.1` | `go.mod` line 11, `playwright.config.js` |
| **Build, Lint & Release** | `Makefile`, `golangci-lint` v2 (`.golangci.yml` + `.golangci-limits.yml`), GoReleaser v2, GitHub Actions, Air | GoReleaser `~> v2`, `golangci-lint v2.9.0` | `Makefile`, `.github/workflows/*.yml`, `.goreleaser.yml`, `.air.toml` |

---

## Build Systems, Configuration & CI/CD Inventory

| Artifact | Purpose | Path |
|---|---|---|
| Go module manifest | Dependencies & Go 1.25.0 version pin | `go.mod`, `go.sum` |
| Build automation | Targets: `build`, `shark`, `install-shark`, `test`, `test-bench`, `lint`, `check-file-length`, `fmt`, `vet` | `Makefile` |
| Hot-reload dev config | Local `air` file watcher for server development | `.air.toml` |
| Linter configuration | Standard linters + strict `funlen` (50 lines) / `gocyclo` (10) gate for code changed since commit `4745edab` | `.golangci.yml`, `.golangci-limits.yml` |
| File-length gate | Enforces 500-line ceiling on changed Go files | `scripts/check_file_length.go`, `internal/filelength/` |
| Runtime config | Database backend/URL, observability, rejection reason, size/tag requirements | `.sharkconfig.json` |
| CI pipeline | 4 jobs (`test` + E40 bench contracts, cross-OS `build` matrix, 4-pass `lint`, `ci-success`) | `.github/workflows/ci.yml` |
| Release pipeline | Tag-triggered (`v*`) tests + GoReleaser v2 multi-platform archives, `.deb`/`.rpm`, Homebrew & Scoop | `.github/workflows/release.yml`, `.github/workflows/release-test.yml`, `.goreleaser.yml` |

---

## High-Level Architecture

Shark follows a **layered modular monolith** architecture with two primary entry points (`cmd/shark` CLI and `cmd/server` / `shark web` HTTP server) sharing a single service and repository core:

```
┌────────────────────────────── Entry Points ──────────────────────────────┐
│  cmd/shark (Cobra CLI)    cmd/server & shark web (HTTP API + SPA Viewer) │
│  cmd/dbdump & cmd/dbrestore (Turso/SQLite backup & restore utilities)    │
└──────────────────┬───────────────────────────────┬───────────────────────┘
                   ▼                               ▼
┌────────────────────────────── Presentation ──────────────────────────────┐
│  internal/cli + internal/cli/commands (205 commands, global singletons)  │
│  internal/api + internal/api/viewer + internal/viewer/{server,assets}    │
└──────────────────────────────────┬───────────────────────────────────────┘
                                   ▼
┌────────────────────── Business Logic & Orchestration ────────────────────┐
│  internal/services (123 files, 32.1k LOC) · internal/workflow            │
│  internal/runner (agent execution) · internal/routing (multi-harness)    │
│  internal/gatepersist · internal/gateresult · internal/gaterun           │
│  internal/taskcreation · internal/status · internal/templates            │
└──────────────────────────────────┬───────────────────────────────────────┘
                                   ▼
┌─────────────────────────── Domain & Persistence ─────────────────────────┐
│  internal/models (49 structs, fan-in=44) · internal/keys · internal/slug │
│  internal/repository/{25 subpackages} · internal/db (SQLite & Turso)     │
│  internal/sharkdata (//go:embed default workflows/skills/agents)         │
└──────────────────────────────────────────────────────────────────────────┘
```

For full architectural diagrams, component breakdowns, and dependency matrices, see [System Overview](architecture/system-overview.md) and [Components](architecture/components.md).

---

## Module & Package Inventory

### Executables (`cmd/`)

| Package | Category | Prod Files | Prod LOC | Test Files | Purpose |
|---|---|---:|---:|---:|---|
| `cmd/shark` | Application | 1 | 113 | 1 | Main CLI entry point (`shark`), version injection, structured JSON/text exit-code handling |
| `cmd/server` | Application | 2 | 93 | 2 | Standalone HTTP API + Viewer server entry point (`127.0.0.1:8080`), OTel & signal lifecycle |
| `cmd/dbdump` | Infrastructure | 1 | 169 | 1 | Dumps configured Turso/libSQL database to a local SQLite snapshot |
| `cmd/dbrestore` | Infrastructure | 1 | 54 | 1 | Restores SQLite dump back to configured database backend |

### Core Application Packages (`internal/`)

| Package Group | Category | Packages | Prod Files | Prod LOC | Test Files | Test LOC | Primary Responsibility |
|---|---|---:|---:|---:|---:|---:|---|
| `internal/cli` + `commands` + `scope` | Application | 3 | 180 | 41,435 | 284 | 82,154 | Cobra CLI tree (205 cmds), global DB/service wiring, JSON/table/field formatting, scope parsing |
| `internal/services` | Application | 1 | 123 | 32,140 | 128 | 70,735 | Core business services: polymorphic `EntityService`, CRUD, transitions, cascades, planning, sprints, viewer, questions |
| `internal/runner` (+ `integration_test`) | Application | 2 | 60 | 13,741 | 136 | 29,747 | Autonomous `shark run` controller, worktree isolation, AI CLI agent dispatchers, stage execution & logging |
| `internal/repository` + 25 subpackages | Infrastructure | 26 | 87 | 16,668 | 93 | 35,342 | Data-access facade + per-entity/feature SQL repositories (`task`, `sprint`, `feature`, `epic`, `bug`, `change`, `techdebt`, `idea`, `question`, `claim`, `worksession`, `tag`, `note`, `entityrel`, `entityhistory`, `entitydoc`, `portfolio`, `planhierarchy`, etc.) |
| `internal/db` + `internal/dbinit` | Infrastructure | 2 | 13 | 8,699 | 25 | 9,774 | Dual SQLite/Turso driver abstraction, schema creation, incremental migrations, slug backfill, cloud-aware init |
| `internal/config` + 4 subpackages | Configuration | 5 | 34 | 8,286 | 56 | 20,108 | `.sharkconfig.json` manager, workflow YAML v2 loader/validator, action/routing definitions, template config |
| `internal/routing` + `inventory` | Application | 2 | 23 | 5,850 | 18 | 4,175 | Multi-harness model routing (E41), harness binary probing, frozen routing plans, routing profiles |
| `internal/api` + `viewer` + `transitionerror` | Application | 3 | 14 | 3,060 | 14 | 5,994 | REST API handlers (`/api/v1/{epics,features,tasks,questions}`), read/edit viewer API handlers, CORS |
| `internal/gatepersist` + `gateresult` + `gaterun` | Application | 3 | 16 | 2,927 | 22 | 4,083 | Parent-owned quality gate execution, `GateResult` v1 model, durable gate persistence & run IDs |
| `internal/models` | Shared/Library | 1 | 27 | 2,922 | 18 | 4,738 | Pure domain structs & enums (49 structs, 0 internal deps, highest fan-in: 44 packages) |
| `internal/sharkdata` | Shared/Library | 1 | 4 | 2,271 | 13 | 4,109 | `//go:embed` canonical `shark-data/` bundle (default workflows, agents, skills, templates) & resolution |
| `internal/status` + `progress` | Shared/Library | 2 | 11 | 2,114 | 8 | 5,199 | Status calculation, rollups, dashboard formatting, weighted progress math |
| `internal/patterns` | Shared/Library | 1 | 8 | 1,510 | 8 | 2,869 | Regex/filename pattern matching, extraction, and generation for docs & keys |
| `internal/templates` | Shared/Library | 1 | 6 | 1,390 | 22 | 5,603 | Go `text/template` prompt & markdown rendering, `{{include:}}` skill inlining |
| `internal/viewer` + `viewer/server` | Application | 2 | 4 | 922 | 34 | 7,521 | Embedded 8,841-line `viewer.html` SPA + loopback HTTP server startup, wiring & graceful shutdown |
| `internal/workflow` | Application | 1 | 3 | 931 | 6 | 2,195 | Centralized workflow transition, level, and outcome routing service |
| `internal/taskcreation` | Application | 1 | 3 | 907 | 4 | 2,317 | Task key generation, file creation, and transactional task authoring |
| `internal/observability` | Infrastructure | 1 | 5 | 714 | 6 | 1,143 | OpenTelemetry tracing/metrics initialization (OTLP gRPC / stdout) and structured `slog` logging |
| `internal/keys` + `slug` + `entitytype` | Shared/Library | 3 | 6 | 843 | 4 | 1,764 | Dual numeric/slugged key parsing, normalization, slug generation, entity-type aliasing |
| `internal/validation` + `dependency` | Shared/Library | 2 | 6 | 805 | 4 | 1,945 | Input/workflow/config validation and circular dependency detection |
| `internal/workercontrol` + `inlineattest` + `attemptjournal` | Application | 3 | 8 | 1,548 | 6 | 876 | Worker lifecycle controls, parent-only Ed25519 inline attestation receipts, attempt journaling |
| `internal/fileops` + `filelength` + `pathresolver` + `pathutil` + `projectroot` + `projectdocs` + `gitutil` | Shared/Library | 7 | 13 | 1,498 | 12 | 2,806 | Atomic file I/O, project root discovery, entity path resolution, git provenance, 500-LOC linter |
| `internal/formatters` + `parser` + `view` + `init` + `research` + `searchindex` + `utils` | Shared/Library | 7 | 21 | 2,323 | 18 | 4,405 | Markdown frontmatter parsing, output formatting, `shark init`, research bundle loader, search index SQL |
| `internal/test` + `researchrig` + `testcapture` | Test | 3 | 6 | 887 | 3 | 396 | Isolated SQLite test DB helpers, workflow fixtures, process-stream capture |

### Non-Core & Supporting Directories

| Directory | Category | Files | Purpose |
|---|---|---:|---|
| `tests/` (`contracts`, `b117witness`, etc.) | Test | 379 | E40 benchmark schema contract tests (`-tags=benchcontracts`, 103 test files / 19,273 LOC) and runtime witness checks |
| `bench/` | Test / Evaluation | 651 | E40 AI-workflow benchmark corpus, adapters, fixture repos, replay engine, retention manifests |
| `skills/` | Configuration / Agent Skills | 64 | Host-side AI coordination skills (`shark-rider`, `shark-attack`) |
| `scripts/` | Infrastructure | 19 | File-length linter (`check_file_length.go`), positional selection linter, DB migration & release verification scripts |
| `docs/` | Documentation | 6,001 | Epic/feature/task specs (`docs/plan/`), CLI reference, user guides, legacy architecture docs (stale) |
| `file_templates/` | Configuration | 2 | Template seeds (including `file_templates/progress.md`) |

---

## Notable Workspace Hygiene Observations (Discovery Baseline)

During the clean workspace scan, several untracked or stale build/runtime artifacts were observed in the repository root that warrant cleanup under the `modernize` posture:

- **Stray compiled binaries in repo root:** `cli.test` (36 MB), `commands.test` (45 MB), `services.test` (31 MB), `sprint.test` (18 MB), `shark` (44 MB), `server` (37 MB), `main` (16 MB), `test-db` (16 MB) — ~243 MB of stale test/app binaries outside `bin/`.
- **Unbounded log file:** `./shark.log` is **145 MB** (configured in `.sharkconfig.json` with `"log_level": "debug"` and no log rotation).
- **Backup & test SQLite files in root:** `shark-tasks_20260801_123641_backup.db`, `test-db.db`, `test-json.db` alongside production `shark-tasks.db`.

---

## Related Documents

- [System Overview](architecture/system-overview.md)
- [Components](architecture/components.md)
- [Dependencies](architecture/dependencies.md)
- [Program Structure](reference/program-structure.md)
- [Executive Technical Debt Report](technical-debt-report.md)
