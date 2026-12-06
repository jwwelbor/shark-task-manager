# Implement incremental review and bounded bug rework

## Goal

Review only what a bug fix changes between candidates, stop repeated automated rework, and pilot a shorter route for localized bugs. For a test-file split, reviewers inspect the original file and its new companion files. Other paths or callers reopen only when the split can affect an obligation they cover.

The [bug workflow research report](bug-workflow-research-report.md) documents the rework loops, the B108 file-split review, and the Git and Shark histories behind this plan. The model-specific prompt audit (local draft `dev-artifacts/planning/shark-model-specific-prompt-audit-plan.md`) can start independently. Evaluate prompt changes against the same workflow version on both sides of each comparison.

## What exists today

Build on these; do not reimplement them.

| Mechanism | Location | Behavior relevant to this plan |
| --- | --- | --- |
| Credit contract v1 | `internal/runner/bug_review_credit.go` | A carried unit is a file-local obligation with a closed `inputs` list and `dynamic_lookup: false`. Admission verifies the predecessor receipt, the predecessor angle's direct inspection, unchanged Git tree entries for the path and inputs, and an uninterrupted history. |
| Pass-only receipt | `bug_review_credit.go:285-306` (`findPredecessorReceipt`) | Accepts only a parent-applied code-review **pass** as the predecessor. |
| Uninterrupted history | `bug_review_credit.go:317-351` (`requireUninterrupted`, `interrupts`) | Any later forced transition or non-success gate outcome voids credit. QA replay bounds the interval with `endID` (`internal/runner/bug_approval.go:369`). |
| Angle packet | `internal/runner/bug_review_evidence.go:25-49` | `bugAngle` has `reviewed_files`, `findings`, `carried_units`, `cross_file_fresh`. A finding has one `file` and `line`. |
| Successor-delta capture | `skills/shark-rider/skills/deep-review/scripts/get_diff.sh`, `review_workflow.js:255-280`, deep-review `SKILL.md` §capture | Records predecessor commit and tree, changed paths since predecessor (including restored paths), and the diff SHA-256. |
| Frozen candidate | deep-review `validate-scope`, `bugReviewIdentity.matches` (`bug_review_evidence.go:51`) | Admission already rejects a report whose commit, tree, diff or plan digest differs from the scope. It does not preserve the work: a development write during validation (B119) discards the whole review. |
| Predecessor binding | `bug_review_credit.go:154` (`bindsPredecessor`), `matchesDelta` | A unit must name the immediate predecessor commit. The predecessor's plan digest is not compared; plan changes void credit today only because `repair_plan` routes are non-success gates. |
| Repair plans | e.g. `docs/plan/bugs/B085.repair-plan.md` §Coverage index | Obligations are prose table rows. Paths appear in free text, not in a machine-readable field. |
| Workflow selection | `internal/config/workflow/index.go:59-130`, `yaml_loader.go:83-88` | One workflow per entity type. `workflow_config` may point at a pilot bundle (directory or master index with `template_directory` for prompts); `<bundle>/overrides/workflow/bug.yaml` replaces the file. With no workflow directory (this repo today) overrides are never read. |
| Bug gate admission | `internal/runner/bug_approval.go:310-322` (`admitBugDownstream`), `bug_admission.go`, `bug_evidence_root.go`, `controller_gate.go:247` | `development`, `code_review` and `qa` require a parent-applied `plan_review` success with `bug_repair_plan` evidence. Gate names are hardcoded in Go. |
| Gate findings | `internal/gateresult/gateresult.go:123-132`, `internal/runner/bug_recurrence.go:78` | Every gate result carries findings with `class_key`, `fingerprint` and `disposition`; recurrence extraction already exists. |
| Gate replay | `internal/gatepersist/coordinator.go:190-260` (`verifyAdmissionReplay`, `admissionReplayApplied`) | A persisted result replays against its bound operation digest and run identity without relaunching. |
| Outcome roles | `internal/sharkdata/default_data/workflow/bug.yaml` (`outcome_roles`), `internal/gateresult/gateresult.go:73`, `internal/config/workflow/validator.go:222` | `fail` on `repair_plan`, `plan_review`, `development`, `code_review` and `qa` has role `route_rework`; `kickback_rework` is a second rework role. |
| No-progress stop | `internal/runner/controller_gate.go:228` (`stopsRun`) | Stops a run only for bugs, and only when a transition returns to the same normalized status. |
| Rider apply path | `skills/shark-rider/verbs/run.md` (`shark run --apply-result`) | Rider applies results through native `shark run`, so a Go-side decision covers both runners if Rider also consults it before launch. |
| File length limit | `internal/sharkdata/default_data/skills/quality/context/craft-rubric.md:40` (500 lines) | A reviewer rubric item only; no tool enforces it. `funlen` enforces function length only. 213 Go files already exceed 500 lines (largest `internal/db/db.go`, 5,379). |


## Owner decisions (2026-12-04, after Architect consultation)

1. **Rework stops on lack of progress toward the goal, not a fixed count** (§C). "Authorization" survives only as the reset point after a human resume.
2. **Short route is a pilot bundle with local workflow and prompt overrides** (§E), not a new loader feature. It runs in a git worktree of this repo against the same tracker.
3. **Scope-change stop** is detected by phase, not outcome names (§C2).
4. **Order:** A → C → D1+D2 → B → D3. The E pilot runs in parallel because it needs no Go.

**B092** (persistent quality-gate failure re-dispatches tech debt without bound; status `development`) is absorbed by §C: the progress rule is entity-agnostic and replaces the same-status check in `stopsRun` that B092 would patch for tech debt. Finish B092's minimal fix only if it is close to merge.

## A. Deterministic pre-review checks

Independent, cheap, and alone would have prevented the B108 R42→R43 loop.

1. **A1.** Add a baseline-relative Go-source file-length check using the rubric limit (500 lines, Go test files included). The candidate includes staged, unstaged, and untracked Go source in the worktree; non-code artifacts are excluded by the Craft Rubric. It fails a changed Go file the candidate pushes past 500, or one that grows while already over 500. Unchanged or shrinking legacy Go files pass. Build the candidate tree with a temporary index that leaves the caller's real index untouched. Expose it as a `make` target that takes the baseline commit. Do not add it to `make lint`, which has no baseline and would fail on the 213 existing files.
2. **A2.** Call that target in the development prompt before the full suite. Native result admission repeats it for successful bug development-to-review results and parent-routes failures through the existing `fail` outcome with check evidence before any reviewer can be dispatched. Rider independently runs the check before applying a successful development result. Do not add a step-level config field unless the prompt route proves insufficient.
3. **A3.** Before claim, resolve the workflow provider through native Shark's actual dispatcher mapping, verify the selected CLI executable, and construct the configured model selector with that dispatcher. Fail before claim for an unsupported route, missing executable, or unconstructible selector. Native Shark has no shared account/deployment availability API, so do not claim remote model availability. Host fallback rules in `.claude/rules/` are Rider's concern, not native Shark's.

**Done when:** a candidate that grows a test file from 498 to 508 lines fails the pre-check with zero reviewer dispatches, in native Shark and Rider, and a candidate that edits `internal/db/db.go` without growing it passes.

## C. Stop rework that makes no progress

### C1. Progress rule

- **Goal:** the approved repair plan (its digest in `bug_repair_plan` evidence). For entities without a repair plan, the goal is the step's acceptance as recorded in the entity.
- **Distance:** the open blocker set at a gate: the `fingerprint` (falling back to `class_key`) of each finding with an open disposition (`gateresult.go:123-132`). Reuse the extraction in `bug_recurrence.go:78`. Deterministic pre-check failures use the check name as the fingerprint.
- **Continue automatically** while each rework-role result at a gate (outcome role `route_rework` or `kickback_rework` from `outcome_roles`) strictly shrinks that gate's open blocker set and reintroduces no blocker previously cleared.
- **Pause before the next launch** when the set is unchanged, grows, reintroduces a cleared blocker, or is empty on a fail result.
- **Derive, don't store.** Compute the state from persisted gate results since the last human resume, not a new mutable field, so resumes and new claims see it.

### C2. Goal change and ceiling

- **Goal change pauses.** A transition from a non-planning phase into a step whose `phase` is `planning` or `research` pauses for the owner. That covers `replan`, `review_plan` and `needs_research` from `development`, `code_review` and `qa`, without naming outcomes. Iteration inside planning (`plan_review` → `repair_plan`) does not pause on this rule; C1 bounds it.
- **Ceiling.** Blocker fingerprints are model-authored, so a reviewer can emit fresh ones every round. Add an optional `rework_limit` per workflow or per step in YAML, default 3 consecutive automatic reworks. Do not derive it from entity size (B092 is sized 2 and reached plan revision 10).
- **Reset.** A human resume with a reason note clears the derived state.

### C3. One decision, two runners

Implement the check in Go beside `stopsRun` (`controller_gate.go:228`) for every entity type. Expose it in the `shark next` dispatch response and the `shark run --apply-result` output. Rider honors it before launching (`run.md`).

**Done when:** a shrinking blocker set continues; an unchanged or recurring set pauses; a goal-change transition pauses; the ceiling pauses a run with ever-new fingerprints; the pause survives `release` and re-`claim`; a resume with a reason continues; in native Shark and Rider, for a bug and a tech-debt item.

## D. Recover interrupted operations

1. **D1. Retry the failed operation.** A resource or infrastructure failure (for example, disk exhaustion during the B092 review) retries that operation with the same operation digest. It does not count toward C.
2. **D2. Replay.** If a result was persisted but not ingested, replay it through `verifyAdmissionReplay` before any new launch. Add the Rider entry point if missing.
3. **D3. Delivery reconciliation.** Before dispatching development, check whether the candidate was already delivered. The repo squash-merges (B119: merge `eaa31a29` has one parent; PR #318 head was `66c29ff5`), so ancestry is not proof. A commit on `main`'s first-parent history whose tree entries equal the candidate's for every manifest path is a *match*, not proof: a revert-and-reapply or unrelated identical change also matches. On a match, pause and surface it with the existing evidence for confirmation. Rider may add the merged PR head SHA; a match plus an equal head SHA reconciles automatically. Native Go makes no GitHub calls.

**Done when:** an interrupted ingestion replays with no worker launch, and a B119-style squash-merged delivery is surfaced instead of redispatched.

## B. Carry coverage from complete failed reviews

First cut: B1, B2, B3 and B6. Until B4 ships, any plan change voids credit, which is safe. Measure on real bugs before building B4 or B5.

### B1. Admit complete failed reviews as predecessors

Bump `bugCreditVersion` to 2. Version 1 units keep v1 semantics (pass-only, uninterrupted), which enforces "historical failures supply no credit". For v2, `findPredecessorReceipt` accepts a parent-applied code-review result with outcome `pass` **or** `fail` if the parent validated it as complete:

- every angle packet present and schema-valid, consolidator completed, `runner_mode` not `incomplete`;
- the packet binds entity, baseline, approved plan digest, candidate identity and operation digest (`bugReviewIdentity`).

A missing, malformed or incomplete packet, an early-stopped review, and any historical failure without stored validated coverage give no credit. Record validated coverage at ingestion for fail outcomes as today for pass.

### B2. Replace "uninterrupted" with "unaffected"

This deliberately relaxes a gate; the new rule is the whole rule. For v2 units, a later event invalidates a unit only if:

1. it is a forced transition;
2. it is a non-success gate result with a finding that touches the unit (B3);
3. it changes the path or any declared input (tree-entry check, unchanged); or
4. it is any plan change (first cut; B4 narrows this later).

Other later failures, including the rework loop that produced the current candidate, leave the unit eligible. QA replay keeps the `endID` bound and applies the same rule.

### B3. Bind findings to units

- A finding touches a unit when its `file` or any entry in a new `related_files` array equals the unit's path or one of its `inputs`.
- Add `related_files` to `bugAngleFinding` and bump `review_contract_version`. Update `internal/sharkdata/default_data/prompts/bug/code_review.md` and the deep-review packet writers. A v2 packet without the field is malformed.
- A finding with an empty or unknown `file` touches every unit.
- A finding stays unresolved until a later complete review that freshly inspects that file reports no finding with the same rule there.

### B6. Dispatch and admission

- Freeze the candidate as an isolated snapshot (deep-review `prepare_candidate.py`) before dispatch, so a concurrent development write cannot void a review in flight. The parent reports any source write during review; the next round treats it as a new successor.
- Before dispatch, compute fresh, carried and reopened paths with a reason for each reopen (changed, input changed, finding, plan change) and show the counts. Fresh = changed since predecessor ∪ reopened. For a split, that is the original file and its companions.
- Send reviewers the fresh paths, unresolved findings on them, and callers named as inputs of carried units the delta touches.
- Admission repeats the computation against the frozen candidate. The consolidator accounts for the whole manifest as fresh plus verified carried. Gaps are reported per path and reason; no partial credit.

**Done when:** the B108 replay below passes and every negative case fails admission with its named reason.

### Deferred (record as ideas)

- **B4. Scoped plan invalidation.** Repair plans name paths only in prose (for example B085's coverage index). Needs a machine-readable path list per obligation, `plan_review` enforcement, and path sets stored at approval, so a revision that names none of a unit's paths keeps its credit. Build if measurement shows plan changes still erase most coverage; B108 returned to `repair_plan` 15 times.
- **B5. Anchor to the original inspection.** Relax `bindsPredecessor` (`bug_review_credit.go:154`) to bind the commit where a unit was last directly inspected, comparing tree entries from there to the candidate. Build if chained carries prove common.

## E. Pilot a short bug route (configuration only)

Runs in parallel with the Go work; no Go changes.

1. **Bundle.** Create a pilot bundle: a workflow directory or master index with `template_directory`, holding a `bug.yaml` and lean bug prompts. Point `workflow_config` at it. An override file alone does nothing in this repo because there is no workflow directory (`yaml_loader.go:83-88`).
2. **Where to run.** A git worktree of this repo, so the bug key, tracker, remote and CI are the real ones (the project root is the nearest `.sharkconfig.json`, `internal/projectroot/projectroot.go:39-47`). Keep the pilot config out of the fix PR: `.sharkconfig.json` is tracked, so use an untracked config via `--config` if it keeps the project root, otherwise revert the field before commit. Verify both before the first run.
3. **Shape.** Keep every status name. Gate admission requires a `plan_review` pass before `development`, `code_review` and `qa` (`bug_approval.go:310-322`), so keep a light `repair_plan` → `plan_review`. Shorten prompts and outcomes only where admission allows. Dry-run dropping `research` or `qa` before trying it on a real bug.
4. **Eligibility at intake (parent, deterministic):** reproduction, expected behavior, baseline, owning surface (path prefixes) and a focused verification command recorded; no paths under `internal/db/`, `internal/repository/`, workflow YAML, gate or persistence packages; at most 5 changed paths.
5. **Escape.** If the diff leaves the owning surface or touches an ineligible path, stop the pilot and continue on the default workflow.
6. **Measure against B114** (3 plan-review rounds, 3 development→code-review handoffs): dispatch count, fresh review paths, full-suite runs, elapsed time and escaped findings. Review after three pilots before adopting the route.
7. **Follow-up (tech debt):** bug gate names and the `plan_review` prerequisite are hardcoded in the runner. Make admission prerequisites workflow-declared only if the pilot shows skipping plan review is worth it.

## Verify

Use historical B108 evidence for regression fixtures. Changes to B108's active branch and tracker are outside this plan.

- **Pre-checks:** the A done-when cases.
- **Rework:** the C done-when cases.
- **Recovery:** infrastructure retry does not count toward C; replay without a worker launch; squash-merged delivery surfaced, and auto-reconciled only with a matching PR head.
- **B108 replay:** an R42-style localized failure followed by an R43-style split. Only the split files and affected inputs are fresh; the other 408 paths carry; QA admits the evidence.
- **Negative carry cases:** v1 receipt from a failed review; incomplete or early-stopped failed review; a unit whose path or input has a finding from the failed review; a cross-file finding missing `related_files`; changed input; any plan change; candidate mutated between dispatch and admission; forced transition in the interval.
- Run `make fmt && make lint && make test` and the deep-review Python suites under `skills/shark-rider/skills/deep-review/scripts/`.

## Work breakdown

Story points; nothing above 3.

| Item | Scope | Size | Depends on | Record as |
| --- | --- | --- | --- | --- |
| A1 | Baseline-relative file-length check + make target | 2 | — | Feature A task |
| A2 | Call it from the development prompt and Rider before review | 2 | A1 | Feature A task |
| A3 | Preflight the selected local provider route before launch | 2 | — | Feature A task |
| C1 | Progress rule derived from gate results | 3 | — | Feature C task |
| C2 | Goal-change pause, `rework_limit` ceiling, resume reset | 3 | C1 | Feature C task |
| C3 | Expose in `shark next` / apply-result; Rider honors it | 2 | C1, C2 | Feature C task |
| D1+D2 | Operation retry and replay before relaunch | 2 | — | Bug |
| D3 | Squash-aware delivery surfacing | 3 | — | Bug |
| B1 | Credit v2; admit complete failed reviews | 3 | C | Feature B task |
| B2 | "Unaffected" interval rule | 2 | B1 | Feature B task |
| B3 | `related_files`, contract bump, prompt and writers | 3 | B1 | Feature B task |
| B6a | Snapshot freeze and fresh/carried/reopened preview | 3 | B2, B3 | Feature B task |
| B6b | Admission accounting and per-path gap report | 2 | B6a | Feature B task |
| B4, B5 | Scoped plan invalidation; anchor to original inspection | — | B | Ideas |
| E | Pilot bundle, lean prompts, intake checklist, report | 3 | — | Change card |
| E-Go | Workflow-declared bug admission prerequisites | — | E result | Tech debt |

Closeout evidence: local, untracked `dev-artifacts/2026-12-03-fix-branch-backlog-audit/closeout-progress.md`.

Tracked in Shark as epic E42 (features E42-F01 checks, E42-F02 rework stop, E42-F03 carry-forward), bugs B120 (retry/replay) and B121 (squash delivery), change card CC-053 (short-route pilot), tech debt TD-260 (hardcoded admission) and ideas I-2026-12-04-01 (B4) and I-2026-12-04-02 (B5).
