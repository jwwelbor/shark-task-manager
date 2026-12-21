# Program Structure — Complete Package & File Inventory

> Part of the Shark Task Manager Brownfield Analysis
> Generated: 2026-12-20T17:45:00-06:00

This document catalogs all **93 Go packages** and **689 production Go source files** (`156,059` production LOC, plus `1,065` test files / `333,951` test LOC) discovered via `go list -json ./...`, together with the embedded single-file viewer SPA (`internal/viewer/assets/viewer.html`, 8,841 LOC).

Complexity levels per file are computed from Go AST analysis:
- **Simple:** `LOC <= 150` and max function cyclomatic complexity `C <= 5`
- **Moderate:** `LOC <= 400` and `C <= 12`
- **Complex:** `LOC > 400` or `C > 12`
- **High-Complexity Hotspot:** `LOC > 500` or `C > 20`

---

## `.`

- **Purpose:** Package sharktaskmanager contains module-level documentation.
- **Size:** 1 prod files (5 LOC) · 0 test files (0 LOC) · Fan-in: 0 · Fan-out: 0

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `embedded.go` | 5 | *(functions/helpers)* | Simple (C=1) | Package sharktaskmanager contains module-level documentation. |

## `cmd/dbdump`

- **Purpose:** Command dbdump connects to the configured turso/libsql database and writes a SQL dump (CREATE + INSERT statements) to stdout.
- **Size:** 1 prod files (169 LOC) · 1 test files (25 LOC) · Fan-in: 0 · Fan-out: 0

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `main.go` | 169 | *(functions/helpers)* | Moderate (C=9) | Command dbdump connects to the configured turso/libsql database and writes a |

## `cmd/dbrestore`

- **Purpose:** Go package
- **Size:** 1 prod files (54 LOC) · 1 test files (109 LOC) · Fan-in: 0 · Fan-out: 1

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `main.go` | 54 | *(functions/helpers)* | Moderate (C=7) |  |

## `cmd/server`

- **Purpose:** Go package
- **Size:** 2 prod files (93 LOC) · 2 test files (311 LOC) · Fan-in: 0 · Fan-out: 4

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `main.go` | 67 | *(functions/helpers)* | Moderate (C=6) | serverAddr returns the loopback TCP address to bind. It checks the PORT |
| `services.go` | 26 | *(functions/helpers)* | Simple (C=1) | This file re-exports ServiceContainer and WireServices from |

## `cmd/shark`

- **Purpose:** Go package
- **Size:** 1 prod files (113 LOC) · 1 test files (14 LOC) · Fan-in: 0 · Fan-out: 4

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `main.go` | 113 | *(functions/helpers)* | Moderate (C=6) |  |

## `docs/plan/tech-debt/scripts`

- **Purpose:** Reconcile the current non-terminal Shark tech-debt collection against the 2026-09-16 residual-closure plan.
- **Size:** 1 prod files (194 LOC) · 1 test files (77 LOC) · Fan-in: 0 · Fan-out: 0

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `reconcile-residual-tech-debt.go` | 194 | *(functions/helpers)* | Moderate (C=6) | Reconcile the current non-terminal Shark tech-debt collection against the |

## `internal/api`

- **Purpose:** Package api provides HTTP handlers for the Shark Task Manager REST API.
- **Size:** 5 prod files (1,398 LOC) · 7 test files (1,729 LOC) · Fan-in: 2 · Fan-out: 4

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `common.go` | 98 | `ErrorResponse` | Moderate (C=6) | Package api provides HTTP handlers for the Shark Task Manager REST API. |
| `epic_handler.go` | 222 | `EpicServicer`, `EpicHandler`, `CreateEpicRequest`, `UpdateEpicRequest` | Moderate (C=4) | EpicServicer is the interface that EpicHandler depends on. |
| `feature_handler.go` | 227 | `FeatureServicer`, `FeatureHandler`, `CreateFeatureRequest`, `UpdateFeatureRequest` | Moderate (C=5) | FeatureServicer is the interface that FeatureHandler depends on. |
| `question_handler.go` | 583 | `QuestionServicer`, `QuestionHandler` | Hotspot (C=10) |  |
| `task_handler.go` | 268 | `TaskServicer`, `TaskHandler`, `CreateTaskRequest`, `UpdateTaskRequest`, `TransitionStatusRequest` | Moderate (C=6) | TaskServicer is the interface that TaskHandler depends on. |

## `internal/api/transitionerror`

- **Purpose:** Package transitionerror projects task transition errors shared by HTTP APIs.
- **Size:** 1 prod files (26 LOC) · 0 test files (0 LOC) · Fan-in: 2 · Fan-out: 1

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `dependency_hold.go` | 26 | *(functions/helpers)* | Simple (C=2) | Package transitionerror projects task transition errors shared by HTTP APIs. |

## `internal/api/viewer`

- **Purpose:** Package viewer provides the HTTP handler layer for the read-only dashboard API under /api/v1/viewer/.
- **Size:** 8 prod files (1,636 LOC) · 7 test files (4,265 LOC) · Fan-in: 1 · Fan-out: 5

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `cors.go` | 73 | *(functions/helpers)* | Simple (C=5) | WithLocalCORS is a middleware that adds CORS headers only for requests |
| `edit_handler.go` | 89 | `EditServicer`, `EditHandler` | Moderate (C=7) | editBodySizeLimit is the maximum allowed request body for the edit endpoint. |
| `handler.go` | 620 | `ViewerHandler` | Hotspot (C=12) |  |
| `mutation_errors.go` | 42 | *(functions/helpers)* | Moderate (C=6) | handleMutationServiceError maps a mutation service error to a viewer response. |
| `mutation_handler.go` | 499 | `MutationHandler` | Complex (C=7) | MutationHandler handles viewer write requests for existing viewer entities. |
| `mutation_service.go` | 266 | `EpicMutationServicer`, `FeatureMutationServicer`, `TaskMutationServicer`, `NoteMutationServicer`, `RelationshipMutationServicer`, `EntityResolver` | Moderate (C=10) | EpicMutationServicer is the minimal epic write interface needed by the viewer mutation faç |
| `service.go` | 36 | `ViewerServicer` | Simple (C=1) | Package viewer provides the HTTP handler layer for the read-only dashboard API |
| `types.go` | 11 | *(functions/helpers)* | Simple (C=1) | This file re-exports viewer-facing sprint DTOs from the services package so |

## `internal/attemptjournal`

- **Purpose:** Go package
- **Size:** 3 prod files (475 LOC) · 3 test files (360 LOC) · Fan-in: 3 · Fan-out: 0

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `attempt_journal.go` | 334 | `InlineAttestation`, `CorrelationSnapshot`, `RecordSnapshot` | Moderate (C=10) |  |
| `lock.go` | 71 | `LockGuard` | Simple (C=5) | LockGuard holds deterministic exclusive OS locks over the run journal and checkout. |
| `lock_unix.go` | 70 | *(functions/helpers)* | Moderate (C=7) |  |

## `internal/cli`

- **Purpose:** Go package
- **Size:** 18 prod files (3,177 LOC) · 18 test files (4,460 LOC) · Fan-in: 3 · Fan-out: 23

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `action_config.go` | 17 | *(functions/helpers)* | Simple (C=5) | resolveActionConfigPath resolves the active .sharkconfig.json path, honoring |
| `cli_error.go` | 51 | `CLIError` | Simple (C=3) | CLIError represents a structured error response for JSON output mode. |
| `console_width.go` | 126 | *(functions/helpers)* | Simple (C=3) | CC-036: Configurable console width for CLI list views. |
| `content_input.go` | 46 | *(functions/helpers)* | Moderate (C=8) | ResolveContentInput returns body content to pre-populate a newly created |
| `db_global.go` | 114 | *(functions/helpers)* | Simple (C=5) | dbContainer holds the database connection and its initialization state. |
| `db_helper.go` | 179 | *(functions/helpers)* | Moderate (C=12) | GetDatabaseConfig reads database configuration from .sharkconfig.json |
| `db_init.go` | 68 | *(functions/helpers)* | Moderate (C=7) | initDatabase initializes a cloud-aware database connection. |
| `field.go` | 152 | `FieldNotFoundError` | Moderate (C=8) | FieldNotFoundError indicates that the requested field was not found in the data. |
| `observability_global.go` | 201 | *(functions/helpers)* | Moderate (C=5) |  |
| `output.go` | 85 | *(functions/helpers)* | Moderate (C=7) | FormatEntityCreationMessage formats a human-readable creation message for any |
| `parking_resume_global.go` | 20 | *(functions/helpers)* | Simple (C=2) | GetParkingResumeService returns a ParkingResumeService wired to the global |
| `rework_resume_global.go` | 91 | *(functions/helpers)* | Moderate (C=7) |  |
| `root.go` | 544 | `Config` | Hotspot (C=10) |  |
| `service_accessors.go` | 445 | *(functions/helpers)* | Complex (C=3) |  |
| `services_global.go` | 913 | *(functions/helpers)* | Hotspot (C=5) |  |
| `size_enforcement_global.go` | 15 | *(functions/helpers)* | Simple (C=3) | getSizeEnforcement returns the SizeEnforcementConfig for the current project. |
| `tag_global.go` | 30 | *(functions/helpers)* | Simple (C=4) | GetTagService returns a *TagService wired to the current project's DB. |
| `workflow_global.go` | 80 | *(functions/helpers)* | Simple (C=3) | workflowContainer holds the workflow service and its initialization state. |

## `internal/cli/commands`

- **Purpose:** Package commands contains Shark CLI command implementations.
- **Size:** 160 prod files (38,024 LOC) · 265 test files (77,399 LOC) · Fan-in: 1 · Fan-out: 35

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `admin.go` | 33 | *(functions/helpers)* | Simple (C=1) | adminCmd is the parent command for setup, configuration, and maintenance subcommands. |
| `admin_harness.go` | 166 | *(functions/helpers)* | Moderate (C=10) |  |
| `admin_harness_inline.go` | 243 | *(functions/helpers)* | Moderate (C=5) |  |
| `advance_target.go` | 31 | *(functions/helpers)* | Simple (C=3) | advanceTargetResolver chooses the default target from a parking step. |
| `analytics.go` | 442 | *(functions/helpers)* | Complex (C=15) | dashboardAnalyticsServicer is the minimal interface that the analytics command |
| `bug.go` | 656 | *(functions/helpers)* | Hotspot (C=15) |  |
| `bug_parent_project.go` | 70 | *(functions/helpers)* | Moderate (C=9) |  |
| `cascade.go` | 8 | *(functions/helpers)* | Simple (C=1) | Package commands contains Shark CLI command implementations. |
| `change.go` | 651 | *(functions/helpers)* | Hotspot (C=12) |  |
| `change_card_commands.go` | 124 | *(functions/helpers)* | Moderate (C=12) | runChangeCardGet retrieves and displays a specific change-card. |
| `claim.go` | 289 | *(functions/helpers)* | Moderate (C=7) | claimCmd leases an entity for an agent/session (E35-F03). |
| `claim_routing_gate.go` | 187 | *(functions/helpers)* | Moderate (C=8) |  |
| `cloud.go` | 428 | `CloudStatus` | Complex (C=13) |  |
| `commands.go` | 3 | *(functions/helpers)* | Simple (C=1) | Package commands contains all CLI command definitions |
| `config.go` | 609 | *(functions/helpers)* | Hotspot (C=10) |  |
| `content_bundle.go` | 235 | *(functions/helpers)* | Moderate (C=10) |  |
| `context.go` | 245 | *(functions/helpers)* | Moderate (C=8) | contextCmd is the top-level smart dispatcher for context operations. |
| `context_generic.go` | 203 | *(functions/helpers)* | Complex (C=14) | printContextData prints context data in human-readable format. |
| `create.go` | 426 | *(functions/helpers)* | Complex (C=8) | createCmd is the parent command for creating entities |
| `data_cmd.go` | 76 | *(functions/helpers)* | Moderate (C=8) |  |
| `delete_dispatch.go` | 69 | *(functions/helpers)* | Moderate (C=11) |  |
| `dispatch_prompt.go` | 114 | *(functions/helpers)* | Simple (C=4) | attachAgentBody inlines the agent persona / config above the rendered |
| `entity_tag_cmd.go` | 200 | `EntityKeyResolver` | Moderate (C=4) | entityTagServiceIface is the narrow tag-service surface the entity-tag |
| `epic.go` | 355 | *(functions/helpers)* | Complex (C=13) |  |
| `epic_context.go` | 5 | *(functions/helpers)* | Simple (C=1) |  |
| `epic_helpers.go` | 1065 | `EpicWithProgress`, `FeatureWithDetails`, `EpicTemplateData`, `EpicGetData` | Hotspot (C=32) |  |
| `epic_next_status.go` | 20 | *(functions/helpers)* | Simple (C=1) |  |
| `epic_note.go` | 6 | *(functions/helpers)* | Simple (C=1) |  |
| `epic_resume.go` | 174 | *(functions/helpers)* | Hotspot (C=32) | epicResumeCmd provides comprehensive context for resuming an epic |
| `epic_set_status.go` | 14 | *(functions/helpers)* | Simple (C=1) |  |
| `errors.go` | 189 | *(functions/helpers)* | Moderate (C=7) | InvalidEpicKeyError returns a user-friendly error for invalid epic keys |
| `feature.go` | 354 | *(functions/helpers)* | Moderate (C=8) |  |
| `feature_context.go` | 5 | *(functions/helpers)* | Simple (C=1) |  |
| `feature_helpers.go` | 331 | `FeatureWithTaskCount`, `FeatureListItemJSON`, `FeatureTemplateData` | Moderate (C=7) | feature_helpers.go contains presentation/rendering helpers for feature commands. |
| `feature_helpers_part01.go` | 334 | *(functions/helpers)* | Moderate (C=10) | feature_helpers.go contains presentation/rendering helpers for feature commands. |
| `feature_helpers_part02.go` | 401 | `FeatureGetData` | Complex (C=9) | feature_helpers.go contains presentation/rendering helpers for feature commands. |
| `feature_helpers_part03.go` | 370 | *(functions/helpers)* | Moderate (C=9) | feature_helpers.go contains presentation/rendering helpers for feature commands. |
| `feature_helpers_part04.go` | 134 | *(functions/helpers)* | Moderate (C=10) | feature_helpers.go contains presentation/rendering helpers for feature commands. |
| `feature_next_status.go` | 14 | *(functions/helpers)* | Simple (C=1) |  |
| `feature_note.go` | 6 | *(functions/helpers)* | Simple (C=1) |  |
| `feature_part01.go` | 104 | *(functions/helpers)* | Moderate (C=7) |  |
| `feature_resume.go` | 173 | *(functions/helpers)* | Hotspot (C=32) | featureResumeCmd provides comprehensive context for resuming a feature |
| `feature_set_status.go` | 14 | *(functions/helpers)* | Simple (C=1) |  |
| `file_assignment.go` | 213 | `EpicRepoInterface`, `FeatureRepoInterface`, `TaskRepoInterface`, `FileCollision` | Moderate (C=12) | EpicRepoInterface defines methods needed from EpicRepository for file collision detection |
| `get.go` | 90 | *(functions/helpers)* | Moderate (C=12) | getCmd represents the unified get command |
| `helpers.go` | 1077 | *(functions/helpers)* | Hotspot (C=34) |  |
| `history.go` | 396 | *(functions/helpers)* | Hotspot (C=25) |  |
| `idea.go` | 1007 | *(functions/helpers)* | Hotspot (C=17) |  |
| `init.go` | 147 | *(functions/helpers)* | Moderate (C=9) |  |
| `link.go` | 325 | *(functions/helpers)* | Complex (C=13) |  |
| `list.go` | 193 | *(functions/helpers)* | Complex (C=17) | listCmd represents the unified list command |
| `migrate.go` | 28 | *(functions/helpers)* | Simple (C=1) |  |
| `migrate_backfill_slugs.go` | 190 | *(functions/helpers)* | Moderate (C=8) |  |
| `migrate_statuses.go` | 303 | *(functions/helpers)* | Moderate (C=8) | statusMigrationTarget maps an entity table to the workflow level whose alias |
| `mock_document_repository.go` | 312 | `DocumentRepositoryInterface`, `MockDocumentRepository`, `EpicRepositoryInterface`, `MockEpicRepository`, `FeatureRepositoryInterface`, `MockFeatureRepository` | Moderate (C=4) | DocumentRepositoryInterface defines methods for testing |
| `mock_idea_repository.go` | 84 | `MockIdeaRepository` | Simple (C=2) | MockIdeaRepository is a mock implementation of IdeaRepository for testing |
| `mock_task_repository.go` | 68 | `TaskRepositoryInterface`, `MockTaskRepository` | Moderate (C=9) | TaskRepositoryInterface defines the methods needed for task workflow operations |
| `next.go` | 490 | `NextResponse` | Complex (C=7) | Package commands provides CLI command implementations. |
| `next_action.go` | 266 | *(functions/helpers)* | Moderate (C=8) |  |
| `next_adapters.go` | 148 | *(functions/helpers)* | Simple (C=3) |  |
| `next_cascade.go` | 338 | *(functions/helpers)* | Moderate (C=10) | tryCascadeCandidates owns keyed-next child enumeration and traversal for |
| `next_placeholders.go` | 33 | *(functions/helpers)* | Simple (C=2) | annotateUnresolvedPlaceholders scans resp.Prompt for surviving `<token>` |
| `next_resolve.go` | 463 | *(functions/helpers)* | Complex (C=8) |  |
| `next_routing_gate.go` | 485 | *(functions/helpers)* | Complex (C=9) |  |
| `next_status_generic.go` | 253 | *(functions/helpers)* | Moderate (C=7) |  |
| `note_generic.go` | 199 | *(functions/helpers)* | Moderate (C=9) | articleEntity returns "a <name>" or "an <name>" depending on the first letter. |
| `notes_add_dispatch.go` | 101 | *(functions/helpers)* | Moderate (C=8) | notesAddCmd is the verb-first unified note-add dispatch. It auto-detects the |
| `notes_search.go` | 189 | `NoteSearchResult` | Hotspot (C=24) | notesCmd is the parent command for note search operations |
| `orchestrator_display.go` | 35 | *(functions/helpers)* | Simple (C=4) | displayOrchestratorAction displays the orchestrator action summary in human-readable forma |
| `overrides_cmd.go` | 151 | *(functions/helpers)* | Moderate (C=5) | Package commands provides CLI command implementations. |
| `plan.go` | 899 | `SprintPlanSelectionResponse`, `PortfolioPlanCandidate`, `PortfolioPlanSelectionResponse`, `CandidateEdge`, `CandidateEdgeWarning`, `HierarchyPlanCandidate` | Hotspot (C=9) | Package commands provides CLI command implementations. |
| `plan_overlay.go` | 196 | *(functions/helpers)* | Moderate (C=10) |  |
| `plan_parking.go` | 100 | *(functions/helpers)* | Simple (C=5) | parkingExitTarget decides what an automatic hop from a parking step does |
| `plan_validate.go` | 24 | *(functions/helpers)* | Simple (C=5) | validatePlanTransition loads the entity and applies its live pre-write rules. |
| `progress.go` | 141 | *(functions/helpers)* | Simple (C=5) | progressCmd is the dedicated command for viewing entity progress rollups, |
| `question.go` | 556 | *(functions/helpers)* | Hotspot (C=9) |  |
| `recent.go` | 175 | *(functions/helpers)* | Moderate (C=11) |  |
| `related_docs.go` | 413 | *(functions/helpers)* | Complex (C=8) |  |
| `render_common.go` | 413 | `EntityDisplayOptions` | Complex (C=11) | EntityDisplayOptions configures entity display rendering. |
| `repository_errors.go` | 22 | *(functions/helpers)* | Simple (C=3) | mapRepositoryError adds the CLI exit code for repository errors with a |
| `rework_stop.go` | 86 | *(functions/helpers)* | Moderate (C=6) | reworkStopChecker is the read-only seam keyed next, run and apply-result use |
| `routing.go` | 23 | *(functions/helpers)* | Simple (C=1) | newRoutingCommand constructs the top-level `shark routing` inspection command. |
| `routing_check.go` | 475 | *(functions/helpers)* | Complex (C=10) |  |
| `routing_check_e40.go` | 210 | *(functions/helpers)* | Moderate (C=10) |  |
| `routing_explain.go` | 461 | *(functions/helpers)* | Complex (C=10) |  |
| `routing_explain_e40.go` | 80 | *(functions/helpers)* | Moderate (C=8) |  |
| `routing_input.go` | 442 | *(functions/helpers)* | Complex (C=10) |  |
| `routing_input_workflow.go` | 187 | *(functions/helpers)* | Moderate (C=10) |  |
| `routing_inventory.go` | 46 | *(functions/helpers)* | Moderate (C=7) |  |
| `run.go` | 230 | *(functions/helpers)* | Moderate (C=9) | Package commands provides CLI command implementations. |
| `run_adapters.go` | 240 | *(functions/helpers)* | Moderate (C=9) | setupWorktree creates a git worktree for the given entity key and returns |
| `run_apply_inline.go` | 348 | *(functions/helpers)* | Moderate (C=8) |  |
| `run_apply_inline_admit.go` | 348 | *(functions/helpers)* | Moderate (C=8) |  |
| `run_apply_result.go` | 461 | *(functions/helpers)* | Complex (C=9) | This file implements `shark run <entity-key> --apply-result=<result-file> |
| `run_apply_result_admission.go` | 124 | *(functions/helpers)* | Moderate (C=9) | prepareApplyResultAdmission clones Coordinator for this ingestion call and |
| `run_apply_result_read.go` | 40 | `UnsafePathError` | Simple (C=4) | errSizeLimitExceeded marks a regular file whose content exceeds maxBytes. |
| `run_apply_result_read_unix.go` | 36 | *(functions/helpers)* | Moderate (C=6) |  |
| `run_inline_launch.go` | 324 | *(functions/helpers)* | Moderate (C=6) |  |
| `run_leases.go` | 328 | *(functions/helpers)* | Moderate (C=9) |  |
| `run_logging.go` | 87 | *(functions/helpers)* | Simple (C=3) | Package commands provides CLI command implementations. |
| `run_mode_validation.go` | 117 | *(functions/helpers)* | Moderate (C=10) |  |
| `run_preflight.go` | 120 | *(functions/helpers)* | Moderate (C=9) | cascadeAvailability is one subtree's preflight verdict: live when some |
| `run_routing_gate.go` | 473 | *(functions/helpers)* | Complex (C=10) |  |
| `run_routing_preflight.go` | 357 | *(functions/helpers)* | Moderate (C=10) |  |
| `run_session.go` | 189 | *(functions/helpers)* | Moderate (C=9) |  |
| `run_session_launch.go` | 159 | *(functions/helpers)* | Moderate (C=8) | launch resolves the working directory, builds the controller and runs it. |
| `run_session_prepare.go` | 270 | *(functions/helpers)* | Moderate (C=8) | runWiring is the shared collaborator set the top-level and child |
| `search.go` | 241 | *(functions/helpers)* | Moderate (C=7) |  |
| `shared_flags.go` | 228 | `FlagSet`, `FlagOption` | Moderate (C=8) | FlagSet represents a group of related flags that can be added to commands |
| `sharkdata_cmd.go` | 425 | *(functions/helpers)* | Complex (C=10) | Package commands provides CLI command implementations. |
| `sprint.go` | 411 | *(functions/helpers)* | Complex (C=1) | sprintCmd is the parent command for all sprint operations. |
| `sprint_assignment.go` | 332 | *(functions/helpers)* | Moderate (C=10) | runSprintAdd handles `shark sprint add <sprint-key> [entity-key]`. |
| `sprint_backlog.go` | 352 | *(functions/helpers)* | Moderate (C=10) |  |
| `sprint_lifecycle.go` | 421 | *(functions/helpers)* | Complex (C=10) |  |
| `sprint_planning.go` | 273 | *(functions/helpers)* | Moderate (C=8) | runSprintPlan handles `shark sprint plan <sprint-key>`. |
| `sprint_register.go` | 112 | *(functions/helpers)* | Simple (C=1) | registerSprintCommands attaches the sprint command and its subcommands. |
| `sprint_reports.go` | 238 | *(functions/helpers)* | Moderate (C=5) | runSprintVelocity handles the `shark sprint velocity` command. |
| `sprint_services.go` | 114 | *(functions/helpers)* | Simple (C=2) | sprintLifecycleServicer defines the lifecycle-focused sprint operations used |
| `status.go` | 34 | *(functions/helpers)* | Simple (C=1) | statusCmd represents the status command |
| `status_abbrev.go` | 115 | *(functions/helpers)* | Simple (C=3) | abbreviateStatus shortens a workflow status name to ≤4 characters for use |
| `status_advance.go` | 359 | *(functions/helpers)* | Moderate (C=10) |  |
| `status_deps.go` | 35 | *(functions/helpers)* | Simple (C=1) | Replaceable dependencies of `status advance` and `task next-status`. Each |
| `status_disposition_guard.go` | 146 | *(functions/helpers)* | Moderate (C=6) | resolveDispositionWorkdir resolves --workdir and computes its candidate |
| `status_group.go` | 360 | `StatusSetResult`, `StatusHistoryResult`, `StatusHistoryEntry` | Moderate (C=9) |  |
| `status_inspect.go` | 191 | *(functions/helpers)* | Moderate (C=9) |  |
| `status_priority.go` | 132 | *(functions/helpers)* | Simple (C=5) | Package commands provides shared logic for CLI command handlers. |
| `status_resume.go` | 62 | *(functions/helpers)* | Moderate (C=6) |  |
| `status_shared.go` | 181 | `EntityNextStatusResult`, `EntityTransitionChoice` | Moderate (C=7) | entityTransitioner is an interface for performing status transitions on entities. |
| `tags.go` | 358 | *(functions/helpers)* | Moderate (C=10) |  |
| `tags_shared.go` | 127 | *(functions/helpers)* | Moderate (C=8) | handleVocabularyErrorWithSnippet renders typed tag errors to the user. |
| `task.go` | 378 | *(functions/helpers)* | Moderate (C=9) | taskGetServicer is the narrow interface consumed by runTaskGet. |
| `task_auto_unblocked.go` | 16 | *(functions/helpers)* | Simple (C=3) |  |
| `task_context.go` | 5 | *(functions/helpers)* | Simple (C=1) |  |
| `task_deps.go` | 680 | `DependencyTree`, `TaskRepositoryInterfaceWithID`, `RelationshipRepositoryInterface` | Hotspot (C=14) | DependencyTree represents a hierarchical tree of task dependencies |
| `task_get.go` | 124 | *(functions/helpers)* | Moderate (C=9) | runTaskGet displays details for a single task with full rich output. |
| `task_get_dependencies.go` | 24 | *(functions/helpers)* | Simple (C=1) |  |
| `task_helpers.go` | 468 | *(functions/helpers)* | Complex (C=20) |  |
| `task_history.go` | 237 | `HistoryOutput`, `HistoryEntry` | Moderate (C=11) |  |
| `task_link.go` | 162 | *(functions/helpers)* | Complex (C=18) | taskLinkCmd creates typed relationships between tasks via the |
| `task_list.go` | 44 | *(functions/helpers)* | Moderate (C=6) |  |
| `task_next_status.go` | 368 | `TransitionChoice`, `NextStatusResult` | Moderate (C=9) |  |
| `task_note.go` | 182 | `TimelineEvent` | Hotspot (C=26) | taskTimelineCmd shows task timeline — task-specific, not consolidated. |
| `task_resume.go` | 315 | `ResumeContext` | Hotspot (C=59) | taskResumeCmd provides comprehensive context for resuming a task |
| `task_sessions.go` | 125 | *(functions/helpers)* | Moderate (C=12) | taskSessionsCmd displays all work sessions for a task |
| `task_unlink.go` | 142 | *(functions/helpers)* | Moderate (C=10) | taskUnlinkCmd removes typed relationships between tasks via the |
| `tech_debt.go` | 464 | *(functions/helpers)* | Complex (C=9) |  |
| `tech_debt_create.go` | 96 | *(functions/helpers)* | Moderate (C=6) | runTdCreate handles the `shark td create` command. |
| `tech_debt_update.go` | 91 | *(functions/helpers)* | Moderate (C=9) | runTdUpdate handles the `shark td update` command. |
| `update_dispatch.go` | 256 | *(functions/helpers)* | Moderate (C=11) | readPriorityIntFromFlag returns the integer value of the --priority flag, |
| `validate.go` | 80 | *(functions/helpers)* | Moderate (C=7) | validateCmd represents the validate command |
| `validators.go` | 112 | `PathValidationResult` | Simple (C=4) | PathValidationResult holds validated path information |
| `validators_reason_doc.go` | 27 | *(functions/helpers)* | Simple (C=4) | ValidateRejectionReasonDocPath validates a document path for rejection reason linking |
| `view.go` | 110 | *(functions/helpers)* | Moderate (C=11) | viewCmd represents the view command |
| `web.go` | 220 | *(functions/helpers)* | Complex (C=17) |  |
| `workflow.go` | 263 | `MultiLevelWorkflowDisplay`, `LevelWorkflowDisplay`, `StatusDisplay` | Complex (C=13) | MultiLevelWorkflowDisplay holds the display data for all workflow levels. |
| `workflow_list.go` | 273 | *(functions/helpers)* | Moderate (C=12) | buildMultiLevelWorkflowDisplay builds display structs for all workflow levels. |
| `workflow_show_action.go` | 259 | *(functions/helpers)* | Moderate (C=7) | workflowShowActionCmd previews the populated orchestrator action for an entity at a status |
| `workflow_show_actions.go` | 373 | `WorkflowActionsDisplay`, `StatusActionDisplay`, `ActionsSummary`, `MultiLevelActionsDisplay`, `MultiLevelActionsSummary` | Complex (C=18) |  |
| `workflow_validate_actions.go` | 506 | `ValidationReport`, `StatusValidationResult`, `MultiLevelValidationReport` | Hotspot (C=18) | workflowValidateActionsCmd validates all orchestrator actions in the workflow |
| `zzz_manage_register.go` | 17 | *(functions/helpers)* | Simple (C=1) | init registers all "manage" group commands in the desired display order. |

## `internal/cli/scope`

- **Purpose:** Go package
- **Size:** 2 prod files (234 LOC) · 1 test files (295 LOC) · Fan-in: 3 · Fan-out: 1

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `interpreter.go` | 195 | `Interpreter` | Complex (C=19) | Interpreter parses CLI arguments to determine scope. |
| `types.go` | 39 | `ScopeType`, `Scope` | Simple (C=1) | ScopeType represents the type of entity being referenced in a CLI command |

## `internal/config`

- **Purpose:** Go package
- **Size:** 6 prod files (1,570 LOC) · 21 test files (6,900 LOC) · Fan-in: 17 · Fan-out: 6

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `aliases.go` | 446 | *(functions/helpers)* | Complex (C=6) | aliases.go provides backward-compatible type aliases and function re-exports |
| `config.go` | 490 | `SprintDefaultsConfig`, `AdvanceGuardConfig`, `Config`, `ObservabilityConfig`, `WebConfig`, `BrowsableFolder` | Complex (C=5) | InlineAttestationKeyFileEnvVar names the parent-only env var that overrides |
| `config_routing_discovery.go` | 108 | *(functions/helpers)* | Moderate (C=8) | GetRoutingConfig returns the configured project routing YAML path, or empty |
| `manager.go` | 407 | `Manager` | Complex (C=9) | Manager handles config file operations |
| `test_config_integration.go` | 37 | *(functions/helpers)* | Simple (C=5) |  |
| `workflow_loader.go` | 82 | *(functions/helpers)* | Simple (C=4) | LoadMultiLevelWorkflowForConfig loads per-entity workflows from configPath |

## `internal/config/action`

- **Purpose:** Go package
- **Size:** 6 prod files (1,457 LOC) · 4 test files (1,274 LOC) · Fan-in: 5 · Fan-out: 3

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `execution_intent.go` | 468 | `ReviewAuthorSource`, `StepReviewPolicy` | Complex (C=10) | Complexity levels a spawn_agent step may declare to express execution intent. |
| `mock_service.go` | 63 | `MockActionService` | Simple (C=2) | MockActionService is a mock implementation of ActionService for testing |
| `orchestrator.go` | 351 | `OrchestratorAction` | Moderate (C=8) | OrchestratorAction defines the action to take when a task enters a status |
| `service.go` | 454 | `ActionService`, `PopulatedAction`, `ValidationResult`, `InvalidAction`, `StatusNotFoundError`, `StatusActionData` | Complex (C=8) | DefaultEntityType is the entity type that base ActionService methods |
| `validation_error.go` | 9 | *(functions/helpers)* | Simple (C=1) | OrchestratorValidationError is an alias to validation.OrchestratorValidationError. |
| `yaml_merge.go` | 112 | `YAMLMergeEntry` | Moderate (C=7) | YAMLMergeEntry is a single key/value pair from a YAML mapping after |

## `internal/config/template`

- **Purpose:** Go package
- **Size:** 4 prod files (991 LOC) · 2 test files (3,356 LOC) · Fan-in: 1 · Fan-out: 2

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `helpers.go` | 473 | *(functions/helpers)* | Complex (C=8) | keyParser is the package-level KeyService used by parseEpicKeyFromEntityKey |
| `helpers_context.go` | 110 | *(functions/helpers)* | Moderate (C=8) | stringifyMetadataValue converts a metadata value of common types to a string |
| `helpers_epic.go` | 50 | *(functions/helpers)* | Simple (C=5) | EpicPlaceholders creates a map of template placeholders from an Epic. |
| `helpers_related.go` | 358 | `DocumentRepository`, `FeatureRelationshipRepository`, `EpicRelationshipRepository`, `TaskRelationshipRepository`, `TemplateEnrichmentData`, `TemplateEnrichmentRepository` | Moderate (C=8) | formatDocPathsAsCSV formats a slice of documents as comma-separated file paths. |

## `internal/config/validation`

- **Purpose:** Go package
- **Size:** 1 prod files (28 LOC) · 0 test files (0 LOC) · Fan-in: 2 · Fan-out: 0

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `error.go` | 28 | `OrchestratorValidationError` | Simple (C=1) | ValidationError is a general validation error type (alias to OrchestratorValidationError f |

## `internal/config/workflow`

- **Purpose:** Go package
- **Size:** 17 prod files (4,240 LOC) · 29 test files (8,578 LOC) · Fan-in: 4 · Fan-out: 5

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `backward_transition.go` | 108 | *(functions/helpers)* | Moderate (C=7) | getPhaseOrder returns the ordering of phases for backward transition detection |
| `defaults.go` | 78 | *(functions/helpers)* | Simple (C=4) | loadEmbeddedWorkflow loads the canonical route-based workflow for the given |
| `execution_intent.go` | 386 | *(functions/helpers)* | Moderate (C=7) | ValidComplexityLevels defines the allowed values for Step.Complexity and StepReviewPolicy. |
| `index.go` | 139 | *(functions/helpers)* | Complex (C=17) | WorkflowIndexFilename is the conventional name of the master index file that |
| `multilevel.go` | 197 | `MultiLevelWorkflow` | Moderate (C=9) | KnownLevels lists every entity workflow level shark supports, in the canonical |
| `owner_approval.go` | 190 | *(functions/helpers)* | Complex (C=17) | OwnerApprovalStepName is the step injected by the require_owner_approval |
| `parser.go` | 386 | *(functions/helpers)* | Moderate (C=8) |  |
| `parser_multilevel.go` | 394 | *(functions/helpers)* | Moderate (C=10) |  |
| `result_contract.go` | 143 | `ResultContractError` | Moderate (C=8) | REQ-F-006 result_contract values a route step can select. |
| `rework_limit.go` | 158 | `ReworkLimit` | Moderate (C=8) | reworkLimitKeyPresence mirrors encoding/json's case-insensitive struct field |
| `schema.go` | 488 | `WorkflowConfig`, `Step`, `StatusMetadata` | Complex (C=5) | WorkflowConfig defines the structure for configurable status workflows in .sharkconfig.jso |
| `selectors.go` | 156 | `NoCandidateError`, `AmbiguousSelectionError` | Moderate (C=8) | Named selectors: the single place where "which status do we mean?" is |
| `steps.go` | 394 | `CoreOutcomeError` | Moderate (C=9) | Core outcome vocabulary (E35-F02, decision D7). Every non-terminal, |
| `validator.go` | 423 | `WorkflowValidationError` | Complex (C=10) | WorkflowValidationError represents a workflow configuration validation error |
| `validator_files.go` | 144 | `WorkflowValidationFinding` | Moderate (C=8) | WorkflowValidationFinding represents a single validation finding. |
| `validator_graph.go` | 173 | *(functions/helpers)* | Moderate (C=10) | validateSpecialStatuses checks that _start_ and _complete_ are defined |
| `yaml_loader.go` | 283 | *(functions/helpers)* | Moderate (C=9) | YAMLWorkflowDir is the subdirectory under shark-data/ that holds per-entity |

## `internal/db`

- **Purpose:** Go package
- **Size:** 10 prod files (8,249 LOC) · 22 test files (9,034 LOC) · Fan-in: 8 · Fan-out: 2

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `auth.go` | 57 | *(functions/helpers)* | Moderate (C=6) | LoadAuthToken loads authentication token from file or environment variable |
| `config.go` | 80 | `DatabaseConfig` | Moderate (C=10) | DatabaseConfig holds configuration for database backend selection |
| `database.go` | 69 | `Database`, `Tx`, `Rows`, `Row`, `Result`, `ColumnType` | Simple (C=1) | Database interface abstracts database operations across different backends (SQLite, Turso) |
| `db.go` | 5379 | *(functions/helpers)* | Hotspot (C=81) |  |
| `migrate.go` | 1493 | *(functions/helpers)* | Hotspot (C=19) | MigrateAddExecutionOrder adds execution_order column to features and tasks tables |
| `migrate_slug_backfill.go` | 628 | `MigrationStats` | Hotspot (C=55) | MigrationStats contains statistics about slug backfill migration |
| `registry.go` | 114 | `DriverFactory` | Moderate (C=6) | drivers stores registered database driver factories |
| `sqlite_driver.go` | 235 | `SQLiteDriver` | Moderate (C=5) | SQLiteDriver implements the Database interface for SQLite |
| `sqlite_dsn.go` | 66 | *(functions/helpers)* | Simple (C=5) | SQLiteImmediateDSN returns a modernc.org/sqlite DSN configured with foreign |
| `turso_driver.go` | 128 | `TursoDriver` | Simple (C=3) | TursoDriver implements the Database interface for Turso (libSQL) |

## `internal/dbinit`

- **Purpose:** Package dbinit provides cloud-aware database initialization that can be used by both cmd/shark (CLI) and cmd/server (HTTP viewer) without importing internal/cli.
- **Size:** 3 prod files (450 LOC) · 3 test files (740 LOC) · Fan-in: 2 · Fan-out: 4

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `backup.go` | 168 | `BackupPolicy` | Complex (C=14) |  |
| `init.go` | 237 | `Options` | Moderate (C=8) | Options controls how Init resolves the project root and config file. |
| `project_root.go` | 45 | *(functions/helpers)* | Simple (C=4) | Package dbinit provides cloud-aware database initialization that can be used |

## `internal/dependency`

- **Purpose:** Package dependency provides circular dependency detection for task dependencies.
- **Size:** 1 prod files (192 LOC) · 1 test files (368 LOC) · Fan-in: 1 · Fan-out: 0

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `detector.go` | 192 | `Detector` | Moderate (C=7) | Package dependency provides circular dependency detection for task dependencies. |

## `internal/entitytype`

- **Purpose:** Package entitytype centralizes entity-type spelling aliases that cross package boundaries.
- **Size:** 1 prod files (63 LOC) · 1 test files (52 LOC) · Fan-in: 5 · Fan-out: 0

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `workflow.go` | 63 | *(functions/helpers)* | Simple (C=2) | Package entitytype centralizes entity-type spelling aliases that cross |

## `internal/filelength`

- **Purpose:** Package filelength checks changed Go blobs against the repository's file limit.
- **Size:** 1 prod files (400 LOC) · 1 test files (31 LOC) · Fan-in: 1 · Fan-out: 0

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `checker.go` | 400 | `ChangedFile`, `LimitExceededError`, `Result` | Moderate (C=9) | Package filelength checks changed Go blobs against the repository's file limit. |

## `internal/fileops`

- **Purpose:** Package fileops provides unified file operations for entity (epic, feature, task) file management.
- **Size:** 5 prod files (505 LOC) · 4 test files (1,369 LOC) · Fan-in: 3 · Fan-out: 0

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `body.go` | 47 | *(functions/helpers)* | Moderate (C=6) | ReplaceBodyAfterFrontmatter swaps the body of a markdown file (everything |
| `doc.go` | 64 | *(functions/helpers)* | Simple (C=1) | Package fileops provides unified file operations for entity (epic, feature, task) file man |
| `rename.go` | 8 | *(functions/helpers)* | Simple (C=1) | RenameExclusive moves a path without replacing an existing destination. |
| `rename_linux.go` | 17 | *(functions/helpers)* | Simple (C=4) |  |
| `writer.go` | 369 | `WriteOptions`, `WriteResult`, `EntityFileWriter` | Hotspot (C=21) | Package fileops provides unified file operations for entity (epic, feature, task) file man |

## `internal/formatters`

- **Purpose:** Go package
- **Size:** 4 prod files (488 LOC) · 3 test files (1,227 LOC) · Fan-in: 1 · Fan-out: 3

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `formatter.go` | 33 | `TaskFormatter`, `Format` | Simple (C=1) | TaskFormatter defines the interface for formatting task output |
| `history_export.go` | 114 | `HistoryExportRecord`, `HistoryWithTask` | Simple (C=5) | HistoryExportRecord represents a single history record for export |
| `json.go` | 105 | `EpicWithProgress`, `FeatureWithTaskCount`, `EpicListResponse`, `FeatureListResponse`, `EpicGetResponse`, `FeatureGetResponse` | Simple (C=2) | EpicWithProgress combines Epic model with calculated progress |
| `task_table.go` | 236 | `TaskTableConfig`, `TaskTableResult` | Complex (C=14) | TaskTableConfig controls which columns to display and their formatting options. |

## `internal/gatepersist`

- **Purpose:** Package gatepersist implements the parent-owned GateResult persistence coordinator: it turns a validated internal/gateresult.GateResult into durable Shark notes, review findings, and child kickback transitions in the feature-defined order, followed by the guarded main-entity transition, all inside a single SQLite database transaction.
- **Size:** 8 prod files (2,064 LOC) · 15 test files (3,060 LOC) · Fan-in: 3 · Fan-out: 6

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `adapters.go` | 363 | `WorkflowStatusValidator`, `StatusTxTransitioner`, `StatusTransitioner`, `TypedTransitionerResolver`, `EntityServiceTransitioner` | Moderate (C=9) | *services.NoteService already satisfies NoteWriter and NoteReader |
| `coordinator.go` | 354 | `Coordinator` | Moderate (C=10) | Coordinator is the parent-owned GateResult persistence coordinator. |
| `coordinator_transition.go` | 366 | *(functions/helpers)* | Moderate (C=9) |  |
| `gatepersist.go` | 147 | `Session`, `Request`, `Result` | Moderate (C=9) | Package gatepersist implements the parent-owned GateResult persistence |
| `interfaces.go` | 231 | `AdmissionVerifier`, `PreCommitVerifier`, `PreCommitVerificationError`, `TxBeginner`, `NoteTxWriter`, `NoteTxReader` | Moderate (C=1) | AdmissionVerifier validates gate-specific evidence before durable writes. |
| `kickback.go` | 312 | `KickbackQuestionBlockedError`, `KickbackValidationError`, `KickbackConflictError` | Moderate (C=10) |  |
| `operations.go` | 277 | `RunSummaryMeta` | Moderate (C=10) | Operation kinds, per architecture.md step 7's suboperation identity list. |
| `request_digest.go` | 14 | *(functions/helpers)* | Simple (C=2) | requestOperationDigest is the operation digest of a request: its bound |

## `internal/gateresult`

- **Purpose:** Package gateresult implements the I-02 GateResult v1 model: the worker-owned nested payload of the canonical `kind: final` worker-control envelope, carrying gate-specific findings and kickbacks.
- **Size:** 3 prod files (644 LOC) · 4 test files (824 LOC) · Fan-in: 6 · Fan-out: 1

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `gateresult.go` | 476 | `Disposition`, `OutcomeRole`, `ErrorClass`, `ValidationError`, `Kickback`, `Finding` | Complex (C=8) | Package gateresult implements the I-02 GateResult v1 model: the worker-owned |
| `role.go` | 111 | *(functions/helpers)* | Complex (C=18) | ValidateRole checks REQ-F-004/I-02 gate-completeness invariants for one |
| `text.go` | 57 | *(functions/helpers)* | Moderate (C=6) | credentialLabelPatterns and forbiddenSubstrings mirror |

## `internal/gaterun`

- **Purpose:** Package gaterun provides lightweight run identifiers, operation digest computation, suboperation ID derivation, and status projection types shared across internal/runner and internal/gatepersist without importing internal/gateresult or internal/services.
- **Size:** 5 prod files (219 LOC) · 3 test files (199 LOC) · Fan-in: 3 · Fan-out: 0

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `digest.go` | 94 | *(functions/helpers)* | Moderate (C=9) | ComputeOperationDigest computes the REQ-F-003 operation digest: SHA-256 |
| `gaterun.go` | 32 | `ConflictError` | Simple (C=2) | Package gaterun provides lightweight run identifiers, operation digest |
| `runid.go` | 23 | *(functions/helpers)* | Simple (C=3) | runIDPattern anchors the accepted run_id shape: it must start with an |
| `status.go` | 32 | `PersistenceState`, `RetirementState`, `StatusProjection` | Simple (C=1) | PersistenceState tracks the lifecycle stage of a persisted gate result. |
| `suboperation.go` | 38 | *(functions/helpers)* | Simple (C=1) | DeriveSuboperationID derives the deterministic per-target-write |

## `internal/gitutil`

- **Purpose:** Go package
- **Size:** 1 prod files (28 LOC) · 1 test files (79 LOC) · Fan-in: 3 · Fan-out: 0

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `command_unix.go` | 28 | *(functions/helpers)* | Simple (C=2) | Command cancels the process group so clean-filter children cannot keep |

## `internal/init`

- **Purpose:** Go package
- **Size:** 7 prod files (422 LOC) · 5 test files (1,084 LOC) · Fan-in: 1 · Fan-out: 4

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `config.go` | 93 | *(functions/helpers)* | Moderate (C=10) | createConfig creates configuration file |
| `database.go` | 87 | *(functions/helpers)* | Moderate (C=8) | createDatabase creates database schema if it doesn't exist |
| `errors.go` | 19 | `InitError` | Simple (C=1) | InitError represents an initialization error |
| `folders.go` | 35 | *(functions/helpers)* | Simple (C=4) | createFolders creates required folder structure. |
| `initializer.go` | 93 | `Initializer` | Moderate (C=6) | Initializer orchestrates Shark CLI initialization. |
| `inventory.go` | 28 | *(functions/helpers)* | Simple (C=5) |  |
| `types.go` | 67 | `InitOptions`, `InitResult`, `ConfigDefaults`, `DatabaseConfigDefault`, `ObservabilityConfigDefault` | Simple (C=1) | InitOptions contains initialization configuration |

## `internal/inlineattest`

- **Purpose:** Package inlineattest implements parent-only Ed25519 receipt signing and verification for bounded Rider inline execution without LLM inference.
- **Size:** 3 prod files (518 LOC) · 2 test files (245 LOC) · Fan-in: 2 · Fan-out: 0

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `attest.go` | 284 | `ObservedIdentity`, `AttemptMeteringSnapshot`, `InlineReceiptPayload`, `SignedInlineReceipt`, `ExpectedReceiptBinding` | Moderate (C=7) |  |
| `keys.go` | 195 | *(functions/helpers)* | Moderate (C=6) | Package inlineattest implements parent-only Ed25519 receipt signing and |
| `keys_unix.go` | 39 | *(functions/helpers)* | Moderate (C=7) |  |

## `internal/keys`

- **Purpose:** Go package
- **Size:** 4 prod files (679 LOC) · 2 test files (1,590 LOC) · Fan-in: 11 · Fan-out: 1

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `duplicate.go` | 12 | *(functions/helpers)* | Simple (C=2) | DuplicateKeyError formats the consistent custom-key collision error used by |
| `link_target.go` | 37 | *(functions/helpers)* | Moderate (C=8) | ClassifyQuestionLinkTarget resolves rawKey to the models.EntityType and |
| `service.go` | 357 | `EntityType`, `ParsedKey`, `KeyService` | Moderate (C=12) | EntityType represents the type of entity identified from a key. |
| `validation.go` | 273 | *(functions/helpers)* | Moderate (C=11) | Compiled regex patterns for pattern matching |

## `internal/models`

- **Purpose:** Go package
- **Size:** 27 prod files (2,922 LOC) · 18 test files (4,738 LOC) · Fan-in: 44 · Fan-out: 0

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `bug.go` | 92 | `BugStatus`, `BugSeverity`, `Bug` | Moderate (C=7) | BugStatus represents the workflow status of a bug. |
| `change_card.go` | 82 | `ChangeCardStatus`, `ChangeCard` | Moderate (C=7) | changeCardKeyPattern matches CC-### format (CC- followed by exactly 3 digits). |
| `completion_metadata.go` | 92 | `VerificationStatus`, `CompletionMetadata` | Moderate (C=7) | VerificationStatus represents the verification state of a task |
| `context_data.go` | 149 | `ContextData`, `ProgressContext`, `BlockerContext` | Moderate (C=10) | ContextData represents structured resume context for a task |
| `document.go` | 24 | `Document`, `NotFoundError` | Simple (C=1) | Document represents a related document linked to epics, features, or tasks |
| `entity.go` | 107 | `Entity`, `BaseEntity` | Simple (C=2) | Entity is the polymorphic interface implemented by all domain entity types. |
| `entity_claim.go` | 90 | `EntityClaim` | Simple (C=5) | maxHarnessFieldLength is the REQ-NF-004 length cap applied to each harness |
| `entity_claim_errors.go` | 16 | *(functions/helpers)* | Simple (C=1) | Claim validation sentinel errors (E35-F03). |
| `entity_history.go` | 46 | `EntityHistory` | Simple (C=5) | EntityHistory represents a status change audit trail entry for any entity type. |
| `entity_note.go` | 68 | `EntityType`, `EntityNote` | Simple (C=5) | EntityType represents the type of entity a note is attached to |
| `entity_relationship.go` | 108 | `EntityRelationshipType`, `EntityRelationship` | Moderate (C=8) | EntityRelationshipType represents the type of a polymorphic entity relationship. |
| `epic.go` | 66 | `EpicStatus`, `Priority`, `Epic` | Moderate (C=9) | EpicStatus represents the status of an epic |
| `feature.go` | 61 | `FeatureStatus`, `Feature` | Moderate (C=8) | FeatureStatus represents the status of a feature |
| `idea.go` | 193 | `IdeaStatus`, `Idea` | Complex (C=13) | IdeaStatus represents the status of an idea |
| `portfolio_advice.go` | 142 | `PortfolioAdviceMode`, `PortfolioEligibility`, `PortfolioBlockerKind`, `PortfolioWarningCode`, `PortfolioAdviceEnvelope`, `PortfolioEpicEvidence` | Simple (C=1) | PortfolioAdviceMode identifies the internal portfolio evidence mode. |
| `question.go` | 398 | `QuestionStatus`, `QuestionResponderStatus`, `QuestionResponder`, `QuestionResponse`, `QuestionState`, `Question` | Hotspot (C=22) | QuestionStatus represents a Question workflow status. Valid status values are |
| `size.go` | 89 | *(functions/helpers)* | Moderate (C=6) | ErrInvalidSize is returned when a size value is not in the canonical |
| `sprint.go` | 230 | `SprintStatus`, `Sprint`, `SprintAssignment`, `SprintCapacity`, `SprintCompletion`, `SprintAdmissionOverride` | Moderate (C=5) | SprintStatus represents the workflow status of a sprint. |
| `status_update.go` | 164 | `TaskDependencyStatusPolicy`, `TaskDependencyChangeKind`, `TaskDependencyChange`, `TaskDependencyMutation`, `TaskStatusTransition`, `DependencyHoldSelectionError` | Moderate (C=1) | ErrGuardedUpdateStale is returned by TaskRepository.StatusUpdateRaw/ |
| `tag.go` | 44 | `Tag`, `EntityTagLink` | Simple (C=2) | tagNamePattern is the compiled allowlist regex for tag names per ADR-4. |
| `task.go` | 82 | `TaskStatus`, `Task` | Moderate (C=12) | TaskStatus represents the status of a task |
| `task_history.go` | 33 | `TaskHistory` | Moderate (C=6) | TaskHistory represents an audit trail entry for task status changes |
| `task_note.go` | 49 | `NoteType`, `TaskNote` | Simple (C=4) | NoteType represents the type of note |
| `tech_debt.go` | 111 | `TechDebtStatus`, `TechDebtCategory`, `TechDebtSeverity`, `TechDebt` | Moderate (C=8) | TechDebtStatus represents the workflow status of a tech-debt item. |
| `validation.go` | 303 | *(functions/helpers)* | Moderate (C=6) | Validation errors |
| `viewer.go` | 13 | `ViewerTaskWithRelationships` | Simple (C=1) | ViewerTaskWithRelationships wraps a Task with pre-resolved relationship JSON |
| `work_session.go` | 70 | `SessionOutcome`, `WorkSession` | Moderate (C=8) | SessionOutcome represents the outcome of a work session |

## `internal/observability`

- **Purpose:** Go package
- **Size:** 5 prod files (714 LOC) · 6 test files (1,143 LOC) · Fan-in: 2 · Fan-out: 1

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `file_jsonl_exporter.go` | 135 | `FileJSONLExporter` | Moderate (C=9) |  |
| `logger.go` | 130 | *(functions/helpers)* | Moderate (C=6) | InitLoggerWithRoot configures the global slog default logger based on cfg. |
| `metrics.go` | 164 | `CommandMetrics`, `DBMetrics` | Moderate (C=4) | CommandMetrics holds OTel metric instruments for CLI command tracking. |
| `noop.go` | 28 | `ShutdownFunc` | Simple (C=1) | ShutdownFunc gracefully shuts down the OTel provider, |
| `provider.go` | 257 | *(functions/helpers)* | Complex (C=14) |  |

## `internal/parser`

- **Purpose:** Go package
- **Size:** 2 prod files (435 LOC) · 4 test files (1,253 LOC) · Fan-in: 1 · Fan-out: 1

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `frontmatter.go` | 151 | `Frontmatter` | Moderate (C=9) | Frontmatter represents parsed YAML frontmatter from a task file |
| `metadata.go` | 284 | `TaskMetadata` | Hotspot (C=25) | TaskMetadata contains extracted metadata from a task file |

## `internal/pathresolver`

- **Purpose:** Go package
- **Size:** 1 prod files (217 LOC) · 2 test files (976 LOC) · Fan-in: 1 · Fan-out: 1

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `resolver.go` | 217 | `EpicRepository`, `FeatureRepository`, `TaskRepository`, `PathResolver` | Moderate (C=12) | EpicRepository defines the interface for epic data access needed by PathResolver |

## `internal/pathutil`

- **Purpose:** Package pathutil holds small filesystem path helpers shared across packages that must not import one another (notably config and templates, which avoid a direct import edge).
- **Size:** 1 prod files (23 LOC) · 1 test files (31 LOC) · Fan-in: 3 · Fan-out: 0

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `pathutil.go` | 23 | *(functions/helpers)* | Simple (C=3) | Package pathutil holds small filesystem path helpers shared across packages |

## `internal/patterns`

- **Purpose:** Go package
- **Size:** 8 prod files (1,510 LOC) · 8 test files (2,869 LOC) · Fan-in: 4 · Fan-out: 0

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `defaults.go` | 59 | *(functions/helpers)* | Simple (C=1) | GetDefaultPatterns returns the default pattern configuration |
| `generator.go` | 225 | `Placeholder` | Moderate (C=8) | Placeholder represents a parsed placeholder from a generation format |
| `loader.go` | 88 | `Config` | Simple (C=4) | Config represents the full configuration with patterns |
| `matcher.go` | 250 | `CompiledPattern`, `MatchResult`, `PatternMatcher` | Moderate (C=11) | CompiledPattern represents a compiled regex pattern with metadata |
| `presets.go` | 360 | `PresetInfo`, `MergeStats` | Moderate (C=10) | PresetInfo contains metadata about a pattern preset |
| `registry.go` | 174 | `PatternRegistry`, `RegistryOptions` | Moderate (C=5) | PatternRegistry manages pattern matching for epic, feature, and task discovery |
| `types.go` | 20 | `PatternConfig`, `EntityPatterns`, `GenerationFormat` | Simple (C=1) | PatternConfig contains regex patterns for epic/feature/task discovery |
| `validator.go` | 334 | `ValidationError`, `ValidationWarning` | Hotspot (C=27) | ValidationError represents a pattern validation error with context |

## `internal/progress`

- **Purpose:** Package progress provides pure progress calculation functions with no dependencies.
- **Size:** 1 prod files (101 LOC) · 0 test files (0 LOC) · Fan-in: 2 · Fan-out: 1

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `calculator.go` | 101 | `ProgressInfo` | Moderate (C=9) | Package progress provides pure progress calculation functions with no dependencies. |

## `internal/projectdocs`

- **Purpose:** Package projectdocs verifies Git provenance of project documents.
- **Size:** 3 prod files (212 LOC) · 2 test files (70 LOC) · Fan-in: 2 · Fan-out: 1

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `committed.go` | 156 | *(functions/helpers)* | Moderate (C=10) | Package projectdocs verifies Git provenance of project documents. |
| `read.go` | 49 | *(functions/helpers)* | Moderate (C=9) | MaxDocumentBytes is the existing maximum size for review evidence. |
| `read_unix.go` | 7 | *(functions/helpers)* | Simple (C=1) |  |

## `internal/projectroot`

- **Purpose:** Package projectroot resolves the Shark project root by walking up the directory tree from a starting directory, looking for .sharkconfig.json, shark-tasks.db, or a valid .git marker (in that priority order).
- **Size:** 1 prod files (113 LOC) · 1 test files (230 LOC) · Fan-in: 2 · Fan-out: 0

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `projectroot.go` | 113 | *(functions/helpers)* | Hotspot (C=21) | Package projectroot resolves the Shark project root by walking up the |

## `internal/repository`

- **Purpose:** Go package
- **Size:** 7 prod files (584 LOC) · 47 test files (16,561 LOC) · Fan-in: 10 · Fan-out: 22

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `advance_guard_repository.go` | 10 | *(functions/helpers)* | Simple (C=1) |  |
| `aliases.go` | 273 | *(functions/helpers)* | Moderate (C=1) | aliases.go provides backward-compatible type and constructor aliases for |
| `key_lookup.go` | 30 | *(functions/helpers)* | Simple (C=2) | key_lookup.go provides backward-compatible package-private wrappers around |
| `polymorphic_doc_adapter.go` | 41 | `PolymorphicDocRepoAdapter` | Simple (C=1) | PolymorphicDocRepoAdapter implements the config.DocumentRepository interface |
| `progress_mutation_repository.go` | 195 | `ProgressMutationRepository` | Moderate (C=5) | ProgressMutationRepository provides the narrow transaction-aware data access |
| `repository.go` | 23 | *(functions/helpers)* | Simple (C=1) | DB is the canonical database connection type for all repositories. |
| `tracing.go` | 12 | *(functions/helpers)* | Simple (C=1) | repoTracer is the package-level OpenTelemetry tracer for the root repository package. |

## `internal/repository/advanceguard`

- **Purpose:** Package advanceguard persists replay-protection records for guarded advances.
- **Size:** 1 prod files (112 LOC) · 1 test files (154 LOC) · Fan-in: 1 · Fan-out: 2

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `repository.go` | 112 | `Repository` | Simple (C=4) | Package advanceguard persists replay-protection records for guarded advances. |

## `internal/repository/bug`

- **Purpose:** Go package
- **Size:** 3 prod files (668 LOC) · 4 test files (1,156 LOC) · Fan-in: 2 · Fan-out: 3

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `aggregate.go` | 180 | `BugStatusSummary`, `BugResolutionStats`, `BugFeatureSummary` | Moderate (C=7) | BugStatusSummary holds aggregate counts across all bug statuses and severities. |
| `repository.go` | 403 | `BugRepository`, `BugListFilters` | Complex (C=9) | BugRepository handles CRUD operations for bugs. |
| `repository_tx.go` | 85 | *(functions/helpers)* | Simple (C=4) | GetByKeyTx retrieves a bug by its key (case-insensitive) inside tx. |

## `internal/repository/changecard`

- **Purpose:** Go package
- **Size:** 3 prod files (661 LOC) · 2 test files (657 LOC) · Fan-in: 2 · Fan-out: 4

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `aggregate.go` | 118 | `ChangeCardStatusSummary`, `ChangeCardThroughputStats` | Moderate (C=6) | ChangeCardStatusSummary holds aggregate counts across all change-card statuses. |
| `repository.go` | 418 | `ChangeCardRepoFilter`, `ChangeCardRepository` | Complex (C=9) |  |
| `repository_tx.go` | 125 | *(functions/helpers)* | Moderate (C=10) |  |

## `internal/repository/claim`

- **Purpose:** Package claim provides data access for entity claims (the in-flight lease introduced in E35-F03).
- **Size:** 1 prod files (251 LOC) · 1 test files (327 LOC) · Fan-in: 4 · Fan-out: 3

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `claim_repository.go` | 251 | `Repository` | Moderate (C=6) | Package claim provides data access for entity claims (the in-flight lease |

## `internal/repository/dbconn`

- **Purpose:** Package dbconn provides the shared database connection type used by all repository sub-packages.
- **Size:** 1 prod files (101 LOC) · 1 test files (39 LOC) · Fan-in: 23 · Fan-out: 0

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `db.go` | 101 | `DB`, `QueryExecutor` | Simple (C=5) | Package dbconn provides the shared database connection type used by all |

## `internal/repository/document`

- **Purpose:** Go package
- **Size:** 1 prod files (145 LOC) · 0 test files (0 LOC) · Fan-in: 1 · Fan-out: 2

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `repository.go` | 145 | `DocumentRepository` | Moderate (C=6) | DocumentRepository manages document data access |

## `internal/repository/entitydoc`

- **Purpose:** Go package
- **Size:** 1 prod files (204 LOC) · 6 test files (1,284 LOC) · Fan-in: 2 · Fan-out: 2

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `repository.go` | 204 | `EntityDocumentRepository`, `BulkDoc` | Moderate (C=7) | EntityDocumentRepository handles polymorphic document linking operations |

## `internal/repository/entityhistory`

- **Purpose:** Go package
- **Size:** 1 prod files (406 LOC) · 1 test files (1,713 LOC) · Fan-in: 2 · Fan-out: 2

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `repository.go` | 406 | `ListRecentAcrossEntitiesOptions`, `RecentActivityRow`, `EntityHistoryRepository` | Complex (C=6) | ListRecentAcrossEntitiesOptions configures the ListRecentAcrossEntities query. |

## `internal/repository/entityrel`

- **Purpose:** Go package
- **Size:** 1 prod files (474 LOC) · 1 test files (766 LOC) · Fan-in: 3 · Fan-out: 2

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `repository.go` | 474 | `EntityRelationshipRepository`, `EntityRelTaskKeyAdapter`, `EntityRelFeatureKeyAdapter`, `EntityRelEpicKeyAdapter` | Complex (C=7) | EntityRelationshipRepository provides data access for the entity_relationships table. |

## `internal/repository/epic`

- **Purpose:** Package epic provides the EpicRepository and related types.
- **Size:** 4 prod files (991 LOC) · 1 test files (903 LOC) · Fan-in: 1 · Fan-out: 5

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `repository.go` | 498 | `EpicRepository`, `FeatureProgressData` | Complex (C=6) | Package epic provides the EpicRepository and related types. |
| `repository_status.go` | 403 | `EpicDisplayDataRaw` | Complex (C=5) |  |
| `repository_tx.go` | 78 | *(functions/helpers)* | Moderate (C=8) | GetByKeyTx retrieves an epic by its numeric or slugged key inside tx. |
| `tracing_test_helper.go` | 12 | *(functions/helpers)* | Simple (C=1) | SetTracerForTesting replaces the package-level tracer with the provided tracer. |

## `internal/repository/feature`

- **Purpose:** Go package
- **Size:** 8 prod files (1,700 LOC) · 1 test files (1,038 LOC) · Fan-in: 1 · Fan-out: 5

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `repository.go` | 367 | `FeatureRepository` | Moderate (C=10) |  |
| `repository_completion_snapshot.go` | 32 | *(functions/helpers)* | Simple (C=5) | ListTasksForCompletionTx obtains the child identities and stored statuses in |
| `repository_lookup_update.go` | 318 | *(functions/helpers)* | Moderate (C=10) |  |
| `repository_mutation.go` | 339 | *(functions/helpers)* | Moderate (C=8) |  |
| `repository_queries.go` | 340 | *(functions/helpers)* | Moderate (C=6) |  |
| `repository_scan.go` | 13 | *(functions/helpers)* | Simple (C=1) | featureScanTargets matches the canonical feature column projection. |
| `repository_status.go` | 279 | `FeatureDisplayDataRaw` | Moderate (C=7) |  |
| `tracing_test_helper.go` | 12 | *(functions/helpers)* | Simple (C=1) | SetTracerForTesting replaces the package-level tracer with the provided tracer. |

## `internal/repository/idea`

- **Purpose:** Go package
- **Size:** 2 prod files (402 LOC) · 1 test files (539 LOC) · Fan-in: 2 · Fan-out: 3

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `repository.go` | 297 | `IdeaRepository`, `IdeaFilter` | Moderate (C=7) | IdeaRepository handles CRUD operations for ideas |
| `repository_tx.go` | 105 | *(functions/helpers)* | Simple (C=5) | GetByKeyTx retrieves an idea by its key inside tx. |

## `internal/repository/note`

- **Purpose:** Package note provides the EntityNoteRepository for storing entity notes (comments, decisions, rejections, etc.) for epics, features, and tasks.
- **Size:** 6 prod files (681 LOC) · 1 test files (28 LOC) · Fan-in: 3 · Fan-out: 3

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `repository.go` | 134 | `EntityNoteRepository` | Simple (C=4) | Package note provides the EntityNoteRepository for storing entity notes |
| `repository_rejection.go` | 220 | `RejectionNoteMetadata`, `RejectionHistoryEntry` | Moderate (C=7) |  |
| `repository_search.go` | 108 | *(functions/helpers)* | Moderate (C=10) | Search searches for notes across entities containing the query string. |
| `repository_tx.go` | 160 | *(functions/helpers)* | Moderate (C=8) |  |
| `rework_resume.go` | 47 | `HistoryTxWriter` | Simple (C=4) | HistoryTxWriter writes one status-history row inside a caller's transaction. |
| `tracing_test_helper.go` | 12 | *(functions/helpers)* | Simple (C=1) | SetTracerForTesting replaces the package-level noteTracer with the provided tracer. |

## `internal/repository/planhierarchy`

- **Purpose:** Package planhierarchy provides one-query direct-child snapshots for one-level hierarchy planning (`shark plan <epic|feature>`).
- **Size:** 1 prod files (323 LOC) · 1 test files (286 LOC) · Fan-in: 2 · Fan-out: 2

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `repository.go` | 323 | `Dependency`, `Child`, `Snapshot`, `Repository` | Moderate (C=8) | Package planhierarchy provides one-query direct-child snapshots for |

## `internal/repository/portfolio`

- **Purpose:** Package portfolio provides set-oriented read models for portfolio advice.
- **Size:** 1 prod files (460 LOC) · 1 test files (827 LOC) · Fan-in: 2 · Fan-out: 2

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `repository.go` | 460 | `ChildStateRow`, `EpicRelationshipRow`, `Snapshot`, `Repository` | Complex (C=7) | Package portfolio provides set-oriented read models for portfolio advice. |

## `internal/repository/question`

- **Purpose:** Package question persists the bounded Question base record.
- **Size:** 2 prod files (497 LOC) · 3 test files (1,072 LOC) · Fan-in: 3 · Fan-out: 3

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `repository.go` | 436 | `QuestionListFilter`, `QuestionRepository`, `ResponderLease` | Complex (C=10) | Package question persists the bounded Question base record. |
| `repository_tx.go` | 61 | *(functions/helpers)* | Simple (C=4) | GetByKeyTx reads a Question by canonical key inside tx. |

## `internal/repository/repoerr`

- **Purpose:** Go package
- **Size:** 1 prod files (49 LOC) · 1 test files (65 LOC) · Fan-in: 15 · Fan-out: 0

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `errors.go` | 49 | *(functions/helpers)* | Simple (C=3) | ErrNotFound is returned by repositories when a requested entity does not |

## `internal/repository/repoutil`

- **Purpose:** Package repoutil provides shared utilities for repository sub-packages.
- **Size:** 3 prod files (196 LOC) · 3 test files (511 LOC) · Fan-in: 7 · Fan-out: 0

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `key_lookup.go` | 70 | *(functions/helpers)* | Simple (C=5) | Package repoutil provides shared utilities for repository sub-packages. |
| `order_resequence.go` | 100 | `OrderedItem` | Complex (C=13) | OrderedItem represents any entity with an ID and execution order. |
| `tracing.go` | 26 | *(functions/helpers)* | Simple (C=3) | NewTracer creates an OTel tracer scoped to a repository sub-package. |

## `internal/repository/search`

- **Purpose:** Go package
- **Size:** 1 prod files (176 LOC) · 1 test files (50 LOC) · Fan-in: 1 · Fan-out: 3

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `repository.go` | 176 | `SearchRepository`, `EntitySearchResult` | Moderate (C=7) | SearchRepository handles full-text search operations using FTS5 |

## `internal/repository/sprint`

- **Purpose:** Go package
- **Size:** 8 prod files (1,967 LOC) · 2 test files (4,103 LOC) · Fan-in: 4 · Fan-out: 4

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `analytics.go` | 416 | `SprintAnalyticsRepository` | Complex (C=10) | SprintAnalyticsRepository provides read-only aggregate queries over |
| `analytics_types.go` | 50 | `VelocityRow`, `VelocitySprint`, `AssignedEntity`, `TaskCompletionEvent`, `PhaseTimeRow` | Simple (C=1) | VelocityRow is one sprint's velocity data, returned by GetVelocityData. |
| `repository.go` | 272 | `SprintRepository`, `SprintListFilters` | Moderate (C=8) | SprintRepository handles CRUD operations for sprints. |
| `repository_assignments.go` | 356 | `BacklogItem`, `AssignmentWithSize` | Moderate (C=7) |  |
| `repository_backlog.go` | 456 | *(functions/helpers)* | Complex (C=10) |  |
| `repository_order.go` | 286 | `RenumberOp` | Moderate (C=6) | RenumberOp describes a single assignment → new-position mapping used by |
| `repository_tx.go` | 62 | *(functions/helpers)* | Simple (C=3) | GetByKeyTx retrieves a sprint by its key (case-insensitive) inside tx. |
| `time_scan.go` | 69 | *(functions/helpers)* | Moderate (C=7) | flexTime is a sql.Scanner that accepts time.Time, int64 (Unix nanoseconds), |

## `internal/repository/tag`

- **Purpose:** Package tag provides TagRepository (vocabulary CRUD) and EntityTagRepository (polymorphic join-table operations) for the entity-tagging feature (E28).
- **Size:** 4 prod files (707 LOC) · 2 test files (1,219 LOC) · Fan-in: 3 · Fan-out: 3

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `entity_tag_repository.go` | 339 | `EntityIDTagName`, `EntityTagRepository` | Moderate (C=8) |  |
| `errors.go` | 8 | *(functions/helpers)* | Simple (C=1) | ErrEmptyTagIDs is returned by FilterEntityIDs when the caller provides an |
| `interfaces.go` | 84 | `TagRepositoryInterface`, `EntityTagRepositoryInterface` | Simple (C=1) | Package tag provides TagRepository (vocabulary CRUD) and EntityTagRepository |
| `tag_repository.go` | 276 | `TagRepository` | Complex (C=14) |  |

## `internal/repository/task`

- **Purpose:** Package repository provides data access layer with context support.
- **Size:** 19 prod files (4,301 LOC) · 17 test files (4,295 LOC) · Fan-in: 2 · Fan-out: 7

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `dependency.go` | 270 | *(functions/helpers)* | Moderate (C=10) | ValidateTaskDependencies validates that adding a task with given dependencies |
| `dependency_batch.go` | 77 | *(functions/helpers)* | Moderate (C=8) | ApplyTaskDependencyTransitionsWithTx applies dependency effects for an |
| `dependency_block.go` | 198 | *(functions/helpers)* | Moderate (C=10) | ReopenTaskWithAutoBlock reopens a task and automatically blocks all dependent tasks. |
| `dependency_discovery.go` | 50 | *(functions/helpers)* | Simple (C=5) |  |
| `dependency_graph.go` | 107 | *(functions/helpers)* | Moderate (C=7) | dependencyGraph is scoped to one epic and one transaction. It indexes both |
| `dependency_unblock.go` | 291 | *(functions/helpers)* | Moderate (C=10) | Constants for dependency block reason prefixes. |
| `history.go` | 370 | `HistoryFilters`, `TaskHistoryRepository` | Complex (C=17) | Deprecated: Use EntityHistoryFilters instead. |
| `repository.go` | 179 | `NoteCreator`, `TaskRepository` | Moderate (C=5) | Package repository provides data access layer with context support. |
| `repository_analytics.go` | 326 | `FeatureTaskCounts` | Moderate (C=9) | GetStatusBreakdownMapBatch returns status counts as maps for multiple features in a single |
| `repository_bulk.go` | 146 | *(functions/helpers)* | Moderate (C=7) | Delete deletes a task (and its history via CASCADE) |
| `repository_create.go` | 134 | *(functions/helpers)* | Moderate (C=7) |  |
| `repository_list.go` | 443 | *(functions/helpers)* | Complex (C=8) | ListByFeature retrieves all tasks for a feature |
| `repository_metadata.go` | 278 | `TaskDisplayDataRaw` | Moderate (C=7) | UpdateMetadata updates only metadata fields (title, description, file_path) |
| `repository_read.go` | 323 | *(functions/helpers)* | Moderate (C=7) |  |
| `repository_status.go` | 283 | *(functions/helpers)* | Moderate (C=9) |  |
| `repository_status_raw.go` | 250 | *(functions/helpers)* | Moderate (C=8) | StatusUpdateRaw performs an atomic status update without any business-logic validation. |
| `repository_task_metadata_update.go` | 96 | *(functions/helpers)* | Moderate (C=9) |  |
| `repository_update.go` | 468 | *(functions/helpers)* | Complex (C=10) |  |
| `tracing_test_helper.go` | 12 | *(functions/helpers)* | Simple (C=1) | SetTracerForTesting replaces the package-level tracer with the provided tracer. |

## `internal/repository/techdebt`

- **Purpose:** Go package
- **Size:** 2 prod files (552 LOC) · 1 test files (721 LOC) · Fan-in: 3 · Fan-out: 4

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `repository.go` | 448 | `TechDebtFilters`, `TechDebtRepository` | Complex (C=8) | TechDebtFilters defines filter options for listing tech-debt items. |
| `repository_tx.go` | 104 | *(functions/helpers)* | Moderate (C=6) | GetByKeyTx retrieves a tech-debt item by its key (case-insensitive) inside tx. |

## `internal/repository/templateenrich`

- **Purpose:** Go package
- **Size:** 1 prod files (210 LOC) · 1 test files (307 LOC) · Fan-in: 1 · Fan-out: 2

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `repository.go` | 210 | `TemplateEnrichmentRepository` | Moderate (C=3) | TemplateEnrichmentRepository provides consolidated enrichment data |

## `internal/repository/worksession`

- **Purpose:** Go package
- **Size:** 1 prod files (615 LOC) · 0 test files (0 LOC) · Fan-in: 2 · Fan-out: 3

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `repository.go` | 615 | `WorkSessionRepository`, `SessionStats`, `SessionAnalytics` | Hotspot (C=17) | WorkSessionRepository handles CRUD operations for work sessions |

## `internal/research`

- **Purpose:** Package research loads and structurally validates the research artifacts required before workflow-managed work can advance beyond research.
- **Size:** 3 prod files (411 LOC) · 2 test files (201 LOC) · Fan-in: 3 · Fan-out: 4

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `failure_source.go` | 26 | `FailureSource`, `ValidationFailure` | Simple (C=2) | FailureSource identifies the operation that produced a validation error. |
| `recipes.go` | 166 | `CatalogSource`, `Catalog`, `Recipe`, `Module`, `Rigor`, `Paths` | Moderate (C=9) | Package research loads and structurally validates the research artifacts |
| `validator.go` | 219 | *(functions/helpers)* | Moderate (C=10) |  |

## `internal/routing`

- **Purpose:** Package routing provides pure Go routing document parsing, route resolution, and diagnostic redaction with zero filesystem, database, or network I/O.
- **Size:** 22 prod files (5,447 LOC) · 17 test files (4,000 LOC) · Fan-in: 4 · Fan-out: 1

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `digest.go` | 134 | *(functions/helpers)* | Moderate (C=6) |  |
| `document.go` | 228 | *(functions/helpers)* | Moderate (C=8) | ParseRoutingDocument parses and strictly validates a schema_version: 1 |
| `document_instruction_levels.go` | 187 | *(functions/helpers)* | Moderate (C=7) |  |
| `document_marshal.go` | 141 | *(functions/helpers)* | Moderate (C=10) | MarshalYAML encodes RouteDescriptor while preserving explicit `effort: null` |
| `document_validate.go` | 368 | *(functions/helpers)* | Moderate (C=9) |  |
| `e40_profile_catalog.go` | 252 | *(functions/helpers)* | Moderate (C=10) |  |
| `e40_profile_import.go` | 313 | *(functions/helpers)* | Moderate (C=9) | MaxE40ProfileBytes caps untrusted E40 profile YAML payloads at 1 MiB. |
| `frozen_bundle.go` | 263 | *(functions/helpers)* | Moderate (C=9) |  |
| `gate_a.go` | 367 | `InlineAdmissibilityDecision`, `StaticInlineAdmissibility` | Moderate (C=10) | InlineSurfaceEnabled activates the Rider inline/v1 execution surface in Gate A. |
| `inventory_store.go` | 446 | `HarnessProber`, `CatalogProber`, `InventoryByteStore`, `RefreshOptions` | Complex (C=7) | InventorySchemaVersion is the current JSON schema version for .shark/harness-inventory.jso |
| `phase1.go` | 130 | `StepSnapshotParams` | Moderate (C=7) | StepSnapshotParams supplies raw workflow step fields for constructing a |
| `phase2_gate.go` | 109 | *(functions/helpers)* | Moderate (C=8) | EvaluatePhase2GateA resolves a RoutePlan for shark run pre-claim Gate A |
| `redact.go` | 269 | *(functions/helpers)* | Moderate (C=10) |  |
| `resolve.go` | 222 | *(functions/helpers)* | Moderate (C=10) | ResolveExecution purely resolves an immutable RoutePlan or redacted |
| `resolve_bindings.go` | 357 | *(functions/helpers)* | Moderate (C=9) |  |
| `resolve_frozen.go` | 220 | *(functions/helpers)* | Moderate (C=10) | UnmarshalJSON decodes FrozenPlanBundle while recording unknown or non-sparse |
| `resolve_precedence.go` | 455 | *(functions/helpers)* | Complex (C=10) |  |
| `resolve_validate.go` | 139 | *(functions/helpers)* | Moderate (C=10) |  |
| `review_merge.go` | 97 | *(functions/helpers)* | Moderate (C=7) | MergeStepReviewPolicy merges two StepReviewPolicy values using the stricter |
| `review_policy.go` | 57 | *(functions/helpers)* | Simple (C=4) | EffectiveReviewDimensions returns the required independence dimensions for policy, |
| `types.go` | 455 | `EffortMode`, `DiagnosticCode`, `RoutingDocument`, `HarnessDescriptor`, `RouteDescriptor`, `WorkflowRoutingOverride` | Complex (C=7) | Package routing provides pure Go routing document parsing, route resolution, |
| `version_constraints.go` | 238 | *(functions/helpers)* | Moderate (C=7) |  |

## `internal/routing/inventory`

- **Purpose:** Package inventory provides OS filesystem (atomic 0600) and direct exec adapters for internal/routing's pure advisory inventory lifecycle.
- **Size:** 1 prod files (403 LOC) · 1 test files (175 LOC) · Fan-in: 2 · Fan-out: 1

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `prober.go` | 403 | `OSInventoryStore`, `ExecHarnessProber` | Complex (C=9) | Package inventory provides OS filesystem (atomic 0600) and direct exec |

## `internal/runner`

- **Purpose:** Package runner provides the AgentDispatcher interface and related types for invoking external AI agents (Claude, Codex, etc.) as part of the E22 run loop.
- **Size:** 59 prod files (13,294 LOC) · 129 test files (28,437 LOC) · Fan-in: 3 · Fan-out: 16

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `adapter_common.go` | 331 | `PolicyDenialError` | Moderate (C=9) |  |
| `attempt_reconcile.go` | 193 | *(functions/helpers)* | Moderate (C=8) |  |
| `attempt_record.go` | 355 | `AttemptIdentityExpectation`, `AttemptVerificationError` | Moderate (C=10) |  |
| `attempt_state.go` | 357 | `AttemptLifecycleState`, `EffectCertainty`, `AttemptCorrelation`, `PromptProvenance`, `AttemptFailure`, `InlineFallbackGateOutcome` | Moderate (C=10) | AttemptVersionV1 identifies the I-02 AttemptRecord schema version. |
| `bug_evidence_root.go` | 144 | *(functions/helpers)* | Moderate (C=10) | BugWorktreeProjectRoot maps the parent Shark project into its linked worktree. |
| `bug_worktree_resume.go` | 42 | *(functions/helpers)* | Moderate (C=10) | RetainedBugWorktree finds the checkout previously created by shark run for |
| `claude_dispatcher.go` | 186 | `ClaudeDispatcher` | Moderate (C=7) | ClaudeDispatcher implements RouteAwareDispatcher by invoking the claude CLI |
| `claude_envelope.go` | 211 | `InvalidProviderEnvelopeError` | Moderate (C=9) | InvalidProviderEnvelopeError indicates an unusable Claude transport result. |
| `codex_dispatcher.go` | 182 | `CodexDispatcher` | Moderate (C=8) | CodexDispatcher implements RouteAwareDispatcher by invoking the codex CLI tool |
| `codex_jsonl.go` | 315 | `InvalidCodexStreamError` | Moderate (C=9) | InvalidCodexStreamError indicates an unusable or truncated Codex JSONL stream. |
| `controller.go` | 488 | `GateIngestDeps`, `RunOptions`, `RunProgress`, `RunResult`, `OutstandingTransition`, `StageLog` | Complex (C=6) | Package runner provides the AgentDispatcher interface and related types for |
| `controller_advance.go` | 155 | *(functions/helpers)* | Moderate (C=7) | The advance_status action and dry-run status simulation. |
| `controller_attempt.go` | 309 | *(functions/helpers)* | Moderate (C=9) |  |
| `controller_attempt_journal.go` | 228 | *(functions/helpers)* | Moderate (C=8) |  |
| `controller_cascade.go` | 271 | *(functions/helpers)* | Moderate (C=10) | The cascade action: child fan-out and parent auto-advance. |
| `controller_gate.go` | 318 | *(functions/helpers)* | Moderate (C=9) | The gate_result_v1 stage: contract resolution, ingestion and triage. |
| `controller_gate_b.go` | 365 | *(functions/helpers)* | Moderate (C=10) | revalidateGateBAndMaybeRerender enforces Gate B launch revalidation |
| `controller_inline_reserve.go` | 307 | `InlineReservationOutput` | Moderate (C=7) |  |
| `controller_parking.go` | 58 | *(functions/helpers)* | Simple (C=5) | The live fail-closed boundary for automatic exits from a parking step (B100). |
| `controller_provenance.go` | 51 | `AttemptProvenanceSummary` | Simple (C=5) | AttemptProvenanceSummary is an opt-in per-attempt routing provenance summary |
| `controller_question.go` | 106 | *(functions/helpers)* | Moderate (C=8) | The Question responder handoff. |
| `controller_recovery.go` | 413 | *(functions/helpers)* | Complex (C=9) |  |
| `controller_route_render.go` | 240 | *(functions/helpers)* | Moderate (C=9) | resolveInitialStagePlan resolves the stage's initial RoutePlan and harness |
| `controller_routing_gate.go` | 193 | *(functions/helpers)* | Moderate (C=10) |  |
| `controller_run.go` | 437 | *(functions/helpers)* | Complex (C=9) | The orchestration loop of RunController. |
| `controller_spawn.go` | 318 | *(functions/helpers)* | Moderate (C=9) | The spawn_agent stage. |
| `controller_spawn_result.go` | 382 | *(functions/helpers)* | Moderate (C=10) | The handling of a spawn_agent stage's dispatch result. |
| `controller_support.go` | 287 | *(functions/helpers)* | Moderate (C=6) | Stage failure, transcript and dispatcher support. |
| `copilot_dispatcher.go` | 169 | `CopilotDispatcher` | Moderate (C=7) | CopilotDispatcher implements RouteAwareDispatcher by invoking the GitHub Copilot |
| `copilot_jsonl.go` | 243 | `InvalidCopilotStreamError` | Moderate (C=9) | InvalidCopilotStreamError indicates an unusable, incomplete, or truncated Copilot JSONL st |
| `dispatcher.go` | 495 | `AgentDispatcher`, `DispatchPreflighter`, `AdapterCapabilities`, `PreparedAttempt`, `RouteAwareDispatcher`, `RouteIdentity` | Complex (C=7) | Package runner provides the AgentDispatcher interface and related types for |
| `dispatcher_unix.go` | 37 | *(functions/helpers)* | Simple (C=3) |  |
| `gate_ingest.go` | 310 | `GateIngestRequest`, `GateIngestResult`, `ResearchSelection` | Moderate (C=7) | This file implements T-E34-F05-004's shared GateResult ingestion boundary |
| `gate_ingest_prepare.go` | 104 | *(functions/helpers)* | Moderate (C=9) |  |
| `liveness.go` | 550 | `LivenessRecorder` | Hotspot (C=6) | Package runner — run-liveness recorder (stage-boundary state machine, |
| `logging.go` | 338 | *(functions/helpers)* | Moderate (C=5) | Package runner |
| `outcome_routing.go` | 216 | *(functions/helpers)* | Moderate (C=6) | Routing a legacy worker reply to a workflow status. |
| `output_format.go` | 38 | *(functions/helpers)* | Simple (C=4) | Package runner provides the AgentDispatcher interface and related types for |
| `recovery_eligibility.go` | 209 | `RecoveryDecision`, `RecoveryEvaluationInput`, `RecoveryEligibility` | Moderate (C=9) | PauseReasonUncertainMutation is the bounded RunResult.PauseReason emitted when |
| `redact.go` | 43 | *(functions/helpers)* | Moderate (C=7) |  |
| `review_admission.go` | 302 | `ReviewAdmissionDecision`, `ReviewAdmissionVerdict` | Moderate (C=9) | ReviewAdmissionDecision is the closed 7-value verdict decision for |
| `review_lineage.go` | 436 | *(functions/helpers)* | Complex (C=9) |  |
| `review_status.go` | 142 | *(functions/helpers)* | Moderate (C=9) | reviewRuntimePrefix names only the parent-designated project's reserved run |
| `rework_blocker_history.go` | 164 | `GateResultHistoryReader` | Moderate (C=9) | GateResultHistoryReader reads persisted GateResult summary and finding notes |
| `rework_candidate.go` | 307 | *(functions/helpers)* | Moderate (C=9) | The identity of the checkout a failing stage worked in (B092). |
| `rework_candidate_flags_unix.go` | 8 | *(functions/helpers)* | Simple (C=1) | Inventory files must not be replaced by symlinks. |
| `rework_candidate_git.go` | 63 | *(functions/helpers)* | Simple (C=3) | Bounded, program-free Git reads for the candidate identity (B092). |
| `rework_candidate_sub.go` | 328 | *(functions/helpers)* | Moderate (C=8) | Content of the submodules and embedded repositories of a candidate (B092). |
| `rework_candidate_support.go` | 42 | *(functions/helpers)* | Moderate (C=8) | bugGitRunner runs one git command against a fixed repository. |
| `rework_decision.go` | 94 | *(functions/helpers)* | Simple (C=5) | Run pauses that stop automatic rework before the next launch (E42-F02). |
| `rework_eligibility.go` | 84 | *(functions/helpers)* | Simple (C=5) | Which applied failure routes the run-local repeat guard observes (B092). |
| `rework_evidence.go` | 215 | *(functions/helpers)* | Moderate (C=7) | A comparable digest of the evidence behind one applied failure route (B092). |
| `rework_guard.go` | 201 | *(functions/helpers)* | Moderate (C=10) | The run-local stop for a rework route that repeats without progress (B092). |
| `rework_project_discovery.go` | 98 | *(functions/helpers)* | Moderate (C=9) | proveNoProjectRepository treats only a normal Git exit with no discovery |
| `rework_stop.go` | 204 | `ReworkStop`, `ReworkStopEvaluator` | Moderate (C=8) | The native rework stop decision shared by shark run, shark next, |
| `rework_window.go` | 167 | `GateReworkEntry`, `GateReworkWindowReader` | Moderate (C=7) | GateReworkEntry is one persisted GateResult summary inside the rework window. |
| `shell_quote.go` | 103 | *(functions/helpers)* | Simple (C=4) | shellSafeChars is the set of ASCII bytes that can appear unquoted in a |
| `transcript.go` | 168 | *(functions/helpers)* | Moderate (C=5) | Package runner — transcript file capture. |
| `worktree.go` | 174 | `WorktreeCreator`, `GitWorktreeCreator` | Moderate (C=7) | Package runner provides the AgentDispatcher interface and related types for |

## `internal/runner/integration_test`

- **Purpose:** Package integration_test provides a self-contained test environment for end-to-end testing of the shark run loop, status transitions, and agent dispatch without real LLM calls or touching the production database.
- **Size:** 1 prod files (447 LOC) · 7 test files (1,310 LOC) · Fan-in: 0 · Fan-out: 6

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `env.go` | 447 | `Env`, `MockDispatcher` | Complex (C=6) | Package integration_test provides a self-contained test environment for |

## `internal/searchindex`

- **Purpose:** Package searchindex provides the shared SQL projection for the unified search index so migrations and repositories cannot drift.
- **Size:** 1 prod files (205 LOC) · 0 test files (0 LOC) · Fan-in: 2 · Fan-out: 1

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `sql.go` | 205 | *(functions/helpers)* | Moderate (C=2) | Package searchindex provides the shared SQL projection for the unified search |

## `internal/services`

- **Purpose:** Package services — CascadeService enumerates dispatchable children for the in-process `shark run` controller.
- **Size:** 123 prod files (32,140 LOC) · 128 test files (70,735 LOC) · Fan-in: 10 · Fan-out: 32

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `aggregate_mutation_coordinator.go` | 234 | `AggregateMutationRepository`, `AggregateMutationCoordinator` | Complex (C=16) | AggregateMutationRepository is the service-owned persistence contract for |
| `aggregate_policy.go` | 82 | *(functions/helpers)* | Moderate (C=12) | calculateFeatureProgressInfo is the single pure policy for deriving feature |
| `analytics_dto.go` | 31 | `SessionAnalytics`, `SessionAnalyticsInput`, `SessionAnalyticsResult` | Simple (C=1) | SessionAnalytics holds aggregated analytics for work sessions across multiple tasks. |
| `bug_dto.go` | 72 | `CreateBugInput`, `BugUpdates`, `BugFilters`, `TriageBugInput` | Simple (C=1) | CreateBugInput contains the parameters for creating a new bug. |
| `bug_repo_adapter.go` | 24 | `BugAdapterRepository` | Simple (C=1) | BugAdapterRepository defines the minimal interface needed by |
| `bug_service.go` | 644 | `BugRepository`, `LinkValidatorEpicRepo`, `LinkValidatorFeatureRepo`, `LinkValidatorTaskRepo`, `TagAttacher`, `BugService` | Hotspot (C=26) |  |
| `cascade_reopen.go` | 499 | `ParentReopenHistoryQuerier`, `CascadeFeatureRepo`, `CascadeEpicRepo`, `EntityHistoryTxRecorder` | Hotspot (C=34) | cascade_reopen.go is the single source of truth for all parent-reopen logic. |
| `cascade_service.go` | 214 | `CascadeChild`, `CascadeChildrenState`, `CascadeTaskRepo`, `CascadeEpicLookup`, `CascadeFeatureLister`, `CascadeWorkflowProvider` | Moderate (C=7) | Package services — CascadeService enumerates dispatchable children for the |
| `change_card_service.go` | 546 | `ChangeCardRepository`, `ChangeCardService` | Hotspot (C=22) |  |
| `change_dto.go` | 64 | `CreateChangeCardInput`, `ChangeCardFilters`, `ChangeCardUpdates` | Simple (C=1) | CreateChangeCardInput contains the parameters for creating a new change-card. |
| `change_repo_adapter.go` | 24 | `ChangeCardAdapterRepository` | Simple (C=1) | ChangeCardAdapterRepository defines the minimal interface needed by |
| `claim_service.go` | 392 | `ClaimRepository`, `WorkSessionLog`, `TaskKeyResolver`, `ClaimService`, `ClaimInput` | Moderate (C=8) |  |
| `config_service.go` | 414 | `ConfigService`, `PatternTestResult`, `PatternValidationReport`, `FormatOutput`, `PresetAddResult`, `ShowConfigResult` | Complex (C=14) | ConfigService encapsulates business logic for configuration management, |
| `content_bundle_service.go` | 487 | `BundleContentKind`, `BundleContentSource`, `BundleContentGetOptions`, `BundleContent`, `BundleContentEntry`, `BundleContentNotFoundError` | Complex (C=9) |  |
| `context_service.go` | 307 | `ContextService` | Moderate (C=10) | Bug is an alias to avoid import issues - the actual type comes from models. |
| `dashboard_analytics_dto.go` | 59 | `BugAnalyticsResult`, `ChangeCardAnalyticsResult`, `TechDebtAnalyticsResult`, `DashboardAnalyticsResult` | Simple (C=1) | BugAnalyticsResult contains bug analytics data for CLI/JSON output. |
| `dashboard_analytics_service.go` | 168 | `BugSummaryRepository`, `ChangeCardSummaryRepository`, `TechDebtSummaryRepository`, `DashboardAnalyticsService` | Moderate (C=5) | BugSummaryRepository defines the aggregate query methods that DashboardAnalyticsService |
| `display_service.go` | 462 | `DisplayEpicRepository`, `DisplayFeatureRepository`, `DisplayTaskRepository`, `DisplayNoteRepository`, `DisplayTemplateEnrichmentRepository`, `DisplayMode` | Complex (C=9) | DisplayEpicRepository is the interface DisplayService needs for epic data access. |
| `display_service_details.go` | 271 | *(functions/helpers)* | Moderate (C=9) | ResolveEpicAction looks up the orchestrator action for an epic's current status. |
| `edit_service.go` | 133 | `EditService`, `WriteFileResult` | Complex (C=14) | EditService provides filesystem write operations for the web viewer. |
| `entity_adapter.go` | 215 | *(functions/helpers)* | Moderate (C=5) | entityAdapterRepo is the minimal typed repository seam every generic |
| `entity_advance_guard.go` | 160 | `AdvanceGuardRecorder`, `AdvanceGuardTxRecorder` | Moderate (C=9) | The advance guard protects a guarded transition against replay. |
| `entity_disposition_attest.go` | 395 | `DispositionMarkerMeta` | Moderate (C=10) |  |
| `entity_disposition_guard.go` | 225 | `TxBeginner`, `DispositionGuardDeps` | Moderate (C=10) |  |
| `entity_document_service.go` | 244 | `EntityDocumentRepository`, `EntityDocumentLinkRepository`, `EntityKeyLookup`, `EntityDocumentService` | Moderate (C=10) | ErrAmbiguousDocumentTitle indicates that more than one linked document on |
| `entity_evidence.go` | 181 | *(functions/helpers)* | Moderate (C=10) | Transition evidence: the research report gate and the bug gate admission. |
| `entity_history_service.go` | 54 | `EntityHistoryQuerier`, `EntityHistoryService` | Simple (C=3) | EntityHistoryQuerier is the interface EntityHistoryService depends on for queries. |
| `entity_preview_transition.go` | 35 | *(functions/helpers)* | Moderate (C=6) | ValidatePreviewTransition checks a projected nonparking transition without |
| `entity_publication.go` | 23 | *(functions/helpers)* | Simple (C=2) |  |
| `entity_registry.go` | 79 | `EntityRegistry` | Simple (C=2) | EntityRegistry maps EntityType to EntityRepository, providing a single |
| `entity_relationship_service.go` | 398 | `EntityRelationshipRepository`, `TaskByIDResolver`, `EntityRelationshipService` | Complex (C=13) | EntityRelationshipRepository defines the data access contract for |
| `entity_repository.go` | 76 | `EntityTxRepository`, `EntityRepository` | Simple (C=1) | EntityTxRepository is an optional capability on EntityRepository |
| `entity_service.go` | 338 | `EntityHistoryRecorder`, `ReviewReworkQuestionBlocker`, `EntityHistoryOpts`, `RejectionNoteCreator`, `RejectionNoteTxCreator`, `TransitionFeatures` | Moderate (C=6) | EntityHistoryRecorder creates entity history records during status transitions. |
| `entity_transition.go` | 476 | *(functions/helpers)* | Complex (C=9) | The shared status transition flow and the status write. |
| `entity_transition_outcome_reason.go` | 59 | *(functions/helpers)* | Moderate (C=7) | transitionReasonSink is implemented by an EntityRepository whose durable |
| `epic_analytics_service.go` | 572 | `EpicAnalyticsRepository`, `EpicAnalyticsTaskRepository`, `EpicAnalyticsService`, `EpicDisplayData` | Hotspot (C=22) |  |
| `epic_base_commit.go` | 165 | `EpicHistoryLister` | Moderate (C=8) | gitRunner runs `git args...` in dir and returns trimmed stdout. It is the |
| `epic_dto.go` | 244 | `CreateEpicInput`, `EpicUpdates`, `CreateFeatureInput`, `EpicFilters`, `EpicHealthInfo`, `Impediment` | Moderate (C=1) | CreateEpicInput contains the parameters for creating a new epic. |
| `epic_repo_adapter.go` | 25 | `EpicAdapterRepository` | Simple (C=1) | EpicAdapterRepository defines the minimal interface needed by |
| `epic_service.go` | 464 | `EpicRepository`, `EpicTaskLister`, `EpicFeatureCounter`, `EpicService` | Complex (C=8) |  |
| `epic_service_crud.go` | 423 | *(functions/helpers)* | Complex (C=9) | GetRelatedDocuments returns the documents associated with an epic. |
| `epic_service_helpers.go` | 271 | *(functions/helpers)* | Moderate (C=9) | validateCreateEpicInput checks the title and the configured size/tag |
| `feature_completion_atomic.go` | 159 | *(functions/helpers)* | Moderate (C=8) |  |
| `feature_dto.go` | 32 | `FeatureUpdates` | Simple (C=1) | FeatureUpdates contains fields that can be updated on an existing feature. |
| `feature_progress_service.go` | 405 | `FeatureProgressRepo`, `FeatureProgressTaskRepo`, `FeatureProgressService` | Complex (C=17) | FeatureProgressRepo defines the minimal feature repository interface needed by FeatureProg |
| `feature_repo_adapter.go` | 24 | `FeatureAdapterRepository` | Simple (C=1) | FeatureAdapterRepository defines the minimal interface needed by |
| `feature_service.go` | 315 | `FeatureRepository`, `FeatureEpicLookup`, `FeatureTaskCounter`, `FeatureService` | Moderate (C=4) |  |
| `feature_service_completion.go` | 358 | *(functions/helpers)* | Moderate (C=10) | UpdateFeatureKey renames a feature key. Returns an error if the new key is already in use. |
| `feature_service_display.go` | 347 | `FeatureDisplayData` | Moderate (C=8) | DeleteFeature deletes a feature by key. |
| `feature_service_progress_create.go` | 458 | *(functions/helpers)* | Complex (C=10) |  |
| `feature_service_read.go` | 238 | *(functions/helpers)* | Moderate (C=8) | GetNextStatus returns the available transitions for the current status of a feature. |
| `feature_service_transition.go` | 285 | *(functions/helpers)* | Moderate (C=10) | TransitionStatusWithTx validates and performs a feature status transition |
| `harness_service.go` | 215 | `HarnessIdentity`, `ClaimReader`, `HarnessResolver` | Moderate (C=9) | HarnessIdentity captures the harness type, version, and model resolved |
| `helpers.go` | 44 | *(functions/helpers)* | Simple (C=3) | requireNonNil panics if value is nil. Used in service constructors to validate |
| `idea_dto.go` | 104 | `CreateIdeaInput`, `UpdateIdeaInput`, `IdeaFilters` | Simple (C=1) | CreateIdeaInput contains the parameters for creating a new idea. |
| `idea_repo_adapter.go` | 34 | `IdeaAdapterRepository` | Simple (C=1) | IdeaAdapterRepository defines the minimal interface needed by |
| `idea_service.go` | 367 | `IdeaRepository`, `IdeaService` | Complex (C=15) | IdeaRepository defines the repository interface needed by IdeaService. |
| `interface_checks.go` | 19 | *(functions/helpers)* | Simple (C=1) | Compile-time interface satisfaction checks. |
| `note_service.go` | 176 | `NoteEntityNoteRepository`, `NoteEntityDetails`, `NoteService` | Moderate (C=9) | NoteEntityNoteRepository defines the repository interface for entity notes. |
| `note_service_tx.go` | 130 | `NoteTxRepository` | Moderate (C=8) | NoteTxRepository is the optional transaction-aware capability on |
| `parking_exit.go` | 120 | `EntityHistoryTxQuerier` | Moderate (C=8) | A parking step grants no exit that the step the entity was parked from lacks. |
| `parking_resume.go` | 146 | `ParkingResumeService` | Moderate (C=7) | ErrParkingResumeUnresolved reports that history does not name the step a |
| `plan_hierarchy_service.go` | 555 | `PlanHierarchyChild`, `PlanHierarchyChildrenState`, `PlanHierarchySnapshotReader`, `PlanHierarchyClaimPolicy`, `PlanHierarchyWorkflowProvider`, `PlanHierarchyEdge` | Hotspot (C=9) | Package services — PlanHierarchyService enumerates direct children for |
| `portfolio_advice_finalize.go` | 126 | *(functions/helpers)* | Moderate (C=8) |  |
| `portfolio_advice_service.go` | 118 | `PortfolioAdviceWorkflowProvider`, `PortfolioAdviceService` | Simple (C=5) |  |
| `portfolio_child_evidence.go` | 178 | *(functions/helpers)* | Moderate (C=8) |  |
| `portfolio_graph.go` | 541 | *(functions/helpers)* | Hotspot (C=10) |  |
| `portfolio_planning_service.go` | 155 | `PortfolioPlan`, `PortfolioPlanningService` | Complex (C=14) | PortfolioPlan is the service-layer selection result for bare shark plan. |
| `portfolio_relationship_evidence.go` | 243 | *(functions/helpers)* | Moderate (C=8) |  |
| `portfolio_snapshot_reader.go` | 21 | `PortfolioSnapshotSource`, `PortfolioClaimFilter` | Simple (C=1) | PortfolioSnapshotSource loads the complete database-backed portfolio advice |
| `question_blocker.go` | 233 | `QuestionBlock`, `QuestionBlockedError`, `QuestionBlockerRelationshipReader`, `QuestionBlockerRegistry`, `QuestionBlockerQuestionReader`, `QuestionBlockerTxRelationshipReader` | Complex (C=18) | questionBlockMatch pairs a qualifying incoming question_blocks edge with |
| `question_repo_adapter.go` | 27 | `QuestionAdapterRepository` | Simple (C=1) | QuestionAdapterRepository is the narrow typed repository seam required by |
| `question_service.go` | 483 | `QuestionRepository`, `QuestionUpdates`, `QuestionListFilter`, `QuestionFullReadDeniedError`, `QuestionOwnerMismatchError`, `QuestionRuleError` | Complex (C=10) |  |
| `question_service_read.go` | 250 | *(functions/helpers)* | Moderate (C=9) | GetQuestion returns a canonical persisted Question. |
| `question_service_status.go` | 45 | `QuestionTransitionPolicyError` | Simple (C=5) | SetQuestionStatus is the narrow persistence seam used by the workflow |
| `question_workflow_service.go` | 377 | `ConfigureWorkflowInput`, `RecordQuestionResponseInput`, `ResolveQuestionInput`, `WithdrawQuestionInput`, `SupersedeQuestionInput` | Hotspot (C=23) |  |
| `recent_dto.go` | 27 | `RecentFilters`, `RecentItem` | Simple (C=1) | RecentFilters is the input DTO for RecentService.ListRecent. |
| `recent_service.go` | 244 | `RecentService` | Hotspot (C=43) | recentTaskRepo is the consumer-side interface for fetching recent tasks. |
| `research_transition_error.go` | 26 | `ResearchTransitionError` | Simple (C=3) | ResearchTransitionError identifies a failure while validating research for a transition. |
| `resume_service.go` | 394 | `ResumeEpicRepository`, `ResumeFeatureRepository`, `ResumeTaskRepository`, `ResumeEntityNoteRepository`, `ResumeSessionStats`, `ResumeWorkSessionRepository` | Hotspot (C=22) | ResumeEpicRepository defines the epic repository interface needed by ResumeService. |
| `rework_resume_marker.go` | 82 | `ReworkResumeMarker` | Moderate (C=10) | ReworkResumeRecordKind is the reserved note metadata kind written only by |
| `rework_resume_service.go` | 178 | `ReworkResumeStore`, `ReworkResumeTxStarter`, `ReworkResumeStatusReader`, `ReworkPauseProof`, `ReworkPauseVerifier`, `ReworkResumeService` | Moderate (C=7) |  |
| `search_indexer.go` | 46 | `SearchIndexer` | Simple (C=4) | SearchIndexer is the service-layer seam for keeping the unified FTS index |
| `search_service.go` | 107 | `SearchRepository`, `SearchService` | Complex (C=14) | SearchRepository defines data access for cross-entity search. |
| `size_enforcement.go` | 63 | `SizeEnforcementConfig`, `EmptySizeEnforcementConfig`, `SizeRequiredError` | Moderate (C=6) | SizeEnforcementConfig is the narrow contract entity services need from |
| `sprint_admission_service.go` | 233 | `SprintAdmissionState`, `SprintAdmissionReasonCode`, `SprintAdmissionCandidate`, `SprintAdmissionEvidence`, `SprintAdmissionEvidenceReader`, `PortfolioSprintAdmissionEvidenceReader` | Moderate (C=12) |  |
| `sprint_analytics_dto.go` | 169 | `AnalyticsVelocityRow`, `AnalyticsVelocitySprint`, `AnalyticsAssignedEntity`, `AnalyticsCompletionEvent`, `AnalyticsPhaseTimeRow`, `SprintAnalyticsRepository` | Moderate (C=1) | --------------------------------------------------------------------------- |
| `sprint_analytics_service.go` | 692 | `SprintAnalyticsService` | Hotspot (C=37) | SprintAnalyticsService orchestrates sprint analytics queries (E19-F04). |
| `sprint_repo_adapter.go` | 32 | `SprintAdapterRepository` | Simple (C=1) | SprintAdapterRepository defines the minimal interface needed by |
| `sprint_service.go` | 3941 | `SprintRepository`, `SprintAssignmentQueryRepository`, `SprintCapacityRepository`, `SprintClaimReader`, `SprintActiveClaimReader`, `SprintQuestionBlocker` | Hotspot (C=42) |  |
| `standalone_planning_service.go` | 382 | `StandalonePlanCollection`, `StandalonePlanCandidate`, `StandalonePlan`, `StandalonePlanBugReader`, `StandalonePlanChangeReader`, `StandalonePlanTechDebtReader` | Moderate (C=11) | StandalonePlanCollection identifies a supported root collection for |
| `tag_errors.go` | 115 | `ValidationError`, `NotFoundError`, `ConflictError`, `TagInUseError`, `UnregisteredTagError`, `TagFilterUnavailableError` | Simple (C=1) | ValidationError is returned by TagService when user-supplied input fails |
| `tag_filter_helper.go` | 25 | *(functions/helpers)* | Simple (C=4) | filterByTagIDs applies an in-memory set-membership filter over ents by |
| `tag_query.go` | 21 | `TagQueryOp` | Simple (C=2) | TagQueryOp is the multi-tag filter operator for EntityIDsByTags. |
| `tag_service.go` | 408 | `TagEnforcementConfig`, `EmptyTagEnforcementConfig`, `TagService`, `TagQuerier` | Complex (C=9) |  |
| `tag_service_helpers.go` | 111 | *(functions/helpers)* | Moderate (C=7) | ListTagsForEntity returns the sorted ascending list of normalized tag names |
| `task_dependency_aggregate.go` | 175 | *(functions/helpers)* | Moderate (C=9) |  |
| `task_dependency_policy.go` | 64 | *(functions/helpers)* | Simple (C=5) |  |
| `task_dto.go` | 125 | `CreateTaskInput`, `TaskUpdates`, `TaskFilters`, `DependencyTree`, `TaskNode` | Simple (C=1) | CreateTaskInput contains the parameters for creating a new task. |
| `task_history_service.go` | 170 | `TaskHistoryTaskRepository`, `TaskHistoryFeatureRepository`, `TaskHistoryEpicRepository`, `TaskHistoryService` | Moderate (C=9) | TaskHistoryTaskRepository defines the task repository methods needed by TaskHistoryService |
| `task_query_builder.go` | 257 | `TaskQueryBuilder`, `SortField` | Complex (C=15) | TaskQueryBuilder provides a fluent interface for building complex task queries. |
| `task_query_service.go` | 281 | `TaskQueryRepository`, `TaskQueryService` | Hotspot (C=22) | TaskQueryRepository defines the repository interface needed by TaskQueryService. |
| `task_repo_adapter.go` | 54 | `TaskAdapterRepository` | Simple (C=2) | TaskAdapterRepository defines the minimal interface needed by |
| `task_service.go` | 382 | `WorkSessionStats`, `TaskWorkSessions`, `WorkSessionRepository`, `TaskRepository`, `TaskHistoryRepository`, `HistoryFilters` | Moderate (C=3) |  |
| `task_service_documents.go` | 96 | *(functions/helpers)* | Simple (C=4) | SetWritableDocRepo sets the writable document repository for link/unlink operations. |
| `task_service_entity_adapter.go` | 309 | *(functions/helpers)* | Moderate (C=7) | statusTransitionOpts bundles metadata for routing through StatusUpdateRaw |
| `task_service_history.go` | 77 | *(functions/helpers)* | Simple (C=3) | GetWorkSessions retrieves work sessions and statistics for a task. |
| `task_service_lookup.go` | 157 | *(functions/helpers)* | Moderate (C=7) |  |
| `task_service_mutation.go` | 347 | *(functions/helpers)* | Moderate (C=8) | CreateTask creates a new task with automatic key generation and file creation. |
| `task_service_query.go` | 337 | `RelationshipWithTask`, `TaskDisplayData` | Moderate (C=9) | GetTask retrieves a task by key. |
| `task_service_transition.go` | 383 | *(functions/helpers)* | Moderate (C=10) |  |
| `tech_debt_dto.go` | 69 | `CreateTechDebtInput`, `TechDebtUpdates`, `TechDebtFilters`, `TriageTechDebtInput` | Simple (C=1) | CreateTechDebtInput contains the parameters for creating a new tech-debt item. |
| `tech_debt_repo_adapter.go` | 24 | `TechDebtAdapterRepository` | Simple (C=1) | TechDebtAdapterRepository defines the minimal interface needed by |
| `tech_debt_service.go` | 412 | `TechDebtRepository`, `TechDebtService` | Complex (C=8) |  |
| `tech_debt_triage.go` | 47 | *(functions/helpers)* | Moderate (C=9) | TriageTechDebt triages a tech-debt item by setting category, severity, and effort estimate |
| `tech_debt_update.go` | 102 | *(functions/helpers)* | Moderate (C=6) | UpdateTechDebt applies partial updates to a tech-debt item. |
| `tracing.go` | 18 | *(functions/helpers)* | Simple (C=1) | recordSpanError records an error on the span and sets the span status to Error. |
| `transactional_entity_repo.go` | 83 | *(functions/helpers)* | Moderate (C=6) | transactionalEntityRepo overlays transaction-aware reads and status writes on |
| `transition_rejection.go` | 52 | `TransitionRejectedError` | Moderate (C=7) |  |
| `transition_types.go` | 209 | `BackwardReasonError`, `TransitionOptions`, `ParentLeaseAuthority`, `ParentLeaseTxVerifier`, `TransitionResult`, `TransitionInfoWithAction` | Moderate (C=2) | Sentinel errors for status transitions. |
| `typed_transition_tx.go` | 131 | *(functions/helpers)* | Moderate (C=7) |  |
| `view_service.go` | 39 | `ViewService` | Simple (C=4) | ViewService provides file path resolution for entity view operations. |
| `viewer_service.go` | 2867 | `SecurityError`, `FileTooLargeError`, `ViewerEpicRepository`, `ViewerFeatureRepository`, `ViewerTaskRepository`, `ViewerBugRepository` | Hotspot (C=45) | Package services provides the business logic layer for the shark task manager. |

## `internal/sharkdata`

- **Purpose:** Package sharkdata embeds the canonical shark-data/ tree shipped with the shark binary and exposes lifecycle helpers (init / upgrade / validate).
- **Size:** 4 prod files (2,271 LOC) · 13 test files (4,109 LOC) · Fan-in: 5 · Fan-out: 0

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `embed.go` | 1553 | `DiffSummary`, `ValidationReport`, `ValidationIssue` | Hotspot (C=17) | Package sharkdata embeds the canonical shark-data/ tree shipped with the |
| `override_baseline.go` | 141 | `OverrideBaselineManifest` | Moderate (C=10) | baselineManifestSchemaVersion is the only schema_version this binary |
| `overrides_status.go` | 301 | `OverrideRow`, `OverrideStatusReport` | Complex (C=15) | Classification values for OverrideRow.Classification. These string |
| `table_parser.go` | 276 | `TierRow` | Moderate (C=8) | Sentinel errors for table_parser.go's three entrypoints. AC-T3 requires |

## `internal/slug`

- **Purpose:** Package slug provides utilities for generating URL-friendly slugs from task titles.
- **Size:** 1 prod files (101 LOC) · 1 test files (122 LOC) · Fan-in: 3 · Fan-out: 0

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `slug.go` | 101 | *(functions/helpers)* | Simple (C=3) | Package slug provides utilities for generating URL-friendly slugs from task titles. |

## `internal/status`

- **Purpose:** Package status provides status derivation and calculation logic for cascading status updates in the Epic -> Feature -> Task hierarchy.
- **Size:** 10 prod files (2,013 LOC) · 8 test files (5,199 LOC) · Fan-in: 3 · Fan-out: 4

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `action_items.go` | 90 | *(functions/helpers)* | Moderate (C=9) | GetActionItems categorizes tasks requiring immediate attention |
| `calculation_service.go` | 312 | `CalculationService` | Moderate (C=10) | CalculationService handles cascading status calculations |
| `derivation.go` | 159 | *(functions/helpers)* | Complex (C=13) | Package status provides status derivation and calculation logic for cascading |
| `errors.go` | 28 | `StatusError` | Simple (C=1) | StatusError represents an error that occurred in the status service |
| `formatter.go` | 575 | *(functions/helpers)* | Hotspot (C=15) | getTerminalWidth detects the current terminal width |
| `models.go` | 224 | `StatusDashboard`, `ProjectSummary`, `CountBreakdown`, `StatusBreakdown`, `EpicSummary`, `TaskInfo` | Moderate (C=5) | ValidTimeframes defines the allowed values for recent completion windows |
| `progress.go` | 13 | *(functions/helpers)* | Simple (C=1) | CalculateProgress delegates to progress.CalculateProgress for backward compatibility |
| `status.go` | 488 | `BugDashboardRepository`, `ChangeCardDashboardRepository`, `StatusServiceOption`, `StatusService` | Hotspot (C=22) | BugDashboardRepository is the narrow interface required by StatusService |
| `types.go` | 65 | `WorkSummary`, `ActionItems`, `TaskActionItem`, `BugFeatureSummary`, `FeatureStatusInfo` | Simple (C=1) | Package status provides status calculation and analysis for features and epics. |
| `work_breakdown.go` | 59 | *(functions/helpers)* | Moderate (C=9) | CalculateWorkRemaining breaks down work by responsibility |

## `internal/taskcreation`

- **Purpose:** Go package
- **Size:** 3 prod files (907 LOC) · 4 test files (2,317 LOC) · Fan-in: 4 · Fan-out: 8

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `creator.go` | 553 | `Creator`, `CreateTaskInput`, `CreateTaskResult` | Hotspot (C=42) |  |
| `keygen.go` | 176 | `KeyGenerator` | Moderate (C=9) | KeyGenerator handles automatic task key generation |
| `validator.go` | 178 | `Validator`, `TaskInput`, `ValidatedTaskData` | Moderate (C=10) | Validator handles input validation for task creation |

## `internal/templates`

- **Purpose:** Go package
- **Size:** 6 prod files (1,390 LOC) · 22 test files (5,603 LOC) · Fan-in: 7 · Fan-out: 2

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `agent_body.go` | 338 | `UnrenderedTokenError` | Moderate (C=7) | UnrenderedTokenError signals that an agent body rendering pass left a |
| `file_templates.go` | 124 | *(functions/helpers)* | Moderate (C=8) |  |
| `includes.go` | 247 | `IncludeResolver` | Complex (C=13) | IncludeDepthCap is the maximum nesting depth for {{include:}} directives. |
| `loader.go` | 61 | `Loader` | Simple (C=4) | Loader handles loading consolidated task file templates from disk or embedded shark-data. |
| `orchestrator_renderer.go` | 537 | `OrchestratorRenderer` | Hotspot (C=13) |  |
| `renderer.go` | 83 | `TemplateData`, `Renderer` | Simple (C=4) | TemplateData holds all variables available to task templates |

## `internal/test`

- **Purpose:** Go package
- **Size:** 2 prod files (505 LOC) · 1 test files (127 LOC) · Fan-in: 0 · Fan-out: 1

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `testdb.go` | 242 | *(functions/helpers)* | Moderate (C=7) |  |
| `workflow_index_fixture.go` | 263 | `WorkflowIndexFixture` | Moderate (C=4) | WorkflowIndexFixture is a generated route-based workflow bundle for tests |

## `internal/test/researchrig`

- **Purpose:** Package researchrig is a test-only fixture that wires the real EntityService, workflow and gatepersist coordinator over an in-memory feature repository and real Git checkouts, so callers above the service can observe which copy of a research report decided a transition.
- **Size:** 1 prod files (258 LOC) · 0 test files (0 LOC) · Fan-in: 0 · Fan-out: 5

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `rig.go` | 258 | `Rig`, `Options`, `ServiceTransitioner` | Moderate (C=3) | Package researchrig is a test-only fixture that wires the real |

## `internal/testcapture`

- **Purpose:** Package testcapture provides safe process-stream capture primitives for tests that need to read captured output after the command finishes.
- **Size:** 3 prod files (124 LOC) · 2 test files (269 LOC) · Fan-in: 0 · Fan-out: 0

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `draining_pipe.go` | 69 | *(functions/helpers)* | Simple (C=3) | Package testcapture provides safe process-stream capture primitives for |
| `logger.go` | 17 | *(functions/helpers)* | Simple (C=1) | SaveLoggerState snapshots both defaults before a test changes either logger. |
| `process_stream.go` | 38 | `PipeOpener` | Simple (C=4) | PipeOpener creates the draining reader and its matching writer. A successful |

## `internal/utils`

- **Purpose:** Go package
- **Size:** 3 prod files (207 LOC) · 3 test files (429 LOC) · Fan-in: 3 · Fan-out: 0

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `path_validation.go` | 62 | *(functions/helpers)* | Moderate (C=8) | Path validation error types |
| `slug.go` | 46 | *(functions/helpers)* | Simple (C=5) | GenerateSlug creates a URL-friendly slug from a title |
| `timeformat.go` | 99 | *(functions/helpers)* | Complex (C=14) | FormatRelativeTime formats a timestamp as a relative time string (e.g., "2 hours ago") |

## `internal/validation`

- **Purpose:** Go package
- **Size:** 5 prod files (613 LOC) · 3 test files (1,577 LOC) · Fan-in: 1 · Fan-out: 3

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `report.go` | 111 | `ValidationResult`, `ValidationFailure`, `ValidationSummary` | Moderate (C=8) | ValidationResult holds the complete validation results |
| `repository_adapter.go` | 53 | `RepositoryAdapter` | Simple (C=1) | RepositoryAdapter adapts the repository layer to the validation.Repository interface |
| `validator.go` | 148 | `Repository`, `Validator` | Simple (C=5) | Repository defines the interface for database operations needed by the validator |
| `workflow.go` | 142 | *(functions/helpers)* | Moderate (C=10) | ErrReasonRequired is returned when a backward status transition is attempted without a rea |
| `workflow_validator.go` | 159 | `StatusValidator` | Moderate (C=7) | StatusValidator provides config-driven status validation |

## `internal/view`

- **Purpose:** Go package
- **Size:** 1 prod files (160 LOC) · 1 test files (237 LOC) · Fan-in: 1 · Fan-out: 2

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `service.go` | 160 | `EpicRepository`, `FeatureRepository`, `TaskRepository`, `ChangeCardRepository`, `BugRepository`, `Service` | Hotspot (C=23) | EpicRepository interface defines methods needed from epic repository |

## `internal/viewer`

- **Purpose:** Package viewer provides the embedded single-file SPA for the shark status viewer dashboard.
- **Size:** 1 prod files (9 LOC) · 1 test files (3,348 LOC) · Fan-in: 1 · Fan-out: 0

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `assets.go` | 9 | *(functions/helpers)* | Simple (C=1) | Package viewer provides the embedded single-file SPA for the shark status |

## `internal/viewer/server`

- **Purpose:** Package server provides the importable StartServer entry point for the shark web dashboard.
- **Size:** 3 prod files (913 LOC) · 33 test files (4,173 LOC) · Fan-in: 2 · Fan-out: 21

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `server.go` | 214 | `Options` | Complex (C=16) | Package server provides the importable StartServer entry point for the |
| `wire.go` | 398 | `ServiceContainer` | Moderate (C=6) |  |
| `wire_helpers.go` | 301 | *(functions/helpers)* | Moderate (C=4) |  |

## `internal/workercontrol`

- **Purpose:** Package workercontrol implements the first Go type and parser for the canonical worker-control envelope described by skills/shark-attack/context/worker-control-schema.yaml (E38-F09, ADR-E34-01 in docs/plan/E34-prompt-and-skill-improvements/architecture.md).
- **Size:** 2 prod files (555 LOC) · 1 test files (271 LOC) · Fan-in: 2 · Fan-out: 0

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `envelope.go` | 451 | `Kind`, `ErrorClass`, `ValidationError`, `EvidenceRef`, `Envelope` | Complex (C=12) | Package workercontrol implements the first Go type and parser for the |
| `question.go` | 104 | *(functions/helpers)* | Moderate (C=8) |  |

## `internal/workflow`

- **Purpose:** Package workflow provides a centralized service for accessing workflow configuration across all CLI commands.
- **Size:** 3 prod files (931 LOC) · 6 test files (2,195 LOC) · Fan-in: 10 · Fan-out: 4

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `levels.go` | 15 | *(functions/helpers)* | Simple (C=1) | Entity level constants identify which workflow level to use. |
| `service.go` | 794 | `Service`, `FormattedStatus` | Hotspot (C=8) | Package workflow provides a centralized service for accessing workflow configuration |
| `types.go` | 122 | `StatusInfo`, `TransitionInfo`, `StatusCount`, `StatusBreakdown` | Moderate (C=6) | StatusInfo provides detailed information about a workflow status. |

## `scripts`

- **Purpose:** Go package
- **Size:** 1 prod files (63 LOC) · 5 test files (803 LOC) · Fan-in: 0 · Fan-out: 1

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `check_file_length.go` | 63 | *(functions/helpers)* | Moderate (C=7) |  |

## `tests/b117witness`

- **Purpose:** Package b117witness records and checks runtime witnesses for the B117 coverage inventory.
- **Size:** 1 prod files (119 LOC) · 1 test files (56 LOC) · Fan-in: 1 · Fan-out: 0

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `witness.go` | 119 | `Line`, `Entry` | Simple (C=1) | Package b117witness records and checks runtime witnesses for the B117 |

## `tests/b117witness/cmd/check`

- **Purpose:** Command check reconciles the B117 assertion inventory with recorded witnesses.
- **Size:** 1 prod files (62 LOC) · 0 test files (0 LOC) · Fan-in: 0 · Fan-out: 1

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `main.go` | 62 | *(functions/helpers)* | Simple (C=1) | Command check reconciles the B117 assertion inventory with recorded witnesses. |

## `tests/contracts`

- **Purpose:** Go package
- **Size:** 1 prod files (26 LOC) · 103 test files (19,273 LOC) · Fan-in: 0 · Fan-out: 0

| File | LOC | Key Types / Symbols | Complexity | Notes |
|---|---:|---|---|---|
| `e42_test_helpers.go` | 26 | *(functions/helpers)* | Simple (C=1) |  |

## Embedded Frontend & Non-Go Assets

| Path | LOC | Complexity | Notes |
|---|---:|---|---|
| `internal/viewer/assets/viewer.html` | 8,841 | Hotspot (314 KB SPA) | Embedded single-file HTML/CSS/ES6+ Status Viewer SPA |
| `internal/sharkdata/default_data/` | 24 skills, 14 agents, 8 workflows | Content Bundle | `//go:embed all:default_data` canonical workflows, prompts, skills, agents, templates |

---

## Related Documents

- [Interfaces](interfaces.md)
- [Data Models](data-models.md)
- [API Reference](api-reference.md)
- [Code Metrics](../analysis/code-metrics.md)
