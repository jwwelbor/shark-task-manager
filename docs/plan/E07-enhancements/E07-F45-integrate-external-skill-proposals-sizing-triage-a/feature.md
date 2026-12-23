---
feature_key: E07-F45-integrate-external-skill-proposals-sizing-triage-a
epic_key: E07
title: Integrate external skill proposals: sizing, triage, amend, vision
description: Merge the useful parts of nine external skill proposals into Shark: AI-native work-item sizing in the assessment bundle and live prompts, a re-entry guard for amended work, safer triage and amend verbs, and a demoable-epic vision verb. Plan: docs/plan/2026-12-21-skill-proposals-integration-plan.md
---

# Integrate external skill proposals: sizing, triage, amend, vision

Merge the useful parts of nine external skill proposals into Shark. The current
plan is `docs/plan/2026-12-22-size-complexity-single-definition-plan.md`. The deferred
amend design is in `docs/plan/2026-12-21-skill-proposals-integration-plan.md`.

## Owner decisions (2026-12-21)

1. L and XL work needs a review, with a recorded reason to stay whole. XXL must be split.
2. Amend never reopens finished work. It creates a linked successor instead.
3. The work is tracked here, under E07.
4. SIMPLE means mostly mechanical, low-risk work. Task generation moves a SIMPLE feature to
   STANDARD because of the kind of work, not the number or size of its tasks.
5. Research alone decides the complexity tier (2026-12-22).
6. The amend rewrite is deferred, and task 005 is on hold (2026-12-22).

## Tasks

| Task | Pull request | Result |
|---|---|---|
| 001 | 1 | Size, tier and scope each have one definition |
| 002 | 1 | Live prompts, skills and docs use them |
| 003 | 1 | Re-entered steps redo changed work |
| 007 | 1 | Research stores the tier, and later steps use it |
| 008 | 1 | Assessment checks scope only, and escalations return to research |
| 009 | 1 | A test keeps the definitions single and in use |
| 004 | 2 | Triage handles epics, sizes, tags and changes to tracked work |
| 006 | 3 | Breakdown proposes demoable epics and replaces vision |
| 005 | On hold | Amend previews, confirms and re-enters safely |

## Split review

Size L. The feature stays whole because the owner asked for one feature. It ships as
three pull requests, and each one is a checkpoint.
