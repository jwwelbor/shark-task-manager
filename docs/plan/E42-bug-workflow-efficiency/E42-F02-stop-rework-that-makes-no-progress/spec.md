# E42-F02 Specification — Stop rework that makes no progress

## Requirements

Incremental to E42: see [epic PRD §§2–4](../epic.md#2-goals-and-success-criteria) and [epic requirements FR-2](../requirements.md#fr-2-bounded-rework-based-on-progress). This feature owns plan §C; it does not reimplement F01 evidence production or F03 review-credit rules.

### Functional requirements

- **REQ-F-001 — Derive blockers from persisted gate evidence.** For every entity type, read persisted gate results for the current entity and gate since its latest reasoned human resume. An open finding contributes `fingerprint`, falling back to `class_key`; a deterministic pre-check failure contributes its check name. Only findings with open disposition contribute. Missing or malformed identity is unknown evidence and cannot count as progress. Reuse the persisted schema and history-reader patterns in `internal/gateresult/gateresult.go` and `internal/runner/bug_recurrence.go`; do not add a mutable entity counter or blocker field.
- **REQ-F-002 — Continue only on strict progress.** For each automatic rework-role result (`route_rework` or `kickback_rework` from configured `outcome_roles`), compare that gate's new open set with prior sets in the current resume window. Continue only if the set is a strict subset of the immediately prior set and contains no blocker cleared in an earlier result. Pause before another worker launch for unchanged, growing, recurring, unknown, or empty-on-fail sets. Infrastructure/resource retry and persisted-result replay do not consume a rework cycle.
- **REQ-F-003 — Stop on goal-phase regression.** Pause before another dispatch when an applied transition leaves a non-planning phase and targets a `planning` or `research` phase. Planning-to-planning iteration remains governed by REQ-F-002.
- **REQ-F-004 — Enforce a configured ceiling and human reset.** Add optional positive integer `rework_limit` at workflow or step scope; step overrides workflow; absent means 3 consecutive automatic reworks. Pause before a further launch when the limit is reached, even if every blocker set shrank. A reasoned human resume starts a new derived-history window. Release/re-claim alone never resets it.
- **REQ-F-005 — One decision across native and Rider callers.** The native decision is exposed by `shark next` and `shark run --apply-result`; `shark run` must not dispatch after a pause decision. Shark Rider honors the native result before claiming or launching another worker. Decision output identifies the pause reason and relevant gate/blocker/limit evidence without exposing prompts or secrets.
- **REQ-F-006 — Activate I-01 production consumption.** Extend the single shared contract test through actual persisted gate-result readback and the production blocker-set reader. Prove the exact `go-file-length-500` identity is consumed on repeated failed candidates, ordinary findings retain their own identities, corrected evidence clears the deterministic-check blocker, and absent check identity does not synthesize one. No fake persistence or substituted blocker interpretation. I-01 remains open until this test passes.

### Non-functional requirements

- **REQ-NF-001:** Fail closed on unreadable history, malformed results, missing identity, ambiguous human-resume boundary, invalid limits, or persistence errors; do not authorize another rework on uncertain evidence.
- **REQ-NF-002:** Preserve legacy workflow behavior when no rework-role result is involved; retain existing v1 gate-result compatibility and operation-digest replay semantics.
- **REQ-NF-003:** History evaluation is deterministic and bounded by persisted records for one entity/gate/resume window; it adds no provider call and no mutable per-entity state.
- **REQ-NF-004:** Pause details are bounded and secret-safe across JSON, text, logs, and Rider handoff.

### Acceptance criteria

- **AC-001:** Production caller tests cover shrinking sets continuing and unchanged, growing, cleared-then-returned, malformed, missing-identity, and empty-on-fail sets pausing before the next launch.
- **AC-002:** `TestE42I01_DeterministicCheckEvidenceContract` uses real persistence and the production reader to prove all four REQ-F-006 cases; the interaction is not marked closed before it passes.
- **AC-003:** A transition from execution/review to planning or research pauses; planning-to-planning remains eligible subject to the other rules.
- **AC-004:** Workflow default 3, step override, invalid/zero/negative values, exact ceiling boundary, and ever-new blocker fingerprints are covered. Ceiling pauses before launch number limit+1.
- **AC-005:** The explicit `shark status resume <key> --reason <text>` operator action records a nonblank, reserved `human_rework_resume` note and resets the derived history; missing/blank reason and generic notes with caller-supplied marker metadata do not. Release/re-claim and config-only changes preserve history for both a bug and tech-debt entity. A same-second resume and GateResult note are ordered by persisted note ID, and the resume reason appears in status history.
- **AC-006:** Native `next`, live `run`, `--apply-result`, and Rider caller paths agree on the decision; a pause never claims/launches another worker.
- **AC-007:** Infrastructure retry and verified result replay neither increase the consecutive-rework count nor erase prior history.
- **AC-008:** Run focused tests, `make fmt`, `make lint`, `make test`, and required deep-review Python suites; test history semantics through production entrypoints.

### Out of scope

F01's precheck and route-preflight implementation; F03 review-credit carry-forward; B120 operation retry implementation; B121 squash delivery reconciliation; CC-053 pilot; new database tables/counters; changing configured status names or outcome roles; claiming account/remote provider state; changing final quality gates.

## Architecture

### Component changes

Implementation changes are owned by the three existing tasks. Expected paths (update task scope if implementation discovery proves additional callers):

- `internal/runner/controller_gate.go` — replace/extend run-local `stopsRun` decision at the applied transition boundary with a shared rework stop decision for all entity types.
- `internal/runner/bug_recurrence.go` — reuse/extend persisted gate history extraction; normalize open blocker identities by fingerprint/class fallback and check identity.
- `internal/runner/rework_guard.go` — retain candidate-repeat protection but distinguish it from persisted cross-run progress and ensure replay/retry exclusions.
- `internal/gateresult/gateresult.go`, `internal/gatepersist/` — consume existing persisted gate results and identity fields; no schema migration or new mutable field.
- `internal/config/workflow/steps.go`, `internal/config/workflow/validator.go`, workflow YAML schema/loading paths — parse, validate and resolve optional workflow/step `rework_limit` with default 3.
- `internal/runner/controller.go`, `controller_run.go`, `controller_advance.go`, `controller_spawn_result.go` — propagate one derived stop decision to all dispatch branches and stop before subsequent launch.
- `internal/cli/commands/next*.go`, `internal/cli/commands/run_apply_result.go`, `internal/cli/commands/run.go` — expose/apply the native decision with bounded reason/evidence fields.
- `skills/shark-rider/verbs/run.md` — honor pause before next claim/launch and retain the native decision as authoritative.
- `tests/contracts/e42_interactions_test.go` — extend `TestE42I01_DeterministicCheckEvidenceContract` through the production consumer (I-01 closure test).
- Add focused tests beside the affected production packages and contract callers; task specs and test plan must name exact paths after dependency discovery.

### Data model

No table, migration, or mutable entity field. Derive the resume window from existing status/history records and reasoned human-resume event; derive blockers from persisted `gate_result` identities and disposition. Persisted history read errors fail closed. `rework_limit` is workflow configuration only, resolved step-over-workflow-over-default.

### Interface contract

Native decision is a stable structured value with: `should_pause` boolean, bounded `reason` enum (`no_progress`, `recurring_blocker`, `unknown_evidence`, `goal_phase_change`, `rework_limit`), gate/status context, prior and current blocker identities (bounded), and effective limit when relevant. Text and JSON report the same decision. `next` may return pause without a worker prompt; apply-result returns the admitted transition plus decision. Rider must not infer blocker semantics or recompute limits.

### Closed lifecycle table: rework decision

| value | meaning | entry transitions | exit transitions | terminal/no-exit marker | invalid-transition list | failure/recovery behavior |
|---|---|---|---|---|---|---|
| `continue` | Evidence proves strict blocker-set shrink, no recurrence, no phase regression, and limit remains | Eligible automatic rework result passes all checks | Next configured workflow dispatch; another result is evaluated anew | Nonterminal | Cannot enter on missing/malformed history, empty-on-fail, non-shrinking or recurring set, phase regression, or exhausted limit | On decision/persistence error, fail closed into `pause:unknown_evidence`; retry only after evidence source recovers, without consuming another worker launch |
| `pause:no_progress` | Blocker set unchanged, growing, or empty on failure | Automatic rework result violates strict-subset rule | Reasoned human resume resets window; otherwise operator resolves/changes goal | Terminal for this automatic run | Cannot transition directly to `continue` through release/re-claim or another automatic result | Preserve history and pause reason; resume only through recorded human reason |
| `pause:recurring_blocker` | A previously cleared identity returned | Automatic rework result contains any cleared identity | Reasoned human resume resets window; otherwise operator resolves/changes goal | Terminal for this automatic run | Cannot auto-clear recurrence merely because set size shrank | Preserve prior cleared identities; fail closed if history cannot establish recurrence |
| `pause:unknown_evidence` | Evidence is missing, malformed, unreadable, or has no valid identity | History/identity/config read fails or evidence is ambiguous | Repair evidence source, then reasoned human resume establishes a new window | Terminal for this automatic run | Cannot be treated as empty blocker set or progress | No further dispatch; preserve diagnostic and source error; retry after repair and explicit resume |
| `pause:goal_phase_change` | Transition regresses from non-planning phase to planning/research | Applied transition enters planning/research from another phase | Human/operator resumes after plan/research work with reason | Terminal for this automatic run | Cannot continue same run into planning/research worker dispatch | Preserve transition; resume begins new history window only with reason |
| `pause:rework_limit` | Consecutive automatic rework ceiling reached | Eligible strict progress would otherwise continue but count reaches effective limit | Reasoned human resume resets count/window; config change alone does not silently reset prior run | Terminal for this automatic run | Cannot dispatch cycle `limit+1` | Show effective limit and count; resume only with reason |

Test planning must use state-transition/decision-table technique for every row, invalid transition, recovery, and state-addition regression; include bug and tech-debt caller axis. See `skills/quality/workflows/state-space-coverage.md#closed-lifecycle-tables`.

### Key technical decisions

1. **Persisted derivation, no counter:** extend existing gate-result/history readers; this is restart/re-claim safe and avoids duplicated mutable truth. Pattern: `internal/runner/bug_recurrence.go`.
2. **Role and phase semantics, not outcome spelling:** use configured `outcome_roles` and resolved workflow phases. Pattern: `internal/gateresult/gateresult.go` and workflow `NextStatusInfo` resolution.
3. **One native decision:** calculate at transition/application boundary and return it through native surfaces; Rider consumes it instead of implementing a parallel state machine. Pattern: native `shark run --apply-result` ingestion plus Rider run procedure.
4. **Strict subset plus cleared-set check:** every accepted set must be a proper subset of immediately prior set and exclude all previously cleared identities; this prevents apparent progress from restoring old blockers.
5. **Human reset is explicit:** only a reasoned human transition creates a new window; claim/session lifecycle is not a semantic reset.
6. **Retry/replay excluded:** operation digest and replay identity remain governed by existing admission/replay paths; they are not workflow rework.

### Dependency discovery (state-space workflow)

- I-01 interaction map: include persisted check identity → blocker fingerprint; T-E42-F02-001 is activation/closure owner.
- Production callers: include `RunController.Run`/gate transition, `shark next`, `run --apply-result`, and Rider pre-launch loop because each can dispatch another rework worker.
- Persistence readers: include gate-result coordinator/store and `bug_recurrence.go` history parsing.
- Dedup/short-circuit: include `rework_guard.go`, `stopsRun`, operation replay/duplicate admission because each can suppress or repeat a transition.
- Prior downstream obligations: include F01's shared `TestE42I01_DeterministicCheckEvidenceContract`; F03 consumes resume/history boundary per parent architecture.
- Excluded axes: X-01–X-14 do not name E42 in the epic map; global product integration map declares no E42 relationship. UI/front-end and database migration paths are excluded because this feature has no UI and adds no mutable schema.

### Cross-feature interactions

- **Consumes I-01 — deterministic-check evidence:** producer E42-F01; shape source `architecture.md §4, deterministic-check evidence consumed by derived blocker-set decision`; test `tests/contracts/e42_interactions_test.go#TestE42I01_DeterministicCheckEvidenceContract`. F02 activation owner; closure key T-E42-F02-001. Contract: preserve check identity, baseline/candidate identity, paths, outcome and bounded output; map check identity exactly to open blocker fingerprint and clear it only with corrected persisted evidence. Keep staged/open until the production consumer case passes.

### Cross-epic integrations

None. `E42-cross-epic-map.md` identifies no X-## rows for E42; the product map has no E42 producer/consumer contract. No new X-## is introduced.
