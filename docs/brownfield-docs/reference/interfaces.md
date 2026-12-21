# Public Interfaces & Contracts

> Part of the Shark Task Manager Brownfield Analysis
> Generated: 2026-12-20T17:46:00-06:00

The Shark codebase defines **230 exported Go interfaces** across `internal/`, heavily favoring consumer-side narrow interfaces (`141` in `internal/services`, `22` in `internal/gatepersist`, `11` in `internal/runner`, `9` in `internal/api/viewer`, `4` in `internal/api`). This reference catalogs the core public contracts by architectural layer.

---

## 1. Domain Entity Contract (`internal/models`)

### `models.Entity` (`internal/models/entity.go`)
Polymorphic base interface satisfied by `Epic`, `Feature`, `Task`, `Bug`, `ChangeCard`, `TechDebt`, `Idea`, `Question`, and `Sprint` (via embedded `BaseEntity` plus per-entity `GetEntityType`/`GetStatus`/`SetStatus`/`Validate`):

| Method | Signature | Purpose |
|---|---|---|
| Identity & Metadata | `GetID() int64`, `GetKey() string`, `GetTitle() string`, `GetSlug() string`, `GetEntityType() EntityType` | Uniform identity across all 9 entity types |
| Status | `GetStatus() string`, `SetStatus(status string)` | Workflow state access |
| Content & Sizing | `GetDescription() string`, `GetFilePath() string`, `GetContextData() *string`, `SetContextData(data *string)`, `GetSize() *int` | Spec linkage, JSON context, story points |
| Lifecycle | `GetCreatedAt() time.Time`, `GetUpdatedAt() time.Time`, `Validate() error` | Timestamps & structural validation |

---

## 2. Core Polymorphic Service Contracts (`internal/services`)

### `EntityRepository` & `EntityTxRepository` (`internal/services/entity_repository.go:11-48`)
Unified persistence abstraction registered in `EntityRegistry` (`internal/services/entity_registry.go:15-79`):

```go
type EntityRepository interface {
    GetByKey(ctx context.Context, key string) (models.Entity, error)
    GetByID(ctx context.Context, id int64) (models.Entity, error)
    UpdateStatus(ctx context.Context, id int64, status string) error
    Update(ctx context.Context, entity models.Entity) error
    GetContextData(ctx context.Context, id int64) (*string, error)
    UpdateContextData(ctx context.Context, id int64, data *string) error
}

type EntityTxRepository interface {
    GetByKeyTx(ctx context.Context, tx *sql.Tx, key string) (models.Entity, error)
    GetByIDTx(ctx context.Context, tx *sql.Tx, id int64) (models.Entity, error)
    UpdateStatusTx(ctx context.Context, tx *sql.Tx, id int64, status string) error
    UpdateStatusIfCurrentTx(ctx context.Context, tx *sql.Tx, id int64, expectedStatus, newStatus string) (bool, error)
}
```

### Transition Pipeline Collaborators (`internal/services/`)

| Interface | File | Key Methods | Purpose |
|---|---|---|---|
| `EntityHistoryRecorder` | `entity_service.go` | `Create(ctx, *models.EntityHistory)`, `CreateTx(ctx, *sql.Tx, *models.EntityHistory)` | Polymorphic audit logging during transitions |
| `RejectionNoteCreator` | `entity_service.go` | `CreateRejectionNote(ctx, ...)`, `CreateRejectionNoteWithTx(ctx, *sql.Tx, ...)` | Persists backward/rework rejection notes |
| `AdvanceGuardRecorder` | `entity_advance_guard.go` | `RecordConsumed`, `IsConsumed`, `DeleteConsumed` | Replay-protection ledger (`advance_guard_consumptions`) |
| `ReviewReworkQuestionBlocker` | `question_blocker.go` | `CheckWithTx(ctx, *sql.Tx, entityType, key)` | Blocks review rework when an open blocking Question targets the entity |
| `AggregateMutationRepository` | `aggregate_mutation_coordinator.go:16-25` | `GetFeatureAndTasksTx`, `UpdateFeatureAggregateTx`, `UpdateEpicStatusTx` | Single-transaction feature/epic progress & reopen refresh |
| `SearchIndexer` | `search_indexer.go` | `IndexEntity(ctx, entityType, id)` | Post-commit FTS5 `entity_search_fts` synchronization |
| `Viewer*Repository` (16 narrow interfaces) | `viewer_service.go:61-194` | Per-entity list/summary/relationship/note/doc queries | Decouples `ViewerService` from concrete repositories |

---

## 3. HTTP API Service Contracts (`internal/api` & `internal/api/viewer`)

### REST CRUD Contracts (`internal/api/`)

| Interface | File | Methods | Consumers |
|---|---|---|---|
| `EpicServicer` | `internal/api/epic_handler.go` | `GetEpic`, `ListEpics`, `CreateEpic`, `UpdateEpic`, `DeleteEpic`, `GetNextStatus`, `TransitionStatus` (7 methods) | `EpicHandler` (`/api/v1/epics/*`) |
| `FeatureServicer` | `internal/api/feature_handler.go` | `GetFeature`, `ListFeatures`, `CreateFeature`, `UpdateFeature`, `DeleteFeature`, `GetNextStatus`, `TransitionStatus` (7 methods) | `FeatureHandler` (`/api/v1/features/*`) |
| `TaskServicer` | `internal/api/task_handler.go:16` | `GetTask`, `ListTasks`, `CreateTask`, `UpdateTask`, `DeleteTask`, `GetNextStatus`, `TransitionStatus` (7 methods) | `TaskHandler` (`/api/v1/tasks/*`) |
| `QuestionServicer` | `internal/api/question_handler.go:26` | CRUD + `GetNextStatus`, `TransitionStatus`, `ConfigureWorkflow`, `RecordResponse`, `Resolve`, `Withdraw`, `Supersede`, `GetQuestionFull`, `ListOpenByResponder`, `ListBlockingFor` (15 methods) | `QuestionHandler` (`/api/v1/questions/*`) |

### Viewer & Edit Contracts (`internal/api/viewer/`)

| Interface | File | Methods | Consumers |
|---|---|---|---|
| `ViewerServicer` | `internal/api/viewer/service.go:15` | `Summary`, `Hierarchy`, `SprintOverview`, `SprintPlan`, `SprintReport`, `History`, `File`, `FeatureTasks`, `RecentActivity`, `WorkflowMeta`, `NavFolders`, `FolderFiles`, `Notes`, `RelatedDocs`, `Tags` (16 methods) | `ViewerHandler` (`GET /api/v1/viewer/*`) |
| `MutationServicer` | `internal/api/viewer/mutation_service.go:48` | `UpdateEpic`, `UpdateFeature`, `UpdateTask`, `TransitionEpic`, `TransitionFeature`, `TransitionTask`, `AddNote`, `CreateRelationship`, `DeleteRelationship` (9 methods) | `MutationHandler` (`PATCH/POST/DELETE /api/v1/viewer/*`) |
| `EditServicer` | `internal/api/viewer/edit_handler.go:20` | `WriteFile(ctx, path, content) (*services.WriteFileResult, error)` | `EditHandler` (`PUT /api/v1/edit/file`) |

---

## 4. Workflow, Action & Template Contracts (`internal/config/action`, `internal/templates`)

| Interface | File | Key Methods | Purpose |
|---|---|---|---|
| `action.ActionService` | `internal/config/action/service.go` | `GetStatusAction`, `GetStatusActionPopulated`, `GetAllActions`, `ValidateActions`, `Reload`, `ForEntity` | Resolves per-status `OrchestratorAction` (`spawn_agent`, `cascade`, `advance_status`, `pause`, `archive`) and renders prompts |
| `templates.IncludeResolver` | `internal/templates/includes.go` | `Resolve(content string) (string, error)` | Expands `{{include:}}` / `{{augment:}}` directives (`overrides/` -> disk -> embedded, depth cap 5) |

---

## 5. Runner, Routing & Gate Persistence Contracts

### Autonomous Runner (`internal/runner/`)

| Interface | File | Key Methods | Implementations |
|---|---|---|---|
| `AgentDispatcher` | `internal/runner/dispatcher.go` | `Dispatch(ctx, DispatchInput) (*DispatchResult, error)`, `BuildCommand(DispatchInput) ([]string, error)`, `Name() string` | `ClaudeDispatcher`, `CodexDispatcher`, `CopilotDispatcher` |
| `RouteAwareDispatcher` | `internal/runner/dispatcher.go` | Extends `AgentDispatcher` with `PrepareAttempt(ctx, PreparedAttemptInput)` | `ClaudeDispatcher`, `CodexDispatcher`, `CopilotDispatcher` |
| `DispatchPreflighter` | `internal/runner/dispatcher.go` | `Preflight(ctx, PreparedAttemptInput) error` | Checks binary availability & sandbox/tool flag validity before spawning |
| `WorktreeCreator` | `internal/runner/worktree.go` | `CreateWorktree(ctx, repoRoot, path, branch)`, `RemoveWorktree(ctx, repoRoot, path)` | `GitWorktreeCreator` |
| `EntityTransitioner` | `internal/runner/controller.go` | `GetNextStatus`, `TransitionStatus`, `TransitionStatusWithTx` | CLI/Service adapters in `internal/cli/commands/run_*.go` |
| `PromptAssembler` | `internal/runner/controller.go` | `Assemble(ctx, AssembleInput) (string, error)` | Inlines worker preamble + `agents/<type>.md` + bug context |
| `CascadeChildrenService` | `internal/runner/controller.go` | `DescribeChildren(ctx, parentKey)` | `PlanHierarchyService` |
| `QuestionBlockChecker` | `internal/runner/controller.go` | `Check(ctx, entityType, key)` | `QuestionBlocker` |

### Multi-Harness Routing (`internal/routing/`)

| Interface | File | Key Methods | Implementations |
|---|---|---|---|
| `InventoryByteStore` | `internal/routing/inventory_store.go` | `Read() ([]byte, error)`, `WriteAtomic([]byte) error` | `inventory.OSInventoryStore` (`0600` atomic `.shark/harness-inventory.json`) |
| `HarnessProber` | `internal/routing/inventory_store.go` | `ProbeHarness(ctx, binary) (HarnessProbeResult, error)` | `inventory.ExecHarnessProber` (`--version` probe, 5s timeout) |
| `CatalogProber` | `internal/routing/inventory_store.go` | `ProbeCatalog(ctx, binary) (*CapabilitySnapshot, error)` | `inventory.ExecHarnessProber` (`codex app-server --stdio` JSON-RPC) |

### Quality Gate Persistence (`internal/gatepersist/`)

Defines **22 narrow interfaces** (`StatusTxTransitioner`, `StatusTransitioner`, `TxBeginner`, `NoteTxWriter`, `NoteTxReader`, `NoteWriter`, `ClaimReleaser`, `ReviewReworkTransitioner`, `PreCommitVerifier`, etc.) in `internal/gatepersist/` so `Coordinator.Persist(ctx, Request)` atomically orchestrates notes, review findings, child kickbacks, main transitions, and two-phase lease retirement without importing concrete repository structs.

---

## 6. Persistence & Driver Contracts (`internal/db`, `internal/repository/dbconn`)

| Interface | File | Key Methods | Implementations |
|---|---|---|---|
| `db.Database` | `internal/db/database.go` | `Connect`, `Close`, `Ping`, `Query`, `QueryRow`, `Exec`, `Begin`, `GetSQLDB`, `DriverName` | `SQLiteDriver` (`modernc.org/sqlite`), `TursoDriver` (`libsql`) |
| `db.Tx` / `Rows` / `Row` / `Result` | `internal/db/database.go` | Standard SQL transaction and cursor wrappers | SQLite and Turso driver wrappers |
| `dbconn.QueryExecutor` | `internal/repository/dbconn/db.go` | `ExecContext`, `QueryContext`, `QueryRowContext` | `*dbconn.DB` and `*sql.Tx` (allows shared SQL helpers inside or outside transactions) |

---

## 7. Wire / Message Contracts

| Contract | File | Format & Bounds |
|---|---|---|
| **Worker Control Envelope (`workercontrol.Envelope`)** | `internal/workercontrol/envelope.go` | JSON outer wrapper (`kind`: `final`, `question`, `needs_council`, `blocked_external`, `failed`; bounded `EvidenceRef[]`; `MaxEnvelopeBytes = 256 KiB`; duplicate-key & secret rejection) |
| **GateResult v1 (`gateresult.GateResult`)** | `internal/gateresult/gateresult.go` | Nested `kind: final` payload (`outcome`, `summary`, `findings[]`, `kickbacks[]`, `no_kickback_reason`; `MaxTotalBytes = 256 KiB`, `MaxCollectionItems = 100`) |
| **RoutePlan v1 (`routing.RoutePlan` & `FrozenPlanBundle`)** | `internal/routing/resolve.go`, `frozen_bundle.go` | Canonical JSON (`route-plan/v1`) with SHA-256 `plan_digest` & `bundle_plan_digest` |
| **Inline Attestation Receipt (`inlineattest.Receipt`)** | `internal/inlineattest/attest.go` | Canonical JSON signed with parent-only Ed25519 key binding attempt, prompt, plan, and result digests |
| **CLI Error Envelope (`cli.CLIError`)** | `internal/cli/cli_error.go` | JSON `{error: true, code, message, entity, entity_key, question_block}` emitted on `stdout` under `--json` |

---

## Related Documents

- [Program Structure](program-structure.md)
- [Data Models](data-models.md)
- [API Reference](api-reference.md)
- [Design Patterns](../architecture/patterns.md)
