# E42 Architecture: Bug workflow efficiency

## 1. Component overview

E42 extends the existing route-based workflow and gate-evidence architecture. It does not add a new workflow engine, database, provider catalog, or review framework.

| Component | Change | Remains authoritative |
|---|---|---|
| Native dispatch/preflight | Resolve provider through the launch dispatcher map; check executable and model-selector command construction before claim | Workflow config and the shared dispatcher map |
| Native gate admission | Repeat baseline-relative Go file check on successful bug development-to-review results; parent routes failures through configured fail outcome | Parent-applied gate result and evidence admission |
| Run controller | Derive rework/pause decision from persisted gate results, outcome roles, goal identity, and human-resume boundary; expose decision to `shark next` and apply-result | Persisted gate transition/history and configured outcome roles |
| Gate result/evidence | Deterministic checks use named finding fingerprints; v2 review findings add related-file scope; persist complete failed-review coverage after parent validation | Gate result schema, operation digest, parent admission |
| Review credit | Add explicit version dispatch. V1 remains pass-only/interrupted semantics. V2 admits complete parent-validated failed reviews and applies unaffected-unit checks | Existing candidate identity and Git tree-entry validation |
| Candidate review lifecycle | Freeze reviewed bytes/tree until admission; concurrent writes become a successor candidate | Existing scope digest, commit/tree identity, diff digest |
| Gate persistence | Reuse operation retry and admission replay to recover without launching duplicate workers | Existing operation digest and replay verification |
| Rider | Run deterministic pre-check before applying successful development results; honor native pause/preflight decisions before launch | `shark run --apply-result` remains the application path |
| Pilot | Isolated workflow/prompt bundle in a worktree; retain statuses and plan-review admission | Existing loader and admission behavior |

## 2. Key technical decisions

### ADR-1: Derive rework decisions from persisted evidence

Use gate results since the last reasoned human resume; do not add mutable counters. A rework-role result proceeds only when the open blocker fingerprint set strictly shrinks and no cleared fingerprint returns. Missing identity cannot prove shrinkage. Pause on unchanged/growing/recurring/empty-on-fail sets, planning/research phase re-entry from a non-planning phase, or configured consecutive-rework ceiling. This extends `bug_recurrence.go` and `controller_gate.go` without making bug-specific behavior the only policy.

### ADR-2: Preserve and version review-credit contracts

Keep v1 behavior byte-for-byte in meaning. V2 failed predecessors require a complete schema-valid packet, all expected angles, completed consolidation, non-incomplete runner mode, and parent-persisted identity binding to entity, baseline, approved plan, candidate, and operation. For v2 a unit remains valid only if no forced transition, touching non-success finding, changed path/input, or plan change invalidates it. Cross-file findings require `related_files`; unknown scope invalidates broadly. This maintains a fail-closed boundary.

### ADR-3: Freeze candidate inputs through review admission

Create/retain an immutable reviewed snapshot. Both reviewers and parent admission use that snapshot's tree, manifest, plan digest, and diff identity. Source writes during review are reported and form a successor candidate; they do not mutate the reviewed object.

### ADR-4: Reuse launch resolution and gate persistence

Provider route resolution and local readiness must use the same dispatcher map as launch, before claim; verify the CLI executable and construct the configured model selector. Do not claim account or remote deployment availability without a shared capability API. Interrupted operation retries retain the same operation digest. Persisted results replay through existing `verifyAdmissionReplay` before any new worker launch.

### ADR-5: Enforce at native and Rider boundaries

Native Shark remains the source of truth for dispatch and evidence admission. Rider independently invokes the cheap file check before full quality runs and review dispatch because host prompts can otherwise omit it. Rider must honor the native pause response. Neither boundary may accept a check result for a different baseline/candidate.

### ADR-6: Treat Git match as a surfaced candidate, not delivery proof

A matching candidate tree on main's first-parent history pauses and presents evidence. Native Go makes no GitHub call. Automatic reconciliation requires Rider to additionally verify the recorded PR head SHA matches.

### ADR-7: Keep pilot configuration isolated

Use existing workflow bundle/override loading in a disposable worktree and untracked config. Retain every status and the repair-plan → plan-review admission path. Restore configuration on success and failure; escape to default workflow when eligibility boundaries are crossed.

## 3. Data model changes

No new database table is planned. Extend versioned gate evidence:

| Evidence | Contract |
|---|---|
| Rework blocker | Stable finding fingerprint; deterministic check name when applicable; persisted gate result and outcome role |
| Resume boundary | Existing human transition plus reason defines the beginning of derived rework window |
| Review finding | V2 `related_files` gives closed cross-file scope; absence cannot silently earn carry |
| Carried unit | Explicit credit version; V1 parser/semantics preserved; V2 binds predecessor receipt, plan, candidate, and operation |
| Candidate snapshot | Immutable reviewed tree/manifest/diff identity retained through parent admission |
| Recovery | Existing operation digest/run identity identifies retry/replay; no new mutable retry counter |
| Rework ceiling | Optional workflow/step `rework_limit`, default 3 consecutive automatic reworks |

Schema/version changes must reject malformed or ambiguous values. Unknown future evidence versions do not receive credit.

## 4. Integration approach

1. F01 adds a baseline-relative checker. The development prompt runs it before the full suite; native result admission repeats it before a successful bug development-to-review transition; Rider independently runs it before applying that result. Native failures become parent-generated configured fail results through the same admission boundary. Local provider-route readiness remains a separate pre-claim check. The named file-check result enters existing gate evidence.
2. I-01 is closed: F01 proved persisted deterministic-check evidence and fresh Shark CLI readback; F02 task 001 activated the production consumer and closed the staged interaction after the shared contract test passed. F02 consumes persisted results and configured outcome roles, using F01's exact deterministic-check identity as a blocker fingerprint. The [interaction map](./E42-interaction-map.md) records the closed gate, activation owner, closure key, counterpart and review basis.
3. B120 recovery uses existing operation digest and gate replay before relaunch. F02's resume boundary bounds derived rework history and is available to F03 admission.
4. F03 consumes F02's persisted resume/history boundary, frozen candidate identity, and prior validated review packets. It emits complete fresh/carried/reopened accounting before QA admission.
5. B121 delivery check runs before development dispatch; tree match surfaces a possible match and Rider supplies PR-head evidence for automatic reconciliation.
6. CC-053 uses a local workflow bundle and records each pilot's eligibility, dispatches, review paths, suite runs, elapsed time, and escaped findings.

### Interaction I-01 contract

F01 produces a persisted deterministic-check result containing check identity, baseline, candidate/tree identity, changed paths, outcome, and bounded output. F01 acceptance verifies the producer through real admission and a fresh Shark CLI readback. F02 is the activation owner; T-E42-F02-001 extends the shared contract test through the production blocker-set reader and verifies that the exact check identity becomes a stable open-blocker fingerprint across repeated failures and clears on corrected evidence. The same test verifies that an ordinary finding keeps its own fingerprint when no deterministic-check identity is present, and no check blocker is synthesized. I-01 closed after all four assertions passed in `TestE42I01_DeterministicCheckEvidenceContract`. Shape source: this section, “Integration approach”; style: persisted gate evidence exposed through the Shark CLI. Both features use the same gate result and candidate identity; no separate caller or store is introduced.

## 5. Migration and rollout

- Existing data remains valid; no backfill grants new review credit.
- Readers preserve v1 behavior. V2 is emitted only by updated writers and accepted only by updated parent validation.
- Roll out deterministic precheck and provider preflight before full-suite/review launch; failures route through existing fail outcomes.
- Roll out rework pause visibility in `shark next` and apply-result before Rider enforces it.
- Enable v2 credit after complete negative-case tests and snapshot validation exist.
- Keep pilot bundle out of fix PRs. Adoption is not automatic; decide after three measured comparisons with B114.

## 6. Security, reliability, and performance

Fail closed on missing identities, invalid packet schemas, unknown file scopes, stale snapshots, or unresolved delivery evidence. Do not expose secrets or full prompts in findings. Git paths must be NUL-safe and candidate-bound. Checks should be deterministic and bounded; replay avoids duplicate provider spend. File-length logic must define line counting and handle deleted/renamed paths. Preserve CI and final quality gates.
