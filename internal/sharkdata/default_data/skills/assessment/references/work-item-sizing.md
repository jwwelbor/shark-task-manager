# Work-Item Sizing

Size says how much execution one item needs: implementation, investigation,
review, and validation together. It is used to plan sprints and to catch work
that is too big for one pass. It does not set the complexity tier.

## Scale

| Label | Points | What it takes | Active agent effort |
|-------|--------|---------------|---------------------|
| XS | 1 | Atomic update with direct verification | Under 5 minutes |
| S | 2 | Small change using a known pattern | 5-20 minutes |
| M | 3 | Cohesive change, bounded context, normal validation | 20-60 minutes |
| L | 5 | Coordinated change or substantial verification | 1-2 hours |
| XL | 8 | Broad execution that needs explicit checkpoints | 2-5 hours |
| XXL | 13 | Too much for one context to hold reliably | Over 5 hours |

Choose by what the work takes. The effort column is a calibration, not a
promise. Do not size by file count, lines of code, or calendar time. When you
are unsure, state your confidence instead of picking a larger size.

## Guardrails

- **Task**: aim for XS-M with one verifiable outcome.
- **Feature**: aim for 2-8 tasks. One task is enough only when it is valuable on
  its own or is an approved prototype.
- Size a feature or an epic by its own characteristics. Do not add up the sizes
  of its children.
- Review the split when a feature has 9 or more tasks, or more than four times
  the tasks of a sibling.

## Split policy

| Size | Required action |
|------|-----------------|
| XS-M | None |
| L, XL | Review for a split. Split, or record in the item's file why it stays whole and where its checkpoints are |
| XXL | Split before work starts. If there is no sound boundary, stop and ask the owner to reduce the scope |

Split only at boundaries that deliver or verify something on their own, never by
technical layer. Do not create tiny tasks to satisfy a number.

Record the size when the item is created and review it when the scope changes.
An item with no size is unsized, not XS.
