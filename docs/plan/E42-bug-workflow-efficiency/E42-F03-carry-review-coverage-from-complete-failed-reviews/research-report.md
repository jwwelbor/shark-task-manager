---
research_schema: 2
rigor: standard
categories:
  - backend
  - data
  - workflow_operations
  - documentation
related_work: true
---

# Research: Carry review coverage from complete failed reviews

## Scope

E42-F03 implements plan §B1–B3 and B6: preserve credit from a **complete, parent-applied failed code review** for directly inspected, unchanged, unimplicated file-local obligations; reopen changed or affected paths; freeze a review candidate; and account for all manifest paths at dispatch and admission. Any plan change still invalidates credit. A unit's declared inputs are a closed list and dynamic lookup is disallowed. A finding touches its own path or `related_files`, including a unit's inputs; unknown scope must not silently grant credit. The historical B108 R42→R43 case supplies a regression target: the split files and affected inputs are fresh while 408 unaffected paths carry, with QA admitting the result. The history describes the earlier attempted carry; it is not evidence that the new contract has passed.

The assessment rates the feature STANDARD (13/27). This report selects standard modules and is scoped to repository evidence; it does not claim product-roadmap advancement or measure realized savings. The parent report and historical analysis provide the background rather than being duplicated here.

## Research checklist

- [x] `scope_vocabulary` — Evidence: docs/plan/E42-bug-workflow-efficiency/E42-F03-carry-review-coverage-from-complete-failed-reviews/feature.md; docs/plan/E42-bug-workflow-efficiency/bug-workflow-plan.md
- [x] `affected_implementation_or_contract` — Evidence: internal/runner/bug_review_credit.go; internal/runner/bug_review_evidence.go; skills/shark-rider/skills/deep-review/scripts/review_workflow.js
- [x] `related_work` — Evidence: docs/plan/E42-bug-workflow-efficiency/research-report.md; docs/plan/E42-bug-workflow-efficiency/E42-F01-deterministic-checks-before-review/research-report.md; docs/plan/E42-bug-workflow-efficiency/E42-F02-stop-rework-that-makes-no-progress/research-report.md; docs/plan/E42-bug-workflow-efficiency/bug-workflow-research-report.md
- [x] `pattern_contract` — Evidence: internal/runner/bug_review_credit.go; internal/runner/bug_review_angles.go; skills/shark-rider/skills/deep-review/scripts/prepare_candidate.py
- [x] `dependency_impact` — Evidence: internal/runner/bug_approval.go; skills/shark-rider/skills/deep-review/scripts/adaptive_review.py; internal/sharkdata/default_data/prompts/bug/code_review.md

## Capability map

| Capability | Decision | Evidence and boundary |
|---|---|---|
| Epic cost reduction and historical B108 review | EXTEND | The [parent research](../research-report.md) and [historical report](../bug-workflow-research-report.md) identify the repeated review and failed-predecessor rejection. F03 implements the planned safe reuse, leaving its achieved savings to verification. |
| F01 pre-review check | REUSE | [F01 research](../E42-F01-deterministic-checks-before-review/research-report.md) supplies an early file-length guard; F03 still needs coverage carry for other complete failures and changes. |
| F02 rework stop | REUSE | [F02 research](../E42-F02-stop-rework-that-makes-no-progress/research-report.md) defines progress from gate results. F03 decides review-unit eligibility, a separate decision over some of the same history; it must not turn an infrastructure retry into a review finding. |
| V1 review credit and parent validation | EXTEND | `internal/runner/bug_review_credit.go` already verifies predecessor receipt, direct inspection, closed inputs and Git tree entries. Keep v1 pass-only and uninterrupted; add v2 rules without changing old evidence interpretation. |
| Candidate capture and identity | EXTEND | `prepare_candidate.py` creates an isolated committed worktree snapshot; `bugReviewIdentity.matches` binds candidate commit, tree, diff and plan. Use these existing mechanisms for the snapshot and its admission identity. |
| Finding path coverage and accounting | EXTEND | `bugAngleFinding` has one file and no `related_files`; producer schemas and prompts currently use review contract version 2. Add explicit cross-file impact under a new compatible contract version, and make preview and admission agree on fresh/carried/reopened paths and reasons. |
| Gate persistence and QA replay | REUSE | `internal/runner/bug_approval.go` revalidates review evidence during QA with `endID` bounding historical credit. Extend the evidence eligibility used there; do not add a separate tracker counter or workflow engine. |

The feature extends existing review, evidence and dispatch capabilities. The path preview and gap reporting are new behavior within those capabilities; a new subsystem is not indicated.

## Findings

1. **V1 explicitly excludes the motivating predecessor.** `findPredecessorReceipt` resolves matching parent review notes and history as a code-review pass, and `requireUninterrupted` rejects subsequent forced transitions or non-success outcomes. These checks also bind the run and operation digest. Allowing a failed receipt therefore requires version-specific eligibility and verified completion evidence, not merely accepting a failure outcome.
2. **Carry is deliberately constrained.** `checkCarriedShape` requires file-local units, closed inputs, no dynamic lookup and the immediate predecessor; `inspectedDirectly` rejects recursive credit and requires the predecessor angle to have inspected the unit and inputs. Tree entry comparisons independently bind mode, type and object. A v2 path should preserve these safeguards and invalidate the unit for a changed input or any plan change.
3. **The finding contract must change across producers and validators.** `bugAngleFinding` has no `related_files`; `review_workflow.js`, `adaptive_review.py`, angle prompts and the bug review prompt produce or validate the existing version 2 review packet. Credit version 2 is a different version number from the already existing review packet version 2: changing credit semantics alone does not define the new finding shape. All producer and admission readers need a coordinated contract bump and clear rejection of missing or ambiguous impact.
4. **Identity is present; snapshot use is not yet the full planned behavior.** `prepare_candidate.py` can create an isolated committed snapshot without altering source state, and the review identity includes commit, tree, diff and repair-plan digest. The deep-review procedure documents snapshot preparation for selected conditions; the feature needs an integrated pre-dispatch freeze and consistent use of that candidate through preview, review and admission. Source writes must be surfaced and treated as a successor rather than silently changing the reviewed candidate.
5. **QA is a separate consumer of the same decision.** `bug_approval.go` invokes review verification for code-review admission and replays it for QA, including a bounded history interval. Changes limited to a preview or only to initial code-review validation would leave inconsistent acceptance. Per-path gap reasons must be derived from the same eligibility rules used at admission; incomplete coverage cannot be admitted.
6. **Regression proof is essential.** The plan specifies a B108-style replay and rejects failed v1 predecessors, incomplete or early-stopped failed reviews, findings on a unit or input, missing cross-file impact, changed inputs, plan changes, candidate mutation, and forced transitions. Include review of the affected obligations and per-path reasons, as well as actual QA admission. These are proposed acceptance cases, not results of this research.

## Decisions

- Extend the existing receipt, identity, Git comparison, snapshot and QA replay mechanisms. Keep version 1 interpretation unchanged and fail closed when complete parent validation or finding impact cannot be established.
- Use the five planned tasks as the delivery boundary. Persist a validated complete failed-review predecessor, calculate whether each obligation is unaffected, update cross-file finding packets and their writers, freeze the candidate, and reconcile every manifest path at admission. Keep the preview tied to the same calculation and candidate.
- Preserve forced-transition, changed-path/input and all plan-change invalidation. An unresolved finding must continue to reopen the affected obligation until a later complete fresh inspection clears it under the plan's rule.
- Defer B4 scoped plan invalidation and B5 anchoring to the original inspection pending evidence that the first cut leaves material savings unrealized. Do not generalize retry or admission infrastructure as part of this feature.
- Tech Director guidance recorded on E42 directs the feature toward reduced redundant review without weaker coverage; the Architect decision recorded on E42-F03 favors reuse of current parent-verified contracts. Product documents have no E42-specific quantitative success threshold, so real savings remain to be measured.

## Sources

- `docs/plan/E42-bug-workflow-efficiency/epic.md`, `requirements.md`, `bug-workflow-plan.md` §§B and Verify, `research-report.md`, and `bug-workflow-research-report.md`.
- `docs/plan/E42-bug-workflow-efficiency/E42-F03-carry-review-coverage-from-complete-failed-reviews/feature.md` and `assessment.md`.
- `docs/plan/E42-bug-workflow-efficiency/E42-F01-deterministic-checks-before-review/research-report.md` and `E42-F02-stop-rework-that-makes-no-progress/research-report.md`.
- `internal/runner/bug_review_credit.go`, `bug_review_evidence.go`, `bug_review_angles.go`, and `bug_approval.go`.
- `skills/shark-rider/skills/deep-review/SKILL.md`, `scripts/prepare_candidate.py`, `scripts/review_workflow.js`, and `scripts/adaptive_review.py`; `internal/sharkdata/default_data/prompts/bug/code_review.md`.
- `shark data get research/recipes.yaml` (universal recipe v2); E42 and E42-F03 Shark decision notes.
