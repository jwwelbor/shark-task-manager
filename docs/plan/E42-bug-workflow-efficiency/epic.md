---
epic_key: E42
title: Bug workflow efficiency
description: Cut repeated bug-workflow cost found in the 2026-12-02..04 closeout. Plan: docs/plan/E42-bug-workflow-efficiency/bug-workflow-plan.md. Evidence: docs/plan/E42-bug-workflow-efficiency/bug-workflow-research-report.md
---

# Bug workflow efficiency

**Epic Key**: E42

## Goal

The December 2–4, 2026 bug closeout spent most of its cost repeating planning, review and full quality gates after small changes. B108 returned to `repair_plan` 15 times, and a one-file test split lost 408 paths of review coverage because the predecessor review had failed. This epic bounds that cost without weakening the gates that caught real defects.

## Scope

| Feature | Plan section | Summary |
| --- | --- | --- |
| E42-F01 Deterministic checks before review | A | Baseline-relative file-length check before full suite and review; provider/model availability before launch |
| E42-F02 Stop rework that makes no progress | C | Continue automatic rework only while the open blocker set shrinks; pause on goal change; `rework_limit` ceiling |
| E42-F03 Carry review coverage from complete failed reviews | B | Credit v2, unaffected rule, `related_files`, snapshot freeze and coverage accounting |

Standalone items: B120 (retry and replay interrupted operations), B121 (squash-merged delivery), CC-053 (short-route pilot, configuration only), TD-260 (hardcoded bug admission), ideas I-2026-12-04-01 and I-2026-12-04-02 (deferred B4, B5). Order: F01 → F02 → B120 → F03 → B121; CC-053 runs in parallel.

## References

- [Plan](bug-workflow-plan.md) — design, code references, owner decisions, verification
- [Research report](bug-workflow-research-report.md) — evidence
