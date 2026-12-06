---
research_schema: 2
rigor: standard
categories:
  - workflow_operations
  - backend
  - documentation
related_work: true
---

# E42-F01 Research Report: Deterministic checks before review

## Scope

Research the F01 baseline-relative file-length check and native local provider-route readiness preflight. Clarify existing contracts and integration points for F01 tasks. Parent research is in [E42 research report](../research-report.md); feature requirements and design are in [feature spec](feature.md), [epic plan §A](../bug-workflow-plan.md), and [epic architecture](../architecture.md).

## Research checklist

- [x] `scope_vocabulary` — Evidence: feature.md; ../bug-workflow-plan.md
- [x] `affected_implementation_or_contract` — Evidence: ../../../../internal/sharkdata/default_data/skills/quality/context/craft-rubric.md; ../../../../internal/config/workflow/; ../../../../internal/cli/commands/
- [x] `related_work` — Evidence: ../research-report.md; ../E42-interaction-map.md; ../E42-F02-stop-rework-that-makes-no-progress/feature.md; ../E42-F03-carry-review-coverage-from-complete-failed-reviews/feature.md
- [x] `pattern_contract` — Evidence: ../architecture.md §2 ADR-4/ADR-5; ../uat-plan.md UAT-01–03; ../../../../internal/config/workflow/orchestrator_action.go

## Capability map

| Capability | Decision | Evidence and boundary |
|---|---|---|
| Quality limit definition | REUSE | `internal/sharkdata/default_data/skills/quality/context/craft-rubric.md` defines a 500-line file limit. F01 consumes this source; it does not establish a competing limit. |
| Baseline-relative diff/path inspection | EXTEND | Existing Git helpers and review scope code provide baseline and changed-path patterns; F01 adds a deterministic line-count check over changed paths. The epic plan requires deleted paths ignored and legacy overages tolerated when untouched or shrinking. |
| Workflow provider/model configuration | REUSE | Workflow action configuration already stores provider/model values. F01 must resolve through the same native dispatcher map as launch, check the selected local executable and selector construction, and avoid a duplicate provider catalog. |
| Dispatch and review lifecycle | EXTEND | Existing native dispatch and Rider `shark run --apply-result` paths remain authoritative. Add preflight before claim/launch and the file check before full suite/reviewer dispatch. |
| F02 rework decision | EXTEND / interaction I-01 | F01 emits persisted check identity and candidate-bound outcome; F02 consumes the deterministic check name as a blocker fingerprint. See the parent interaction map and UAT integration case. |

## Findings

1. The existing quality craft rubric sets a 500-line file limit but does not enforce it with a baseline-aware tool. The epic plan explicitly excludes `make lint`, because many legacy Go files already exceed the limit.
2. The check must compare baseline and candidate line counts for changed paths, including tests. It must distinguish new over-limit growth from unchanged legacy debt; deleted, renamed, whitespace-containing, and no-final-newline files need defined handling and regression coverage.
3. Only Git-detected renames meeting the explicit 1% similarity threshold inherit an existing over-limit baseline. Below-threshold or ambiguous additions remain new files, so unrelated content cannot inherit a deleted file's legacy allowance.
4. Provider/model fields are configured on workflow actions. The native CLI has no shared remote availability API. Preflight must reuse the provider-to-dispatcher map and verify local executable/selector readiness before claim; account or deployment availability remains unverified.
5. F01 spans a Make target, native Shark dispatch and Rider launch/review behavior. A prompt-only instruction is insufficient because host and native entry paths both need enforcement.
6. F01 produces I-01 evidence used by F02. Persist check identity, baseline, candidate/tree identity, changed paths, outcome, and bounded output so F02 can derive progress from the same gate evidence.

## Decisions

- Extend existing quality, Git-diff, workflow-action, dispatch, and Rider patterns; introduce no separate provider registry or workflow loader.
- Make the line-count command baseline-explicit and changed-path-relative; do not wire it into baseline-free `make lint`.
- Run file precheck before full suite and code review in both native and Rider paths; route failure through existing gate evidence and dispatch no reviewer.
- Resolve through launch's dispatcher map and check local executable/model-selector readiness before claim; do not claim remote account or deployment availability.
- Emit candidate-bound deterministic gate evidence for I-01; F02 owns the derived progress/pause decision.
- F01 is STANDARD rigor; its three tasks, cross-surface regression risk, and manual-execution recommendation are recorded in the feature triage report and Shark note 7460.

## Sources

- `docs/plan/E42-bug-workflow-efficiency/E42-F01-deterministic-checks-before-review/feature.md`
- `docs/plan/E42-bug-workflow-efficiency/E42-F01-deterministic-checks-before-review/tasks/T-E42-F01-001.md`
- `docs/plan/E42-bug-workflow-efficiency/E42-F01-deterministic-checks-before-review/tasks/T-E42-F01-002.md`
- `docs/plan/E42-bug-workflow-efficiency/E42-F01-deterministic-checks-before-review/tasks/T-E42-F01-003.md`
- `docs/plan/E42-bug-workflow-efficiency/research-report.md`, `architecture.md`, `uat-plan.md`, `E42-interaction-map.md`
- `internal/sharkdata/default_data/skills/quality/context/craft-rubric.md`
- `internal/config/workflow/`, `internal/cli/commands/`, `internal/runner/`, `skills/shark-rider/verbs/run.md`
- `shark data get research/recipes.yaml`
