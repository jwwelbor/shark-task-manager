# Design Patterns

> Part of the Shark Task Manager Brownfield Analysis
> Generated: 2026-12-20T17:42:00-06:00

This catalog documents the recurring architectural, creational, structural, and behavioral design patterns observed directly in the Shark Task Manager codebase, backed by exact file paths.

---

## Architectural Patterns

### 1. Polymorphic Repository + Registry (`EntityRegistry` / `EntityRepository`)
- **Category:** Architectural / Structural
- **Where Used:**
  - `internal/services/entity_repository.go:11-48` (`EntityRepository`, `EntityTxRepository`)
  - `internal/services/entity_registry.go:15-79` (`EntityRegistry`)
  - `internal/cli/services_global.go`, `internal/viewer/server/wire.go` (registration sites)
- **Implementation:** A thread-safe (`sync.RWMutex`) registry maps `models.EntityType` (`epic`, `feature`, `task`, `bug`, `change`, `tech_debt`, `idea`, `question`, `sprint`) to polymorphic `EntityRepository` implementations. Duplicate registrations and missing lookups (`MustGetRepository`) panic at startup to fail fast.
- **Why Used:** Eliminates per-entity switch duplication across generic services (`EntityService`, `NoteService`, `ContextService`, `EntityDocumentService`, `EntityRelationshipService`, `ViewerService`) as Shark expanded from 3 entity types to 9.

### 2. Consumer-Side Narrow Interfaces (Interface Segregation)
- **Category:** Architectural
- **Where Used:**
  - `internal/services/viewer_service.go:61-194` (16 narrow `Viewer*Repository` interfaces)
  - `internal/services/cascade_reopen.go:50-85` (`CascadeFeatureRepo`, `CascadeEpicRepo`, `ParentReopenHistoryQuerier`)
  - `internal/gatepersist/` (22 narrow interfaces such as `StatusTxTransitioner`, `NoteTxWriter`, `TxBeginner`)
  - `internal/runner/controller.go` (`EntityTransitioner`, `CascadeChildrenService`, `QuestionBlockChecker`, `PromptAssembler`)
- **Implementation:** Consumer packages define minimal 1–5 method interfaces covering only the operations they call, rather than importing fat concrete repository or service structs.
- **Why Used:** Enables isolated unit testing with lightweight in-memory mocks (`internal/services/*_test.go`, `internal/runner/*_test.go`) without spinning up SQLite, and breaks import cycles between `runner`, `gatepersist`, and `services`.

### 3. Facade & Type-Alias Re-Export Package
- **Category:** Structural / Architectural
- **Where Used:**
  - `internal/repository/aliases.go` (re-exports all 25 `internal/repository/*` subpackages via Go `type T = subpkg.T` and `var NewX = subpkg.NewX`)
  - `cmd/server/services.go` (thin re-export of `internal/viewer/server/wire.go`)
- **Implementation:** Subpackages own SQL implementation (`internal/repository/task`, `sprint`, `epic`, etc.) while root `internal/repository` exposes a unified import surface and wires cross-repo dependencies (e.g., `NewTaskRepository` injecting `EntityNoteRepository`).
- **Why Used:** Allowed incremental extraction of a former monolithic `internal/repository` package into 25 cohesive subpackages without breaking downstream callers.

---

## Creational Patterns

### 4. Driver Registry / Factory
- **Category:** Creational
- **Where Used:**
  - `internal/db/registry.go` (`RegisterDriver`, `NewDatabase`)
  - `internal/db/sqlite_driver.go`, `internal/db/turso_driver.go`
  - `internal/dbinit/init.go:41` (`dbinit.Init`)
- **Implementation:** Drivers register themselves in package `init()` under backend names (`"sqlite"`, `"libsql"`), and `dbinit.Init` acts as an abstract factory inspecting `.sharkconfig.json` and environment variables to instantiate either a local WAL SQLite connection (with daily backup rotation) or a Turso cloud connection.
- **Why Used:** Abstracts local SQLite vs. Turso cloud initialization behind a single startup path. *(Note: repositories still unwrap `*sql.DB` via `GetSQLDB()`, limiting full abstraction.)*

### 5. Scoped Lightweight View / Prototype Clone (`ForLevel` / `ForEntity`)
- **Category:** Creational / Structural
- **Where Used:**
  - `internal/workflow/service.go:93-106` (`(*workflow.Service).ForLevel`)
  - `internal/services/entity_service.go:130-140` (`(*EntityService).ForLevel`)
  - `internal/config/action/service.go:196-200, 396-454` (`(*DefaultActionService).ForEntity`)
- **Implementation:** Returns a shallow value/view struct bound to a specific workflow level (`task`, `feature`, `epic`, `bug`, `sprint`, `question`) while sharing the underlying immutable workflow maps and thread-safe `dispositionGuardHolder`.
- **Why Used:** Avoids reloading or duplicating multi-level YAML configs when servicing polymorphic entity operations.

### 6. Atomic-Swapped Lazy Singleton (CLI Service Locator)
- **Category:** Creational
- **Where Used:**
  - `internal/cli/db_global.go:27`
  - `internal/cli/services_global.go:57`
  - `internal/cli/workflow_global.go:24`
  - `internal/cli/observability_global.go:41`
  - `internal/templates/orchestrator_renderer.go:40-46` (`sync.Once` template engine)
- **Implementation:** Container structs holding `sync.Once` guards are referenced through `unsafe.Pointer` (`atomic.LoadPointer`/`StorePointer`) so `Reset*()` test helpers can swap in fresh containers without racing on `sync.Once`.
- **Why Used:** Lazily initializes SQLite/Turso and service graphs on first CLI command usage while permitting test teardown. *(Modernization candidate: migrate `unsafe.Pointer` to type-safe Go 1.19+ `atomic.Pointer[T]`, already used for `getDBTestHook` in `db_global.go:33`.)*

---

## Structural Patterns

### 7. Generic Adapter with Optional Capability Discovery
- **Category:** Structural
- **Where Used:**
  - `internal/services/entity_adapter.go:22-215` (`entityAdapter[PT models.Entity, S ~string]`)
  - `internal/services/task_repo_adapter.go:28-54` (`taskRepositoryAdapter`)
  - `internal/services/task_service_entity_adapter.go:34-260` (`taskEntityRepoAdapter`)
- **Implementation:** A Go generic struct wraps heterogeneous typed repositories into `EntityRepository`. At runtime it checks optional capability interfaces (`entityStatusSetter[S]`, `entityContextDataRepo`, `entityTxReader[PT]`, `entityStatusTxSetter[S]`, `entityStatusTxCAS[S]`) rather than forcing every entity repository to implement every method.
- **Why Used:** Bridges 8 distinct typed entity repositories into one generic transition/context pipeline without losing entity-specific semantics (such as `Task`'s `StatusUpdateRawDetailedWithTx` timestamp/unblock behavior).

### 8. Transaction & Virtual-Preview Decorators
- **Category:** Structural
- **Where Used:**
  - `internal/services/transactional_entity_repo.go:12-83` (`transactionalEntityRepo`, `wrapEntityRepoWithTx`)
  - `internal/cli/commands/plan_overlay.go:24-196` (`planOverlay`, `virtualTransitioner`, `virtualGenerator`)
  - `internal/api/viewer/cors.go` (`WithLocalCORS` HTTP middleware decorator)
  - `internal/viewer/server/server.go:147` (`otelhttp.NewHandler` HTTP tracing decorator)
- **Implementation:** `transactionalEntityRepo` wraps an `EntityRepository` to route `GetByKey`/`UpdateStatus`/`UpdateStatusIfCurrent` through an active `*sql.Tx`. `planOverlay` wraps `nextAdapters` so `shark plan <key>` simulates automatic `advance_status` transitions in memory without mutating SQLite.
- **Why Used:** Keeps core transition and dispatch resolution logic pure and reusable across real mutations, multi-repo transactions, and read-only planning previews.

---

## Behavioral Patterns

### 9. Template Method (Feature-Flagged Transition Pipeline)
- **Category:** Behavioral
- **Where Used:**
  - `internal/services/entity_transition.go:32-297` (`EntityService.transitionStatus`)
  - `internal/services/entity_service.go:79-107` (`TransitionFeatures`, `DefaultTransitionFeatures`, `SimpleTransitionFeatures`, `ResolveActionFn`)
  - `internal/services/typed_transition_tx.go:16-131` (`transitionSimpleEntityWithTx`)
- **Implementation:** Defines a fixed 10-step transition skeleton (load -> normalize -> preflight guards/disposition -> idempotency check -> validate/evidence/backward-reason/advance-guard -> persist + history + notes -> post-commit FTS5 -> resolve next action) parameterized by `TransitionFeatures` flags and a `ResolveActionFn` hook.
- **Why Used:** Enforces consistent workflow validation, audit logging, rejection reasons, and advance/disposition guards across 8 entity types while letting tasks/epics/features keep specialized hooks.

### 10. Strategy Pattern (Dispatchers & Resolution Modes)
- **Category:** Behavioral
- **Where Used:**
  - `internal/runner/dispatcher.go` (`AgentDispatcher`, `RouteAwareDispatcher`) implemented by `ClaudeDispatcher` (`claude_dispatcher.go`), `CodexDispatcher` (`codex_dispatcher.go`), and `CopilotDispatcher` (`copilot_dispatcher.go`)
  - `internal/cli/commands/next_resolve.go:17-97` (`entityResolutionStrategy`: `nextResolutionMode` vs `planResolutionMode`)
  - `internal/routing/inventory/prober.go` (`HarnessProber`, `CatalogProber`)
- **Implementation:** `RunController` dispatches to any registered AI CLI strategy by harness/provider name; `resolveEntity` swaps cascade behavior between recursive multi-hop `shark next` and single-edge read-only `shark plan`.
- **Why Used:** Isolates CLI flag quirks, JSON/JSONL output decoding, and sandbox constraints per AI harness.

### 11. State Machine (Config-Driven Workflow + Closed Attempt Lifecycle)
- **Category:** Behavioral
- **Where Used:**
  - `internal/config/workflow/schema.go`, `steps.go` (route-based YAML state machines per entity)
  - `internal/runner/attempt_state.go`, `attempt_record.go` (closed 7-state `AttemptLifecycleState`: `planned -> reserved -> launched -> stopped | result_received -> result_admitted -> terminal`)
  - `internal/runner/liveness.go` (stage-boundary liveness state machine)
  - `internal/services/question_workflow_service.go` (programmatic Question state machine: `draft -> open -> answering -> ready_for_resolution -> resolved | withdrawn | superseded`)
- **Implementation:** Combines declarative YAML-configured entity workflows with strict Go-enforced state machines for crash-recoverable attempt journaling and question governance.
- **Why Used:** Separates customizable project workflows from non-negotiable execution integrity invariants.

### 12. Two-Phase Optimistic Concurrency & Idempotent Replay (CAS + Ledger)
- **Category:** Behavioral / Reliability
- **Where Used:**
  - `internal/repository/dbconn/db.go` (`ConditionalStatusUpdateTx` — `WHERE id = ? AND lower(status) = lower(?)`)
  - `internal/services/entity_advance_guard.go:32-160` (`advance_guard_consumptions` replay ledger + `compensateAdvanceGuard`)
  - `internal/gatepersist/coordinator.go` (operation-digest idempotency via `entity_notes` metadata + `PreCommitVerifier` + two-phase `RetirementConfirmed` lease release)
- **Implementation:** Guarded transitions verify expected source status via SQL CAS alongside a unique-constrained consumption/digest ledger inside a single transaction, making agent retries and crash recovery safe against duplicate status advances.
- **Why Used:** Prevents race conditions and double-advances when parallel or retried AI workers submit outcomes.

---

## Related Documents

- [System Overview](system-overview.md)
- [Components](components.md)
- [Behavior & Business Logic](../behavior/business-logic.md)
- [Technical Debt — Maintenance Burden](../technical-debt/maintenance-burden.md)
