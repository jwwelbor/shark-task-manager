---
feature_key: E42-F02-stop-rework-that-makes-no-progress
epic_key: E42
title: Stop rework that makes no progress
description: Plan section C: continue automatic rework only while the open gate blocker set (finding fingerprints) shrinks; pause on no progress, recurrence, or a move back to planning/research phase; rework_limit ceiling (default 3); human resume with reason resets. All entity types; absorbs B092. See docs/plan/E42-bug-workflow-efficiency/bug-workflow-plan.md.
---

# Stop rework that makes no progress

**Feature Key**: E42-F02 · **Epic**: E42 · **Plan section**: C

## Goal

Replace fixed retry counts with progress toward the goal. Automatic rework continues while each rework-role result strictly shrinks the gate's open blocker set (finding fingerprints) and reintroduces nothing already cleared. It pauses on no progress, on a move back into a planning or research phase, or at the `rework_limit` ceiling (default 3). A human resume with a reason resets. All entity types; absorbs B092.

## Done when

See plan §C "Done when": shrinking continues, unchanged or recurring pauses, goal change pauses, ceiling pauses ever-new fingerprints, pause survives release and re-claim, resume continues; native Shark and Rider; a bug and a tech-debt item.

## References

- [Plan §C](../bug-workflow-plan.md)
- [Research report](../bug-workflow-research-report.md)

## Cross-feature interactions

- **Consumes I-01** from E42-F01. Shape source: [architecture.md §4 Integration approach](../architecture.md#4-integration-approach). Contract test pointer: `tests/contracts/e42_interactions_test.go#TestE42I01_DeterministicCheckEvidenceContract`. F02 uses the deterministic check identity as a blocker fingerprint in the persisted open-blocker set.
