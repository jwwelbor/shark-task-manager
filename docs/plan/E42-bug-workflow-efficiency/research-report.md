---
research_schema: 2
rigor: complex
categories:
  - workflow_operations
  - backend
  - documentation
related_work: true
---

# E42 Research Report: Bug workflow efficiency

## Scope

Assess the existing Shark workflow, gate evidence, review-credit, replay, and Rider prompt mechanisms relevant to E42. Determine whether the planned improvements extend existing capabilities, identify dependencies and compatibility boundaries, and inform F01–F03 implementation. Primary evidence: [epic](epic.md), [plan](bug-workflow-plan.md), and [closeout research](bug-workflow-research-report.md). Related standalone items and sibling features are inventoried in [Shark E42 state](../../../../.shark/) and their feature specifications.

## Research checklist

- [x] `scope_vocabulary` — Evidence: epic.md; bug-workflow-plan.md
- [x] `affected_implementation_or_contract` — Evidence: internal/runner/bug_review_credit.go; internal/runner/controller_gate.go; internal/gatepersist/coordinator.go; internal/config/workflow/yaml_loader.go; internal/sharkdata/default_data/prompts/bug/development.md; skills/shark-rider/verbs/run.md
- [x] `related_work` — Evidence: E42-F01-deterministic-checks-before-review/feature.md; E42-F02-stop-rework-that-makes-no-progress/feature.md; E42-F03-carry-review-coverage-from-complete-failed-reviews/feature.md; bug-workflow-plan.md
- [x] `pattern_contract` — Evidence: internal/runner/bug_review_credit.go; internal/runner/bug_review_evidence.go; internal/config/workflow/validator.go; internal/gateresult/gateresult.go
- [x] `dependency_impact` — Evidence: internal/runner/bug_approval.go; internal/gatepersist/coordinator.go; internal/config/workflow/yaml_loader.go; skills/shark-rider/verbs/run.md
- [x] `cross_boundary_risks` — Evidence: internal/runner/controller_gate.go; internal/runner/bug_review_credit.go; internal/gatepersist/coordinator.go; skills/shark-rider/verbs/run.md
- [x] `alternatives` — Evidence: bug-workflow-plan.md; internal/runner/bug_review_credit.go; internal/runner/bug_recurrence.go

## Capability map

| Capability | Decision | Brownfield evidence and conclusion |
|---|---|---|
| Workflow dispatch and configured outcomes | EXTEND | `internal/config/workflow/` loads per-entity workflows; `internal/config/workflow/validator.go` validates bug evidence routes. Keep the established workflow/outcome contract and add the preflight/rework decision at shared dispatch boundaries. |
| Rework and recurrence | EXTEND | `internal/runner/controller_gate.go` has `stopsRun`, which currently stops a bug on same-status results; `internal/runner/bug_recurrence.go` already extracts finding recurrence. Derive broader pause decisions from persisted gate evidence rather than adding parallel mutable counters. |
| Review credit | EXTEND | `internal/runner/bug_review_credit.go` implements contract v1, requires a parent-applied pass receipt, and rejects interrupted intervals; `internal/runner/bug_review_evidence.go` binds evidence to candidate identity. Add versioned semantics while preserving v1. |
| Gate replay | REUSE | `internal/gatepersist/coordinator.go` implements persisted operation/admission replay checks. Route interrupted-result recovery through this contract before launching another worker. |
| Rider bug workflow | EXTEND | `skills/shark-rider/verbs/run.md` drives native `shark run --apply-result`; bug development instructions live in `internal/sharkdata/default_data/prompts/bug/development.md`. Add explicit deterministic pre-check behavior at both host and native boundaries. |
| Pilot workflow configuration | REUSE | `internal/config/workflow/yaml_loader.go` supports configured workflow bundles/overrides. Use an isolated bundle and worktree; do not create another workflow loader. |

## Findings

1. **Existing functionality is substantial and should be extended.** Gate findings already include `class_key`, `fingerprint`, and disposition; recurrence extraction is implemented. Review evidence already binds reports to candidate identity, and gate persistence supports validated replay.
2. **The plan’s gaps are concrete.** Review-credit v1 is pass-only and interruption-sensitive (`bug_review_credit.go`); same-status stopping is bug-specific (`controller_gate.go`); no baseline-relative 500-line precheck is present in the current contract; workflow route readiness is handled at dispatch but the plan requires a pre-claim local executable and selector check through the same resolver.
3. **The changes cross host and runtime boundaries.** Native Shark controls claim, provider/model resolution, evidence admission, and status application; Rider controls host-side launch and prompt steps. Enforcing only one side can leave a dispatch path that bypasses the check.
4. **Compatibility and integrity dominate optimization.** A failed review can carry credit only after parent validation of complete schema-bound evidence. Version 1 must remain unchanged. For v2, missing cross-file scope or blocker identity must fail closed. Frozen review bytes and admission-time recomputation prevent concurrent writes from changing what was reviewed.
5. **Delivery evidence is not equivalent to ancestry.** Squash merges do not preserve candidate ancestry. A tree match is only a surfaced candidate match; automatic reconciliation also needs the matching PR head identity.
6. **Pilot evidence must measure quality as well as effort.** Compare three eligible localized cases against B114 using dispatch count, fresh paths, full-suite runs, elapsed time, and escaped findings. Prompt comparisons require the same workflow and harness versions; prompt length alone cannot establish improvement.

## Decisions

- Classify the work as extending existing workflow, gate persistence, review-credit, and Rider capabilities; no new runtime subsystem is indicated.
- Preserve v1 review-credit behavior and introduce any relaxed failed-review carry under an explicit v2 contract.
- Keep rework state derived from persisted gate results and human-resume boundaries; do not add a separately mutable counter as the source of truth.
- Use the same provider-to-dispatcher mapping as launch before claim, and check local executable/selector readiness. The repository has no shared account or remote deployment availability API, so the preflight must not claim those checks. Rider separately enforces its pre-review command because native-only enforcement cannot guarantee prompt compliance.
- Keep the short route as an isolated pilot with all status names and the current plan-review admission gate. Treat adoption as a measured decision after three pilots.
- Prefer extending existing replay and outcome-role mechanisms over adding independent retry, recurrence, or workflow-loader frameworks.
- The owner’s intake decision and consulted Tech Director/Architect recommendations are recorded in Shark note 7459; this report provides the durable implementation evidence.

## Sources

- `docs/plan/E42-bug-workflow-efficiency/epic.md`
- `docs/plan/E42-bug-workflow-efficiency/bug-workflow-plan.md`
- `docs/plan/E42-bug-workflow-efficiency/bug-workflow-research-report.md`
- `docs/plan/E42-bug-workflow-efficiency/E42-F01-deterministic-checks-before-review/feature.md`
- `docs/plan/E42-bug-workflow-efficiency/E42-F02-stop-rework-that-makes-no-progress/feature.md`
- `docs/plan/E42-bug-workflow-efficiency/E42-F03-carry-review-coverage-from-complete-failed-reviews/feature.md`
- `internal/runner/bug_review_credit.go`, `internal/runner/bug_review_evidence.go`, `internal/runner/bug_recurrence.go`, `internal/runner/controller_gate.go`
- `internal/gateresult/gateresult.go`, `internal/gatepersist/coordinator.go`, `internal/runner/bug_approval.go`
- `internal/config/workflow/yaml_loader.go`, `internal/config/workflow/validator.go`
- `internal/sharkdata/default_data/prompts/bug/development.md`, `skills/shark-rider/verbs/run.md`
- `shark data get research/recipes.yaml` (universal research recipe v2)
