---
research_schema: 2
rigor: standard
categories:
  - backend
  - data
  - workflow_operations
related_work: true
---

# Research: Stop rework that makes no progress

## Scope

E42-F02 implements plan section C: derive per-gate open blocker sets from persisted `gate_result` findings; continue automatic rework only when the set strictly shrinks without restoring a cleared blocker; pause on unchanged/growing/recurring or empty-on-fail sets, planning/research phase changes, or the configured rework ceiling; and reset the derived window after a reasoned human resume. It exposes the decision to native `shark next`/`--apply-result` and Rider before another launch. The feature is STANDARD (15/27), so this report uses the standard research modules only. No product critical-path advancement is claimed: the four roadmap artifacts are absent, and the Tech Director authorized proceeding as a side quest based on the documented workflow failures (E42 epic and Shark note 7459).

Vocabulary: a blocker identity is a finding's `fingerprint`, falling back to `class_key`; deterministic pre-check failures use the check name. A gate's set is derived from persisted results since the last human resume. Rework roles are `route_rework` and `kickback_rework` as configured by `outcome_roles`.

## Research checklist

- [x] `scope_vocabulary` — Evidence: `docs/plan/E42-bug-workflow-efficiency/E42-F02-stop-rework-that-makes-no-progress/feature.md`, `docs/plan/E42-bug-workflow-efficiency/bug-workflow-plan.md` §C
- [x] `affected_implementation_or_contract` — Evidence: `internal/runner/controller_gate.go`, `internal/runner/rework_guard.go`, `internal/gateresult/gateresult.go`, `internal/runner/bug_recurrence.go`
- [x] `related_work` — Evidence: `docs/plan/E42-bug-workflow-efficiency/epic.md`, `docs/plan/E42-bug-workflow-efficiency/E42-interaction-map.md`, `docs/plan/E42-bug-workflow-efficiency/E42-F01-deterministic-checks-before-review/feature.md`, `docs/plan/E42-bug-workflow-efficiency/E42-F03-carry-review-coverage-from-complete-failed-reviews/feature.md`
- [x] `pattern_contract` — Evidence: `internal/gateresult/gateresult.go`, `internal/config/workflow/steps.go`, `internal/config/workflow/validator.go`
- [x] `dependency_impact` — Evidence: `internal/runner/controller_gate.go`, `internal/runner/rework_guard.go`, `skills/shark-rider/verbs/run.md`, `tests/contracts/e42_interactions_test.go`

## Capability map

| Capability | Decision | Evidence and boundary |
|---|---|---|
| E42 epic rework efficiency goal | EXTEND | F02 implements section C of the existing plan and reduces repeated rework dispatch while preserving final quality gates; see `epic.md` and plan §C. |
| F01 deterministic pre-check evidence | EXTEND | F01 already persists check identity, candidate/baseline binding, changed paths, outcome and bounded output, and proves fresh CLI readback. F02 consumes this evidence as a stable blocker identity; it owns production blocker-set interpretation. The I-01 interaction remains staged until T-E42-F02-001 proves that path. |
| F03 failed-review coverage carry-forward | REUSE | F03 has an independent plan §B capability: review-credit eligibility and path-level carry. F02 does not change review-credit rules; both consume persisted gate results but own different decisions. |
| Existing gate result finding schema | REUSE | `gateresult.Finding` already stores `Fingerprint`, `ClassKey`, and `Disposition`; no new mutable entity field is needed. |
| Existing run-local repeat guard | EXTEND | `rework_guard.go` detects an identical route/candidate/evidence repeat only within one `Run` call. F02 must derive cross-round progress from persisted gate results so release/re-claim and later runs retain the decision. |
| Existing stop behavior | EXTEND | `controller_gate.go:stopsRun` currently stops terminal outcomes, holds returning to the same step, and same-status bugs. F02 replaces that narrow stop criterion with the entity-agnostic persisted progress/phase/limit decision. |

This feature extends existing runner, GateResult, workflow, and Rider capabilities; it creates no new subsystem or mutable tracker field.

## Findings

- **Persisted inputs are already adequate.** Gate results expose finding identity and disposition; `bug_recurrence.go` demonstrates history extraction with fingerprint/class fallback. The progress evaluator can reuse these persisted records rather than store another counter or blocker-set field.
- **The current stop rule is too narrow and history is too short-lived.** `stopsRun` special-cases bugs and same-status results. `rework_guard.go` retains route, candidate and evidence observations only for a single invocation. Neither alone implements strict blocker-set progress across repeated claims, reintroduction detection, goal-phase changes, or a configurable ceiling.
- **Configuration owns semantics.** `workflow/steps.go` exposes outcome roles and validates their mapping. The decision should key off `route_rework`/`kickback_rework`, and planning/research phases, rather than hard-coded outcome names. `rework_limit` should be optional with default 3 as the plan specifies.
- **Both launchers must honor one native decision.** Shark owns persisted history and `next`/`--apply-result`; Rider must stop before dispatch when native Shark says pause. This avoids divergent host and Go rules.
- **I-01 is a direct dependency and remains open.** T-E42-F02-001 must extend the shared producer/readback test through the production blocker-set reader and prove exact identity, repeated failures, corrected-candidate clearance, ordinary finding identity, and absent check identity behavior. F01 UAT is conditionally accepted, not proof of this consumer edge.
- **Primary risks:** malformed or missing findings must fail closed rather than look like progress; a cleared blocker must not silently recur; only a human resume with a reason resets history; infrastructure retry/replay must not count as rework; `rework_limit` applies to consecutive automatic reworks, not entity size or all worker launches.

## Decisions

- Reuse persisted gate results as the source of truth and derive history since the last human resume; do not add a mutable entity field.
- Implement the reusable blocker-set decision in native Go, expose its result through `shark next` and `shark run --apply-result`, and have Rider obey it before another launch.
- Keep the execution sequence task-based: T001 establishes blocker-set semantics and closes I-01 only with its production consumer test; T002 adds phase/ceiling/resume reset; T003 exposes/enforces the combined decision across native and Rider callers.
- Preserve operation retry/replay as a separate recovery concern; it must not advance or consume the rework window.
- Run the specified cases for both a bug and tech-debt entity, including release/re-claim persistence, before feature acceptance.

## Sources

- `docs/plan/E42-bug-workflow-efficiency/bug-workflow-plan.md` §§C, Verify, Work breakdown
- `docs/plan/E42-bug-workflow-efficiency/epic.md` §§2–4
- `docs/plan/E42-bug-workflow-efficiency/E42-interaction-map.md` (I-01)
- `docs/plan/E42-bug-workflow-efficiency/bug-workflow-research-report.md` (historical motivation; cited, not copied)
- `docs/plan/E42-bug-workflow-efficiency/E42-F01-deterministic-checks-before-review/feature.md`
- `docs/plan/E42-bug-workflow-efficiency/E42-F03-carry-review-coverage-from-complete-failed-reviews/feature.md`
- `docs/plan/E42-bug-workflow-efficiency/E42-F02-stop-rework-that-makes-no-progress/feature.md`
- `internal/gateresult/gateresult.go`; `internal/runner/bug_recurrence.go`; `internal/runner/controller_gate.go`; `internal/runner/rework_guard.go`
- `internal/config/workflow/steps.go`; `internal/config/workflow/validator.go`
- `skills/shark-rider/verbs/run.md`
- `tests/contracts/e42_interactions_test.go`
- Shark decision notes 7459, 7479, and 7490; F01 UAT report `docs/review/E42-bug-workflow-efficiency/E42-F01-deterministic-checks-before-review/uat-20261206-E42-F01.md`
