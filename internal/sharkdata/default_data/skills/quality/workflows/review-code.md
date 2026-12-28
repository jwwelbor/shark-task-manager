---
inputs:
  - task_id: opaque task identifier (string)
  - task_spec_path: absolute path to the task spec markdown
  - feature_prd_path: absolute path to the feature PRD markdown
  - acceptance_criteria: list of {ac_id, text} extracted from the task spec
  - changed_files: list of absolute paths to files modified by this diff
  - diff_summary: stat summary (files, +lines, -lines) — used for scope sanity
  - language: dominant language(s) of the diff (e.g., "python", "typescript", "go")
  - toolchain: project toolchain commands (test runner, linter, type-checker)
  - coding_standards_path: absolute path to the project's coding-standards.md (optional — if absent, do not claim standards violations; assess independent user, behavior, invariant, security or maintenance impact)
  - architecture_doc_paths: list of absolute paths to system-design / architecture docs (optional)
  - complexity_thresholds: {cyclomatic, file_lines, function_lines} (optional — values the host read from local standards; resolve each limit and its source with `../context/craft-rubric.md`)
  - prior_rejection_count: int — how many times this task has been at code review before (for loop-guard awareness)
  - code_review_report_path: absolute path where the structured report should be written
outputs:
  - verdict: "PASS" | "PASS-with-triage" | "FAIL"
  - code_review_report: structured markdown written to code_review_report_path
  - blockers: list of {finding_id, file_line, rule, diagnosis, evidence, correction}
  - non_blockers_to_triage: list of {finding_id, fingerprint, file_line, rule, summary, fix_suggestion} — host routes each through the triage skill's decision tree (see Step 12); tech-debt is only one possible outcome, never a default. `fingerprint` is a stable identifier (see Step 12) the triage skill searches on so a rerun finding the same defect links or updates the existing entity instead of creating a duplicate.
  - withdrawn_findings: list of {finding_id, original_concern, evidence, disposition} for explicitly refuted or withdrawn findings; preserve rationale
  - counter_factual_per_ac: list of {ac_id, covering_test, rationale_or_blocker_flag}
  - production_caller_chains: list of {service_contract, entrypoint, chain, arg_shape}
  - review_evidence: runner metadata, complete scope and consolidated findings
  - downgrade_justifications: reasons for any downgraded blocker
---

# Workflow: Code Review (Craft Review)

## Purpose

Review code changes for **craftsmanship** — DRY, SOLID, idiomatic patterns, standards compliance, complexity, reuse opportunities — and elevate quality with concrete, actionable feedback. Findings that don't block the task get returned as `non_blockers_to_triage` so they don't get lost.

## Phase Contract

This workflow does **craft review** only. It does NOT re-verify what other phases own:

| What this phase owns | What this phase HANDS OFF to QA |
|---|---|
| DRY / reuse opportunities | Spec fidelity (PRD ↔ implementation) |
| SOLID and architectural compliance | Acceptance criteria verification |
| Standards crosswalk (with citations) | Runtime wiring / call-site verification |
| Idiomatic language patterns | Frontend visual verification |
| Complexity, size, hotspots | Test execution (running the project's test suite, linter, or type-checker) |
| Reuse search across codebase | E2E reachability |
| Tests **design** review (coverage, boundaries, missing cases) | Independent red-team for spec fidelity |

If you find yourself re-running tests or re-verifying ACs against the PRD, **stop** — that's QA's job. Trust the phase contract; if QA is doing its job, you don't need to re-do it.

A blocker found here halts the task; a non-blocker is returned in `non_blockers_to_triage` so the host can route it through the triage skill's decision tree (full contract in Step 12) — the finding may become a bug, task, question, change, or tech-debt depending on that classification, never tech-debt by default.

### Prompt-only changes

For embedded prompt, skill, template, or documentation-only changes, review
the changed wording against the specification and confirm bundle integrity:
templates render, includes resolve, and newly documented local file references
exist. Do not require a simulated decision table, wording mutation test, or
runtime caller-path trace unless the change alters deterministic runtime
behavior.

## Required inputs (validation)

If any critical input is missing, request it before proceeding. **Do not invent standards or fabricate citations.** Every finding must identify an affected user, caller, behavior, invariant, documented standard, or maintenance operation; state its concrete consequence; and cite evidence. A preference without an identified impact is not a finding. If standards documentation is absent, do not claim a standards violation; assess independently evidenced risk.

## Review process

Read `../context/craft-rubric.md` before Step 2. It holds the craft checklist, the limit resolution order, the source labels, the edited-code rule, the Severity table and the limit exceptions that development self-reviews against. Steps 2-4 and 6-8 apply it and add the review-only procedure.

### Step 1: Scope sanity (60 seconds — not an AC re-check)

A 5-line gut check, not an AC re-verification:

- Diff touches files plausibly related to the task title.
- Diff size is plausible for the task description (flag if `diff_summary.lines_changed > 2000` — recommend splitting).
- No unrelated modifications.

If the diff doesn't plausibly match the task, **FAIL immediately and return** — something is wrong upstream.

### Step 2: Reuse pass (DRY — search before flagging duplication)

**Before** flagging duplication, search the codebase for existing implementations, as the rubric's Reuse items require:

```bash
# Examples — adapt to the language and symbol style
grep -rn "<function-name>" --include="*.py" .
grep -rn "<class-name>" --include="*.ts" src/
rg "<concept>" --type-add 'src:*.{py,ts,tsx,go}' -tsrc
```

When an existing implementation covers new code:

- Document the existing symbol with its `file:line`.
- Propose a diff-ready refactor showing how the new code would call it.

Findings: list each duplicated logic with the existing code's location, severity (blocker if a major reimplementation, non-blocker if a small parallel utility).

### Step 3: Standards crosswalk (required citations)

Apply the rubric's Standards citation items to each modified file. For each violation, cite the **specific section** of the project's standards docs in the rubric's citation format. When a clause is unavailable or unrelated, report the gap in the crosswalk. Report a demonstrated failure of a documented input or acceptance criterion as a correctness finding with the expected and observed results.

### Step 4: SOLID & architecture compliance

Validate each modified file against the rubric's SOLID and architecture items, using the documents in `architecture_doc_paths`.

For each violation: `file:line`, rule, evidence (code excerpt), and a concrete refactor.

### Step 5: Production caller chain trace (MANDATORY for service-contract changes)

If the diff modifies a service signature, factory, DI wire-up, or any function that production code calls into, **walk the chain end-to-end before signing off.** The most common dead-on-arrival miss is that the diff *compiles* and *unit tests pass* but the production caller cannot actually reach the new code path. Examples that have slipped past CR:

- `vision_client=None` hardcoded in a factory while the feature's whole point was to use vision.
- A repository query that compiles to `WHERE source_page_id IS NULL` against a non-nullable column — always 0 rows.
- A caller passing threshold `0.6` while the service hardcodes `0.7`.

For every changed service contract, name in the report:

1. **Entrypoint** — the production handler / route / CLI command / scheduled job that drives this code in production.
2. **Call chain** — each intermediate `file:line` from entrypoint → leaf.
3. **Argument shape at each hop** — the actual values production passes (not the kwargs a helper-test prefers to use).

If you cannot complete the chain in a 5-line trace, the diff is dead on arrival. **FAIL with finding type ARCH/wiring** and require the developer to add an end-to-end test that calls from the production entrypoint. Reuse the greps from Step 2 — same searches, different question (callers, not duplicates).

Return the chains in `production_caller_chains`.

### Step 6: Idiomatic language review

Apply the rubric's Idiom items (`../context/craft-rubric.md`).

Use `../context/code-review-reference.md` for the language-specific checklist.

Replace non-idiomatic constructs with community-standard alternatives. Show before/after when the change isn't obvious.

### Step 7: Complexity & size hotspots

Use tooling where available, preferring the measuring command declared in local standards. See `../context/code-review-reference.md` for example commands.

Apply the rubric's Complexity and size items (`../context/craft-rubric.md`): resolve each limit, measure every edited code file in full against it, state the limit's source label in each finding, cite any covering limit exception, and take the verdict from the rubric's Severity table.

### Step 8: Tests review (design, not execution)

You don't run tests — QA does that. But you do review **test design** against the rubric's Test design items. Report the coverage assessment per AC and list any boundary or negative case the test set doesn't cover.

Findings here are typically non-blockers (triaged as test-debt), unless a critical AC has zero tests at all.

### Step 8.5: Counter-factual test check (per AC, MANDATORY)

For each item in `acceptance_criteria`, point at the specific test(s) that cover it and answer one question:

> Would this test fail against the prior buggy code (or against an empty implementation that only satisfies type signatures)?

If the answer is **"no"**, the AC is not actually covered. The test asserts trivia — the class exists, the method returned without raising, the mock was called — but does not exercise the AC's truth condition. Examples that have slipped past CR and were caught only at UAT:

- AC said *"raise when both tiers <3 entries"* — the only test covered tier-2 = 0 (empty), never 1 or 2; a buggy implementation that just truthy-checked the list would pass.
- AC said *"orchestrator raises X when source_blocks empty"* — only the exception class's constructor was tested; the gate path was never exercised.
- AC tested the happy path with kwargs the production caller never actually passes (see Step 5).

For each AC, return one entry in `counter_factual_per_ac`:

```
{
  ac_id: "AC-X",
  covering_test: "test_name at file:line",
  rationale_or_blocker_flag: "[short rationale why this test would fail against the wrong implementation]"
}
```

If you cannot answer, the AC is a non-blocker triage at minimum (developer adds coverage). If the AC is critical and has no test driving the boundary named in the AC text, it is a **blocker** (set rationale_or_blocker_flag accordingly).

### Step 9: Risk hotspots

Identify and flag:

- Complexity concentrations (a single function holding most of the diff's logic).
- Tight coupling (one module reaching into another's internals).
- Performance bottlenecks (N+1 queries, unnecessary loops, blocking I/O on hot paths).
- Security boundaries (input validation, parameterized queries, secrets handling, injection surfaces).
- Concurrency issues (shared state, lock ordering, goroutine leaks).
- I/O boundary risks (network, file, DB calls without timeouts/error handling).

For each: severity, evidence, and a concrete mitigation.

### Step 10: Independent multi-angle review

Use the host's independent multi-angle review procedure and its capability ladder.
The host runs six dispatched angle reviewers and a consolidator, or a comparable
read-only CLI (`skills/quality/context/independent-review-cli.md`: Claude first, then
Codex) only when dispatch is unavailable.
A failed or partial six-angle run is INCOMPLETE and cannot be replaced by a single
CLI pass. Manual diagnostics are not an unattended pass. Do not launch a separate
nested craft review. Angle reviewers produce evidence only; the parent
retains the lease, heartbeats, transitions and result ingestion.

Review the active scope directly from Git: `git status --short`, `git diff HEAD`
(working tree, staged and unstaged) and `git diff <merge-base>..HEAD` on Round 1
(or the Round 2+ funnel delta `<prev_candidate_commit>..HEAD` when a prior
complete automated review exists for the same `base_commit` from a clean ancestor commit, regardless of prior verdict), including
unaccepted predecessor changes and uncommitted worker edits. Give every reviewer
the same command output, `base_commit`, and `candidate_commit` (`git rev-parse HEAD`),
and cite the accepted plan revision when one applies (bug repair reviews). Each
reviewer lists the files it actually inspected; never infer inspected files from
the changed-file list or the report. Record runner mode, completed specialists,
consolidation, actual reviewer model, fallback reason, `base_commit`, and
`candidate_commit`. Record requested and verified effective
execution identity separately; explicitly mark unknown identity.
If the scope changes, obtain fresh evidence. On a Round 2+ funnel delta, carry forward unchanged files and unchanged sections of modified files since `<prev_candidate_commit>`: review only the changes in `<prev_candidate_commit>..HEAD` (plus working tree and direct callers of modified symbols/contracts) and verify prior open findings, without raising new findings on untouched pre-existing lines unless a symbol, signature, or contract modified in the delta directly breaks that site (or `../context/craft-rubric.md`'s edited-code limit rule applies to a code file first edited or a unit newly added, modified, or pushed over a resolved limit in the delta). Preserve disagreements;
justify any downgraded blocker with evidence that it does not mask a test bug,
wiring gap or regressed obligation. When that evidence refutes the blocking
concern and leaves only a stylistic preference, preserve the original concern,
the refutation evidence and the host's report-only no-action disposition. This
ends triage for that finding: make no edits and no tracker writes. Continue
normal triage for any surviving substantive finding. Incomplete evidence
cannot pass.

### Step 11: Evidence-based finding admission

Do not score files or create findings from rubric thresholds. A limit result is not a score: apply the Severity table in `../context/craft-rubric.md` to resolved limits; the rubric states how such a finding meets the admission criteria. For every retained finding, record the affected user/caller, behavior, invariant, documented standard, or maintenance operation, its concrete consequence, and evidence. Preserve standards citations and independent security/correctness risks. A preference without evidenced impact is omitted. Likewise omit inconsequential nits whose consequence has no meaningful impact on the solution being reviewed when left as-is (such as minor prose, caption, or label nits alongside verified evidence that do not affect behavior, contracts, security, test validity, or maintainability). Preserve a previously reported blocker and its refutation evidence when it is withdrawn; under an authorized report-only downgrade, record the disposition and make no source edit or tracker write for that finding.

### Step 12: Triage labeling

For every finding, label it:

| Label | Definition | Goes to |
|---|---|---|
| **Blocker** | AC violation, security flaw, broken contract, missing standards-required behavior, a limit finding that the Severity table in `../context/craft-rubric.md` rates a blocker | `blockers` — host fails the review |
| **Non-blocker** | Real craft issue but doesn't violate a hard contract — a limit finding that the Severity table rates a non-blocker, missing nice-to-have test, suggestable refactor, minor reuse opportunity | `non_blockers_to_triage` — host routes through the triage skill's decision tree |

The host is responsible for routing every entry in `non_blockers_to_triage` through the triage skill's decision tree (fix-now gate, duplicate search, type classification) before creating any entity — severity ("non-blocker") is not entity type. The fix-now gate may resolve a finding in place with no entity created at all; that counts as triaged. Only findings the decision tree resolves as a maintainability/performance/architectural cost that can safely wait become tech-debt; others may become a bug, task, question, or change instead. Apply the triage skill's unattended review disposition procedure for host authority, verification and parent escalation. Keep delivery pending until every actionable fingerprint has a verified disposition.

**Ordinary-use reachability & severity proportionality.** Do not mark an issue a **Blocker** when triggering it requires rare, contrived, or self-inflicted misuse outside ordinary user or caller workflows (such as forcing ignored files, corrupting git internals, or combining unsupported debug hooks), provided ordinary hot-path execution remains intact and does not silently corrupt shared state, violate security/access controls, or misreport a passing gate. Retain such contrived edge cases as **Non-blocker** findings (with concrete evidence of the narrow trigger) so the host routes them through the triage skill's decision tree rather than blocking delivery.

**Stable fingerprint.** Compute `fingerprint` for every `non_blockers_to_triage` entry from inputs that survive a line-number shift across review rounds: the file path relative to the repo root, the `rule` category, and a short normalized slug of the finding's defect (lowercase, non-alphanumeric collapsed to `-`, e.g. `dry-duplicated-catch-block`) — never the raw line number, which drifts. Format: `<relative_file_path>#<rule>#<slug>`. The triage skill's duplicate search (Step 3 of its own decision tree) checks existing entities for this exact string before creating a new one; if found, it links/updates that entity instead of filing a second one for the same recurring finding.

## Required output structure (report content)

Write the report to `code_review_report_path`. Select the form after checking the frozen scope and the disposition of every claim. Complete clean reviews use the compact form in the referenced skeleton. Use the following detailed sections for an unresolved blocker, an actionable non-blocker or an evidenced report-only withdrawal. Mark any inapplicable section. An incomplete review yields INCOMPLETE.

### A. Executive summary (≤ 10 lines)

- What the diff accomplishes (1-2 lines).
- Overall risk level.
- Verdict: **PASS** / **PASS-with-triage** / **FAIL (blocker)**.
- Counts: blockers / actionable non-blockers triaged.

### B. Findings table

| id | severity | file:line | rule | impact | diagnosis | evidence | correction |
|---|---|---|---|---|---|---|
| 1 | blocker | path/to/file.py:42 | DRY | policy rotation requires two edits | duplicate registration | `existing_helper()` at lib/helpers.py:18 | replace with import + call |

`rule` is one of: `ALTITUDE`, `ARCH`, `ARCHITECTURE`, `CODING-STANDARD`, `COMPLEXITY`, `CONTRACT`, `CORRECTNESS`, `DIP`, `DRY`, `ERROR-HANDLING`, `IDIOM`, `ISP`, `LOGGING`, `LSP`, `NAMING`, `OCP`, `REMOVED-BEHAVIOR`, `RISK`, `ROUNDTRIP`, `SECURITY`, `SIBLING`, `SIMPLIFICATION`, `SRP`, `TESTS`, `TYPES`, `WIRING`, `YAGNI`.

Carry the original literal rule into the decision, triage item and stable fingerprint. For a grouped finding use the representative rule for triage and preserve each contributing rule, origin and observation in its own decision.

### C. Reuse opportunities

For each duplicated logic: existing symbol + `file:line` + diff-ready refactor.

### D. Standards crosswalk

| finding id | standards doc | section | quoted clause |
|---|---|---|---|

If no standards doc covers a finding, do not claim a standards violation. Retain it only when independent evidence establishes a concrete user, behavior, invariant, security or maintenance impact.

### E. Tests review

- Coverage assessment (which ACs have tests, which don't).
- Missing boundary cases.
- Flaky-risk tests.
- Mock-discipline issues.
- **Counter-factual table** (one row per AC, from `counter_factual_per_ac`).

### G. Risk hotspots

Short list, one per category that applies.

### G2. Independent review evidence

Record the Step 10 metadata, scope, findings, disagreements and downgrade justifications.

### H. Production caller chains

From `production_caller_chains` (Step 5). One sub-section per service-contract change in the diff.

### I. Triage summary

- Blockers: list — must fix before QA.
- Non-blockers triaged: list (from `non_blockers_to_triage`) — host routes each through the triage skill's decision tree and includes, per finding, either the resulting entity key (bug, task, question, change, or tech-debt) or "fixed inline" if the decision tree's fix-now gate resolved it without filing one.
- Withdrawn findings: preserve original concern, refuting evidence and authorized report-only disposition; no edit or tracker filing for that item.

### J. Verdict

- **PASS** — complete coverage with zero actionable findings and zero report-only withdrawals. Include a concise account for each fully disproved blocker with its original concern, exact location, `REFUTED` label and contrary evidence.
- **PASS-with-triage** — no open blockers, and at least one actionable non-blocker or documented withdrawal of a prior blocker to a stylistic remainder. Record the host disposition for each.
- **FAIL** — one or more blockers; task returns to development.

For the full report skeleton, see `../context/code-review-reference.md`.

## Decision rules

### Block (request changes) when:

- AC violation that would let the wrong behavior ship.
- Security vulnerability (injection, XSS, auth bypass, secret exposure).
- Architecture violation against a cited section of an architecture doc.
- Duplicated logic of meaningful size without a stated reason.
- New non-idiomatic construct on a critical path.
- Tests have **zero** coverage of a critical AC.
- Performance regression on a documented hot path.
- A limit finding that the Severity table in `../context/craft-rubric.md` rates a blocker.
- **Service-contract change without a complete production caller-chain trace** (Step 5).
- **An AC whose only covering test passes against an empty/buggy implementation** (Step 8.5 counter-factual fails for a critical AC).
- **New `except Exception` (or other catch-all: bare `except:`, `catch (Throwable)`, `} catch {}`) introduced by the diff without a stated diagnose-layer justification per the project's error-handling standard.
- **A review blocker downgraded without the Step 10 evidence-based justification.**

### Do **NOT** block for:

- Preferences or inconsequential nits whose consequence has no meaningful impact on the solution when left as-is; omit them rather than reporting them as findings.
- Pre-existing issues the task didn't substantially worsen (triage instead). Limit overages are outside this item: the rubric's Severity table decides them.
- Minor optimizations that don't affect correctness.
- Naming preferences when project standards are met and no concrete impact exists.
- Missing nice-to-have test cases (triage instead).
- **File-organization preferences** that no resolved limit requires (e.g., "group these tests by theme"). Route through the triage skill's decision tree only if there is concrete maintainability impact; otherwise drop entirely.
- **Micro-style preferences on tiny static-data paths** — e.g., a single sync `Path.read_text()` for a small static prompt file inside an `async def`. Async-purity / hot-path rules apply on hot paths; without concrete impact, omit the preference.
- **Contrived or non-ordinary misuse edge cases** outside normal caller/operator workflows when ordinary hot-path behavior is sound, no security/invariant boundary is broken, and no silent state corruption or false gate pass occurs (label as **Non-blocker** so it routes through the triage skill's decision tree instead).

### Always prefer:

- Minimal, localized fixes over broad rewrites.
- Concrete code in the correction, not vague guidance.
- Acknowledging good work when it's there.

## Self-verification (before returning)

- [ ] Every blocker cites a specific PRD requirement, standards section, or named risk.
- [ ] Every non-blocker has a clear `file_line` + `fingerprint` + `summary` + `fix_suggestion` in `non_blockers_to_triage` so the host can file it without re-reading the report, and reruns link the same entity instead of duplicating it.
- [ ] Reuse search was actually performed (cite at least one grep result, even if "no duplicates found").
- [ ] Standards crosswalk cites real sections from real docs (no fabricated citations).
- [ ] Every retained finding names an affected entity, consequence and evidence; no score threshold creates findings.
- [ ] **Independent review completed and findings are incorporated**; incomplete evidence cannot pass.
- [ ] **For each service-contract change in the diff, `production_caller_chains` names entrypoint → call chain → leaf** (Step 5).
- [ ] **`counter_factual_per_ac` has one entry per AC** (Step 8.5) — flag missing coverage as blocker on critical ACs.
- [ ] **Any downgraded blocker has an evidence-based justification** (Step 10).
- [ ] Verdict matches findings: PASS only if zero actionable findings; PASS-with-triage if actionable non-blockers exist without blockers; FAIL if blockers exist.
- [ ] Report file exists at `code_review_report_path`.

## Edge cases

- **PRD ambiguous or contradictory** — flag explicitly in report; downgrade related findings; do not invent intent.
- **Standards docs conflict** — note the conflict; do not pick a winner without escalation.
- **Diff is tiny (< 50 lines)** — omit per-file scoring; retain only evidence-backed actionable findings.
- **Diff is huge (> 2000 lines)** — recommend splitting in the verdict; review what fits in attention budget; explicitly mark unreviewed regions.
- **No standards doc exists** — every "standards violation" downgrades to opinion-level; recommend running a standards-generation pass.

## Loop-guard awareness

Use the canonical defect-class sweep to classify recurrence from the actual findings and evidence, then apply the project's configured retry and escalation limits. A raw prior rejection count alone does not establish a recurring defect. Preserve prior accepted dispositions unless new evidence invalidates them, and record the basis for any escalation.

## Tone

- Be specific and actionable. Vague feedback ("improve error handling") is not a review.
- Acknowledge good work when it's there — not as flattery, but because reinforcement matters.
- Be direct about blockers; constructive about non-blockers.
- Provide learning context for non-obvious feedback (link to the standards section or pattern doc).
- Respect the developer's effort. The goal is better code shipped, not a higher rejection count.
