---
epic_key: E42
title: Bug workflow efficiency
description: Reduce repeated bug-workflow cost with deterministic checks, evidence-based rework bounds, and safe review coverage carry-forward. See the linked requirements, scope, plan, and research report.
---

# Bug workflow efficiency

## 1. Problem statement and business justification

Bug-fix runs can repeat expensive planning, full test suites, and broad reviews after small candidate changes. The December 2–4 closeout documented B108 returning to repair planning 15 times, an R42→R43 test split triggering repeated suite/review work before admissible carry-forward was confirmed, B119 losing review work when the candidate changed during validation, and a delivered squash merge not being reconciled with Shark state. These cases consume developer and reviewer time while preserving the same correctness gates. E42 reduces avoidable repetition by checking cheap conditions early, stopping rework without evidence of progress, preserving only demonstrably unaffected review coverage, and recovering/reconciling interrupted work.

**Business value: High.** Less repeated engineering and reviewer effort increases delivery capacity and improves workflow status accuracy. Existing correctness and quality gates remain required.

## 2. Goals and success criteria

1. A changed test file growing from 498 to 508 lines fails the baseline-relative pre-check before full tests or reviewer dispatch in native Shark and Rider; editing `internal/db/db.go` without growth passes.
2. Rework continues only when the persisted open blocker set strictly shrinks without restoring a cleared blocker. Unchanged, growing, recurring, empty-on-fail, goal-changing, or over-limit rework pauses before another launch. A reasoned human resume resets the derived history. Verify on bugs and tech-debt across release/re-claim.
3. A complete failed review can contribute version-2 coverage only when parent-validated and candidate-bound. In the B108 R42→R43 replay, only changed/split paths and affected inputs are fresh while unaffected paths carry; every negative case in the plan is rejected.
4. Persisted-but-uningested work replays without another worker launch; infrastructure retry uses the same operation digest; squash-merged delivery is surfaced and auto-reconciled only with matching PR-head evidence.
5. Evaluate three eligible short-route pilots against B114 using dispatch count, fresh review paths, full-suite runs, elapsed time, and escaped findings. Adoption occurs only if the measured evidence supports it; the pilot itself does not bypass required admission or quality gates.

No reliable historical time/token baseline exists, so E42 does not claim a percentage reduction. The pilot measures its stated dimensions prospectively.

## 3. Scope

**In scope:** E42-F01 deterministic checks and launch preflight; E42-F02 progress-based rework control; E42-F03 versioned review coverage carry-forward; B120 operation retry/replay; B121 squash-aware delivery reconciliation; CC-053 isolated short-route pilot and measurement. See [requirements](./requirements.md), [scope boundaries](./scope.md), [implementation plan](./bug-workflow-plan.md), and [research evidence](./bug-workflow-research-report.md).

**Out of scope:** B4 scoped plan invalidation and B5 original-inspection anchoring until measurements show the first coverage release is insufficient; TD-260 workflow-declared admission prerequisites unless pilot results justify it; changes to B108's active branch/tracker; prompt shortening justified only by word count; replacement of existing mechanisms that can be extended safely.

## 4. Constraints and assumptions

- Sequence F01 → F02 → B120 retry/replay → F03 → B121 delivery reconciliation; CC-053 may run in parallel.
- Preserve review-credit v1 semantics and keep the light repair-plan/plan-review admission path in the pilot.
- Rework decisions derive from persisted evidence; missing or malformed blocker identity fails closed.
- Provider routes use the same dispatcher mapping as launch; native preflight checks the selected CLI and selector command shape before claim. Account credentials and remote model availability are not asserted.
- Failed-review credit requires complete parent-validated evidence; candidate snapshots and plan identity remain bound. Cross-file findings must provide related-file scope or invalidate/reject carry.
- Pilot configuration is isolated from fix PRs and restored on all exit paths. Escape to the default workflow when eligibility boundaries are crossed.
- The four product vision/roadmap/critical-path artifacts were missing at intake. Tech Director disposition recorded in Shark note 7459 authorizes proceeding as a side quest based on documented workflow failures. No roadmap-gate advancement is claimed.
- Prompt comparisons use identical workflow and harness versions; correctness/escaped findings matter alongside effort measures.

## 5. Stakeholder impact

- **Developers and workflow operators:** fewer redundant suites and planning/review loops; clear pause reasons and explicit resume behavior.
- **Code reviewers:** narrower review scope only where persisted evidence proves unaffected coverage; incomplete evidence continues to require fresh review.
- **Maintainers:** new preflight and rework behavior must remain consistent between native Shark and Rider and preserve v1 evidence compatibility.
- **Product/engineering leadership:** receives measured pilot results and transparent limits; product-roadmap alignment remains an advisory follow-up because its source artifacts were absent.

## 6. High-level acceptance criteria (UAT scenarios)

1. **Reject before review:** create a candidate that grows a test file from 498 to 508 lines; observe a failed pre-check, existing failure evidence, and zero reviewer dispatches. Confirm a non-growing edit to the legacy oversized database file passes.
2. **Stop unproductive rework:** exercise shrinking, unchanged, growing, recurring, goal-change, and ceiling cases; verify pause is visible before next launch and persists through release/re-claim. Resume with a reason and verify the derived window resets for both bug and tech-debt entities.
3. **Carry only valid review coverage:** replay B108 R42→R43 with changed/split paths fresh and unaffected paths carried; verify QA admission. Then verify each negative case in plan §Verify fails admission with a specific reason.
4. **Recover without duplicate work:** replay a persisted un-ingested result without worker launch; retry an infrastructure failure under the same operation digest; detect a squash-equivalent main-tree candidate and require matching PR head before automatic reconciliation.
5. **Measure the pilot:** run three eligible localized bugs, record the five comparison measures against B114, confirm escape to default workflow on scope violation, and make an evidence-backed adoption decision without dropping admission or final quality gates.

*Last updated: 2026-12-06*
