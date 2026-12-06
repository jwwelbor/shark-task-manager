---
feature_key: E42-F01-deterministic-checks-before-review
epic_key: E42
title: Deterministic checks before review
description: Plan section A: baseline-relative 500-line file check, called before full suite and review from the development prompt and Rider; provider/model availability before launch. Would alone have prevented B108 R42->R43. See docs/plan/E42-bug-workflow-efficiency/bug-workflow-plan.md.
---

# Deterministic checks before review

**Feature Key**: E42-F01 · **Epic**: E42 · **Plan section**: A

## Goal

Run cheap deterministic checks before the expensive ones. A changed file the candidate pushes past 500 lines, or grows while already over, fails before the full suite and before any reviewer is dispatched. Native Shark verifies the step's configured provider and model before launch.

## Done when

A candidate growing a test file from 498 to 508 lines fails the pre-check with zero reviewer dispatches in native Shark and Rider; editing `internal/db/db.go` without growing it passes.

## References

- [Plan §A](../bug-workflow-plan.md)
- [Research report](../bug-workflow-research-report.md)
