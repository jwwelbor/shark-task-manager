# System Components

> Part of the Shark Task Manager Brownfield Analysis
> Generated: 2026-12-20T17:42:00-06:00

This document catalogs every major architectural component of **Shark Task Manager**, derived directly from the 93 Go packages and embedded assets in the repository.

---

## 1. CLI Presentation & Command Layer

- **Packages:** `cmd/shark`, `internal/cli`, `internal/cli/commands`, `internal/cli/scope`
- **Technology:** Go 1.25.0, Cobra `v1.10.2`, Viper `v1.21.0`, pterm `v0.12.82`
- **Size:** 181 production files / 41,548 LOC · 285 test files / 82,168 LOC
- **Purpose:** Provides the primary developer and AI-agent CLI interface (43 registered top-level commands, 205 Cobra commands total) with dual human-readable table/color output and machine-readable `--json` / `--field` extraction.
- **Responsibilities:**
  - Command routing across three groups (`inspect`, `manage`, `advanced`) plus ungrouped workflow/orchestration commands (`claim`, `release`, `heartbeat`, `link`, `next`, `plan`, `run`, `tags`, `web`).
  - Process-wide lazy singleton lifecycle for DB, services, workflow, and observability (`internal/cli/*_global.go`).
  - Exit-code normalization (`0` success, `1` error/not-found, `2` DB failure, `3` state conflict, `4` `--field` not found) via `cmd/shark/main.go`.
  - Thin dispatch adapters for `shark next`, `shark plan`, and `shark run` (including in-memory `planOverlay` previewing).
- **Key Entry Points:** `cmd/shark/main.go:main`, `internal/cli/root.go:RootCmd`, `internal/cli/commands/next.go:runNext`, `internal/cli/commands/plan.go:runPlan`, `internal/cli/commands/run_session.go:runRun`
- **Interfaces Exposed:** CLI binary contract (`--json`, `--field`, exit codes 0–4), `cli.Get*Service()` accessors, `cli.OutputJSON`, `cli.ErrorJSON`.
- **Dependencies:** `internal/services`, `internal/runner`, `internal/routing`, `internal/gatepersist`, `internal/viewer/server`, `internal/workflow`, `internal/config`, `internal/dbinit`, `internal/observability`, `internal/models`, `internal/keys`, `internal/templates`, `internal/sharkdata` (fan-out: 35 packages in `internal/cli/commands`).

---

## 2. HTTP REST API & Embedded Web Viewer

- **Packages:** `cmd/server`, `internal/api`, `internal/api/transitionerror`, `internal/api/viewer`, `internal/viewer`, `internal/viewer/server`
- **Technology:** Go stdlib `net/http` (Go 1.22+ `ServeMux`), `otelhttp v0.67.0`, `//go:embed` vanilla HTML/CSS/ES6+ SPA (`internal/viewer/assets/viewer.html`, 8,841 LOC)
- **Size:** 20 production files / 4,075 LOC Go + 8,841 LOC HTML/JS/CSS · 50 test files / 13,826 LOC
- **Purpose:** Serves the browser-based Shark Status Viewer SPA and HTTP JSON APIs for reading, navigating, editing specs, and transitioning entities.
- **Responsibilities:**
  - REST CRUD + transition endpoints for Epics, Features, Tasks, and Questions (`/api/v1/{epics,features,tasks,questions}`).
  - Viewer read/analytics/folder/file/sprint endpoints (`/api/v1/viewer/*`), viewer mutation endpoints (`PATCH/POST/DELETE /api/v1/viewer/...`), and local markdown file editing (`PUT /api/v1/edit/file`).
  - Loopback-restricted CORS middleware (`WithLocalCORS`), `otelhttp` HTTP tracing, shared `ServiceContainer` wiring (`internal/viewer/server/wire.go`), and 30s graceful shutdown.
- **Key Entry Points:** `cmd/server/main.go:main`, `internal/viewer/server/server.go:StartServer`, `internal/viewer/server/wire.go:WireServices`, `internal/api/{epic,feature,task,question}_handler.go`, `internal/api/viewer/{handler,mutation_handler,edit_handler}.go`
- **Interfaces Exposed:** 40+ HTTP routes, `viewerserver.StartServer(ctx, opts)` (reused by `shark web` and `cmd/server`).
- **Dependencies:** `internal/services`, `internal/models`, `internal/dbinit`, `internal/repository`, `internal/workflow`, `internal/observability`, `internal/config`.

---

## 3. Core Business Services

- **Packages:** `internal/services`, `internal/taskcreation`, `internal/status`, `internal/progress`, `internal/validation`, `internal/dependency`
- **Technology:** Go 1.25.0
- **Size:** 144 production files / 36,866 LOC · 148 test files / 80,261 LOC
- **Purpose:** Encapsulates all domain business rules, entity lifecycle management, workflow transition pipelines, progress rollups, sprint governance, question blocking, and read-model projections.
- **Responsibilities:**
  - Polymorphic status transition engine (`EntityService`, `EntityRegistry`, `entityAdapter[PT, S]`) with advance guards, disposition guards, rejection notes, and atomic parent-aggregate recalculation (`AggregateMutationCoordinator`).
  - Per-entity CRUD & lifecycle services (`TaskService`, `EpicService`, `FeatureService`, `BugService`, `ChangeCardService`, `TechDebtService`, `IdeaService`, `QuestionService`, `SprintService`, `ClaimService`).
  - Planning & dispatch read-models (`PortfolioAdviceService`, `PortfolioPlanningService`, `PlanHierarchyService`, `StandalonePlanningService`, `SprintAdmissionService`, `CascadeService`).
  - Viewer aggregation & safe file editing (`ViewerService`, `EditService`), notes/context/document/relationship/tag/search/resume/analytics services.
- **Key Entry Points:** `internal/services/entity_service.go`, `entity_transition.go`, `task_service.go`, `sprint_service.go`, `viewer_service.go`, `question_service.go`, `claim_service.go`, `plan_hierarchy_service.go`, `internal/taskcreation/creator.go`
- **Interfaces Exposed:** 141 exported interfaces in `internal/services` (predominantly consumer-side narrow repository/collaborator interfaces plus `EntityRepository`, `EntityTxRepository`).
- **Dependencies:** `internal/models`, `internal/workflow`, `internal/repository`, `internal/config`, `internal/templates`, `internal/keys`, `internal/slug`, `internal/entitytype`, `internal/fileops`, `internal/research`, `internal/gateresult`, `internal/inlineattest`, `internal/attemptjournal`, `internal/sharkdata` (fan-out: 32 packages).

---

## 4. Workflow, Action & Template Configuration Engine

- **Packages:** `internal/workflow`, `internal/config`, `internal/config/workflow`, `internal/config/action`, `internal/config/template`, `internal/config/validation`, `internal/templates`, `internal/sharkdata`, `internal/patterns`, `internal/research`
- **Technology:** Go 1.25.0, `gopkg.in/yaml.v3`, stdlib `text/template`, `//go:embed`
- **Size:** 58 production files / 14,799 LOC · 107 test files / 35,082 LOC
- **Purpose:** Loads `.sharkconfig.json` and per-entity route-based YAML workflows (Shark 2.x), resolves orchestrator actions, renders prompt templates with `{{include:}}`/`{{augment:}}` skill inlining, and manages the embedded `shark-data` bundle.
- **Responsibilities:**
  - Strict YAML workflow schema parsing, `DeriveLegacy()` projection, `outcome_roles` / `gate_result_v1` validation, named selector disambiguation (`primary: true`), parking-step rules, and alias normalization.
  - Three-tier content resolution (`overrides/` -> disk `shark-data/` -> embedded `sharkdata.ReadEmbedded`) for prompts, skills, agent personas, file templates, and research recipes.
  - Two-pass prompt rendering (`OrchestratorRenderer` + `RenderAndLintAgentBody`) with strict fail-fast linting on unrendered `<token>` placeholders.
  - Bundle lifecycle (`Init`, `Upgrade`, `Validate`, 5-state override drift classification).
- **Key Entry Points:** `internal/workflow/service.go`, `internal/config/manager.go`, `internal/config/workflow/schema.go`, `internal/config/action/service.go`, `internal/templates/orchestrator_renderer.go`, `internal/sharkdata/embed.go`
- **Interfaces Exposed:** `action.ActionService`, `templates.IncludeResolver`, `config.Manager`, `workflow.Service`.
- **Dependencies:** `internal/models`, `internal/entitytype`, `internal/gateresult`, `internal/projectdocs`, `internal/sharkdata` (zero internal deps).

---

## 5. Autonomous Runner & Agent Dispatch Engine

- **Packages:** `internal/runner`, `internal/runner/integration_test`, `internal/gitutil`, `internal/attemptjournal`, `internal/inlineattest`, `internal/workercontrol`
- **Technology:** Go 1.25.0, `os/exec` subprocess management, Unix `flock` / process groups, `crypto/ed25519`
- **Size:** 69 production files / 15,317 LOC · 143 test files / 30,702 LOC
- **Purpose:** Executes `shark run <key>` — driving an entity across workflow stages by dispatching external AI CLI agents, isolating edits in Git worktrees, journaling attempts on disk, enforcing review independence and anti-looping guards, and ingesting structured or legacy results.
- **Responsibilities:**
  - `RunController` stage loop (`pause`, `archive`, `advance_status`, `cascade`, `spawn_agent`, `check_or_resume`), dispatch budgets, and Gate B pre-dispatch revalidation.
  - Subprocess dispatchers (`ClaudeDispatcher`, `CodexDispatcher`, `CopilotDispatcher`) with process-group kill on timeout/cancellation, 256 KiB output capping, secret stripping, and diagnostic redaction.
  - Closed 7-state `AttemptRecord` disk journal (`.shark/runs/<run_id>/attempts/*.json`), dual `flock` concurrency control, crash reconciliation, `rework-candidate/v3` checkout hashing, and parent-only Ed25519 inline attestation receipts.
  - `LivenessRecorder` (`run.log` NDJSON/text + 10s heartbeats) and agent transcript capture.
- **Key Entry Points:** `internal/runner/controller.go:NewRunController`, `controller_run.go:Run`, `dispatcher.go`, `worktree.go`, `attempt_record.go`, `review_admission.go`
- **Interfaces Exposed:** `AgentDispatcher`, `RouteAwareDispatcher`, `DispatchPreflighter`, `WorktreeCreator`, `EntityTransitioner`, `PromptAssembler`, `GateIngestDeps` (11 interfaces in `internal/runner`).
- **Dependencies:** `internal/routing`, `internal/gatepersist`, `internal/gateresult`, `internal/gaterun`, `internal/attemptjournal`, `internal/inlineattest`, `internal/workercontrol`, `internal/services`, `internal/config/action`, `internal/workflow`, `internal/gitutil`, `internal/models`.

---

## 6. Multi-Harness Model Routing Subsystem (E41)

- **Packages:** `internal/routing`, `internal/routing/inventory`
- **Technology:** Pure Go 1.25.0 (core) + `os/exec` probing (`inventory`)
- **Size:** 23 production files / 5,850 LOC · 18 test files / 4,175 LOC
- **Purpose:** Deterministically resolves which AI harness, provider, model, effort level, instruction level, and fallback chain should execute each workflow step, and verifies frozen routing plans for reproducible benchmark/production runs.
- **Responsibilities:**
  - Strict `schema_version: 1` routing document parsing and validation.
  - 7-level precedence route resolution emitting SHA-256-digested `RoutePlan` (`route-plan/v1`).
  - Gate A static validation (`inline/v1` admissibility, entitlement, effort compatibility, independent-review feasibility).
  - Frozen plan bundle export/verification (`FrozenPlanBundle`), E40 `1.0` profile import, and `.shark/harness-inventory.json` probing (`--version` + Codex `app-server --stdio` JSON-RPC).
- **Key Entry Points:** `internal/routing/resolve.go:ResolveExecution`, `gate_a.go:EvaluateGateAPlan`, `frozen_bundle.go:BuildFrozenPlanBundle`, `inventory/prober.go:ExecHarnessProber`
- **Interfaces Exposed:** `InventoryByteStore`, `HarnessProber`, `CatalogProber`.
- **Dependencies:** `internal/routing` has only 1 internal dependency (`internal/gateresult` or `internal/config` leaf); `internal/routing/inventory` depends solely on `internal/routing`.

---

## 7. Quality Gate Contract & Persistence

- **Packages:** `internal/gateresult`, `internal/gaterun`, `internal/gatepersist`
- **Technology:** Go 1.25.0, `database/sql` transactional coordination
- **Size:** 16 production files / 2,927 LOC · 22 test files / 4,083 LOC
- **Purpose:** Implements the `gate_result_v1` structured worker outcome contract and guarantees atomic, idempotent SQLite persistence of gate summaries, review findings, child kickbacks, and guarded status transitions.
- **Responsibilities:**
  - Bounded JSON decoding (`MaxTotalBytes = 256 KiB`, `MaxCollectionItems = 100`), duplicate-key rejection, and outcome-role validation (`success`, `route_rework`, `kickback_rework`, `blocked`, `hold`, `cancelled`).
  - Single-transaction orchestration (`gatepersist.Coordinator.Persist`) combining notes, child `TransitionReviewReworkWithTx`, main entity transition, `PreCommitVerifier`, post-commit FTS5 callbacks, and two-phase lease retirement.
  - Operation digesting and replay/conflict detection via `entity_notes` metadata.
- **Key Entry Points:** `internal/gateresult/gateresult.go:Decode`, `internal/gatepersist/coordinator.go:Persist`
- **Interfaces Exposed:** 22 narrow collaborator interfaces in `internal/gatepersist` (`StatusTxTransitioner`, `TxBeginner`, `NoteTxWriter`, `ClaimReleaser`, etc.).
- **Dependencies:** `internal/services`, `internal/models`, `internal/gateresult`, `internal/gaterun`, `internal/repository/repoerr`.

---

## 8. Persistence, Schema & Repository Layer

- **Packages:** `internal/db`, `internal/dbinit`, `internal/repository` + 25 subpackages, `internal/searchindex`, `cmd/dbdump`, `cmd/dbrestore`
- **Technology:** Go `database/sql`, `modernc.org/sqlite v1.47.0`, `libsql-client-go`
- **Size:** 103 production files / 25,795 LOC · 120 test files / 45,250 LOC
- **Purpose:** Owns database initialization, SQLite/Turso driver abstraction, Schema v36 DDL and migration lifecycle, daily local backups, FTS5 search indexing, and all SQL CRUD/query repositories.
- **Responsibilities:**
  - Cloud-aware `dbinit.Init` routing between local WAL/IMMEDIATE SQLite (with `.shark-backups/` rotation) and remote Turso/libSQL.
  - 25 active tables, 1 FTS5 virtual table (`entity_search_fts`), 9 SQL views (including JSON-aggregating `*_display_data` views), and 36 versions of incremental migrations.
  - Per-entity and cross-cutting repositories re-exported through `internal/repository/aliases.go`, sharing `dbconn.DB`, `repoerr`, and `repoutil` (OTel spans).
- **Key Entry Points:** `internal/dbinit/init.go:Init`, `internal/db/db.go:ApplySchemaIfNeeded`, `internal/repository/aliases.go`, `internal/repository/dbconn/db.go`
- **Interfaces Exposed:** `db.Database`, `db.Tx`, `dbconn.QueryExecutor`, repository structs and `repoerr` error sentinels.
- **Dependencies:** `internal/models`, `internal/keys`, `internal/slug`, `internal/entitytype`, `internal/searchindex`, `internal/projectroot`.

---

## 9. Shared Domain Primitives, Filesystem & Observability

- **Packages:** `internal/models`, `internal/keys`, `internal/slug`, `internal/entitytype`, `internal/observability`, `internal/fileops`, `internal/filelength`, `internal/pathresolver`, `internal/pathutil`, `internal/projectroot`, `internal/projectdocs`, `internal/parser`, `internal/formatters`, `internal/view`, `internal/init`, `internal/utils`
- **Technology:** Go 1.25.0, OpenTelemetry SDK `v1.42.0`, stdlib `log/slog`
- **Size:** 63 production files / 8,828 LOC · 63 test files / 15,759 LOC
- **Purpose:** Provides zero- or low-dependency domain types (`internal/models`, fan-in=44), dual-key/slug parsing, atomic markdown file I/O, project-root discovery, frontmatter parsing, and OpenTelemetry + `slog` telemetry.
- **Key Entry Points:** `internal/models/entity.go`, `internal/keys/service.go:Parse`, `internal/fileops/writer.go`, `internal/observability/provider.go:InitProvider`, `internal/observability/logger.go:InitLoggerWithRoot`.

---

## Related Documents

- [System Overview](system-overview.md)
- [Dependencies](dependencies.md)
- [Program Structure](../reference/program-structure.md)
- [Interfaces](../reference/interfaces.md)
