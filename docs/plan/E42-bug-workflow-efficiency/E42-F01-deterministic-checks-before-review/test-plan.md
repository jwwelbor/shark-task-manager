# E42-F01 Test Plan — Deterministic checks before review

**Feature source**: [feature.md](feature.md) and [spec.md](spec.md)
**Tier**: STANDARD
**Decision**: Proceed as a side quest. E42's four product critical-path artifacts were missing at intake; no roadmap advancement is claimed. The owner-authorized reason is documented in the parent PRD and Shark note 7459.

## Traceability and scope

| Spec requirement | Test cases |
|---|---|
| REQ-F-001, REQ-F-002 | TC-001 through TC-005 |
| REQ-F-003 | TC-006 through TC-007 |
| REQ-F-004 | TC-008 |
| REQ-F-005 / I-01 | TC-009 |
| REQ-NF-001 through REQ-NF-004 | TC-001 through TC-009 as noted |

No scope drift is introduced. These cases elaborate feature acceptance only; implementation details remain bounded by `spec.md`.

## Test infrastructure and observability

- Use Go temporary repositories and actual Git subprocesses for blob/diff behavior; use the repository's existing test command/process seams only at the worker-launch boundary.
- Run Make-target cases in subprocesses with an explicit baseline commit and either a current worktree candidate or an explicit candidate commit. Preserve exit code and bounded output; assert the temporary index preserves the caller's real index.
- Runtime evidence: structured gate result includes check name, baseline/candidate identity, changed paths, outcome, and bounded diagnostic. Route preflight failure reports requested/effective provider/model and a pre-claim stop reason. Do not log credentials or full prompts.
- A violating path is stored as complete hex identity up to 256 hex characters; longer paths use an explicit truncation marker while preserving candidate/count/reason/line-count evidence. Keep the violating-path record before optional changed-path inventory records.
- Exact 4096/4097-byte command-output and 1000/1001-byte persisted-summary helper boundaries are tested directly. The production formatter test uses a real checker-result shape to verify structured records and explicit path-list truncation; the shared CLI contract verifies fresh persisted readback stays within 1000 bytes and reports path-list truncation. The structured response's 512-byte path-record budget and fixed fields normally keep this producer below the separate 1000-byte persistence cap, which remains a defensive bound.
- Staged I-01 contract test: `tests/contracts/e42_interactions_test.go#TestE42I01_DeterministicCheckEvidenceContract`. F01 creates the shared test and proves the real producer, persisted gate-summary evidence, fresh CLI readback, candidate binding, stale replay rejection, production upper bounds, and explicit path-list truncation. Direct helper tests prove the exact command-output and persisted-summary boundaries. F02 task 001 extends this same test through the production blocker-set reader and proves fingerprint derivation and clearance. The interaction-map entry records the staged gate, activation owner, closure key, counterpart, and review basis. Keep I-01 open until the F02 consumer proof passes.

## Acceptance Test Cases

### TC-001: Baseline-relative line-count partitions

**Feature Requirement:** REQ-F-001, REQ-NF-001
**Task Acceptance Criterion:** T-E42-F01-001 requires the baseline-taking Make target and 500-line threshold.
**Technique Applied:** Boundary Value Analysis; Equivalence Partitioning
**ISO 25010 Characteristic(s):** Functional Suitability, Reliability

**Caller-Path Contract:**
- **Entrypoint:** Make target invoked as `make check-file-length BASELINE=<baseline-sha>` in a repository with a committed baseline and a current candidate worktree; also cover explicit candidate commit selection.
- **Lowest allowed mock seam:** None; use a real temporary Git repository and target subprocess.
- **Forbidden mocks:** Do not mock Git diff/blob reads or line counting.
- **Counter-factual:** An implementation that checks only candidate length rejects unchanged legacy files or misses growth from 501 to 502.

**Preconditions/Input:** Apply the line-count partitions to Go production/test files: 498→508; 499→500; 500→501; 501→502; 503→502; content-changing 501→501; new Go file→500 and new Go file→501; empty Go file; no changed paths. Include oversized non-Go documentation and diff artifacts and assert they are ignored. Include staged, unstaged, and untracked Go candidate changes plus a deletion; verify worktree candidate construction leaves the real index unchanged. Include multiple changed paths with the violating path sorted last. Repeat identical LF and CRLF fixtures on each supported CI OS. Use a 1000-Go-file repository with exactly 10 changed files and 990 untouched oversized files; count blob reads to prove no untouched blob is scanned, and on the same host compare precheck elapsed time with the full-suite duration.
**Expected Output:** 498→508, 500→501, 501→502, and new→501 fail. Content-changing 501→501 passes because line count does not grow. 499→500, 503→502, new→500, empty file, and empty diff pass. Multi-path case fails regardless of violating path order. Assert exact baseline/candidate logical counts, exit code, and diagnostic path. Supported OS runs produce identical outcomes for identical blobs.
**Edge Cases:** 499/500/501 boundaries; empty blob; final newline present/absent; CRLF; worktree/index candidate identity; non-code artifacts; violation last among several changed Go files. On the same 1000-file fixture (10 changed, 990 untouched), instrument test Git wrapper to assert zero untouched blob reads and compare precheck elapsed time with the full suite on the same host; require precheck duration to be lower.
**Negative Cases:** Must not fail for unchanged-size or shrinking legacy overage, even when content changes and remains above 500; must not pass a newly introduced 501-line file.

### TC-002: Deleted and renamed paths

**Feature Requirement:** REQ-F-001, REQ-F-002
**Task Acceptance Criterion:** T-E42-F01-001 covers changed candidate paths.
**Technique Applied:** Equivalence Partitioning
**ISO 25010 Characteristic(s):** Functional Suitability, Reliability

**Caller-Path Contract:**
- **Entrypoint:** `make check-file-length BASELINE=<sha>` over a real repository with delete and rename commits.
- **Lowest allowed mock seam:** None; real Git metadata and blobs.
- **Forbidden mocks:** Do not synthesize changed-path lists or mock blob access.
- **Counter-factual:** Treating rename destination as a brand-new path or counting a deleted path as candidate content yields a false failure/pass.

**Input:** Delete an oversized file; rename an oversized file unchanged; rewrite an oversized file during rename while retaining enough shared lines to meet Git's explicit 1% similarity threshold, and shrink it; rename and grow an oversized file. Also delete one 600-line legacy file and add one dissimilar 501-line Go file; assert the new file does not inherit the deleted baseline. Test ambiguous multiple delete/add pairs and assert unmatched additions are checked as new files. Test literal names beginning with `:(glob)`, leading dash, newline, and shell metacharacters. For pathspec-looking names, create below-limit and over-limit counterparts: below-limit passes; over-limit fails with exact path and counts. Include a well-formed NUL-delimited record containing `../outside` through parser seam; require fail-closed handling and verify the outside file is never opened.
**Expected Output:** Delete ignored; Git-detected shrinking renames meeting the 1% threshold pass using the original baseline blob; growing rename fails using old baseline blob and new destination blob; below-threshold unrelated additions are checked against zero baseline and fail at 501 lines; copies are checked as new files.
**Edge Cases:** Rename with spaces in both source and destination.
**Negative Cases:** Must not silently omit the destination of a rename.

### TC-003: NUL-safe unusual filenames

**Feature Requirement:** REQ-F-002, REQ-NF-002
**Task Acceptance Criterion:** T-E42-F01-001 path handling.
**Technique Applied:** Attack-class enumeration
**ISO 25010 Characteristic(s):** Security, Reliability

**Caller-Path Contract:**
- **Entrypoint:** Make target on a real Git repository with filenames containing spaces, tabs, and valid non-ASCII bytes.
- **Lowest allowed mock seam:** Actual Git/filesystem for end-to-end names; parser input seam for malformed NUL records and incomplete rename metadata only.
- **Forbidden mocks:** Do not replace Git path enumeration or shell argument handling with a test fixture parser.
- **Counter-factual:** A newline/space-delimited parser splits one file into multiple entries and can skip an over-limit path.

**Expected Output:** Place the only violation under each adversarial filename in separate runs; assert exact path identity, one path count, and no unexpected side effects. Malformed NUL records, incomplete rename pairs, and a syntactically valid `../outside` path record fail closed before any outside read. Legal unusual names are treated literally, not blanket-rejected. Verify no file outside the temporary repository is opened or modified.
**Negative Cases:** Must not execute a filename as shell syntax or split it on whitespace.

### TC-004: Logical line semantics

**Feature Requirement:** REQ-F-001, REQ-NF-001
**Task Acceptance Criterion:** T-E42-F01-001 line counts.
**Technique Applied:** Boundary Value Analysis
**ISO 25010 Characteristic(s):** Functional Suitability, Reliability

**Caller-Path Contract:**
- **Entrypoint:** `make check-file-length BASELINE=<sha>` against blobs containing zero bytes, newline-terminated lines, and unterminated final fragments.
- **Lowest allowed mock seam:** None; actual blob content.
- **Forbidden mocks:** Do not mock the line-count helper or supply expected counts directly.
- **Counter-factual:** A newline-count-only implementation reports zero for a one-line file without a trailing newline.

**Input/Expected:** Empty→0; `a`→1; `a\n`→1; `a\nb`→2; `a\nb\n`→2. Threshold decisions use these counts. A new blob with 500 newline-terminated lines followed by a final nonempty unterminated fragment reports 501 and makes the Make target exit nonzero.
**Negative Cases:** Must not count an empty trailing delimiter as an extra logical line.

### TC-005: Invalid baseline and candidate references

**Feature Requirement:** REQ-F-002, REQ-NF-004
**Task Acceptance Criterion:** T-E42-F01-001 invalid invocation handling.
**Technique Applied:** Equivalence Partitioning
**ISO 25010 Characteristic(s):** Reliability, Security

**Caller-Path Contract:**
- **Entrypoint:** Run `make check-file-length BASELINE=<sha>` with the default worktree candidate and with explicit `CANDIDATE=<full-object-id>`. Test missing, malformed, and non-ancestor baseline refs with a valid candidate, then independently use a valid baseline and an unborn or unresolvable explicit candidate.
- **Lowest allowed mock seam:** None; real Git repository.
- **Forbidden mocks:** Do not mock revision resolution.
- **Counter-factual:** A checker that falls back to working-tree state or an arbitrary merge base may approve a stale candidate.

**Expected Output:** Every invalid reference exits nonzero with an actionable diagnostic naming baseline versus candidate. Full uppercase and mixed-case hexadecimal baseline/candidate IDs resolve to the same canonical lowercase objects. Candidate-only invalid case has zero success evidence emitted.
**Negative Cases:** Must not silently select a different baseline.

### TC-006: Native result admission enforces the file precheck

**Feature Requirement:** REQ-F-003, REQ-NF-004
**Task Acceptance Criterion:** T-E42-F01-002 requires native admission before development-to-review transition.
**Technique Applied:** Decision Table
**ISO 25010 Characteristic(s):** Functional Suitability, Reliability

**Caller-Path Contract:**
- **Entrypoint:** Submit through `runner.IngestGateResult` and `shark run --apply-result` with a real temporary Git worktree, accepted `bug_review_baseline` evidence, and configured pass/fail outcomes.
- **Lowest allowed mock seam:** Existing injected gate persistence collaborators; exercise the shared trusted Go checker and result admission through the real ingestion boundary. Candidate Makefile and checker source are intentionally irrelevant to parent admission.
- **Forbidden mocks:** Do not mock the checker, proposed outcome routing, or parent-generated failure result.
- **Counter-factual:** A check outside the shared ingestion boundary can be bypassed by another caller or can fail without persisting the configured route.

**Input:** Submit a proposed successful bug development-to-code-review result for a changed 501-line Go file and for a passing worktree. Replace the candidate Makefile target with a no-op and assert the trusted parent still fails the oversized candidate. Pass a malformed worker baseline containing Make expansion and assert no command executes. Include non-applicable task routes and bug development results routed to development to establish the narrow edge. Capture persisted transition, outcome, deterministic-check evidence, and blocker fingerprint.
**Expected Output:** The violating candidate is parent-converted to the configured fail route, persisted as a development rework result with zero code-review transition, and includes `go-file-length-500` evidence bound to run ID, baseline, candidate tree, changed-file count, encoded changed paths (with an explicit truncation marker when needed), outcome, and bounded diagnostic. A fresh CLI process reads the persisted evidence and verifies all fields. The passing candidate preserves success and receives pass evidence. Other entity/gate/outcome edges bypass this check. Prompt still places the first check before full-suite execution.
**Edge Cases:** Missing/ambiguous baseline and unavailable checker fail closed through configured fail; cancellation propagates without persistence.
**Negative Cases:** Must not admit review on a failing or unverified candidate; must not rewrite unrelated outcomes.

### TC-007: Rider pre-apply ordering and prompt contract

**Feature Requirement:** REQ-F-003
**Task Acceptance Criterion:** T-E42-F01-002 covers Rider host behavior.
**Technique Applied:** Contract surface enumeration
**ISO 25010 Characteristic(s):** Functional Suitability, Reliability

**Caller-Path Contract:**
- **Entrypoint:** Installed Shark Rider run workflow at `skills/shark-rider/verbs/run.md`, before applying a successful bug development result.
- **Lowest allowed mock seam:** OS process observer at the spawned worker boundary; render the shipped development prompt with the production renderer.
- **Forbidden mocks:** Do not mock the prompt ordering or fake a passing check for the failure case.
- **Counter-factual:** Applying a success result without a same-worktree precheck can dispatch review for an ineligible candidate.

**Input:** Follow the Rider procedure with a linked worktree that fails the Go file check, then one that passes. Render `internal/sharkdata/default_data/prompts/bug/development.md` through the production renderer and verify the rendered command precedes the full suite instructions.
**Expected Output:** Rider runs the check in the selected worktree with the accepted baseline before applying the result. On failure, unavailable check, or baseline mismatch, it constructs the configured fail envelope with candidate-bound evidence and submits that result once through `--apply-result`; native admission persists the failure and starts zero reviewers. On pass, Rider applies the original proposed result and native admission independently repeats and persists the check. The production-rendered prompt places the baseline-relative check before the full suite and distinguishes a new file over the Craft Rubric file-length limit, crossing or growth beyond that limit, and an unchanged or shrinking legacy overage; the separate edited-code rule remains explicit.
**Negative Cases:** Must not apply the success result after a failed/unavailable check; must not treat a pass as full-suite success.

### TC-008: Provider dispatcher and selector resolve before claim

**Feature Requirement:** REQ-F-004
**Task Acceptance Criterion:** T-E42-F01-003 requires local route readiness before claim.
**Technique Applied:** Decision Table
**ISO 25010 Characteristic(s):** Reliability, Functional Suitability, Security

**Caller-Path Contract:**
- **Entrypoint:** Non-dry-run built `shark run <task-key>` through real workflow action lookup, provider alias resolution, `acquireRunLeaseForRunnableAction(...)`, then `RunController` using the same dispatcher map.
- **Lowest allowed mock seam:** Dispatcher executable lookup and process observer at actual `RunController.Run` launch, using production controller wiring and the same dispatcher map passed to preflight; action lookup, provider alias resolution, pre-claim ordering, and claim acquisition remain real.
- **Forbidden mocks:** Do not duplicate provider resolution in tests or mock the dispatcher map used by launch.
- **Counter-factual:** Checking after `acquireRunLease` leaves a claim for an unsupported or unavailable local CLI route; resolving through a different map can probe one dispatcher and launch another.

**Input:** Exercise the configured default provider, supported aliases (`anthropic`, `openai`, `codex`), unknown provider, missing selected executable, omitted model and explicit model selector through the built CLI with a temporary database and workflow. Capture executable lookup, claim attempts, and actual controller dispatch. Assert event order `preflight → claim → dispatch` and compare the exact model received by preflight and launch. Include credential-shaped provider/model values, wrapped preflight errors, opaque `Authorization: Bearer` values without vendor prefixes, mixed case/whitespace, Basic authorization values, and a sentinel credential in process environment; verify diagnostics exclude secrets while ordinary route names remain visible. Test model strings containing unsupported command-line bytes through the production selector builder.
**Expected Output:** Empty provider resolves to the registered default Claude dispatcher; `anthropic` selects that same dispatcher; `openai` and `codex` select the Codex dispatcher. The same selected dispatcher instance performs preflight and handles launch, and the exact configured model reaches its selector and worker, which observes the active SQLite claim. Unknown provider, missing executable, and unconstructible selector return before a durable claim or worker launch. Diagnostics report requested provider/model and effective dispatcher/model, redact credentials/environment values, and stay within 4096 UTF-8 bytes. Explicitly state that this local check does not verify account credentials or remote model deployment availability.
**Edge Cases:** Empty provider and omitted model preserve native defaults. Dry run skips provider preflight, dispatcher selection, claims, and worker launch; worker previews report `simulated=true`, `would_dispatch=true`, `route_availability=not_checked`, and `exit_code=null`, with only a registered provider alias or generic configured label shown. Text output and progress logs state that no worker launched. `check_or_resume` preflights its worker route before controller dispatch but preserves its existing session and acquires no new lease. Non-worker control-flow actions (`cascade`, `advance_status`) skip their own route preflight; cascade children still preflight the route for any actual worker they dispatch.
**Negative Cases:** Must not claim for unknown dispatcher, missing executable, or invalid selector. Must not verify one dispatcher/model and launch through another. Must not claim remote availability without a shared provider capability API.

### TC-009: I-01 deterministic evidence contract

**Feature Requirement:** REQ-F-005
**Task Acceptance Criterion:** T-E42-F01-002 producer contract; T-E42-F02-001 owns the consumer extension and I-01 closure.
**Technique Applied:** Contract surface enumeration
**ISO 25010 Characteristic(s):** Reliability, Functional Suitability, Compatibility
**Interaction:** I-01

**Caller-Path Contract:**
- **Entrypoint:** F01 runs the real native check and `--apply-result` path, then reopens persisted evidence through a fresh `shark` CLI invocation. F02 task 001 extends the same shared test through the production blocker-set reader before I-01 closes. The shared test function is `TestE42I01_DeterministicCheckEvidenceContract` in `tests/contracts/e42_interactions_test.go`.
- **Lowest allowed mock seam:** Process observer around real CLI invocations; do not substitute a fake persistence adapter. F01 uses actual database persistence and readback. F02 uses the production blocker-set decision path.
- **Forbidden mocks:** Do not mock evidence schema, candidate identity, or persistence. F02 must not mock fingerprint derivation or blocker-set interpretation.
- **Counter-factual:** If F01 omits check identity or candidate binding, F02 cannot safely recognize the blocker clearing on the corrected successor.

**Expected Output:** F01 proves fresh CLI readback returns all six §4 fields with exact fixture values. It replays prior success after changing candidate and baseline independently and mutates source before admission; each stale result leaves the candidate unauthorized. Assert the production command-output and persisted-summary upper bounds with deterministic truncation markers and complete encoded path records. Direct helper tests exercise the exact 4096/4097-byte command-output and 1000/1001-byte summary boundaries. F02 extends the same test through the production reader: a persisted deterministic-check identity becomes the exact open fingerprint; an ordinary finding keeps its own fingerprint; corrected evidence clears the deterministic-check blocker; and missing check identity does not synthesize one. Keep I-01 open until the F02 extension passes.
**Negative Cases:** Must not consume evidence bound to a different candidate or accept a missing check identity.

## Integration and coverage

- I-01's shared shape is defined in [parent architecture §4](../architecture.md#4-integration-approach). TC-009 is staged: F01 proves the producer and readback, and F02 task 001 completes the production consumer case in the same test before closure. The test pointer appears in the parent map and both feature specs.
- UAT-01–03 in the parent plan exercise live entrypoints; test fixtures alone do not establish golden-path acceptance.
- F01's Make, native result admission, Rider, and provider preflight paths are distinct boundaries; test each at its actual caller path. Provider preflight verifies local dispatcher/executable/selector readiness only, not remote account or deployment state.

## Red-team review

**Prompt used:** For each REQ-F-001 through REQ-F-005 and REQ-NF-001 through REQ-NF-004, assess AC specificity, technique fit, partition/boundary completeness, ISO 25010 coverage, runtime observability, explicit negative behavior, and caller-path contract adequacy. Identify blockers only where a criterion is untestable, a real caller is bypassed, or a dangerous counterfactual is not caught. Check I-01 pointer identity and that TC-009 asserts the parent architecture shape.

**Review status:** Pending red-team execution against this draft. Do not advance until the review outcome is recorded and any returned delta is reviewed.

## Codex Test-Plan Red-Team

**Initial verdict:** FAIL (7 blockers, 3 major).
**Delta verdict:** FAIL (3 blockers, 4 major on second review; latest delta review found 2 remaining cases, TC-004 and TC-005).
**Initial findings addressed in this revision:** 10.
**Issues deferred:** 0.

The latest delta review left a small set of concrete corrections, now applied: 501→501 is pass in the expected-results line; scan assertions use the same 10/990 fixture and require zero untouched reads plus faster-than-suite elapsed time; TC-002/003 inject a well-formed `../outside` record and assert zero outside opens; TC-004 requires 501 and nonzero exit for an unterminated 501-line file; TC-005 independently invalidates candidate with valid baseline and zero success evidence. A further delta review is pending for TC-004 and TC-005; do not advance until it is recorded.

### Final delta review result

**Verdict:** PASS
**Issues raised in final delta:** 0
**Issues addressed:** 2 (TC-004 and TC-005)
**Issues deferred:** 0

Read-only delta-only red-team confirmed TC-004 requires a 501-line final unterminated file to report 501 and fail the Make target; TC-005 independently invalidates candidate selection with a valid baseline, requires a candidate-specific diagnostic, and asserts zero success evidence. Earlier findings remain covered by their preceding delta revisions.
