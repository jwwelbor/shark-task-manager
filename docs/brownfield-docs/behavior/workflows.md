# End-to-End Workflows

> Part of the Shark Task Manager Brownfield Analysis
> Generated: 2026-12-20T17:50:00-06:00

This document traces the five core end-to-end process flows across Shark's CLI, services, workflow engine, runner, and SQLite/Turso persistence layer.

---

## 1. Entity Status Transition & Parent Cascade

- **Trigger:** `shark status advance/set <key>`, `POST /api/v1/{epics,features,tasks,questions}/{key}/transition`, `POST /api/v1/viewer/.../transition`, or `gatepersist.Coordinator.Persist`.
- **Participating Components:** `TaskService` (`task_service_transition.go`), `EntityService` (`entity_transition.go`), `entity_disposition_guard.go`, `entity_advance_guard.go`, `AggregateMutationCoordinator`, `taskEntityRepoAdapter`, `SearchIndexer`.
- **Terminal States:** Success (`TransitionResult{Transitioned: true, NewStatus, NextAction}` or idempotent `Transitioned: false`); Failure (rolled-back TX with typed validation/guard/conflict error).

```mermaid
sequenceDiagram
    actor Caller
    participant TS as TaskService
    participant ES as EntityService
    participant Guard as Disposition / Advance Guards
    participant Repo as taskEntityRepoAdapter (SQL TX)
    participant Agg as AggregateMutationCoordinator
    participant FTS as SearchIndexer (FTS5)

    Caller->>TS: TransitionStatus(key, target, opts)
    TS->>Repo: BeginTx()
    TS->>ES: transitionStatus(txRepo, key, target, opts)
    ES->>Repo: GetByKeyTx(key)
    ES->>Guard: preflightGuardedTransition (reviewRework? QuestionBlocker? VerifySessionWithTx? Attestation?)
    alt source == target
        ES-->>TS: Transitioned=false (idempotent)
    else status changes
        ES->>Guard: checkTransition (workflow validate, evidence, backward reason, advance guard)
        ES->>Repo: RecordConsumed + StatusUpdateRawDetailedWithTx (CAS + timestamps + task_history + unblock deps)
        ES->>Repo: entity_history.CreateTx + rejection/disposition note
        TS->>Agg: refreshTaskAffectedAggregates (Feature progress_pct & status, Epic status, auto-reopen)
        TS->>Repo: Commit()
        TS->>FTS: IndexEntity (post-commit)
        TS-->>Caller: TransitionResult + OrchestratorAction
    end
```

---

## 2. Keyed Dispatch & Prompt Assembly (`shark next <key> --json`)

- **Trigger:** Host coordinator (`/shark-rider run <key>`) or user runs `shark next <key> --json`.
- **Participating Components:** `next.go`, `next_resolve.go`, `next_cascade.go`, `next_action.go`, `dispatch_prompt.go`, `PlanHierarchyService`, `QuestionBlocker`, `ReworkStopEvaluator`, `DefaultActionService`, `OrchestratorRenderer`, `sharkdata`.
- **Branching Logic:**
  - Terminal/archived/claimed/question-blocked/rework-stopped → returns `action: "pause"` or `"archive"`.
  - `action: "cascade"` → single-SQL `DescribeChildren` → tiers by `(execution_order, priority, repository_order)`: 0 non-terminal children auto-advances parent (`AvailableTransitions[0]`) and recurses; 1 live child returns child dispatch with `ResolvedVia`; >1 live children returns `parallel_candidates` with inter-child dependency edges.
  - `action: "advance_status"` (agentless) → auto-advances via `pass` outcome and recurses (`depth+1`).
  - `action: "spawn_agent"` / `"check_or_resume"` → runs E41 routing gate, prepends `workerOwnershipPreamble`, inlines `agents/<agent_type>.md` (`RenderAndLintAgentBody`, exit code 3 on unrendered tokens), computes `PromptSHA256`, outputs JSON.

```mermaid
sequenceDiagram
    actor Rider as Host Coordinator / CLI
    participant Next as commands/next_resolve.go
    participant Status as Entity/Workflow Service
    participant QBlk as QuestionBlocker & ReworkStop
    participant PlanH as PlanHierarchyService
    participant Act as ActionService + OrchestratorRenderer
    participant Prompt as dispatch_prompt.go + sharkdata

    Rider->>Next: shark next <key> --json
    Next->>Status: GetNextStatus(key)
    alt Terminal / Claimed
        Next-->>Rider: {action: "pause"|"archive"}
    end
    Next->>QBlk: Check(entityType, key) & Evaluate(reworkStop)
    alt Blocked / Rework-Stopped
        Next-->>Rider: {action: "pause", question_block|rework_stop}
    end
    Next->>Act: GetStatusActionPopulated(status, placeholders + harness vars)
    alt action == "cascade"
        Next->>PlanH: DescribeChildren(key)
        alt All children terminal
            Next->>Status: autoAdvanceCascadeParent (ExpectedSource CAS)
            Next->>Next: recurse(key, depth+1)
        else 1 live child
            Next->>Next: recurse(childKey, depth+1)
        else >1 live children
            Next->>PlanH: DescribeChildEdges(children)
            Next-->>Rider: {action: "parallel_candidates", candidates, edges}
        end
    else action == "advance_status" (agentless)
        Next->>Status: TransitionStatus(pass target)
        Next->>Next: recurse(key, depth+1)
    else action == "spawn_agent"
        Next->>Prompt: assembleDispatchPrompt (preamble + agents/<type>.md + lint)
        Next-->>Rider: {action: "spawn_agent", entity_key, status, prompt, prompt_sha256}
    end
```

---

## 3. Autonomous Stage Execution (`shark run <key>`)

- **Trigger:** User or benchmark harness executes `shark run <key> [--worktree] [--once] [--external-only] [--profile ...]`.
- **Participating Components:** `run_session.go`, `run_leases.go`, `RunController` (`controller_run.go`, `controller_spawn.go`, `controller_gate_b.go`, `controller_recovery.go`), `routing.ResolveExecution`, `GitWorktreeCreator`, `Claude/Codex/CopilotDispatcher`, `attemptjournal`, `gatepersist.Coordinator`, `LivenessRecorder`.
- **Terminal States:** `completed` (entity reaches terminal/pause/once budget), `paused` (question block, inline reservation, uncertain mutation / pre-commit failure, rework stop), `failed` (exhausted retries/fallbacks or fatal preflight/adapter error). Always releases owned lease and cleans non-bug clean worktrees on teardown.

```mermaid
sequenceDiagram
    actor User
    participant CLI as run_session.go
    participant Claim as ClaimService + Heartbeat
    participant RC as RunController
    participant Route as Routing (Gate A / Gate B)
    participant Disp as AgentDispatcher (claude/codex/copilot)
    participant Gate as gatepersist.Coordinator
    participant DB as SQLite / Turso

    User->>CLI: shark run <key> [--worktree]
    CLI->>Route: preflightRoutingBeforeClaim (Gate A)
    CLI->>Claim: Claim(key) + startRunHeartbeat(TTL/3)
    opt --worktree
        CLI->>CLI: GitWorktreeCreator.CreateWorktree()
    end
    CLI->>RC: Run(ctx, key, opts)
    loop While !terminal && !budgetExhausted
        RC->>Route: revalidateGateBAndMaybeRerender()
        RC->>RC: reconcileInterruptedStageAttempts() + write AttemptRecord(planned->reserved->launched)
        RC->>Disp: Dispatch(ctx, PreparedAttempt) [Setpgid, 256KiB cap, env stripped]
        Disp-->>RC: stdout/stderr + usage + exitCode
        alt Non-zero exit / crash
            RC->>RC: ClassifyEffectCertainty + EvaluateRecoveryEligibility (retry / fallback / inline handoff / pause)
        else Exit 0
            RC->>RC: verifyAndAdmitAttempt (result_digest, candidate_digest, identity -> result_admitted)
            RC->>RC: enforceReviewAdmissionBeforeApply()
            RC->>Gate: IngestGateResult -> Persist (single SQL TX: notes + findings + kickbacks + guarded transition)
            Gate->>DB: Commit TX (after PreCommitVerifier)
            Gate->>Claim: Two-phase Release (only when RetirementConfirmed && RunConcluded)
        end
    end
    RC-->>CLI: RunResult (stages, outcome, digests)
    CLI->>Claim: Teardown Release & Worktree Cleanup
    CLI-->>User: JSON / Summary + run.log path
```

---

## 4. Read-Only Work Selection (`shark plan`)

- **Trigger:** `shark plan` (portfolio), `shark plan sprint|S###`, `shark plan bugs|change-cards|tech-debt`, or `shark plan <entity-key>`.
- **Participating Components:** `commands/plan.go`, `plan_overlay.go`, `PortfolioAdviceService`, `PortfolioPlanningService`, `SprintService`, `StandalonePlanningService`, `PlanHierarchyService`.
- **Key Invariant:** **Zero database mutations and zero claims.** For `shark plan <key>`, `planOverlay` wraps `nextAdapters` in `virtualTransitioner` / `virtualGenerator` decorators to simulate agentless `advance_status` chains in memory and returns 1-level edge-less `HierarchyPlanSelectionResponse` on `cascade` steps.

---

## 5. Sprint Close & Carryover (`shark sprint close S###`)

- **Trigger:** User/coordinator invokes `shark sprint close S### --carryover=next|backlog`.
- **Participating Components:** `SprintService.CloseSprintWithCarryover` (`sprint_service.go:2720-2910`), `SprintRepository`, `WorkflowService` (per entity type).
- **Steps & Branching:**
  1. Verify sprint is in `execution` phase.
  2. Classify every active `SprintAssignment` as completed vs. incomplete using each entity's own workflow (`isTerminal`).
  3. Open SQLite transaction; verify latest `SprintGoalReview` exists with `outcome == accepted` (else reject).
  4. If `CarryoverNext`: locate or auto-create next contiguous planning sprint *(currently non-tx — tracked debt)*, `ReassignToSprintTx` incomplete items preserving `(sprint_order, assigned_at, id)`. If `CarryoverBacklog`: `DropAssignmentsTx` (sets `removed_at`, clears `sprint_order`).
  5. Transition sprint to `CompletedSprintStatus` (`UpdateStatusTx`) and insert immutable `SprintCompletion` snapshot (`CreateCompletionTx`). Commit.

---

## 6. Question Blocking & Resolution Lifecycle

- **Trigger:** `shark question create` → `configure-workflow` → `link --type=question_blocks` → responder `claim` + `response` → owner `resolve`/`withdraw`/`supersede`.
- **Flow:** Linking an incoming `question_blocks` edge from an `open`/`answering` blocking Question pauses `shark next`, omits candidates from `shark plan sprint`, and rejects child `TransitionReviewReworkWithTx` inside transactions. Once all serial responders record responses (verified against active claim session), the Question moves to `ready_for_resolution`; the `resolution_owner` invokes `Resolve` (with destination validated by `ResolutionKind`), moving it to terminal `resolved` and automatically unblocking all dependent entities.

---

## Related Documents

- [Business Logic](business-logic.md)
- [Decision Logic](decision-logic.md)
- [Sequence Diagrams](../diagrams/behavioral/sequence-diagrams.md)
- [Activity Diagrams](../diagrams/behavioral/activity-diagrams.md)
