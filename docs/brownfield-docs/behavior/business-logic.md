# Business Logic

> Part of the Shark Task Manager Brownfield Analysis
> Generated: 2026-12-20T17:50:00-06:00

Shark Task Manager implements **seven core business domains** governing AI-assisted software engineering delivery. Every rule below is verified directly against the current Go implementation.

---

## 1. Hierarchical Work Breakdown & Rollup Domain (`Epic → Feature → Task`)

- **Core Files:** `internal/services/epic_service.go`, `feature_service.go`, `task_service.go`, `aggregate_policy.go`, `aggregate_mutation_coordinator.go`, `cascade_reopen.go`, `internal/progress/`
- **Business Rules & Invariants:**
  - **Parent-Child Progress Rollup (`aggregate_policy.go:49-81`):** A Feature's `ProgressPct` (`0.0–100.0`) is weighted across non-excluded child tasks. When `StatusOverride == false`, hitting `>= 100.0%` advances a feature out of an `action: cascade` aggregation step, and regressing `< 100.0%` reopens a completed feature.
  - **Epic Aggregation (`aggregate_mutation_coordinator.go:118-161`):** Epic status derives from child feature status breakdowns inside the same transaction as task/feature mutations (`AggregateMutationCoordinator`).
  - **Automatic Ancestor Reopen (`cascade_reopen.go`, `aggregate_mutation_coordinator.go`):** Triggered by child `creation`, terminal→non-terminal `regression`, or `deletion`. Reopen target resolves in 3-step priority: (1) most recent non-terminal status in `entity_history`, (2) `PrimaryAggregationStatus()`, (3) `GetInitialStatusString()`. Writes `changed_by = "system"` history records.
  - **Dual Key & Slug Identity (`internal/keys/service.go`, `internal/slug/slug.go`):** All keys are case-insensitive and accept optional NFD-normalized slugs (`E07` / `E07-user-management`, `E07-F01` / `F01`, `T-E07-F01-001` / `E07-F01-001`). Standalone formats: `B\d+`, `CC-###`, `TD-###`, `S###` (`S001`–`S999`), `Q001`–`Q999`, `I-YYYY-MM-DD-##`.

---

## 2. Standalone Operational Entities (`Bug`, `ChangeCard`, `TechDebt`, `Idea`)

- **Core Files:** `internal/services/bug_service.go`, `change_card_service.go`, `tech_debt_service.go`, `idea_service.go`
- **Business Rules & Invariants:**
  - **Workflow Participation:** `Bug`, `ChangeCard`, and `TechDebt` use `EntityService` with `SimpleTransitionFeatures()`, tags, size enforcement (`size_required_for`), and FTS5 indexing. `Idea` (`idea_service.go:33-147`) bypasses `EntityService` and `workflow.Service`, using fixed enum states (`new`, `on_hold`, `converted`, `archived`) and one-way conversion (`MarkAsConverted`).
  - **Bug Evidence Isolation (`internal/config/workflow/validator.go:196-248`, `internal/runner/bug_evidence_root.go`):** Bug workflows forbid `success` and rework outcomes from targeting the same step on `development`, `code_review`, and `qa`, and retain Git worktrees across stages so reviewers verify fixes against committed evidence.
  - **Transactional Publication Asymmetry:** `BugService` and `ChangeCardService` insert into SQLite first and execute `rollbackPublication` if file write fails; `TechDebtService` (`tech_debt_service.go:102-111`) writes the file first without deleting it on DB failure (tracked debt).

---

## 3. Route-Based Workflow 2.x & Prompt Assembly Domain

- **Core Files:** `internal/config/workflow/`, `internal/config/action/`, `internal/workflow/service.go`, `internal/templates/`, `internal/sharkdata/`
- **Business Rules & Invariants:**
  - **Core Outcome Completeness (`steps.go:17-220`):** Every non-terminal, non-parking step must declare `pass`, `fail`, and `blocked` outcomes targeting valid steps.
  - **Pass-First Ordering (`steps.go:341-349`):** `DeriveLegacy()` sorts `AvailableTransitions` as `pass=0, fail=1, blocked=2, other=3`, establishing the `AvailableTransitions[0]` pass-first contract used by cascade auto-advance.
  - **Single Primary Selector Rule (`selectors.go:15-156`, `validator.go:263-325`):** When multiple steps share a phase or terminal/aggregation role, exactly one must declare `primary: true` (`*AmbiguousSelectionError` otherwise). On multi-terminal workflows, every terminal step except `ArchiveTerminalStatus()` must set `exclude_from_progress: true`.
  - **Parking Steps (`parking_exit.go`, `parking_resume.go`):** Parking steps (`parking: true`) cannot use `action: advance_status`. Resuming walks `entity_history` newest-first past chained parking statuses to restore the pre-parking origin and its evidence rules.
  - **Prompt & Persona Inlining (`templates/orchestrator_renderer.go`, `templates/includes.go`, `templates/agent_body.go`):** Resolves `{{include:}}`/`{{augment:}}` across `overrides/ → disk shark-data/ → embedded` (max depth 5), strips frontmatter, renders Go templates, inlines `agents/<agent_type>.md`, and **fails fast (exit code 3)** if any `<token>` placeholder survives (`UnrenderedTokenError`).

---

## 4. Work Leases, Replay Protection & Independent Review Governance

- **Core Files:** `internal/services/claim_service.go`, `entity_advance_guard.go`, `entity_disposition_guard.go`, `entity_disposition_attest.go`, `internal/inlineattest/`, `internal/runner/review_admission.go`
- **Business Rules & Invariants:**
  - **Exclusive Leases (`claim_service.go:22-392`):** At most one active `EntityClaim` per `(entity_type, entity_key)`. Default TTL is `15m` (`SHARK_CLAIM_TTL_SECONDS`). Every `Claim` first reclaims expired leases. `Release` requires matching `session_id` unless `--force`.
  - **Advance Guard (`entity_advance_guard.go:32-160`):** When `advance_guard.enabled`, guarded advances require `session_id`, matching `from_status`, CAS `UpdateStatusIfCurrent`, and unique `(entity_type, entity_id, session_id, from_status, outcome)` recording in `advance_guard_consumptions` to block duplicate agent retries.
  - **Disposition Guard & Independent Review (`entity_disposition_guard.go:69-225`, `review_admission.go`):** Activated on `review.independent: true` or E41 `gate_result_v1` steps. Enforces single-tx execution, live session verification (`VerifySessionWithTx`), unconsumed `attempt_id`, cryptographic/digest binding to `.shark/runs/<run>/<attempt>.json` (`result_digest`, `candidate_digest`, live checkout digest), fresh reviewer session, and dimension separation from producer lineage — or explicit `--manual-override --reason`.

---

## 5. Sprint Planning, Capacity, Admission & Carryover Domain

- **Core Files:** `internal/services/sprint_service.go` (3,941 LOC), `sprint_admission_service.go`, `sprint_analytics_service.go`
- **Business Rules & Invariants:**
  - **Single Active Sprint Membership:** Enforced by partial unique index `idx_sprint_assignments_active_one(entity_type, entity_id) WHERE removed_at IS NULL`. Only sprints in `planning` or `execution` phase accept assignments.
  - **Roadmap Admission Gate (`sprint_admission_service.go:132-233`):** Blocks adding an entity to a sprint if its parent epic has unmet `depends_on` ancestors (`ancestor_dependency_unmet`) or lies outside the active portfolio epic gate (`outside_portfolio_gate`). Standalone entities (`bug`, `change`, `tech_debt`) bypass admission. Overrides require a 20–500 character `--override-reason` logged in `sprint_admission_overrides`.
  - **Advisory Capacity & 100-Point Readiness (`sprint_service.go:1192-1245, 3152-3373`):** Story-point capacity warnings are advisory (never block assignment). Readiness scores 6 factors totaling 100 points (Capacity 25, Dependencies 20, Task Count 15, Agent Balance 15, Sizing 15, Oversized >=8 Flag 10), forced to `0` if any item is admission-blocked.
  - **Close & Carryover Gate (`sprint_service.go:2720-2910`):** Closing requires the sprint to be in `execution` phase AND the latest `SprintGoalReview` to have `outcome == accepted`. Incomplete items either carry over to the next contiguous planning sprint (`CarryoverNext`, preserving `(sprint_order, assigned_at, id)`) or drop to backlog (`CarryoverBacklog`).

---

## 6. Question Blocking & Resolution Domain (E39)

- **Core Files:** `internal/services/question_service.go`, `question_workflow_service.go`, `question_service_status.go`, `question_blocker.go`
- **Business Rules & Invariants:**
  - **Strict State Progression:** `draft → open` (via `ConfigureWorkflow` with `resolution_owner` + serial `responders`) `→ answering` (via `RecordResponse` matching active claim session & current responder) `→ ready_for_resolution → resolved` (or `withdrawn`/`superseded` by `resolution_owner` with 1–1000 char reason). Direct `TransitionStatus` rejects any target outside `answering`/`archived` (`QuestionTransitionPolicyError`).
  - **Validated Resolution Destinations:** `Resolve` enforces destination format by `ResolutionKind`: `no_lasting_consequence`, `follow_up_work`, `local_clarification` (`note:<id>`), `product_decision` (`docs/product/progress.md#<anchor>`), `architecture_decision` (`>= 2` artifact paths).
  - **Cross-Domain Blocking Gate (`question_blocker.go:116-233`):** Any incoming `question_blocks` relationship from a Question with `blocking == true && status in {open, answering}` halts `shark next <key>`, excludes the item from `shark plan sprint`, and rejects child `TransitionReviewReworkWithTx` inside SQLite transactions (returning oldest-edge-first `QuestionBlock`).

---

## 7. Multi-Harness Routing & Quality-Gate Ingestion Domain (E40–E42)

- **Core Files:** `internal/routing/`, `internal/runner/`, `internal/gateresult/`, `internal/gatepersist/`, `internal/workercontrol/`
- **Business Rules & Invariants:**
  - **7-Level Deterministic Routing (`internal/routing/resolve_precedence.go`):** Resolves execution harness/provider/model/effort/instruction-level from CLI flags → step `execution_override` → project workflow step → project workflow complexity → project complexity → global complexity → legacy step fields. Enabled profiles must cover `low`, `medium`, and `high` complexities.
  - **Gate A (Static) & Gate B (Pre-Dispatch) Verification:** Fails closed on tampered `FrozenPlanBundle` digests (`DiagFrozenPlanMismatch`), entitlement/effort/version violations, or unavailable executables unless a valid fallback or inline handoff exists.
  - **Atomic Gate Ingestion (`internal/gatepersist/coordinator.go`):** Ingests `workercontrol.Envelope` (`kind: final`, max 256 KiB, zero credential/transcript leakage) + `gateresult.GateResult` (`findings[]`, `kickbacks[]`, `no_kickback_reason`, `outcome_roles`) in a single SQLite transaction, rejecting syntactic self-kickbacks and verifying `PreCommitVerifier` before commit.

---

## Related Documents

- [Workflows](workflows.md)
- [Decision Logic](decision-logic.md)
- [Error Handling](error-handling.md)
- [Data Models](../reference/data-models.md)
