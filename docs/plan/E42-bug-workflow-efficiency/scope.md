# Scope Boundaries

**Epic**: [Bug workflow efficiency](./epic.md)

## In scope

- Three runtime capabilities tracked as E42-F01, E42-F02, and E42-F03.
- Related recovery and delivery reconciliation work B120 and B121.
- The isolated short-route pilot tracked as CC-053, plus measurement needed to decide whether to adopt it.
- Prompt changes required to enforce deterministic checks, review coverage contracts, and measured prompt comparisons.
- Regression evidence based on B108 and other documented closeout cases, without modifying their active branches or tracker state.

## Out of scope

- Deferred B4 scoped plan invalidation and B5 original-inspection anchoring until measurement shows the first coverage-credit release is insufficient; these remain ideas.
- Making bug admission prerequisites workflow-declared (TD-260) unless pilot evidence shows the plan-review gate should be skipped.
- Broad prompt optimization based only on length or token estimates; evaluate changes against equivalent workflow and harness versions and quality outcomes.
- Changes to B108's active branch or tracker state.
- Replacing existing gate, replay, review-credit, workflow-selection, or recurrence mechanisms where they can be extended safely.
- Treating a matching Git tree alone as proof of prior delivery; automatic reconciliation requires matching PR head identity.

## Constraints and dependencies

- F01 precedes F02; D1+D2 recovery work precedes F03; D3 follows F03. The short-route pilot may proceed in parallel.
- F03 depends on F02 as recorded in the epic plan and feature tasks.
- Preserve version 1 review-credit behavior and existing hardcoded plan-review admission while the pilot retains the gate.
- Pilot configuration must remain isolated from the fix PR and must be restored/removed after the pilot, including failure paths.
- Every feature must pass candidate-bound review, required CI, QA, and the repository quality gate before merge.
