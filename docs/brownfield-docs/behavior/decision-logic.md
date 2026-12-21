# Decision Logic & State Machines

> Part of the Shark Task Manager Brownfield Analysis
> Generated: 2026-12-20T17:50:00-06:00

This document captures the non-trivial state machines, precedence engines, gating decision trees, and configuration-driven behaviors in Shark Task Manager.

---

## 1. Closed 7-State Attempt Lifecycle (`internal/runner/attempt_state.go`)

Every dispatched worker attempt is journaled to `.shark/runs/<run_id>/attempts/<attempt_id>.json` and follows a strict, closed state machine:

```mermaid
stateDiagram-v2
    [*] --> planned: startPlannedAttempt
    planned --> reserved: reserveAttempt / Gate A inline reserve
    planned --> stopped: pre-launch failure / interrupt
    reserved --> launched: launchAttempt / --launch-inline
    reserved --> stopped: preflight failure / interrupt
    launched --> result_received: exit 0 + digests recorded
    launched --> stopped: non-zero exit / timeout / crash reconcile
    result_received --> result_admitted: VerifyAttemptIdentity passes
    result_received --> stopped: identity/digest mismatch
    result_admitted --> terminal: gate persisted & retired
    stopped --> terminal: certainty classified & finalized
    terminal --> [*]
```

### Recovery Eligibility Decision Tree (`internal/runner/recovery_eligibility.go`, `controller_recovery.go`)

```mermaid
flowchart TD
    FAIL["Attempt Failed / Interrupted"] --> CERT["ClassifyEffectCertainty()"]
    CERT -->|"no_effects (pre-launch)"| ELIG["Check Lease + Budget"]
    CERT -->|"replay_safe (read-only + unchanged checkout digest)"| ELIG
    CERT -->|"uncertain_mutation (launched write step)"| PAUSE["PAUSE: PauseReasonUncertainMutation<br/>(OutstandingTransition preserved)"]
    ELIG -->|"Budget/Lease exhausted"| STOP["FAIL / STOP"]
    ELIG -->|"same_route_retries remaining"| RETRY["Backoff & Retry Same Route"]
    ELIG -->|"FallbackCandidates remaining"| FALLBACK["Advance to Next Fallback Route"]
    ELIG -->|"--external-only & inline handoff allowed"| INLINE["Reserve Gate A Inline Prompt + Pause"]
    ELIG -->|"No recovery routes left"| STOP
```

---

## 2. Multi-Harness 7-Level Routing Precedence (`internal/routing/resolve_precedence.go`)

`routing.ResolveExecution` selects the winning route using a strict top-down precedence chain:

```mermaid
flowchart TD
    S["ResolveExecution(input)"] --> P1{"1. Runtime CLI flags?<br/>(--execution-route or --execution-harness)"}
    P1 -->|Yes| OUT["Emit RoutePlan (route-plan/v1)<br/>+ Resolve InstructionLevel (6-tuple)"]
    P1 -->|No| P2{"2. Step execution_override?"}
    P2 -->|Yes| OUT
    P2 -->|No| P3{"3. Project profile:<br/>workflows.<wf>.steps.<step>?"}
    P3 -->|Yes| OUT
    P3 -->|No| P4{"4. Project profile:<br/>workflows.<wf>.complexity.<eff>?"}
    P4 -->|Yes| OUT
    P4 -->|No| P5{"5. Project profile:<br/>complexity.<eff>?"}
    P5 -->|Yes| OUT
    P5 -->|No| P6{"6. Global profile:<br/>complexity.<eff> (inherit_global)?"}
    P6 -->|Yes| OUT
    P6 -->|No| P7["7. Legacy step fields<br/>(provider / model / effort)<br/>Sets LegacyCompat = true"]
    P7 --> OUT
```

- **Profile Completeness Rule:** If an active routing profile is enabled, it must resolve `low`, `medium`, and `high` complexities after global inheritance merge, or fail statically with `DiagMissingRoute`.
- **Instruction Level Selection (`resolve_bindings.go`):** Matches a 6-tuple `(workflow_step, provider, model, effort, harness_version, permission_mode)` against `InstructionLevels` rules to choose `Frontier`, `Working`, `Eco`, or `default` + `prompt_bundle_id`.

---

## 3. Question Entity State Machine (`internal/services/question_workflow_service.go`)

```mermaid
stateDiagram-v2
    [*] --> draft: CreateQuestion
    draft --> open: ConfigureWorkflow(owner, responders[])
    open --> answering: RecordResponse (active claim + current_responder)
    answering --> answering: RecordResponse (next serial responder)
    answering --> ready_for_resolution: Final responder records response
    ready_for_resolution --> resolved: Resolve(owner, kind, validated destination)
    draft --> withdrawn: Withdraw(owner, reason)
    open --> withdrawn: Withdraw(owner, reason)
    answering --> withdrawn: Withdraw(owner, reason)
    ready_for_resolution --> withdrawn: Withdraw(owner, reason)
    open --> superseded: Supersede(owner, reason, superseded_by)
    answering --> superseded: Supersede(owner, reason, superseded_by)
    ready_for_resolution --> superseded: Supersede(owner, reason, superseded_by)
    resolved --> archived: TransitionStatus(archived)
    withdrawn --> archived: TransitionStatus(archived)
    superseded --> archived: TransitionStatus(archived)
```

---

## 4. Transition Guard & Evidence Gate Tree (`internal/services/entity_transition.go`)

When `EntityService.TransitionStatus` runs:

1. **Review Rework Detection (`opts.ReviewRework`):** Resolves target via workflow `rework_outcomes`, checks `QuestionBlocker.CheckWithTx` inside TX, verifies parent lease (`VerifySessionWithTx`), and switches to conditional CAS update.
2. **Disposition Guard Activation (`entity_disposition_guard.go:69-225`):** Activates if step has `review.independent == true`, OR `result_contract == gate_result_v1` with E41 routing intent, OR `opts.ForceDispositionGuard`. Requires either attested `.shark/runs/<run>/<attempt>.json` digest match (plus unconsumed `attempt_id`) OR `--manual-override --reason`.
3. **Parking Exit Inheritance (`parking_exit.go:32-54`):** Unforced exits from a `parking: true` step on evidence-gated workflows walk `entity_history` to find the pre-parking status and enforce that origin's allowed transitions and evidence rules.
4. **Backward-Transition Rejection Reason:** If `workflow.Service.DetectBackward(from, to)` is true and `.sharkconfig.json` `require_rejection_reason: true`, requires non-empty `opts.Reason` (returns `BackwardReasonError`).
5. **Advance Guard Replay Protection (`entity_advance_guard.go`):** If `advance_guard.enabled && opts.GuardAdvance`, enforces `session_id`, `from_status == current`, unique consumption in `advance_guard_consumptions`, and SQL CAS `UpdateStatusIfCurrent`.

---

## 5. Sprint Roadmap Admission & Readiness Decision Rules

- **Admission (`sprint_admission_service.go:132-233`):**
  - Standalone entity (`bug`, `change`, `tech_debt`) → **Allow** (bypasses portfolio gate).
  - Parent epic has unmet `depends_on` ancestor → **Block (`ancestor_dependency_unmet`)** unless 20–500 char `--override-reason` provided.
  - Active portfolio epic gate exists and `candidate.EpicKey != PortfolioEpicKey` → **Block (`outside_portfolio_gate`)** unless override reason provided.
- **Readiness Score (`sprint_service.go:3152-3373`):**
  - Weighted 0–100 sum across 6 factors (Capacity 25 + External Deps 20 + Task Count 15 + Agent Balance 15 + Sizing Coverage 15 + Oversized `>= 8` Penalty 10).
  - **Hard Gate Override:** If *any* assigned item has `SprintAdmissionBlocked` without an override, `OverallScore` is forced to **`0`**.

---

## 6. Configuration-Driven Behavior & Feature Flags (`.sharkconfig.json` & Env)

| Setting / Toggle | Location | Effect on System Behavior |
|---|---|---|
| `workflow_config` | `.sharkconfig.json` | Points to per-entity YAML directory (`shark-data/workflow/`) or master index file; defines all entity statuses, transitions, outcomes, and actions |
| `shark_data_path` | `.sharkconfig.json` | Overrides content bundle root; enables 3-tier resolution (`overrides/ → disk → embedded`) |
| `advance_guard.enabled` / `mode` / `allow_repeat_with_force` | `.sharkconfig.json` | Activates CAS + `advance_guard_consumptions` replay ledger on guarded status advances |
| `require_rejection_reason` | `.sharkconfig.json` | Enforces mandatory `--reason` on backward status transitions |
| `size_required_for` / `tag_required_for` | `.sharkconfig.json` | Blocks entity creation/updates lacking required size or registered tags |
| `max_parallel_items` / `sequential_dispatch` | `.sharkconfig.json` | Caps or disables `parallel_candidates` fan-out in `shark next` and `shark plan` |
| `claim_ttl_seconds` / `SHARK_CLAIM_TTL_SECONDS` | `.sharkconfig.json` / env | Lease expiration window (default 900s / 15m) |
| `database.skip_migrations` | `.sharkconfig.json` | Turso-only fast-path flag: `true` skips full DDL replay when `schema_version >= 36` |
| `observability.enabled` / `tracing_enabled` / `metrics_enabled` / `capture_agent_transcripts` | `.sharkconfig.json` / `SHARK_OTEL_*` | Controls OTel spans/metrics, `slog` file output, and `.shark/runs/` transcript capture |
| `routing.InlineSurfaceEnabled` | `internal/routing/gate_a.go` | Compile-time constant (`true`) gating Gate A `inline/v1` handoff admissibility |

---

## Related Documents

- [Business Logic](business-logic.md)
- [Workflows](workflows.md)
- [Error Handling](error-handling.md)
- [Activity Diagrams](../diagrams/behavioral/activity-diagrams.md)
