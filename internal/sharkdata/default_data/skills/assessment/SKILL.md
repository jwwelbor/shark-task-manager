---
name: assessment
description: Definitions for judging work items. Use when deciding whether work is an epic, feature or task, choosing a SIMPLE/STANDARD/COMPLEX tier, sizing work, or refiling an item created as the wrong type.
inputs:
  - work_item: the item's description, parent context, and the evidence gathered so far
  - question: which decision is needed (scope, tier, size, or refile)
outputs:
  # `blocked` means the decision cannot be reached because evidence or authority
  # is missing; it is not a failed assessment.
  - outcome: pass | fail | blocked
  - decision: the answer, with the evidence that supports it
---

# Assessment Skill (craft)

Each definition below has one home. Workflow prompts include these files, and
other documents link to them. Do not copy a definition elsewhere.

| Question | File |
|----------|------|
| Is it an epic, a feature, or a task? Split or merge? | `references/scope.md` |
| How much design and checking does it need? | `references/complexity-tiers.md` |
| How big is it, and is it too big? | `references/work-item-sizing.md` |
| It was filed as the wrong type. How is it refiled? | `workflows/reclassify-misfiled-entity.md` |

Which artifacts and gates each tier requires is defined by the quality skill in
`skills/quality/context/tier-matrix.md`.

## Outcome contract

Every assessment returns one `outcome`. `pass` and `fail` report a completed
decision. `blocked` reports missing evidence or authority. The host owns all
workflow transitions and maps the outcome to its own state model.
