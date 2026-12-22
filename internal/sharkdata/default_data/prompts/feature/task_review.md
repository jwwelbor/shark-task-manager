Review tasks for feature {{.id}}: "{{.title}}".

{{template "_durable_sources" .}}

Review round rules (check existing report at {{.review_base}}{{.id}}-task-review.md and `[task_review]` review / `gate: task_review` `review-finding` notes on {{.id}} first):
- **Round 1** (no prior `[task_review]` `review` note, no `review-finding` note with `gate: task_review`, and no prior `FAIL` report at {{.review_base}}{{.id}}-task-review.md): if a report already records `PASS` for unmodified artifacts and no later rejection, requirement or decision note exists, advance immediately; otherwise execute the full checklist below.
- **Round 2+ Re-Review Funnel** (any prior `[task_review]` `review` note, `review-finding` note with `gate: task_review`, or prior `FAIL` report at {{.review_base}}{{.id}}-task-review.md exists): do NOT auto-fail because a prior `FAIL` report exists; overwrite {{.review_base}}{{.id}}-task-review.md after verifying closure of every prior open finding, inspecting only modified sections/files and their direct `I-##` / `X-##` / `CONTRACT-###` counterparts, and carrying forward previously verified unchanged items without inventing new blocking findings on untouched sections unless directly invalidated by rework or a hard code/schema contract contradiction.

---

{{template "_product_critical_path_guard" .}}

TASK DECOMPOSITION REVIEW

This is a quality gate comparing the generated tasks against the feature specification. The goal is to catch gaps, ordering issues, or spec misalignment BEFORE development begins.

READ:
(1) Feature spec at {{.file_path}} for requirements, architecture decisions, and acceptance criteria
(2) Feature test-plan.md (sibling of spec.md) for expected test cases
(3) All task files: {{template "list_json" .}}, then read each task's file_path
(4) Parent epic context for cross-feature dependency awareness
(5) Parent interaction map if present
(6) Parent {{.epic_id}}-cross-epic-map.md and
    docs/product/cross-epic-integration-map.md if present

VERIFY:

## Requirements Coverage
- [ ] Every requirement in spec.md is addressed by at least one task
- [ ] Every acceptance criterion in spec.md maps to at least one task
- [ ] No spec requirements are missing or only partially covered

## Task Quality
- [ ] Each task file is 50 lines or less (not counting frontmatter)
- [ ] No code blocks in task files (references only)
- [ ] Each task references spec.md and test-plan.md sections (not copy-pasted content)
- [ ] Task scopes are coherent (each modifies a related set of files)
- [ ] Task titles accurately reflect their content
- [ ] TDD shape: no task is pure "write tests for X" following a preceding
      "implement X" task. Each implementation task owns its own tests — its
      Scope must list both implementation file(s) AND test file(s).
      Exception: a single feature-level integration/e2e test suite that
      spans multiple components may be its own task (goal must say so).
      If this rule is violated, FAIL and send back with reason: "merge
      test-only task(s) into their implementation task(s) for TDD."

## Shared naming integrity
- [ ] Compare every shared field/state/event/contract name the task touches
      against the owning specification and interaction map verbatim; report
      unexplained drift as a contract finding (blocking) even when the local
      name compiles/passes tests. See
      `skills/quality/workflows/state-space-coverage.md`.

## Ordering & Dependencies
- [ ] Execution order reflects actual dependencies
- [ ] Dependencies form a valid DAG (no circular chains)
- [ ] Foundation tasks (shared types, interfaces, DB schema) come first
- [ ] Tasks can be worked on in the specified order without blocking

## Scope Alignment
- [ ] Tasks stay within feature scope (no scope creep beyond spec.md)
- [ ] No unnecessary tasks that don't map to spec requirements
- [ ] Task granularity is appropriate (each is a focused unit of work)
- [ ] **Architecture boundary & 3-round planning circuit-breaker (`TD-276`):** Tasks do not add a database table or schema migration contradicting the parent epic architecture doc, and pre-code planning (`task_generation` ↔ `task_review`) has not exceeded 3 rework rounds. Flag any unapproved DB table/migration or >3-round planning spin as a blocking finding requiring an Architect + Tech Director checkpoint rather than another tactical rework round.

### Integration coverage (STANDARD/COMPLEX only)

- Every CONTRACT-### declared for internal feature contracts appears in exactly
  one producer task and at least one consumer task
- Producer and consumer cite the same shape source
- Each contract has a single contract-test pointer that both sides reference
  verbatim
- No orphans (missing producer, missing consumer, mismatched pointer) is FAIL
- Every I-## the feature spec declares under "Cross-feature interactions" is
  mirrored in the producing/consuming task spec(s) under "Integration Contracts
  > Cross-feature"
- Every mirrored I-## keeps the same shape source and contract-test pointer from
  the feature spec
- Every staged I-## mirrors the map-assigned gate mode, counterpart identities and
  a current status read live from Shark, shared-contract evidence, activation owner, closure key, and review
  basis. A `contract-only` edge must be declared no later than feature
  specification; late declarations, mismatched staged-edge values, or incomplete
  declarations are FAIL findings. A complete, predeclared `contract-only`
  obligation with a named activation owner is conditionally open but
  handoff-complete for this producer feature: record the handoff and do not
  reject it before the activation owner performs the deferred live proof. The
  activation owner's UAT must close it; an open internal obligation blocks epic
  completion. Report reverse build-order consumption as a decomposition warning
  rather than accepting it as live evidence.
- Rejection signals: late declaration, mismatched staged-edge values, reverse
  build-order consumption warning, and incomplete declaration blocker.
- Every X-## the feature spec declares under "Cross-epic integrations" is
  mirrored in the producing/consuming/validating task spec(s) under
  "Integration Contracts > Cross-epic"
- Every mirrored X-## keeps the same producer/consumer feature refs, contract /
  shape source, UX / CX handoff notes, and test coverage pointer or explicit
  progress-log deferral from the feature spec
- Missing X-## producer task, consumer task, validation task, mismatched shape
  source, or missing coverage disposition is FAIL

## Severity & Anti-Bureaucracy Guardrails

- Reserve `FAIL` (`recommended_outcome: fail`) for blocking defects: missing/uncovered requirements, overlapping scope, dependency cycles/unstated reverse prerequisites, genuine code/DTO/schema/shared-name contract contradictions, missing `I-##` / `X-##` / `CONTRACT-###` wiring, TDD shape violations (test-only tasks split from implementation), unapproved DB table/migration or >3-round planning spin (`TD-276`), late/incomplete/mismatched `contract-only` staged `I-##` declarations, or missing shipped-consumer/test obligations.
- Pure markdown link formatting, duplicate heading-anchor citations, or provenance-wording nits without contract contradiction are non-blocking (`low`/`medium`) and must never trigger `recommended_outcome: fail`. On `recommended_outcome: pass`, record such non-blocking observations in the report body only — never emit them with `disposition: open` or `severity_conflict` in `gate_result.findings[]` (a `success` role rejects any open or conflicting finding).

{{template "_review_output_policy" .}}

PRODUCE task review report at {{.review_base}}{{.id}}-task-review.md:
- If zero findings: compact PASS artifact only
  - Verdict: PASS
  - Scope reviewed: feature spec, test-plan, task count, and parent integration context checked
  - Checklist section totals: Requirements Coverage, Task Quality, Ordering & Dependencies, Scope Alignment
  - Integration row counts reviewed for CONTRACT-###, I-##, and X-## (if applicable)
  - Duration if known
  - `0 defects found`
- If any blocking defect or non-blocking observation exists: full detailed report
  - Verdict: PASS (when only non-blocking `low`/`medium` observations exist) or FAIL (when any blocking finding exists)
  - Requirements coverage matrix (spec requirement -> task mapping)
  - Integration coverage matrix for CONTRACT-###, I-##, and X-## rows, including producer task, consumer task(s), shape source, contract-test pointer, and closure status
  - Gaps identified
  - Ordering issues
  - Task quality issues
  - Recommendations

DECISION:
- ALL PASS -> recommended_outcome: pass
- ANY FAIL -> recommended_outcome: fail. This outcome's role is `route_rework`
  — the whole feature routes back to task generation as a unit, so
  `gate_result.kickbacks` must stay empty; put the specific gaps or issues to
  fix in `gate_result.summary` and/or `findings[]` instead.
- Do NOT run Shark status commands yourself; the parent loop will apply the outcome and route the feature.

{{template "_gate_result_directive" .}}
