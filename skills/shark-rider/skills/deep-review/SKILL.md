---
name: deep-review
description: >
  Adaptive multi-angle code review. Selects the strongest available runner: native Workflow,
  six dispatched angle reviewers, an out-of-band alternate-model CLI, or a clearly incomplete
  diagnostic result. Never labels fallback evidence as the canonical six-specialist review.
  Triggered by /deep-review, /comprehensive-review, and /pr-review.
---

# Deep Review

Use the capability ladder below in order. The persisted report must state the actual evidence
mode; a manual or partial review is never silently promoted to a six-angle automated review.

| Priority | Capability | `runner_mode` | Pre-merge status |
|---|---|---|---|
| 1 | Native `Workflow` | `canonical-six-angle` | Complete when all 6 specialists and the consolidator finish |
| 2 | Host subagent dispatch without `Workflow` | `dispatched-six-angle` | Complete when 6 angle reviewers and the consolidator finish |
| 3 | Alternate/comparable CLI | `adversarial-cli` | Complete when one bounded comparable CLI review is structurally valid |
| 4 | Local/manual review | `manual-diagnostic` | Diagnostic only; stop before merge unless the user explicitly authorizes an exception |
| none | No valid automated evidence | `incomplete` | Stop before CI/merge |

## Required report metadata

Every persisted report, including failures, must contain these fields in its header or machine-
readable metadata block:

```text
runner_mode
specialists_completed
consolidator_completed
adversarial_model
fallback_reason
base_commit
diff_path
```

Determine host subagent-dispatch availability before running
`scripts/adaptive_review.py`. Host dispatch is available when the current
runtime provides a tool that can start independent subagents. Do not infer
that dispatch is unavailable because native `Workflow` is unavailable.

`scripts/adaptive_review.py` cannot detect or invoke host-native subagent
dispatch. Use it for the CLI fallback and for report persistence only. Do not
pass `--no-agent-dispatch-available` when host dispatch exists. If native
Workflow is unavailable and host dispatch exists, Runner 2 is mandatory; do
not use Runner 3 instead.

The script emits an explicit `INCOMPLETE` report when no valid automated
reviewer is available, and rejects timeout, non-zero exit, empty, malformed,
and partial CLI output. It runs CLI review in read-only/plan mode with a
bounded timeout. The host is supplied as `--host codex|claude` (or
`DEEP_REVIEW_HOST`), so Codex-hosted sessions prefer Claude and Claude-hosted
sessions prefer Codex. If the preferred alternate CLI is unavailable,
unauthenticated, exits non-zero, times out, or returns malformed output, retry
with the host's own comparable CLI when it is installed. In a Codex-hosted
session, this means falling back to `codex exec --sandbox read-only` when
Claude CLI cannot complete the review. Record the CLI that actually produced
the valid review in `adversarial_model` and preserve the fallback reason.

## Integrated workflow review

For a dispatched code-review gate, use the rendered prompt unchanged. For bug reviews, pass the accepted plan and revision, research, coverage evidence and prior findings as `repair_context`, together with `entity_type=bug`, to the native workflow; supply that same context to every host-dispatched angle and consolidator. Apply the
portable craft criteria included from `skills/quality/workflows/review-code.md`,
with the shared limits, edited-code rule, Severity table and checklist in
`skills/quality/context/craft-rubric.md`, as the canonical craft rubric
alongside the angle assignments. The existing
parent retains its lease, heartbeats, transitions and result ingestion; angle
reviewers only supply evidence. Include requested and verified effective model
identity separately, marking unknown identity explicitly. Bind the complete
manifest, candidate tree and diff hash to every review and the accepted plan
revision when applicable. Reject stale or incomplete evidence. The scope must
include every unaccepted predecessor change; obtain the accepted baseline from
the plan rather than assuming the last commit. If capture cannot represent the
full candidate, stop and report incomplete. Pass the captured JSON as
`--scope-file`, the trusted reviewed-worktree `--project-root`, and the independently established original repository `--source-root` to `adaptive_review.py run-cli` or `write-report`; the writer
revalidates candidate, diff and manifest and persists their identities. Pass
`--requested-model` and `--effective-model` only when known; absent values are
recorded as unknown. On `run-cli`, `--effective-model` describes the first eligible CLI. Supply
`--fallback-effective-model` only when the host independently verified the model for the second CLI.

For six-angle bug review, ask every specialist and the consolidator for review packet version 3. Each finding must carry `related_files`: use an explicit empty array only when its impact is known to be limited to its primary file; otherwise list each additional impacted repository-relative path once. Preserve the same paths in consolidation. If scope is unknown, retain the finding and report the uncertainty instead of supplying an empty array. These bug-specific instructions override version 2 examples in the angle references.

For a bug, set `REVIEW_BASE` to the independently approved `bug_review_baseline` commit and `REVIEW_PLAN_SHA256` to the 64 lowercase hex characters of the approved plan digest before capture. Every angle must include that digest as `candidate_identity.repair_plan_sha256`; supply the same scope field and `repair_context.plan_revision` (`sha256:<digest>`) to the native workflow. A report for a different plan revision or baseline cannot satisfy the gate.

On Windows, snapshot inventory delegates its confined filesystem reads to the installed Shark binary; it must include the matching `review-source-inventory` helper. Set `SHARK_REVIEW_INVENTORY_BIN` to that binary when it is not the `shark` on PATH. The parent still owns review dispatch and transitions.

## Capture the review scope

Before navigating to the reviewed repository or entering a snapshot, set
`DEEP_REVIEW_SKILL_DIR` to the absolute directory containing the `SKILL.md`
that the host loaded for this invocation. Use the path from the host's skill
catalog or invocation context; when the host does not expose it, supply that
absolute path explicitly. Do not infer this installation from the repository
being reviewed or from a candidate snapshot. The resolver checks that the
required scripts and angle references exist and fails before dispatch if the
installation is incomplete.

```bash
export DEEP_REVIEW_SKILL_DIR="<absolute directory containing the loaded SKILL.md>"
skill_dir="$(bash "${DEEP_REVIEW_SKILL_DIR:?set the loaded skill directory first}/scripts/resolve_skill_dir.sh")"
project_root=$(git rev-parse --show-toplevel)
source_root="$project_root"  # Preserve this original root if reviewing a snapshot.
REVIEW_BASE="<accepted-baseline-commit>" bash "$skill_dir/scripts/get_diff.sh" > /tmp/deep-review-scope.json
```

For any non-parent-captured review, always `unset REVIEW_PREDECESSOR_COMMIT
REVIEW_ADDITIONAL_PREDECESSOR_COMMITS` first (even when no predecessor anchor
applies). When the parent provides verified predecessor comparison anchors
(either from a parent capture or via `shark next`'s
`review_predecessor_commit` / `review_additional_predecessor_commits`), set only
the current round's values before capture.
The optional `successor_delta` records that commit and tree, any
`additional_predecessors` comparisons, the ordered paths changed since then,
and the SHA-256 of the binary diff. Use those commits to inspect every
`successor_only_paths` entry, including files restored to the approved baseline
or removed after an intermediate review. The original `changed_files` still defines
the full gate manifest. An unavailable comparison requires fresh review. Credit
for a previous inspection also requires the parent-verified receipt, history and
obligation evidence.

Capture treats untracked files under the designated Shark project's `.shark/runs/`
as runtime artifacts; tracked changes there and all other source changes remain
in scope. If the Shark project is nested below the Git root, set
`REVIEW_SHARK_PROJECT_ROOT` to the independently established absolute Shark project
root before capture, and pass that root as `--shark-project-root` to
`prepare_candidate.py`, `run-cli`, `write-report`, and `validate-scope` as applicable.
For an isolated snapshot, use the corresponding nested directory in the snapshot
when capturing or validating it. Supply `--source-root "$source_root"` to
`run-cli`, `write-report`, and `validate-scope`, deriving that original root
from the parent context rather than the scope. For a normal committed review,
source and reviewed roots are the same. A mismatched location fails validation.

The capture requires a clean committed candidate apart from those runtime artifacts. If relevant work is uncommitted,
the parent first enumerates every candidate path, including unaccepted predecessor
changes and relevant untracked files, and prepares an isolated snapshot without
altering the source worktree or index. An untracked plan outside the runtime
namespace also requires a snapshot; select the actual candidate paths and retain
the plan in the source inventory so later changes invalidate the review:

```bash
python3 "$skill_dir/scripts/prepare_candidate.py" --project-root "$project_root" \
  --destination /absolute/new/review-worktree --metadata-file /absolute/new/snapshot.json \
  -- path/to/first-candidate path/to/second-candidate
cd /absolute/new/review-worktree
project_root=$(git rev-parse --show-toplevel)
REVIEW_BASE="<accepted-baseline-commit>" REVIEW_SOURCE_METADATA=/absolute/new/snapshot.json \
  bash "$skill_dir/scripts/get_diff.sh" > /tmp/deep-review-scope.json
```

Select paths explicitly; do not include unrelated work. Inspect the full diff and
manifest to ensure no relevant work was omitted and no unrelated work included.
The scope validator rechecks selected source files and source HEAD before accepting
the report. Retain the isolated worktree and snapshot metadata for review and QA;
never modify or clean the original worktree as part of capture. If a complete
snapshot cannot be prepared, report INCOMPLETE. Set `REVIEW_BASE` to the accepted
baseline when specified; otherwise omit it to use the merge base.

Retain `candidate_commit`, `candidate_tree`, `diff_sha256`, `diff_path`, `base_commit`, `changed_files`, `changed_file_count`, `diff_shortstat`,
`project_root`, `coding_standards_path`, `branch`, and `review_output_path`. Review the complete
changed-file list unless a verified parent assignment identifies eligible carried coverage.
When capture supplies `successor_delta`, pass that object intact with the full scope to
the native workflow, each host specialist and the consolidator. Use its predecessor
commit and the frozen candidate to inspect changed inputs, including a path restored
to baseline. Trace the effects on callers in the full review manifest.
Credit for an earlier inspection is optional and parent-owned. Only when the parent has
resolved a prior applied code-review receipt for the same entity may it pass `carry_units`
(version 1, `file_local` obligation, closed `inputs`, `dynamic_lookup: false`, predecessor
commit, run id and operation digest) to the native workflow. Each reviewer reports actual
`reviewed_files` and explicitly asserts `cross_file_fresh: true` only after completing fresh
cross-file inspection. The runner attaches only units the reviewer did not inspect. A carried path must be unchanged since the predecessor, along with every
declared input. Admission re-verifies the receipt, the predecessor angle's direct inspection, Git tree
entries and an uninterrupted history; otherwise every angle must list the full manifest.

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

## Runner 1: native Workflow

When `Workflow` is available, invoke `scripts/review_workflow.js` with the scope metadata and the
requested effort (`low|medium|high|xhigh|max`). It runs all six angle prompts in parallel and the
consolidator. Only a valid result from all six angles, complete changed-file coverage, and a valid consolidator report may be recorded as complete. An exception, partial result, coverage gap, or malformed report is INCOMPLETE; persist actual counts, or `unknown` when the host did not return them, and never replace it with a CLI pass. The returned report is compact on a clean PASS and detailed only for findings or
triage. Persist the returned body with `adaptive_review.py write-report` and:

For a parent capture, run `adaptive_review.py validate-scope` with the scope, roots and
`--preview-file "$REVIEW_PARENT_PREVIEW_PATH"` immediately before dispatch. Pass its
`capture_binding`, `review_preview` and `review_assignments` output fields unchanged to
the workflow with `review_preview_required: true`. A missing or invalid preview requires
full fresh review; invalid capture or snapshot evidence makes the review incomplete.

When the consolidator lists a `discoveries` entry (a causal site no angle inspected), dispatch the named angle once to inspect that exact path and range on the frozen tree with the same repair context and, when `validate-scope` returned `review_assignments`, only that angle's assignment inputs (never the full diff or manifest) plus the discovered site, store its reply as `site_inspections` on that angle's packet (`file`, `start_line`, `end_line`, `observation`, `tree`, `assigned_angle`, `responder_angle`; the last two are set by you from the actual dispatch, never from the reply), and ask the consolidator to reconsolidate with that observation copied exactly into the discovery. The writer reports INCOMPLETE without this. The native result contains `report`, `angle_results`, and `decisions`; save these separately and pass the latter two with `--angle-results` and `--review-decisions` to `write-report`. For host dispatch, assemble the six returned objects under keys `a` through `f` and ask the consolidator for its candidate-bound decisions. Do not substitute caller-supplied counts for these artifacts. Save it first; do not dump the full report inline on a clean PASS. Tell the user only a short verdict summary plus `review_output_path`.

For an incomplete native or host-dispatched review, pass the failure diagnostic
with `--fallback-reason` and every returned angle packet with `--angle-results`.
Preserve the producing labels even when some packets fail validation. The writer
checks their candidate and coverage before recording the specialist count. If
dispatch returned no observations, omit the angle file and pass
`--specialists-completed unknown`. For host dispatch, include `--carry-plan` as
in Runner 2 step 5.

```text
runner_mode=canonical-six-angle
specialists_completed=6
consolidator_completed=true
adversarial_model=none
fallback_reason=none
base_commit=<captured base commit>
diff_path=<captured diff path>
```

## Runner 2: host-dispatched six-angle review

Use this runner whenever native Workflow is unavailable and the host exposes
subagent dispatch. Do not use the alternate-model CLI in that case.

1. Read `references/angle-a-bugs.md` through
   `references/angle-f-standards.md` and `references/consolidator.md`.
   For a parent capture, run `adaptive_review.py validate-scope` with the
   capture scope, project and source roots, and `--preview-file "$REVIEW_PARENT_PREVIEW_PATH"`
   immediately before dispatch. Use only the returned verified assignments;
   if preview verification fails, review the full manifest fresh. A capture
   validation failure makes the review incomplete.
2. Dispatch all six angle agents through the host subagent tool, using the
   available parallel capacity. If the host cannot queue all six at once,
   dispatch the remaining angles as slots become available.
   Give every agent its verified angle assignment, its one assigned angle
   prompt, the canonical craft criteria (`shark skill get quality workflows/review-code.md` and `shark skill get quality context/craft-rubric.md`, or each extracted file), and these constraints: read-only work; no edits, commits, pushes,
   or PR comments; return the required JSON schema with `candidate_identity` containing the exact captured commit, tree and diff hash; list every file inspected.
   Every agent also returns `"cross_file_fresh": true`, but only after completing a fresh cross-file inspection of callers and inputs; otherwise it omits the field. Carried coverage requires it.
   Use each angle's `fresh_paths` as `changed_files`, `base_diff_path` as DIFF_PATH,
   `delta_diff_path` for primary successor changes, and every `additional_delta_diffs`
   patch and `delta_context_paths` entry for additional comparisons. Include
   `successor_only_paths` (deleted, renamed-away, and baseline-restored predecessor paths)
   directly in every angle's `reviewed_files` and trace changed inputs and callers. When
   validated assignments are unavailable, provide
   the complete captured manifest and diff (plus any `successor_delta.changed_files`
   and `additional_predecessors[].changed_files`)
   for a full fresh review.
   Keep the same frozen candidate and scope for every angle, regardless of
   scheduling; do not consolidate until all six results have arrived.
3. Wait for all six results. If any result is missing, malformed, timed out, has a mismatched candidate identity,
   or its actual fresh paths plus verified carried units do not cover its manifest obligations, mark the review `incomplete` and skip to
   step 5 to persist it. Do not replace a failed dispatched review with the
   CLI fallback; the comparable-CLI retry rule applies when Runner 3's
   preferred alternate CLI is unavailable, not when a six-angle dispatch is
   incomplete.
4. Dispatch one read-only consolidator with `references/consolidator.md`, the
   captured scope (including `diff_path`, `base_commit` and any `successor_delta`), the complete changed-file
   manifest as CHANGED_FILES, and ANGLE_RESULTS keyed by the six producing invocations (a through f). When `validate-scope` returned `review_assignments`, add to each packet a `carried_units` list holding that angle's `review_preview.carry_units` entries whose path is absent from its `reviewed_files`; for a parent-resolved `carry_units` list, do the same with that list. Preserve the original packets, including each ordered declaration, findings and supporting observations. Require the consolidator to verify
   coverage and return the required Markdown report and a decisions JSON object. The decisions object contains `candidate_identity` and a `findings` array; each finding has `file`, positive integer `line`, `severity`, `rule`, `summary`, `diagnosis`, `disposition`, and a nonempty `reason`. Give each specialist decision a unique `finding_id`, set `origin` to its original lowercase packet label (`a` through `f`), and copy its original `evidence`. Give a consolidator-only decision the origin `consolidator`. For packet version 3, also give each consolidator-only decision a unique `finding_id`, so a GateResult finding can name it in `review_finding_ids`. A GateResult finding that no decision scopes omits `review_finding_ids`. Every raw finding must have an exact matching decision. A raw blocker must be refuted with evidence or downgraded with an evidence-based reason; record the original concern and contrary evidence. If only a preference remains, record the host’s report-only disposition and end triage for that finding with zero source edits and tracker writes. Route a substantive remainder through normal triage. A downgrade permits only PASS-with-triage, and a clean PASS cannot retain an unrefuted finding. An empty findings array explicitly asserts no findings.
5. Persist with `scripts/adaptive_review.py write-report`, passing the
   captured `base_commit` and `diff_path` and the consolidator's verdict. If
   all six specialist results and the consolidator are valid, use
   `runner_mode=dispatched-six-angle`, `specialists_completed=6`,
   `consolidator_completed=true`, `adversarial_model=none`,
   `fallback_reason=native Workflow unavailable`. Otherwise use
   `runner_mode=incomplete` with `specialists_completed` and
   `consolidator_completed` reflecting what actually completed.
   In either case, attach eligible carry with `--carry-plan`, or the writer counts
   the carried paths as uninspected. When `validate-scope` returned
   `review_assignments`, pass `--carry-plan "$REVIEW_PARENT_PREVIEW_PATH"`. For a
   parent-resolved `carry_units` list without a preview, save that list to a file
   and pass it. Omit the flag after a `preview_error`.

## Runner 3: alternate/comparable-model CLI

Build one read-only adversarial prompt containing the diff path, standards path,
task context, the craft rubric (`craft-rubric.md`, which the reviewer reads with
`shark skill get quality context/craft-rubric.md` or from the extracted
`skills/quality/context/craft-rubric.md`), and the following output contract.
The runner supplies each attempt with the absolute path and digest of the
validated scope file. The reviewer reads its `changed_files` array (plus any
`successor_delta.changed_files` paths outside `changed_files`) for the exact
frozen Git names and declares its own inspections in `decisions.reviewed_files`.

```text
Return a JSON object containing `report` (the Markdown review, including
scope, findings and verdict) and `decisions` (the same candidate-bound
findings and disposition object required for six-angle consolidation).
```

Reserve a new job directory for each invocation. Keep its absolute path with the
selected review. Pass the upstream requested model when supplied, including an
explicit empty string. The job caller runs `adaptive_review.py run-cli`, captures
its result and verifies that the returned report and sidecar paths belong to
the assigned destination before saving the ready reference.

```bash
request_args=()
if [[ -v requested_model ]]; then request_args=(--requested-model "$requested_model"); fi
scope_args=(--project-root "$project_root" --source-root "$source_root"
  --diff-path "$diff_path" --base-commit "$base_commit" --scope-file "$scope_file")
python3 "$skill_dir/scripts/cli_review_job.py" produce "$job_dir" \
  "${scope_args[@]}" "${request_args[@]}" --prompt-file "$prompt_file" --host "${DEEP_REVIEW_HOST:-unknown}"
```

The producer's `report_path` is the completed report. For a companion report,
use the same saved job on immediate publication or after restart. Supply a fresh
output destination and the same frozen scope.

```bash
python3 "$skill_dir/scripts/cli_review_job.py" publish "$job_dir" \
  "${scope_args[@]}" --review-output-path "$review_output_path"
```

The runner tries the preferred opposite-host CLI first, then any installed
comparable CLI (including the host CLI) when the preferred process is
unavailable or its output fails validation. It records the CLI that actually
produced the valid result in `adversarial_model`,
`specialists_completed=0`, and `consolidator_completed=true` only after a
complete adversarial result validates. A successful fallback is not a
six-angle review and must be reported as `adversarial-cli` with the fallback
reason retained.

The native Codex command emits JSONL events. The runner joins its `thread.started`
ID to the matching persistent rollout before it records the provider, producing
model, usage, or cost. Native Claude output uses JSON. The runner keeps every
attempt's receipt with that attempt, including attempts rejected before a later
CLI succeeds. Missing fields stay unknown. Publication passes the producer’s
exact UTF-8 body, validated decisions, original `--attempts-file` and saved
`--expected-attempts-sha256` to `write-report`. The writer checks both the
selected execution and its accepted packet before crediting the reviewer.
Its header and JSON use the original request and final fallback reason from
that receipt. Optional companion flags assert exact agreement. A missing or
conflicting reference produces INCOMPLETE. Preserve the producer job for
diagnosis and resume publication without another reviewer invocation.

## Runner 4: manual diagnostic

A human/local review may be used to understand failures or prepare a later automated run. Record
`runner_mode=manual-diagnostic`, `specialists_completed=0`, `consolidator_completed=false`, and
why automated review was unavailable. It cannot satisfy the unattended pre-merge gate.

## Consolidation contract

`references/consolidator.md` accepts either six angle findings or one complete adversarial review.
It must state the evidence mode and use the matching coverage claim. It may say
“6-angle automated” only for `canonical-six-angle` or `dispatched-six-angle` with six completed
specialists. For fallback findings, fix every blocker or route it through the triage skill's decision tree (see `skills/triage/SKILL.md`'s routing contract; tech-debt is only one possible outcome, never a default) before CI/merge. Apply the triage skill's unattended review disposition procedure for host authority, verification and parent escalation. Keep delivery pending until every actionable fingerprint has a verified disposition. An incomplete report cannot advance the gate.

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

In a completed report, a product finding may use either exact line `FINDING_DETAIL: INCOMPLETE VALIDATION | F-1 | non-blocker | triage` or `FINDING_DETAIL: INCOMPLETE PRODUCT BEHAVIOR | F-1 | non-blocker | triage`; describe its context on another line. For an earlier attempt use `HISTORICAL_REVIEW_STATUS: DID_NOT_FINISH`. Put these special fields in a contiguous footer after all prose, with no prose following them. Each finding field must use a unique F-number and reference exactly one retained decision with the same `finding_id`, severity and disposition; use unique IDs such as `F-1`. Either special field requires exactly one `CURRENT_REVIEW_STATUS: COMPLETE` line. Other uses of the word `INCOMPLETE` are rejected to prevent ambiguous current-review claims. The status checks cannot establish the meaning of arbitrary prose; the consolidator remains responsible for substantive consistency. Review Git commands use a 120-second deadline by default; set `SHARK_REVIEW_GIT_TIMEOUT` to a positive number of seconds when the repository needs a different limit.
