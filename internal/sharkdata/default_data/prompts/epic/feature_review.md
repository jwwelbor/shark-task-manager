Review features for epic {{.id}}: "{{.title}}".

{{template "_durable_sources" .}}

Review round rules (check existing report at {{.review_base}}{{.id}}-feature-review.md and `[feature_review]` review / `gate: feature_review` `review-finding` notes on {{.id}} first):
- **Round 1** (no prior `[feature_review]` `review` note, no `review-finding` note with `gate: feature_review`, and no prior `FAIL` report at {{.review_base}}{{.id}}-feature-review.md): if a report already records `PASS` for unmodified artifacts and no later rejection, requirement or decision note exists, advance immediately; otherwise execute the full checklist below.
- **Round 2+ Re-Review Funnel** (any prior `[feature_review]` `review` note, `review-finding` note with `gate: feature_review`, or prior `FAIL` report at {{.review_base}}{{.id}}-feature-review.md exists): do NOT auto-fail because a prior `FAIL` report exists; overwrite {{.review_base}}{{.id}}-feature-review.md after verifying closure of every prior open finding, inspecting only modified sections/files and their direct `I-##` / `X-##` / `CONTRACT-###` counterparts, and carrying forward previously verified unchanged items without inventing new blocking findings on untouched sections unless directly invalidated by rework or a hard code/schema contract contradiction.

---

FEATURE DECOMPOSITION REVIEW

This is a quality gate comparing the generated features against the epic requirements. The goal is to catch gaps, overlaps, or misalignments BEFORE task generation begins.

SCOPE: decomposition produces thin, one-paragraph feature descriptions by design (full PRD, architecture, and test planning happen later in the feature workflow). Judge completeness ONLY on requirements coverage, overlap, ordering, and interaction-map/cross-epic closure below. Do NOT flag a feature's file for unfilled PRD/architecture/test-plan template placeholders, missing acceptance criteria, or any other feature-level template section — those are expected to be empty at this stage and are filled in later. A FAIL verdict must cite one of the checklist items below, never a template-placeholder gap.

READ:
(1) Epic PRD at {{.file_path}} for goals, scope, requirements, and success criteria
(2) All feature files: {{template "list_json" .}}, then read each feature's file_path
(3) Architecture doc (if exists) in the epic directory for component boundaries
(4) Research report (if exists) in the epic directory for implementation context
(5) {{.id}}-interaction-map.md if present
(6) {{.id}}-cross-epic-map.md and docs/product/cross-epic-integration-map.md if present

VERIFY:

## Requirements Coverage
- [ ] Every epic requirement is addressed by at least one feature
- [ ] No epic requirements are missing or only partially covered
- [ ] Success criteria from the epic PRD map to specific features

## Feature Quality
- [ ] Each feature represents a cohesive, independently deliverable capability
- [ ] Feature descriptions are specific enough for assessment and specification
- [ ] No overlapping scope between features (clear boundaries)
- [ ] Feature titles accurately reflect their content
- [ ] Each feature names a real trigger, observable result, production path,
      complete UAT scenario, current prerequisites, and outputs for later
      consumers
- [ ] No feature acceptance depends on a later feature unless it was reassigned
      to the named activation owner with a complete staged declaration; otherwise
      the boundary is redesigned
- [ ] A feature that adds or widens a state value read by an already-completed
      feature's consumer follows
      `skills/quality/workflows/state-space-coverage.md`'s "Shipped consumer
      re-verification" section

## Ordering & Dependencies
- [ ] Execution order reflects actual dependencies
- [ ] No circular dependency chains
- [ ] Foundation features (shared infrastructure, data models) come first
- [ ] Features can be worked on in the specified order

## Scope Alignment
- [ ] Features stay within epic scope (no scope creep)
- [ ] No unnecessary features that don't map to epic requirements
- [ ] Feature granularity is appropriate (not too large, not too small)

### Interaction-map closure (multi-feature epics only)

For multi-feature epics, read {{.id}}-interaction-map.md and verify:

- Every I-## row has a producer feature that exists
- Every I-## row has at least one consumer feature that exists
- The producer feature's description or spec names the I-## under "Produces"
- Each consumer feature's description or spec names the I-## under "Consumes"
- Producer and consumer cite the SAME shape source
- `live` is the default gate mode. Every `contract-only` row names counterpart
  identities, a current status read live from Shark, shared-contract evidence, activation owner, closure
  key, and review basis; incomplete or late declarations are FAIL.
- The readiness evidence remains complete and separate: assessor verdict, owner
  decision, open conditions, gate mode, activation owner, closure key,
  counterpart status, review basis, and demonstrability disposition.
- No orphans: an I-## with no producer, no consumer, or mismatched shape source
  is FAIL

### Cross-epic integration closure

If {{.id}}-cross-epic-map.md or docs/product/cross-epic-integration-map.md
contains X-## rows relevant to this epic, verify:

- Every relevant X-## row has producer epic and consumer epic(s) named
- Producer and consumer feature ownership is named before this review passes
  (except consumer features of an undecomposed `draft` future epic with `0`
  features, which may be deferred as allowed below)
- Each referenced producer or consumer feature exists in the feature list
  (except deferred consumer features targeting an undecomposed `draft` future
  epic with `0` features)
- Contract / shape source matches between the per-epic map, the global product
  map, and any feature description that names the X-##
- UX / CX handoff notes are populated or marked not applicable with a reason
- Test coverage pointer exists or is explicitly deferred in
  docs/product/progress.md with a decision-log entry
- No orphans: an X-## with missing producer feature, missing consumer feature
  (outside the undecomposed `draft` future-epic deferral below), mismatched
  shape source, or missing coverage disposition is FAIL

## Severity & Anti-Bureaucracy Guardrails

- Reserve `FAIL` (`recommended_outcome: fail`) for blocking defects: missing/uncovered requirements, overlapping scope, dependency cycles/unstated reverse prerequisites, genuine code/DTO/schema/shared-name contract contradictions, missing `I-##` / `X-##` / `CONTRACT-###` wiring, late or incomplete `contract-only` staged `I-##` declarations or readiness evidence, or missing shipped-consumer/test obligations.
- `X-##` rows targeting an undecomposed `draft` future epic (`0` features) may use `consumer: deferred to <epic-key> decomposition` plus a `docs/product/progress.md` decision-log entry.
- Canonical `#anchor` pointers live in the maps; do not fail thin 1-paragraph feature decomposition stubs for omitting duplicate `#anchor` suffixes.
- Pure markdown link formatting, duplicate heading-anchor citations, or provenance-wording nits without contract contradiction are non-blocking (`low`/`medium`) and must never trigger `recommended_outcome: fail`. On `recommended_outcome: pass`, record such non-blocking observations in the report body only — never emit them with `disposition: open` or `severity_conflict` in `gate_result.findings[]` (a `success` role rejects any open or conflicting finding).

{{template "_review_output_policy" .}}

PRODUCE feature review report at {{.review_base}}{{.id}}-feature-review.md:
- If zero findings: compact PASS artifact only
  - Verdict: PASS
  - Scope reviewed: epic PRD, feature count, and which supporting docs/maps were checked
  - Checklist section totals: Requirements Coverage, Feature Quality, Ordering & Dependencies, Scope Alignment
  - Interaction-map rows reviewed count and cross-epic rows reviewed count (if applicable)
  - Duration if known
  - `0 defects found`
- If any blocking defect or non-blocking observation exists: full detailed report
  - Verdict: PASS (when only non-blocking `low`/`medium` observations exist) or FAIL (when any blocking finding exists)
  - Requirements coverage matrix (epic requirement -> feature mapping)
  - Interaction-map closure table (multi-feature epics): one row per I-## with producer, consumer(s), shape source, and closure status
  - Cross-epic integration closure table: one row per relevant X-## with producer epic/feature, consumer epic(s)/feature(s), shape source, coverage pointer or deferral, and closure status
  - Gaps identified
  - Overlaps identified
  - Ordering issues
  - Recommendations

Print interaction-map closure table and cross-epic integration closure table in the detailed report before the final verdict.

DECISION:
- ALL PASS -> recommended_outcome: pass
- ANY FAIL -> recommended_outcome: fail; a fail on this step kicks back individual features (`entity_key` = the feature key; `target_status` is optional and derived server-side from the feature's workflow rework route), naming the specific gaps or issues to fix in each kickback's `reason`
- Do NOT run Shark status commands yourself; the parent loop will apply the outcome and route the epic.

{{template "_gate_result_directive" .}}
