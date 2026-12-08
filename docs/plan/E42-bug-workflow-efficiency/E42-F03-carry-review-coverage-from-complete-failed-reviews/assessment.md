# Complexity Triage Report — Carry review coverage from complete failed reviews

- **Feature:** E42-F03 — Carry review coverage from complete failed reviews
- **Assessment date:** 2026-12-07
- **Score:** 13/27
- **Tier:** STANDARD

## Scope validation

E42-F03 is correctly scoped as a feature. Its five tasks cover distinct but dependent capabilities: admitting complete failed-review receipts under v2, evaluating whether later history affects a carried obligation, recording cross-file finding impact, freezing the review candidate and previewing fresh/carried/reopened paths, and reporting per-path admission gaps. These changes cross the runner's receipt and evidence validation, deep-review packet production, prompts, and regression tests. They require coordinated contract and safety decisions and cannot be reduced to one atomic task.

The implementation should stay within plan section B (B1-B3, B6). Preserve v1 behavior; keep obligations file-local with closed inputs; fail closed for incomplete or ambiguous evidence; reuse the existing candidate identity and admission paths. Defer scoped plan invalidation and original-inspection anchoring unless pilot evidence shows the first cut leaves too much useful coverage behind.

## Evidence reviewed

- Feature description and five task records under this feature directory.
- `docs/plan/E42-bug-workflow-efficiency/bug-workflow-plan.md`, especially sections B1-B3, B6, Verify, and Deferred.
- `internal/runner/bug_review_credit.go`: existing predecessor receipt, carried-unit and history checks.
- `internal/runner/bug_review_evidence.go` and `bug_review_decisions.go`: candidate identity, reviewed-file, finding and packet validation.
- `skills/shark-rider/skills/deep-review/SKILL.md` and its packet-writer scripts: current review evidence and carried-unit contract.

## Dimension scores

### Technical complexity (6 dimensions)

1. **File impact: 3/3** — The planned work spans the runner's credit, evidence, and candidate admission code, packet writers and prompts, snapshot preparation, and focused tests. The expected authored and test surface is 10 or more files.
2. **Pattern novelty: 2/3** — The implementation extends existing receipt, candidate-identity, and review-packet patterns, but adds a v2 rule for complete failed-review predecessors, finding-to-obligation impact, and frozen-snapshot coverage accounting. Those semantics need explicit negative-case design rather than a mechanical extension.
3. **Data model: 0/3** — No SQLite schema or persisted table change is identified. The versioned JSON evidence contract changes, but the database model does not.
4. **API surface: 2/3** — No new CLI command or HTTP endpoint is planned. The existing reviewer packet contract gains `related_files` and a versioned acceptance rule, requiring coordinated changes to producers and validators.
5. **Cross-feature dependencies: 1/3** — The plan depends on the completed rework-progress behavior from F02 so a failed review can be a predecessor. No circular dependency is identified.
6. **UI complexity: 0/3** — This is runner and review-workflow behavior; it adds no interactive UI.

**Technical total:** 8/18

### Execution complexity (3 dimensions)

7. **Task estimation: 2/3** — Five existing tasks (13 story points total) form a moderate, dependency-ordered implementation.
8. **Regression risk: 2/3** — This changes which evidence may satisfy review admission. V1 behavior remains intact, but v2 deliberately allows some later failures while still requiring all paths to be freshly reviewed or safely carried; behavior-preserving regression coverage is essential.
9. **Execution effort: 1/3** — Estimate 1-2 weeks for the bounded five-task scope, including packet contract updates, implementation, negative-case tests, the B108 replay, and repository quality gates.

**Execution total:** 5/9

**Overall total:** 13/27

## Tier assignment

**Assigned tier:** STANDARD

**Rationale:** The work is cross-cutting and changes an important admission contract, but it builds on existing evidence and snapshot mechanisms, needs no schema migration, and has five bounded tasks. Standard planning and combined review/QA provide suitable rigor without classifying the feature as a new subsystem.

## Autonomous build feasibility

- **Task count:** 5 (within the <=7 Standard-tier guideline)
- **Regression risk:** 2 (exceeds the <=1 threshold)
- **Execution effort:** 1 (within the <=1 threshold)
- **Circular dependencies:** No; task dependencies are sequential and acyclic.

**Recommendation:** Manual execution recommended. Keep the implementation limited to the stated B1-B3/B6 requirements. Validate the B108 R42→R43 replay and every named negative carry case; use those results to decide whether the deferred B4/B5 work is warranted.

## Route

Proceed to research with the Standard-tier artifacts and gates defined in `skills/quality/context/tier-matrix.md`. The feature is coherent and worth doing; success is less redundant review work without weakening review coverage.
