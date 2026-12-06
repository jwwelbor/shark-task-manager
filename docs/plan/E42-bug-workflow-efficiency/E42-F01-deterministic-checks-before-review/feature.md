---
feature_key: E42-F01-deterministic-checks-before-review
epic_key: E42
title: Deterministic checks before review
description: Plan section A: baseline-relative 500-line Go source check, called before full suite and review from the development prompt and Rider; provider dispatcher, executable, and model-selector readiness before claim. Would alone have prevented B108 R42->R43. See docs/plan/E42-bug-workflow-efficiency/bug-workflow-plan.md.
---

# Deterministic checks before review

**Feature Key**: E42-F01 · **Epic**: E42 · **Plan section**: A

## Goal

Run cheap deterministic checks before the expensive ones. A changed Go source file, including a test, that the candidate pushes past 500 lines or grows while already over fails before the full suite and before any reviewer is dispatched. The candidate includes staged, unstaged, and untracked Go files; documentation and other non-code artifacts are outside the local Craft Rubric. Native Shark verifies the configured provider resolves to the same dispatcher and the selected CLI executable/model selector are locally ready before claim; remote account/deployment availability is not asserted.

## Done when

A candidate growing a test file from 498 to 508 lines fails the pre-check with zero reviewer dispatches in native Shark and Rider; editing `internal/db/db.go` without growing it passes.

## References

- [Plan §A](../bug-workflow-plan.md)
- [Research report](../bug-workflow-research-report.md)

## Cross-feature interactions

- **Produces I-01** for E42-F02. Shape source: [architecture.md §4 Integration approach](../architecture.md#4-integration-approach). Contract test pointer: `tests/contracts/e42_interactions_test.go#TestE42I01_DeterministicCheckEvidenceContract`. The persisted result binds check identity, baseline, candidate/tree identity, changed paths, outcome, and bounded output.
