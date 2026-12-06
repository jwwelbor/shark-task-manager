---
feature_key: E42-F03-carry-review-coverage-from-complete-failed-reviews
epic_key: E42
title: Carry review coverage from complete failed reviews
description: Plan section B (B1-B3, B6): credit v2 admits complete failed code reviews as predecessors; unaffected-not-uninterrupted rule; related_files binds findings to carried units; snapshot freeze and fresh/carried/reopened accounting. Any plan change still voids credit. See docs/plan/E42-bug-workflow-efficiency/bug-workflow-plan.md.
---

# Carry review coverage from complete failed reviews

**Feature Key**: E42-F03 · **Epic**: E42 · **Plan section**: B

## Goal

Let a complete failed code review supply review credit for paths the fix did not touch. Credit contract v2 admits complete failed reviews; a later failure voids a unit only if a finding touches it, its inputs changed, a forced transition occurred, or the plan changed. Findings gain `related_files`. The review candidate is frozen as a snapshot and every manifest path is fresh or verified carried.

## Done when

The B108 R42→R43 replay carries the 408 unaffected paths and freshly reviews only the split files; every negative case in plan §Verify fails admission with its named reason.

## References

- [Plan §B](../bug-workflow-plan.md)
- [Research report](../bug-workflow-research-report.md)
