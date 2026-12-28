---
name: deep-review
description: >
  Adaptive multi-angle code review. Selects the strongest available runner: six dispatched
  angle reviewers, an out-of-band alternate-model CLI, or a clearly incomplete diagnostic
  result. Reviewers read the scope directly from Git. Never labels fallback evidence as the
  canonical six-specialist review. Triggered by /deep-review, /comprehensive-review, and /pr-review.
---

# Deep Review

Use the capability ladder below in order. The persisted report must state the actual evidence
mode; a manual or partial review is never silently promoted to a six-angle automated review.

| Priority | Capability | `runner_mode` | Pre-merge status |
|---|---|---|---|
| 1 | Host subagent dispatch | `dispatched-six-angle` | Complete when 6 angle reviewers and the consolidator finish |
| 2 | Separate read-only CLI (Claude first, then Codex) | `adversarial-cli` | Complete when one bounded comparable CLI review returns a complete result |
| 3 | Local/manual review | `manual-diagnostic` | Diagnostic only; stop before merge unless the user explicitly authorizes an exception |
| none | No valid automated evidence | `incomplete` | Stop before CI/merge |

## Required report metadata

Every persisted report, including failures, must contain these fields in its header:

```text
runner_mode
specialists_completed
consolidator_completed
adversarial_model
fallback_reason
base_commit
candidate_commit
changed_files
```

Host dispatch is available when the current runtime provides a tool that can start independent
subagents. Do not infer that dispatch is unavailable from the absence of any other tool. When
host dispatch exists, Runner 1 is mandatory; do not use Runner 2 instead.

## Integrated workflow review

For a dispatched code-review gate, use the rendered prompt unchanged. For bug reviews, pass the
bug description, research report (`<KEY>.research-report.md`), decision notes, and prior findings
to every angle and the consolidator. Apply the portable craft criteria included from
`skills/quality/workflows/review-code.md`, with the shared limits, edited-code rule, Severity
table and checklist in `skills/quality/context/craft-rubric.md`, as the canonical craft rubric
alongside the angle assignments. The parent retains its lease, heartbeats, transitions and
result ingestion; angle reviewers only supply evidence. Record requested and verified effective
model identity separately, marking unknown identity explicitly. Reject stale or incomplete
evidence.

## Review scope

Reviewers read the scope directly from Git in the checkout under review.

- **Round 1 (initial review — no prior complete automated review for the same `base_commit`):** Use the full branch/task scope from the repository root and give every reviewer the same output:

```bash
git status --short
git diff HEAD                     # working tree: staged and unstaged edits
git diff <merge-base>..HEAD       # committed changes since the base
```

Use the accepted baseline from the plan or specification as `<merge-base>` when it names one; otherwise use `git merge-base HEAD <base-branch>`. Uncommitted worker edits in an in-place checkout are part of the scope, as are unaccepted predecessor changes and relevant untracked files from `git status --short`; never assume the last commit is the whole scope.

- **Round 2+ (review funnel — prior complete `dispatched-six-angle` or `adversarial-cli` report exists for the same `base_commit`, regardless of prior verdict, with a `candidate_commit` `<prev_candidate_commit>` that is a reachable ancestor of `HEAD`):**
  1. Confirm `<prev_candidate_commit>` was recorded from a clean committed tree (no uncommitted edits were included in that prior round) and is an ancestor of `HEAD` (`git merge-base --is-ancestor <prev_candidate_commit> HEAD`); if clean-tree status cannot be confirmed or dirty-tree edits existed in the prior round, fall back to Round-1 scope so nothing modified before `<prev_candidate_commit>` is skipped.
  2. Narrow `CHANGED_FILES` and the diff strictly to what changed since the prior reviewed candidate: `git status --short`, `git diff HEAD` (working tree, staged and unstaged), and `git diff <prev_candidate_commit>..HEAD` (including deleted or restored paths since `<prev_candidate_commit>`).
  3. Pass the prior round's open or triaged findings alongside that delta. Reviewers re-verify prior findings, inspect every file in the Round 2+ delta, and trace direct callers or contracts of symbols modified in `<prev_candidate_commit>..HEAD`.
  4. Carry forward unchanged files and unchanged sections of modified files since `<prev_candidate_commit>`: review only the changes in `<prev_candidate_commit>..HEAD` (plus working tree and prior open findings), and do not re-audit or raise new findings outside those changed hunks unless a symbol, signature, or contract changed in the delta directly breaks that caller or consumer. **Craft-rubric limit precedence:** Apply `craft-rubric.md`'s full-file edited-code limit check to any code file first edited since `<prev_candidate_commit>`, and for code files already reviewed at `<prev_candidate_commit>`, enforce `craft-rubric.md` limits only on prior open limit findings and on units newly added, modified, or pushed over a resolved limit by the delta (without re-auditing untouched functions carried forward from `<prev_candidate_commit>`).
  5. Fall back to full Round-1 scope (`<merge-base>..HEAD`) only if `<prev_candidate_commit>` is missing, unreachable, or not an ancestor of `HEAD`, `base_commit` changed, or the prior review was `incomplete`, `manual-diagnostic`, or restricted to a user-narrowed file subset.

Save the diff output to a file and pass its path as `DIFF_PATH` when the output is large.

Retain `base_commit`, `candidate_commit` (`git rev-parse HEAD`), the `changed_files` list (every path in the active round's `git status --short` and diff, with deleted paths included so reviewers can read removed lines), and `review_output_path`. Review the complete active round's `changed_files` list unless the user explicitly narrows scope. If the scope changes during review, discard the stale results and review again.

## Craft rubric precondition

Before any runner dispatches a reviewer, confirm that the craft rubric is
readable by either route: `shark skill get quality context/craft-rubric.md`, or
the extracted `skills/quality/context/craft-rubric.md`. When neither route works
(for example, an installed Shark binary older than the rubric), stop and
dispatch no reviewer. Persist the review with `runner_mode=incomplete`,
`specialists_completed=0`, `consolidator_completed=false`, verdict INCOMPLETE
and a `fallback_reason` that names the missing
`skills/quality/context/craft-rubric.md`, and tell the user the review is
incomplete. Never review without the rubric.

## Runner 1: host-dispatched six-angle review

Use this runner whenever the host exposes subagent dispatch. Do not use the
alternate-model CLI in that case.

1. Read `references/angle-a-bugs.md` through `references/angle-f-standards.md`
   and `references/consolidator.md`.
2. Dispatch all six angle agents through the host subagent tool, using the
   available parallel capacity. If the host cannot queue all six at once,
   dispatch the remaining angles as slots become available. Give every agent
   the Review scope commands and their output, its one assigned angle prompt, the
   canonical craft criteria (`shark skill get quality workflows/review-code.md` and `shark skill get quality context/craft-rubric.md`, or each extracted file), and these constraints: read-only work; omit inconsequential nits that have no meaningful impact on the solution when left as-is; no edits, commits, pushes, or PR comments; return the required JSON schema; list every file inspected. Keep the same scope for every angle, regardless of scheduling; do not consolidate until all six results have arrived.
3. Wait for all six results. If any result is missing, malformed, timed out, or does
   not list the entire changed-file list, mark the review `incomplete` and skip to
   step 5 to persist it. Do not replace a failed dispatched review with the CLI
   fallback.
4. Dispatch one read-only consolidator with `references/consolidator.md`, the
   Review scope output (`DIFF_PATH`, `base_commit`), the complete changed-file
   list as CHANGED_FILES, and ANGLE_RESULTS keyed by the six producing invocations
   (a through f). Preserve the original packets, including each ordered declaration,
   findings and supporting observations. Require the consolidator to verify coverage
   and return the Markdown report plus a decisions JSON object. Each decision has
   `file`, positive integer `line`, `severity`, `rule`, `summary`, `diagnosis`,
   `disposition`, and a nonempty `reason`, a unique `finding_id`, and an `origin`
   (the original lowercase packet label `a` through `f`, or `consolidator`). A raw
   blocker must be refuted with evidence or downgraded with an evidence-based reason;
   record the original concern and contrary evidence. If only a preference remains,
   record the host's report-only disposition and end triage for that finding with zero
   source edits and tracker writes. Route a substantive remainder through normal triage.
   A downgrade permits only PASS-with-triage, and a clean PASS cannot retain an
   unrefuted finding.
5. Persist the report at `review_output_path`. If all six specialist results and the
   consolidator are valid, use `runner_mode=dispatched-six-angle`,
   `specialists_completed=6`, `consolidator_completed=true`, `adversarial_model=none`,
   `fallback_reason=none`. Otherwise use `runner_mode=incomplete` with
   `specialists_completed` and `consolidator_completed` reflecting what actually
   completed. The report is compact on a clean PASS and detailed only for findings or
   triage. Save it first; do not dump the full report inline on a clean PASS. Tell the user only a short verdict summary plus `review_output_path`.

When the consolidator lists a `discoveries` entry (a causal site no angle inspected),
dispatch the named angle once to inspect that exact path and range, then ask the
consolidator to reconsolidate with that observation copied exactly into the discovery.
The review is INCOMPLETE without this.

## Runner 2: alternate/comparable-model CLI

Build one read-only adversarial prompt containing the Review scope commands, the
standards path, task context, and the craft rubric (`craft-rubric.md`, which the
reviewer reads with `shark skill get quality context/craft-rubric.md` or from the
extracted `skills/quality/context/craft-rubric.md`). Run it with the commands, order and
limits in `independent-review-cli.md`, read with
`shark skill get quality context/independent-review-cli.md`: the Claude CLI first on every
host, then Codex. The Claude reviewer has no shell, so write the output of the Review scope
commands, the standards and the rubric to files and name them in the prompt. Ask for the output contract:

```text
Return a JSON object containing `report` (the Markdown review, including
scope, findings and verdict) and `decisions` (the same findings and
disposition object required for six-angle consolidation, with `reviewed_files`
listing every file the reviewer actually inspected).
```

Reject a timeout, non-zero exit, empty, malformed or partial output as `incomplete`.
Record the CLI that produced the valid review in `adversarial_model`,
`specialists_completed=0`, and `consolidator_completed=true` only after a complete
adversarial result validates, and preserve any fallback reason. A successful fallback
is not a six-angle review and must be reported as `adversarial-cli`.

## Runner 3: manual diagnostic

A human/local review may be used to understand failures or prepare a later automated run. Record
`runner_mode=manual-diagnostic`, `specialists_completed=0`, `consolidator_completed=false`, and
why automated review was unavailable. It cannot satisfy the unattended pre-merge gate.

## Consolidation contract

`references/consolidator.md` accepts either six angle findings or one complete adversarial review.
It must state the evidence mode and use the matching coverage claim. It may say
“6-angle automated” only for `dispatched-six-angle` with six completed specialists. For fallback
findings, fix every blocker or route it through the triage skill's decision tree (see `skills/triage/SKILL.md`'s routing contract; tech-debt is only one possible outcome, never a default) before CI/merge. Apply the triage skill's unattended review disposition procedure for host authority, verification and parent escalation. Keep delivery pending until every actionable fingerprint has a verified disposition. An incomplete report cannot advance the gate.

## Flags and references

`--fix` is limited to confirmed one-line safe corrections (missing await, inverted boolean,
copy-paste variable, or loop-bound error). `--comment` may post verified findings as PR comments.
Read the angle prompts and consolidator only when that runner is selected:

| File | Focus |
|---|---|
| `references/angle-a-bugs.md` | Bugs and production caller chains |
| `references/angle-b-behavior.md` | Removed behavior and SOLID |
| `references/angle-c-sibling.md` | Contracts, siblings, round trips |
| `references/angle-d-cleanup.md` | Reuse, complexity, idioms |
| `references/angle-e-tests.md` | Tests and counter-factuals |
| `references/angle-f-standards.md` | Standards, security, error handling |
| `references/consolidator.md` | Verification, triage, evidence-mode report |
