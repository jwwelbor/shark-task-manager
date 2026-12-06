# Requirements

**Epic**: [Bug workflow efficiency](./epic.md)

## Functional requirements

### FR-1: Deterministic pre-review checks

Before the full quality suite and code review, compare changed Go source files, including tests, with the candidate baseline. The candidate is the complete worktree tree, including staged, unstaged, and untracked Go files; non-Go artifacts are excluded by the Craft Rubric and local coding standards. A file at or below 500 lines passes; a changed file that exceeds 500 lines fails, as does a changed file that grows while already above 500. Unchanged or shrinking legacy files pass. Deleted paths are ignored and path handling must support spaces and renames safely. Candidate construction must not alter the caller's Git index. A failed check must prevent reviewer dispatch and route through the existing failure evidence path.

Before a worker claim/launch, native Shark must resolve the configured provider through the same dispatcher map used by launch, verify the selected CLI executable, and construct the model selector through that dispatcher. This local check does not verify account credentials or remote model deployment availability. Rider must independently run the deterministic file check before full tests and review dispatch.

### FR-2: Bounded rework based on progress

For every entity type, derive rework eligibility from persisted gate results since the latest human resume with a reason. Continue automatic rework only when the open blocker fingerprint set strictly shrinks and no previously cleared blocker returns. Missing blocker identity cannot establish progress. Pause before another launch when the blocker set is unchanged, grows, a cleared blocker returns, or a failed result has no open blockers.

Pause when a transition leaves a non-planning phase for a planning or research phase. Support an optional `rework_limit` (default 3 consecutive automatic reworks); human resume with a reason resets derived history. The decision must survive release and re-claim and be exposed consistently by `shark next`, `shark run --apply-result`, and Rider.

### FR-3: Carry review coverage from complete failed reviews

Preserve version 1 review-credit semantics. Version 2 may use a failed code review as predecessor only when the parent has validated and persisted a complete, schema-valid review bound to entity, baseline, approved plan digest, candidate identity, and operation digest. Incomplete, early-stopped, malformed, or historical failures without validated coverage earn no credit.

For version 2, invalidate a carried unit only for a forced transition, a non-success gate finding that touches the unit, changed path/input tree entries, or plan digest change. Cross-file findings must identify related files; missing/unknown scope must fail closed. Freeze the candidate snapshot before review and validate against that snapshot. Report fresh, carried, and reopened coverage with per-path reasons; admission must account for the complete manifest without gaps.

### FR-4: Recover interrupted operations and reconcile delivery

Retry infrastructure/resource failures using the same operation digest without consuming rework allowance. Replay persisted but un-ingested results before launching another worker. Before development dispatch, detect candidate content already present in main's first-parent history; surface a match for confirmation, and auto-reconcile only when the matching PR head SHA also matches.

### FR-5: Evaluate a short-route pilot

Run the localized-bug pilot in an isolated workflow/prompt bundle and worktree against the real tracker. Retain all status names and the light repair-plan/plan-review admission path. Intake requires a reproduction, expected behavior, baseline, owning surface, focused verification command, no ineligible paths, and at most five changed paths. Escape to the default workflow if scope leaves the owning surface. Compare three pilots with B114 on dispatches, review paths, full-suite runs, elapsed time, and escaped findings before adoption. Compare prompt variants on identical workflow and harness versions.

## Non-functional requirements

- Decisions must be derived from persisted evidence where possible; avoid mutable duplicated counters.
- Missing or malformed evidence must fail closed and never grant review credit or automatic progress.
- Existing default workflows and version 1 evidence remain compatible.
- Rider and native Shark must enforce the same applicable pre-launch and rework decisions.
- Verification includes focused regression cases, full `make fmt`, `make lint`, `make test`, and deep-review Python suites.

## Acceptance evidence

Acceptance is established by the concrete done-when cases in the feature specifications and plan: pre-check blocks before review dispatch; rework shrink/recurrence/goal-change/ceiling/resume behavior across bug and tech-debt; interrupted replay without relaunch; squash-delivery surfacing; and B108 R42→R43 coverage carry with all listed negative cases rejected.

*See also*: [Plan](./bug-workflow-plan.md), [Scope](./scope.md)
