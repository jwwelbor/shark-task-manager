# Data Models

> Part of the Shark Task Manager Brownfield Analysis
> Generated: 2026-12-20T17:48:00-06:00

All core domain models live in `internal/models/` (**27 production files**, **49 exported structs**, `0` internal dependencies, fan-in = `44` packages). Models are pure data containers with `json` and `db` struct tags plus self-validation (`Validate() error`); business rules live in `internal/services/` and persistence lives in `internal/repository/*`.

---

## 1. Shared Polymorphic Base (`internal/models/entity.go`)

### `BaseEntity` (`internal/models/entity.go:43`)
Embedded by `Epic`, `Feature`, `Task`, `Bug`, `ChangeCard`, `TechDebt`, and `Question` (note: `Idea` and `Sprint` define their own fields directly without embedding `BaseEntity`):

| Field | Go Type | DB / JSON | Purpose |
|---|---|---|---|
| `ID` | `int64` | `id` | Auto-increment primary key |
| `Key` | `string` | `key` | Unique canonical entity key (`E07`, `E07-F01`, `T-E07-F01-001`, `B001`, `CC-001`, `TD-001`, `Q001`) |
| `Title` | `string` | `title` | Human-readable title (non-empty) |
| `Slug` | `*string` | `slug` | URL/filename-friendly NFD-normalized slug (max 100 chars) |
| `Description` | `*string` | `description` | Optional description |
| `FilePath` | `*string` | `file_path` | Project-relative markdown spec path |
| `ContextData` | `*string` | `context_data` | JSON-serialized `ContextData` (or `QuestionState` for `Question`) |
| `Size` | `*int` | `size` | Optional story-point/Fibonacci estimate |
| `CreatedAt`, `UpdatedAt` | `time.Time` | `created_at`, `updated_at` | Creation and trigger-maintained update timestamps |

---

## 2. Core Work-Hierarchy Domain

### `Epic` (`internal/models/epic.go:26`) → table `epics`
- **Embeds:** `BaseEntity`
- **Additional Fields:** `Status EpicStatus`, `Priority Priority` (`high`/`medium`/`low`), `BusinessValue *Priority`, `Metadata map[string]interface{}` (`db:"-"`, derived)
- **Relationships:** 1:N with `Feature` (`features.epic_id ON DELETE CASCADE`); polymorphic notes, history, docs, tags, relationships, claims.

### `Feature` (`internal/models/feature.go:19`) → table `features`
- **Embeds:** `BaseEntity`
- **Additional Fields:** `EpicID int64` (FK `epics.id`), `Status FeatureStatus`, `StatusOverride bool` (locks derived status against automatic rollup), `ProgressPct float64` (`0.0..100.0`), `ExecutionOrder *int`, `Metadata map[string]interface{}` (`db:"-"`)
- **Relationships:** N:1 `Epic`; 1:N `Task` (`tasks.feature_id ON DELETE CASCADE`).

### `Task` (`internal/models/task.go:15`) → table `tasks`
- **Embeds:** `BaseEntity`
- **Additional Fields:** `FeatureID int64` (FK `features.id`), `Status TaskStatus`, `AgentType *string`, `Priority int` (`1..10`), `DependsOn *string` (legacy JSON array), `AssignedAgent *string`, `BlockedReason *string`, `ExecutionOrder *int`, `StartedAt sql.NullTime`, `CompletedAt sql.NullTime`, `BlockedAt sql.NullTime`, plus completion columns (`completed_by`, `completion_notes`, `files_changed`, `tests_passed`, `verification_status`, `time_spent_minutes` modeled in `CompletionMetadata`, `completion_metadata.go:19`).
- **Relationships:** N:1 `Feature`; polymorphic notes, history (`entity_history` + legacy `task_history`), relationships (`entity_relationships`), sprint assignments, work sessions.

### Task Status Update & Dependency DTOs (`internal/models/status_update.go`)
- `StatusUpdateParams` (21 fields): Atomic task status update payload (timestamps, rejection reason, agent, guard flag).
- `TaskDependencyStatusPolicy`, `TaskDependencyChange`, `TaskDependencyMutation`, `TaskStatusTransition`, `DependencyHoldSelectionError`: Dependency hold/unblock transition records.

---

## 3. Standalone Operational Entities

### `Bug` (`internal/models/bug.go:33`) → table `bugs`
- **Embeds:** `BaseEntity`
- **Fields:** `Status BugStatus`, `Severity BugSeverity` (`critical`/`high`/`medium`/`low`), `LinkedEntityType *string`, `LinkedEntityKey *string`.

### `ChangeCard` (`internal/models/change_card.go:31`) → table `change_cards`
- **Embeds:** `BaseEntity`
- **Fields:** `Status ChangeCardStatus`, `Priority int` (`1..10`), `RequestedBy *string`, `AssignedTo *string`, `EpicID *int64`, `FeatureID *int64`, `RelatedTaskID *int64`, `Justification *string`, `ImpactAnalysis *string`, `RollbackPlan *string`.

### `TechDebt` (`internal/models/tech_debt.go:55`) → table `tech_debts`
- **Embeds:** `BaseEntity`
- **Fields:** `Status TechDebtStatus`, `Category TechDebtCategory` (`code-quality`/`architecture`/`dependency`/`testing`/`performance`/`documentation`), `Severity TechDebtSeverity` (`critical`/`high`/`medium`/`low`), `EffortEstimate *string`.

### `Idea` (`internal/models/idea.go:24`) → table `ideas`
- **Fields (standalone, does not embed `BaseEntity`):** `ID`, `Key` (`I-YYYY-MM-DD-##`), `Title`, `Description`, `CreatedDate`, `Priority *int` (`1..10`), `Order *int`, `Notes *string`, `RelatedDocs *string` (JSON), `Dependencies *string` (JSON), `Status IdeaStatus` (`new`/`on_hold`/`converted`/`archived`), `ConvertedToType *string`, `ConvertedToKey *string`, `ConvertedAt *time.Time`, `Size *int`, `CreatedAt`, `UpdatedAt`.

---

## 4. Question Lifecycle Domain (`internal/models/question.go`)

| Struct | Location | Fields & Purpose |
|---|---|---|
| `Question` | `question.go:267` | Embeds `BaseEntity` + `Status QuestionStatus`, `Summary string`, `Blocking bool`, `Requester string`. Key validated `Q001`–`Q999`. Persisted in `questions`. |
| `QuestionState` | `question.go:67` | Stored inside `Question.ContextData`: `ResolutionOwner string`, `Responders []QuestionResponder`, `Responses []QuestionResponse`, `ResolutionKind string`, `ResolutionPointer string`. |
| `QuestionResponder` | `question.go:51` | `Identity string`, `Status QuestionResponderStatus` (serial responder queue). |
| `QuestionResponse` | `question.go:57` | `SessionID`, `Responder`, `Summary`, `EvidencePointer`, `RecordedAt`. |
| `QuestionProjection` | `question.go:281` | Safe public read projection (excludes private responder details / `ContextData`). |
| `QuestionFullProjection` | `question.go:299` | Actor-gated projection embedding `QuestionProjection` + full `QuestionState` fields. |

---

## 5. Sprint Domain (`internal/models/sprint.go`)

| Struct | Table | Key Fields & Invariants |
|---|---|---|
| `Sprint` (`sprint.go:25`) | `sprints` | `ID`, `Key` (`S###`), `Name`, `Goal`, `StartDate`, `EndDate` (`StartDate < EndDate`), `Status SprintStatus`, `Slug`, `FilePath`, timestamps |
| `SprintAssignment` (`sprint.go:52`) | `sprint_assignments` | `ID`, `SprintID` (FK), `EntityType`, `EntityID`, `AssignedAt`, `RemovedAt *time.Time` (soft-delete), `SprintOrder *int` (unique per active sprint) |
| `SprintCapacity` (`sprint.go:65`) | `sprint_capacity` | `ID`, `SprintID` (FK), `AgentType`, `CapacityPoints float64`, `AllocatedPoints *float64`, timestamps (`UNIQUE(sprint_id, agent_type)`) |
| `SprintCompletion` (`sprint.go:171`) | `sprint_completions` | Close snapshot (`UNIQUE(sprint_id)`): `PlannedEntityCount`, `CompletedEntityCount`, `CarriedOverCount`, `DroppedCount`, `PlannedSizeSum`, `CompletedSizeSum`, `CarryoverMode` (`next`/`backlog`), `NextSprintID` |
| `SprintAdmissionOverride` (`sprint.go:186`) | `sprint_admission_overrides` | Audit record for overriding roadmap admission blocks (`Reason` 20–500 chars, `RequestedBy`, `ReasonCode`) |
| `SprintGoalReview` (`sprint.go:205`) | `sprint_goal_reviews` | Pre-close review (`Goal`, `BeforeResult`, `AfterResult`, `Reviewer`, `Outcome`: `accepted`/`rejected`, `ReviewedAt`) |

---

## 6. Cross-Cutting Polymorphic, Lease, Audit & Read-Model Structs

| Struct | File | Table / Backing | Key Fields |
|---|---|---|---|
| `EntityClaim` | `entity_claim.go:22` | `entity_claims` | `EntityType`, `EntityKey` (`UNIQUE`), `ClaimedBy`, `SessionID`, `ClaimedAt`, `LastHeartbeat`, `Progress *float64`, `Note`, `Harness`, `HarnessVersion`, `HarnessModel` |
| `WorkSession` | `work_session.go:24` | `work_sessions` | `EntityType`, `EntityKey`, `TaskID` (nullable FK), `AgentID`, `SessionID`, `StartedAt`, `EndedAt`, `Outcome`, `SessionNotes`, `ContextSnapshot` |
| `EntityHistory` | `entity_history.go:15` | `entity_history` | `EntityType`, `EntityID`, `FromStatus`, `ToStatus`, `ChangedBy`, `Notes`, `Forced`, `RejectionReason`, `ChangedAt` |
| `TaskHistory` *(legacy)* | `task_history.go:6` | `task_history` | `TaskID`, `OldStatus`, `NewStatus`, `Agent`, `Notes`, `RejectionReason`, `Timestamp` |
| `EntityNote` | `entity_note.go:42` | `entity_notes` | `EntityType`, `EntityID`, `NoteType`, `Content`, `CreatedBy`, `Metadata *string` (JSON — also carries `disposition_guard` / `gate_summary` / `review-finding` metadata), `CreatedAt` |
| `TaskNote` *(legacy wrapper)* | `task_note.go:27` | `entity_notes` | `TaskID`, `NoteType`, `Content`, `CreatedBy`, `Metadata`, `CreatedAt` |
| `EntityRelationship` | `entity_relationship.go:70` | `entity_relationships` | `FromEntityType`, `FromEntityID`, `ToEntityType`, `ToEntityID`, `RelationshipType` (`depends_on`, `blocks`, `related_to`, `follows`, `spawned_from`, `duplicates`, `references`, `linked_to`, `question_blocks`), `CreatedAt` |
| `Document` & `NotFoundError` | `document.go:9,17` | `documents` + `entity_documents` | `ID`, `Title`, `FilePath` (`UNIQUE(title, file_path)`), `CreatedAt` |
| `Tag` & `EntityTagLink` | `tag.go:18,27` | `tags` + `entity_tags` | Case-insensitive `Name` (`COLLATE NOCASE UNIQUE`), polymorphic `(EntityType, EntityID, TagID)` |
| `ContextData`, `ProgressContext`, `BlockerContext` | `context_data.go:10-29` | `*.context_data` JSON | `Progress`, `ImplementationDecisions`, `OpenQuestions`, `Blockers`, `Metadata`, `BaseCommit` |
| `PortfolioAdviceEnvelope` (+ 6 child structs) | `portfolio_advice.go:59-120` | Read-only DTO | `PortfolioEpicEvidence`, `PortfolioBlockedItem`, `PortfolioActiveWork`, `PortfolioEpicRelationship`, `PortfolioWarning`, `PortfolioOrdering` (`DependencyLayers`, `RoadmapLayers`) |
| `ViewerTaskWithRelationships` | `viewer.go:10` | `viewer_task_relationships` view | Embeds `*Task` + `RelationshipsJSON string` |

---

## 7. Execution, Routing & Quality-Gate Domain Models (Outside `internal/models`)

| Domain | Key Structs | Location |
|---|---|---|
| **Workflow 2.x Config** | `WorkflowConfig`, `StepDefinition`, `OrchestratorAction`, `AdvanceGuardConfig` | `internal/config/workflow/schema.go`, `internal/config/action/` |
| **Multi-Harness Routing** | `RoutingDocument`, `HarnessDescriptor`, `RouteDescriptor`, `ProfileDescriptor`, `FallbackPolicy`, `RoutePlan`, `BoundRoute`, `FrozenPlanBundle`, `InventorySnapshot` | `internal/routing/types.go`, `resolve.go`, `frozen_bundle.go`, `inventory_store.go` |
| **Runner & Attempts** | `RunOptions`, `RunResult`, `StageLog`, `AttemptRecord` (7-state lifecycle), `EffectCertainty`, `RecoveryDecision`, `ReworkStop`, `ReviewAdmissionVerdict` | `internal/runner/controller.go`, `attempt_record.go`, `attempt_state.go`, `rework_stop.go`, `review_admission.go` |
| **Gates & Envelopes** | `workercontrol.Envelope`, `gateresult.GateResult`, `Finding`, `Kickback`, `OutcomeRole`, `inlineattest.Receipt` | `internal/workercontrol/envelope.go`, `internal/gateresult/gateresult.go`, `internal/inlineattest/attest.go` |

---

## Related Documents

- [SQLite / Turso Schema](../specialized/database/sqlite-turso-schema.md)
- [Class Diagrams](../diagrams/structural/class-diagrams.md)
- [Interfaces](interfaces.md)
- [API Reference](api-reference.md)
