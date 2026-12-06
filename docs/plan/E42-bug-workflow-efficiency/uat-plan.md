# E42 UAT Plan

## Purpose and entry criteria

Validate the success criteria in [epic.md](./epic.md) against native Shark and Rider. Entry requires candidate-bound architecture implementation, complete persisted evidence, and the relevant feature-level checks. Historical B108 evidence may seed fixtures but does not substitute for exercising production paths.

## UAT scenarios

| ID | Scenario | Acceptance |
|---|---|---|
| UAT-01 | A test file grows from 498 to 508 lines | Baseline-relative check fails before full suite/review; existing fail evidence is recorded; reviewer dispatch count is zero in native Shark and Rider |
| UAT-02 | A legacy oversized file is edited without growth | Check passes; untouched or shrinking oversized files also pass |
| UAT-03 | Provider/model route is unavailable | Native dispatch blocks before claim using the same resolver/fallback as launch and identifies the missing route |
| UAT-04 | Rework blocker set shrinks, stays equal, grows, recurs, or is empty on fail | Only strict shrink with no cleared blocker recurrence continues automatically; other cases pause before launch with a clear reason |
| UAT-05 | Goal changes phase; ceiling reached; human resumes | Planning/research re-entry and default three-rework ceiling pause; reasoned resume starts a new derived window. Verify for bug and tech-debt, including release/re-claim |
| UAT-06 | Persisted result is not ingested; infrastructure fails | Replay ingests without worker launch; infrastructure retry retains the same operation digest and does not consume rework allowance |
| UAT-07 | Candidate may already be squash-merged | Tree-equivalent first-parent match is surfaced. Automatic reconciliation occurs only when PR head SHA also matches |
| UAT-08 | B108 R42→R43 split follows complete failed review | Changed/split paths and affected inputs are fresh; unaffected paths carry; the complete manifest is accounted for and QA admits |
| UAT-09 | Invalid carry evidence | Each negative case in plan §Verify is rejected with its specific reason: v1 failed receipt, incomplete/early-stopped review, touching finding, missing related_files, changed input, plan change, mutated candidate, forced transition |
| UAT-10 | Eligible short-route pilot changes owning surface or touches an excluded path | Pilot exits to default workflow before unsafe continuation; status names and plan-review gate remain intact |
| UAT-11 | Three eligible pilots compared to B114 | Record dispatch count, fresh review paths, full-suite runs, elapsed time, escaped findings; decide adoption from evidence, not prompt length alone |

## Acceptance descriptions

- Operators can identify which deterministic check or finding caused a pause and what human action resumes work.
- Reviewers can distinguish fresh, carried, and reopened paths and see a reason for each reopened obligation.
- A candidate mutation cannot change the bytes used for admission after review begins.
- Existing v1 receipts retain prior behavior; malformed and unknown versions grant no credit.
- Retry/replay preserves operation identity and prevents duplicate launch or provider spend.
- Pilot escape returns the operator to the standard workflow without losing the bug, current evidence, or decision history.

## Cross-feature integration scenarios

1. **I-01 F01→F02:** deterministic check outcome is persisted with check name and candidate identity; F02 consumes the check name as the blocker fingerprint. Verify failure pauses before review and a corrected successor clears the fingerprint.
2. **F02→F03 resume boundary:** F03 evaluates only evidence after the latest reasoned human resume; release/re-claim preserves the boundary and v2 carry eligibility.
3. **F03→QA:** frozen snapshot and complete fresh/carried/reopened accounting are the same candidate identity admitted by QA; any gap or source mutation rejects admission.
4. **Recovery→dispatch:** retry/replay completes before any new provider launch; delivery match check precedes development dispatch.

## Performance and security considerations

Measure added preflight latency and compare it with avoided full-suite/reviewer launches. Keep file scanning bounded to changed paths and use literal/NUL-safe Git path handling. Avoid logging credentials, full prompts, or unbounded provider output. Ensure pause/replay evidence is scoped to entity, operation, candidate and plan digests. Tests must include path rename/deletion, whitespace paths, malformed evidence and concurrent source mutation.

## Evidence

Feature tests and integration/UAT reports must identify exact candidate, baseline, workflow version, command, and observed dispatch count. Full repository gates and deep-review Python suites remain required by the plan. A passing component test alone does not establish live golden-path acceptance.
