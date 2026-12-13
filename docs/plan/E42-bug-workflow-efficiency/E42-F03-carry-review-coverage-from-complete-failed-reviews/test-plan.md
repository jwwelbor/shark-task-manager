# E42-F03 test plan

**Date:** 2026-12-07. **Status:** Approved after addressing the red-team findings. **Sources:** [feature](feature.md), [specification](spec.md), [research](research-report.md), [epic UAT](../uat-plan.md), [plan §Verify](../bug-workflow-plan.md#verify). Tests below are planned, not results.

## Scope and traceability

FR-3 maps to REQ-F-001 through 005 and AC-001 through 006 in the specification. Tasks 001–006 implement those requirements (with 006 adding `review_finding_ids` scope linkage per the 2026-12-12 amendment); AC-006 exercises all five requirements in one offline fixture-backed critical-path replay. Task records are thin descriptions and need the caller-path and observability requirements below when elaborated. The feature description says split files are fresh; the specification also includes affected inputs, as required by plan §B. No uncovered requirement or unresolved drift was found. No measured production savings or roadmap advancement is claimed.

The product gate cannot be identified: `docs/product/D01-vision-statement.md`, `docs/product/D02-success-criteria.md`, `docs/plan/product-delivery-roadmap.md`, and `docs/plan/product-critical-path.md` are missing. Proceed on the documented review waste and Tech Director's E42 decision; the replay is regression evidence, not live golden-path advancement.

## Techniques and ISO 25010 coverage

| AC | Technique and cases | Functional | Performance | Compatibility | Usability | Reliability | Security | Maintainability | Portability |
|---|---|---|---|---|---|---|---|---|---|
| 001 | Decision table, equivalence partitions: TC-001 | TC-001 | N/A: no latency bound | TC-001 v1/v2/v3 | N/A: receipt internal | TC-001 retry | TC-001 forged identity | lint and TC-001 | TC-007 path forms |
| 002 | State transitions and decision table: TC-002, TC-005 | TC-002 | TC-007 indexed reads | TC-002 F02 | TC-002 reasons | TC-002 resume/replay | TC-002 force/plan | lint and TC-005 | TC-007 |
| 003 | Contract surface and state transitions: TC-003 | TC-003 | N/A: no latency bound | TC-003 v2/v3 | N/A: packet internal | TC-003 clearance | TC-003 unknown scope | lint and TC-003 | TC-007 |
| 004 | Attack-class and contract surface: TC-004 | TC-004 | TC-007 no provider | TC-004 host/native | TC-004 preview | TC-004 drift | TC-004 swapped evidence | lint and TC-004 | TC-007 |
| 005 | State transitions and decision table: TC-005 | TC-005 | TC-007 bounded reads | TC-005 QA | TC-005 gaps | TC-005 replay | TC-005 invalid credit | lint and TC-005 | TC-007 |
| 006 | Offline critical-path replay: TC-006 | TC-006 | TC-006 counts | TC-006 QA | TC-006 preview | TC-006 applied receipt | TC-006 identity | full gates | TC-007 |

N/A means no separate feature requirement for that characteristic; portability is exercised on supported CI platforms and through literal Git path handling. Performance is an operation-count and provider-dispatch assertion, not an invented latency threshold. Maintainability is checked by repository lint and the focused tests. No characteristic is deferred.

## Observability contract

The existing review output and bounded evidence are the operator-facing record; no new metric, trace, or alert threshold is required. These fields are mandatory task implementation requirements and must be asserted in tests.

| Behavior | Runtime evidence and assertion |
|---|---|
| Complete failed receipt or normal failure | TC-001 reads applied run/operation/candidate binding and receipt presence or absence; failure remains a failure. |
| Unit affected, resume, finding lifecycle | TC-002/003 read per-path/angle reopen reason and history cutoff from preview or gap report; no secrets/full prompts are emitted. |
| Snapshot, source drift and preview | TC-004 checks candidate/scope digest, manifest/fresh/carried counts, reasons, source drift and reviewer subset in preview/report. |
| Admission and replay | TC-005/006 read each path/angle gap or verified disposition, QA candidate and counts; TC-007 checks no duplicate receipt or launch after retry. |

## Caller-path contracts and acceptance cases

Use isolated scratch projects with real Git and CLI subprocesses for production contract tests under `tests/contracts`, following `tests/contracts/e42_f02_resume_test.go`, `e42_f02_retry_contract_test.go`, and existing review-credit tests. Unit/CLI tests follow `.claude/rules/testing/architecture.md`: mock repository dependencies and use no shared project database. Test doubles may intercept only external provider execution (assert zero in preview) and injected I/O failure at the persistence/filesystem boundary; do not mock the parent coordinator, admission, receipt/history readers, Git tree lookup, snapshot identity, or QA replay. Clean scratch resources after each test.

### Dependency-aware test ownership

Run focused component tests with their implementation task. Run each full caller-path acceptance only after every task providing that caller or dependency is complete. The earliest eligible owner is:

| Test case | Focused component work | Full acceptance owner | Required tasks |
| --- | --- | --- | --- |
| TC-001 | T001 credit receipt; T003 packet validation | T003 | T001, T003 |
| TC-002 | T002 interval/history; T004 preview | T005 | T001–T005 |
| TC-003 | T003 packet and finding scope; T002 interval/history; T006 `review_finding_ids` | T004, T006 | T001–T006 |
| TC-004 | T004 capture, preview, and source drift | T005 | T001–T005 |
| TC-005 | T005 | T005 | T001–T005 |
| TC-006 | Each task's component coverage (and T006 `review_finding_ids`) | T005, T006 | T001–T006 |
| TC-007 | Each task's changed persistence/path behavior | T005 | T001–T005 |

Task review must verify that a full test's owner is not earlier than any task dependency needed by its production path. T001 and T002 must not claim completion of the full TC-001/TC-002 gate or QA path; those checks run at the owners above. Apply the same check to TC-003 (its complete history/clearance path follows T002) and TC-004 (its QA source-match path follows T005).

### TC-001 — Parent-applied complete failed review (AC-001, REQ-F-001)

Technique decision table; ISO functional, compatibility, reliability, security. **Entry:** `shark run B001 --apply-result <result.json> --run-id <run-id> --session <session>` through real CLI coordinator and `NewBugGateAdmissionForWorkflow(notes, history, workflow, items)`; observe the bound operation and persisted run artifacts. **Seam:** injected persistence failure or provider process only; forbidden: mocked coordinator, validation, or fabricated applied transition. **Counterfactual:** accepting worker-declared completeness or mismatched artifacts grants unearned credit.

T001 tests credit-v2 receipt admission and binding with the packet shape available at that point; it does not claim AC-001 complete. After T003 implements packet v3, run this full caller-path acceptance: create six matching packet-v3 angles with complete consolidation and one blocker; apply failed result and assert exactly one parent-recorded receipt bound to B001, plan, candidate commit/tree/diff, run and operation. Apply same operation again and assert no duplicate. Independently omit one angle, stop early, use one-angle fallback, use historical failed result without parent coverage, swap run/digest/entity/candidate/plan, remove or corrupt an artifact, provide uncommitted receipt, and attempt credit-v1 from failed review: each routes failure normally and grants no carry. A valid v1 pass still qualifies under its prior rules. Empty or unknown contract version grants no credit.

### TC-002 — Unaffected interval, resume, and QA cutoff (AC-002, REQ-F-002)

Technique state transition and decision table; ISO functional, compatibility, reliability, security. **Entry:** T002 covers the interval/history eligibility calculation and reasoned resume boundary. After T004 and T005 provide the preview and QA paths, T005 runs this full acceptance through native `shark run` dispatch preparation, shared preview, `shark run B001 --apply-result <result.json> --run-id <run-id> --session <session>`, and QA admission (host-dispatched Rider review runs full-fresh without carry until B123, per the 2026-12-11 spec amendment). **Seam:** external provider; forbidden: mock history, predecessor, resume marker, Git comparisons, or QA replay. **Counterfactual:** blanket interruption voids unaffected units or an affected unit survives a history event.

Start with unit `a.go`, input `lib.go`, and separate `b.go` finding. Assert `a.go` remains eligible after a scoped failure on `b.go`; a finding on `a.go` or `lib.go`, changed path/input, forced transition, invalid predecessor, approved plan change and change followed by reversion each reopen it with the matching reason. A reasoned `shark status resume B001 --reason "review goal clarified"` followed by `shark release B001 --session <session>` and `shark claim B001 --by qa --session <new-session>` preserves the marker and excludes predecessors before it; reasonless resume does not manufacture a boundary. Add later history after accepted review and assert QA uses its recorded cutoff, while initial admission uses current relevant history. Run F02's existing `TestTC005HumanResumeResetsOnlyWithReason`.

### TC-003 — Finding scope and clearance (AC-003, REQ-F-003)

Technique contract surface and state transition; ISO functional, compatibility, reliability, security. **Entry:** T003 tests packet-v3 production and scope validation using the normal six-angle inputs. After T002 supplies interval history, T004 owns the full parent validation and finding-clearance check through `shark run B001 --apply-result <result.json> --run-id <run-id> --session <session>`. T005 owns QA replay. **Seam:** stub reviewer process only; forbidden: mock packet/schema validation, finding consolidation, or parent admission. **Counterfactual:** one writer or reader omits cross-file impact and carries an implicated unit.

For both producers and parent, accept v3 `related_files: []` for a known `a.go` finding; `related_files: ["lib.go"]` reopens a unit on `lib.go` including when it is an input. Missing, null, wrong type, malformed path, conflicting duplicates or unknown scope grants no unsafe carry; v2 retains historical interpretation and cannot pretend to be v3. Under the 2026-12-12 `review_finding_ids` amendment (T006), when `GateResult.findings` is non-empty on a complete packet-v3 bug `code_review`, valid unique `review_finding_ids` referencing existing non-refuted packet-v3 `finding_id` values preserve unaffected units; absent/empty, duplicate, unknown, or refuted `review_finding_ids` reopen all units fail-closed. Persist a finding with identifiable primary file/rule: unrelated failure, carried-only review, and partial inspection leave it unresolved. A later complete review freshly inspecting the primary file with no same rule clears it; same rule still present does not.

### TC-004 — Frozen candidate and source drift (AC-004, REQ-F-004)

Technique attack-class and contract surface enumeration; ISO functional, compatibility, reliability, security. **Entry:** T004 tests `prepare_candidate.py`, snapshot identity, and shared-preview behavior. After T005 provides QA source matching, T005 runs the full dispatch/report/apply/QA acceptance through native `shark run` dispatch preparation (host-dispatched Rider review runs full-fresh without carry until B123, per the 2026-12-11 amendment). **Seam:** reviewer process may be simulated after it reads captured input; forbidden: mocking candidate capture, digest verification, Git index, or source/snapshot comparison. **Counterfactual:** source drift changes reviewed bytes or a swapped snapshot is accepted.

Capture staged and unstaged source with index fingerprint, then change source after capture. Assert preview includes full manifest, fresh/carried/reopened counts and reasons and assigned reviewer subset, snapshot bytes remain original, reviewer completes against snapshot, parent reports source drift, and original source index stays byte-identical. QA refuses changed source on that receipt; successor capture is required. Separately mutate snapshot bytes, substitute another scope, replace digest, or remove captured artifact: report/admission rejects each and never records successful matching evidence. Test source rename, deletion and whitespace path in TC-007.

### TC-005 — Manifest accounting lifecycle (AC-005, REQ-F-005)

Technique state-transition / decision-table, per `shark skill get quality workflows/state-space-coverage.md`; ISO functional, compatibility, usability, reliability, security. **Entry:** preview then actual `shark run B001 --apply-result <result.json> --run-id <run-id> --session <session>` and QA apply-result. **Seam:** external reviewer process; forbidden: fabricated successful accounting, mocked admission, or mocked QA replay. **Counterfactual:** a missing angle/path or invalid credit is silently counted as reviewed.

Known limit (TD-261, deferred by owner 2026-12-11): an unreadable `carried_units` entry yields one generic error without path or angle gaps, so the report-all-gaps expectation below does not cover that case.

For every path and each of six angles, cover the closed states: `fresh_required -> fresh_verified` with matching direct evidence and `fresh_required -> gap` when absent; `carry_eligible -> carried_verified` after revalidation, `carry_eligible -> fresh_verified` after direct review, and `carry_eligible -> gap` after missing/conflicting proof. Assert `fresh_required -> carried_verified` using stale receipt is rejected; carry cannot skip parent revalidation or be both fresh and carried; terminal `fresh_verified`, `carried_verified`, and `gap` cannot transition within one admission or transfer to another scope. On corruption reject, preserve other verified evidence and require a new validation attempt; recapture after identity change; require fresh inspection after later reopen. Assert adding a new declared lifecycle value without a consumer fails a state-enumeration regression. Remove one direct inspection and substitute invalid carry for another path: report *all* path/angle/reason gaps and reject; valid fresh plus valid carry exactly partitions manifest per angle, with reopened counted once within fresh. The same frozen identity and coverage then admit at QA.

### TC-006 — Offline critical-path replay (AC-006, REQ-F-001–005)

Technique end-to-end decision table; ISO functional, performance, compatibility, reliability, security, usability. **Entry:** existing production review capture and dispatch preparation invoking the shared preview, `shark run B001 --apply-result <failed-result> --run-id <run-id> --session <session>`, successor preparation and review apply-result, then QA apply-result. **Seam:** six deterministic reviewer processes at the external execution boundary; forbidden: bypassing parent application, receipt persistence, Git identity, production preview, admission or QA. **Counterfactual:** the system performs a complete re-review, carries a split file, or QA accepts a different candidate.

In one offline isolated canonical historical-size fixture, seed an R42-style complete failed review freshly inspecting every path in all six angles and emitting realistic non-empty `GateResult.findings` linked via `review_finding_ids` to the packet-v3 decisions, and apply it through the real coordinator. Replay the R43-style split through dispatch preparation, code-review result application and QA admission. Assert exactly 408 unaffected paths carry in the canonical fixture (and verify an unlinked `GateResult` finding drops carried count to 0), the exact fresh set includes the original, every companion and affected path or input, no split path carries, and QA replays the same frozen candidate. Other fixtures derive expected counts from their manifests. Record exact manifest size, fresh/carried sets, identity, workflow and commands. Historical evidence informs fixture layout; second-hand R42 carry is not treated as fresh inspection. AC-001–005 cover the focused negative cases; unrelated plan §Verify items are not implicit F03 gates.

### TC-007 — Bounded work, retry, path forms (REQ-NF-001–003; supporting AC-001–005)

Technique equivalence/attack-class enumeration; ISO functional, performance, portability, reliability, security. **Entry:** same capture, existing dispatch preparation/shared preview, apply-result and QA paths as TC-006; execute the existing F02 `TestTC007InfrastructureRetryDoesNotAdvanceReworkWindow` through its real result application. **Seam:** provider executable count and injected I/O failure; forbidden: replacing the shared eligibility calculation or Git reader. **Counterfactual:** preview launches a provider, doubles a receipt after retry, or normalizes distinct Git paths into one.

Assert preview makes zero provider calls; instrument Git reads and history indexing to show one indexed comparison shared across six angles (no per-angle full-history scan). Same operation after injected write failure retains its identity, does not advance rework history or create duplicate receipts, and can be replayed. Exercise whitespace, non-UTF-8 bytes where platform supports them, rename, deletion, mode-only change, empty manifest, malformed/unknown versions, evidence outside authorized root, and digest mismatch; assert correct literal path identity or explicit safe rejection. Run OS matrix for supported path representations and document platform limitations.

## Integration, dependencies, and infrastructure

UAT-08/09 are covered by TC-006/007; F02→F03 resume is TC-002 and F03→QA is TC-004–006. I-01 belongs exclusively to F01→F02; F03 has no I-## row. No X-## row names F03 in either cross-epic map. No staged contract is invented. Regression F02 AC-005 and AC-007 uses the existing tests named in TC-002/007.

Dependency discovery: interaction maps exclude I-01 and all X rows; production callers include native/host capture, both packet writers, `run_apply_result.go` coordinator and `verifyBugPriorGate` → `replayReviewForQA`; persistence includes `findPredecessorReceipt`, `readBugApprovalResult`, `verifyBugApprovalIdentity`, `decodeBugApprovalResult`, and the F02 marker reader; early-return/replay includes `newBugGateAdmission`, `admitBeforeWrites`, and `verifyAdmissionReplay`; shipped consumer obligations are F02 AC-005/007, whose caller paths and regression pointers are in spec.md. Reuse `internal/runner/bug_review_credit_test.go`, `bug_candidate_test.go`, `scripts/test_review_workflow.py`, `scripts/test_adaptive_review.py`, `scripts/test_get_diff.py` and contract-test scratch helpers. Add only shared fixture builders for six parent-applied angles and the 408-path tree, never a bypass of production admission. Apply `make fmt && make lint && make test` and the deep-review Python suites as required project gates; collect exact command, candidate and results.

## Additional enumerated contracts and partitions

For every apply-result invocation above, create an isolated scratch bug, use `shark next B001 --json` to establish the actual routed stage, then `shark claim B001 --by qa --session <session>` and bind the persisted stage run ID, result and operation. Supply `--session <session>` on both code review and QA apply. Release with the same session; re-claim before another session. Assert apply reaches the coordinator, not merely an authorization error.

Per the 2026-12-11 amendment, host-dispatched Rider review runs full-fresh without carry until B123. The host-route shared preview and the both-paths subset assertion in the next paragraph are deferred to B123; host capture and report writing still apply.

For host capture run `python3 <skill-dir>/scripts/prepare_candidate.py --project-root <source-root> --destination <new-absolute-snapshot> --metadata-file <new-absolute-snapshot.json> <explicit-candidate-path>...`; from snapshot run `REVIEW_BASE=<approved-baseline> REVIEW_SOURCE_METADATA=<snapshot.json> REVIEW_PREDECESSOR_COMMIT=<preceding-commit> bash <skill-dir>/scripts/get_diff.sh > <scope.json>`. Feed that exact scope, snapshot/root metadata and source root through existing host dispatch preparation to the shared preview calculation and the `adaptive_review.py` report-writing path; native dispatch uses the same frozen scope and shared preview in `review_workflow.js` via the normal bug code-review prompt `internal/sharkdata/default_data/prompts/bug/code_review.md`. Assert both six-angle paths see the same digest and assigned subset. Exercise one-reviewer fallback as full-manifest fresh review and assert it cannot issue failed six-angle credit. Report writing and result application must consume the identical scope and its source metadata; use the actual documented script flags in the implementing test and assert their inputs, rather than invoking helper functions directly.

| AC / case | Input partition or substitution | Expected |
|---|---|---|
| 001 / TC-001 | Each of scope, six angle packets, consolidated decisions, stored result envelope, coverage receipt and transition: absent, truncated, invalid JSON, digest mismatch, or other run substituted | No carry; retain ordinary failed route. Independently swap entity, approved baseline, plan digest, candidate commit/tree/diff, scope/angle/decision digests, source-status anchor, run ID, operation digest, or pair envelope with another applied transition | No credit for each mismatch |
| 002 / TC-002 | Missing or unverifiable relevant history; another gate's unknown-scope finding | Reopen all units with reason; no carry based on ignorance |
| 002 / TC-002,007 | Infrastructure failure before applied operation | No new history event or extra receipt; unaffected unit remains eligible after replay |
| 003 / TC-003 | Empty/unknown primary path; raw finding vs consolidated decision disagree on scope; duplicate paths in one array; duplicate finding decisions; scope cannot be represented by current observation | Reject malformed or contradictory packet and grant no unsafe carry, for both producers and parent. Explicit `[]` on known primary remains valid |
| 004 / TC-004 | Substitute candidate, approved baseline, plan, repository/root, or source anchor at report-writing and parent admission | Each mismatch rejects that evidence; it cannot authorize carry. A changed source after valid snapshot is reported separately and requires successor before QA |

## Scope-delta review note

After the original red-team review, the Architect removed the proposed default preview CLI and narrowed AC-006 to one offline fixture-backed critical-path replay. The test-plan edits here review only that scope delta; the earlier review and its findings below remain historical evidence, and its references to the earlier draft and line numbers do not prescribe the removed CLI. Existing dispatch preparation must expose the shared preview before provider launch; a new CLI option is conditional on demonstrating that the existing path cannot expose it. The earlier valid AC-001–005 evidence and focused negative cases carry forward.

## Codex Test-Plan Red-Team

**Verdict:** FAIL on draft. **Issues raised:** 9 (7 blocker classes, 2 concerns). **Addressed before development:** 9. **Deferred:** 0. The response below is retained verbatim; the additions above address its caller authorization, capture, negative-class and scope concerns. No second review is claimed.


## Verdict: **FAIL**

The plan covers most acceptance behavior and has a strong lifecycle model, but it has **BLOCKER** gaps in executable caller contracts and in explicitly enumerating required attack and input classes. Those gaps could let tests pass without exercising the production wiring or important fail-closed behavior.

### BLOCKER — Production caller paths are not executable as written

- **AC-001, AC-002, AC-005, AC-006:** Every sample `shark run ... --apply-result` command omits `--session`. Production requires an authorized active claim session and rejects the call before reading the result or constructing the coordinator. The commands therefore cannot exercise the claimed apply and QA paths as written. Add the active session to each invocation and spell out how the scratch fixture obtains it. Evidence: [test plan, lines 41, 47, 65, 71](test-plan.md#L41); [production check](../../../../internal/cli/commands/run_apply_result.go#L132).

- **AC-006:** “Production review capture/preview,” “successor preparation,” and “reviewer report generation” do not specify the host and native dispatch-preparation calls, the bug code-review prompt path, or their argument/artifact shapes. The spec explicitly requires those callers and the single-reviewer fallback regression. Name the actual commands/scripts and inputs for each route, including the fallback case, and assert each feeds the same preview scope to reviewers. Evidence: [test plan, lines 59, 71, 85](test-plan.md#L59); [spec production callers](spec.md#L105).

- **AC-004, AC-006:** `prepare_candidate.py` is named without its required project root, destination, metadata file, or selected paths; the specified `get_diff.sh` capture step and its baseline/source-metadata inputs are absent. The plan therefore does not define a reproducible frozen-snapshot caller contract. Add the command shapes and verify the resulting metadata and scope are the ones passed to preview, report writing, and apply. Evidence: [test plan, lines 59–61](test-plan.md#L59); [capture procedure](../../../../skills/shark-rider/skills/deep-review/SKILL.md#L133).

### BLOCKER — Required robustness classes remain open-ended or underspecified

- **AC-001:** “Remove or corrupt an artifact” does not enumerate which receipt-bound artifacts are missing, truncated, malformed, or mismatched. The binding assertions name candidate commit/tree/diff but omit the spec’s baseline, scope/angle/decision digests, source status, and exact stored-envelope/applied-transition pairing. Enumerate those fields and per-artifact failure mutations, asserting that none grant carry. Evidence: [test plan, lines 41–43](test-plan.md#L41); [spec receipt contract](spec.md#L45).

- **AC-002:** The history partitions omit explicit cases for missing/unverified history, unknown-scope findings from another gate, and infrastructure retries with no applied operation. Those cases determine whether credit can be established or unrelated credit preserved. Add each as an input partition with its expected eligibility and reopen reason. Evidence: [test plan, lines 47–49](test-plan.md#L47); [spec interval rules](spec.md#L95-L96).

- **AC-003:** The plan’s “malformed path” and “conflicting duplicates” do not distinguish the specified cases: empty/unknown primary path; raw finding versus consolidated-decision scope mismatch; duplicate paths within an array; duplicate finding decisions; and a scope that cannot be represented by the current observation. Enumerate these packet/decision partitions for both producers and parent validation, with fail-closed expected outcomes. Evidence: [test plan, lines 53–55](test-plan.md#L53); [spec packet contract](spec.md#L42-L43).

- **AC-004:** The named attack cases cover snapshot mutation, another scope, changed digest, and missing artifact, but omit candidate, baseline, plan, repository/root, and source-anchor substitutions. The spec says a preview or packet with any of those mismatches cannot authorize carry. Add explicit swaps and assertions at report writing and parent admission. Evidence: [test plan, lines 59–61](test-plan.md#L59); [spec candidate-scope contract](spec.md#L42).

### BLOCKER — The referenced negative-case scope conflicts with the spec boundary

**AC-006:** “Execute all plan §Verify negative cases” refers to a section that includes the broader A and C done-when cases and recovery/delivery reconciliation, including squash-merge delivery behavior. The spec explicitly excludes B120’s broader recovery and B121 delivery reconciliation from F03 scope. Replace this instruction with an explicit list of the F03 negative cases required by AC-001 through AC-005; do not make unrelated section contents implicit acceptance gates. Evidence: [test plan, line 73](test-plan.md#L73); [spec scope boundary](spec.md#L34-L36).

### CONCERN — Technique and lifecycle coverage need sharper traceability

- **AC-001–AC-004:** The technique column labels cases as “decision table,” “state transition,” or “attack-class” coverage, but does not show the actual AC-to-partition/transition tables. The listed cases are useful, yet the missing classes above make coverage difficult to audit. Add compact tables mapping each required input class or transition to case and expected outcome. Evidence: [technique matrix](test-plan.md#L13-L22).

- **AC-002:** Resume is shown as `shark status resume B001` without the required `--reason`, and release/re-claim are described without commands or session arguments. Add the exact reasoned-resume and release/re-claim sequence so the test proves the persisted boundary, rather than an unspecified setup. Evidence: [test plan, line 49](test-plan.md#L49); the CLI contract is `shark status resume <key> --reason <text>`.

### No material gap found

- **AC-005 lifecycle:** TC-005 enumerates all specified states, allowed and forbidden transitions, recovery, per-angle/path gaps, and manifest reconciliation. This is a good fit for state-transition and decision-table techniques. Evidence: [test plan, lines 65–67](test-plan.md#L65).
- **ISO 25010 and runtime observability:** Performance is tied to operation counts and provider dispatch; portability to literal Git path handling and supported platforms. Internal receipt/packet usability N/A rationales are stated, and runtime assertions cover receipts, reasons, cutoffs, drift, gaps, and replay. These are adequate for the stated scope. Evidence: [matrix and N/A rationale](test-plan.md#L13); [observability contract](test-plan.md#L24).

**Responses:** Added authorized session sequence and reasoned resume; supplied explicit capture/preview input shapes and host/native/fallback callers; enumerated all listed binding, history, packet and scope substitutions; and restricted §Verify to F03 cases. TC-005 already enumerates the complete lifecycle. Matrix and observability remain as reviewed.

**Recommendation:** Ready for development subject to the parent verifying this resolution and updating task specs with the observability and caller-path contracts.
