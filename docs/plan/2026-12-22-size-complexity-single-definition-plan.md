# One definition each for size, complexity and scope, wired into the live workflow

Feature: E07-F45. Branch: `feat/skill-proposals-integration`.

## Context

Size and complexity are defined in many places, and some copies disagree. Several skill files are never used by a workflow step. You asked for single definitions, prompts that are actually wired in, and an honest answer on whether any of this helps.

## Does this information add value?

Measured on this project's own data. Samples are small.

| Information | What it changes today | Evidence | Verdict |
|---|---|---|---|
| **Complexity tier** | SIMPLE skips spec and test plan. COMPLEX gets a separate QA step. | Review sent COMPLEX features back about 3.9 times each (14 features) and STANDARD about 2.2 (26). QA caught problems in 3 of 11 COMPLEX features after review had passed them. | **Keep, but fix it** |
| **9-dimension score** | Nothing directly. It only writes a note. | It disagreed with research on 5 of 29 features. Four that research called COMPLEX skipped QA. | **Drop** |
| **Size** | Sprint capacity, readiness and velocity, plus the split check. | Weak predictor: median time in development is 19 min for S, 23 for M, 36 for L (only 6 L tasks). | **Keep it small**: catch oversized work and plan sprints |
| **Scope (epic, feature or task)** | Whether work is filed correctly before the expensive steps run. | Defined separately in triage, breakdown, and epic and feature assessment. | **Keep, define once** |

SIMPLE cannot be judged yet: only 2 completed features have usable history.

**Two bugs found on the way**
- The `complexity_tier` value in prompts is always empty, because nothing stores it. The final review prompt therefore never asks for the QA report.
- `shark run` ignores the `COMPLEXITY NOTE` line. Only Rider saves it.

## File review: ours, the new version, and the live workflow

`A/` is `internal/sharkdata/default_data/skills/assessment/`.

| File | Finding | Action |
|---|---|---|
| `work-item-sizing.md` (new) | Clear, and nothing live says it as well | **Keep** as the only size definition |
| `complexity-dimensions.md`, `tier-thresholds.md`, `complexity-triage.md` | 840 lines supporting a score that routes nothing. No step reads the autonomous-build verdict | **Replace** with `complexity-tiers.md`, about 50 lines |
| `scope-criteria.md`, `scope-validation.md` | Good rules on merging and splitting. Some examples contradict triage, such as "one CLI flag is a feature" | **Condense** into `scope.md`, about 60 lines |
| `readiness-gates.md`, `readiness-check.md` | Repeat each prompt's own exit gate, and describe steps we don't have (task QA, autonomous build) | **Discard** |
| `effort-estimation.md` | Repeats the sizing file | **Discard** |
| Three example reports in `A/assets/` | Examples of the score being dropped | **Discard** |
| `reclassify-misfiled-entity.md` | Used by three live prompts | **Keep** |
| `specification-writing/workflows/plan/*`, `decompose-epic.md` | Written for older steps. They carry their own tier definitions, and `decompose-epic.md` suggests splitting by technical layer | **Discard**, after moving any rule the live prompts lack |

Before each deletion, search for references again and compare the file with the live prompt that replaces it. Record what moved in the commit message.

## Target design

| Subject | Only home | Read by |
|---|---|---|
| Size scale, split policy | `A/references/work-item-sizing.md` | Feature assessment, epic decomposition, task generation, triage, breakdown, sprint planning |
| Tier meanings, escalation | `A/references/complexity-tiers.md` | Feature research, task generation |
| Epic, feature, task; when to split or merge | `A/references/scope.md` | Epic and feature assessment, triage, breakdown |
| Artifacts and gates per tier | `skills/quality/context/tier-matrix.md` (exists) | Unchanged |
| Valid sizes, oversized limit | `internal/models/size.go` | Go code |

Prompts pull these in with `{{include: …}}`, so workers always see the text. Rider files use `shark skill get`. Everything else links.

**Tiers, by kind of work and never by size**
- **SIMPLE (snow shoveling):** mechanical and low risk, following a known pattern.
- **STANDARD (IKEA furniture):** needs design choices, a schema or API change, or changes behavior people rely on.
- **COMPLEX (heart surgery):** new architecture, crosses system boundaries, or failure is costly or hard to undo.

## Work

### PR 1: single definitions, one complexity decision

0. **Rebase** onto `origin/main`. #338 changed feature rework routes and template links.
1. **Definitions (rework of tasks 001 and 002).**
   - Create `complexity-tiers.md` and `scope.md`, and make the deletions above.
   - Turn `_partials/_sizing.md` into an include of the sizing file. Replace restated rules in the other prompts, skills and docs with links.
   - Remove the days-based human scale from `docs/cli-reference/sizing.md`, and the wrong score table from `feature-commands.md`.
   - Remove the PRD-writing include from `prompts/epic/decomposition.md`, which tells workers not to write a PRD.
2. **Research decides the tier (new task, Go).**
   - When a feature leaves research, store the validated report's `rigor` as `complexity_tier` in the feature's context data, in the same transaction as the status change. Start from `validateTransitionEvidenceWithTx` and `persistTransition`; the `base_commit` stamp in `epic_base_commit.go` is the precedent for merging context.
   - Reject an outcome that contradicts the report, such as `simple` with `rigor: complex`.
   - Make `FeaturePlaceholders` read the stored value, so `shark next`, `shark run` and Rider all render it. Features already in progress fall back to the `rigor` in their research report.
   - Review, QA and approval prompts use that value. Remove `COMPLEXITY NOTE` from the prompts and Rider.
3. **Escalation goes back to the decider.** Add an `escalate: research` outcome to `task_generation` in `workflow/feature.yaml`. Today's route goes to test planning and skips the missing spec.
4. **Assessment becomes a scope check:** right entity type, and split if oversized. No scoring.
5. **Go size cleanup.** Put the oversized limit in `models/size.go`, and use it and `SizeLabel` in `sprint_service.go` and `sprint_analytics_service.go`.
6. **Re-entry guard (task 003).** Nine prompts let a worker advance at once if the artifact already exists. Add one shared partial: if a rejection or requirement note is newer than the artifact, do the work first. This helps ordinary rework too, so it stays even with amend deferred.
7. **Duplication test.** Fail if the size scale or tier definitions appear outside their home file, or if an assessment file is not referenced by any prompt, workflow or Rider file.

Run `make install-shark` after merge and before PR 2, because Rider files go live immediately but bundled prompts need the new binary.

### PR 2: triage

8. **Triage (task 004).** Keep the fix-now gate, fingerprint search and unattended rules. Add:
   - **epics:** one epic-sized item becomes an epic, checked against `docs/product/` D01 and D02 when they exist. Several epics go to `breakdown`. Unattended runs never create epics;
   - `--size` on every create and `--tag` where required, which this repo currently rejects without;
   - `--all` on duplicate searches, so finished work is found;
   - changes to tracked work: add a requirement note if the item is unfinished, or propose a new item linked to it if it is finished. Triage never reopens anything.
### PR 3: product design to epics

9. **Breakdown replaces vision (task 006).** `breakdown` already turns a document into epics.
    - With no path and D01 and D02 present, it reads D01–D14, skips scope that is excluded, scrapped or already claimed, and asks if you already have epics in mind.
    - It proposes an ordered list of epics, each with something a stakeholder can see working end to end. You choose the first, all, or changes.
    - Each epic records which product documents it came from. Fix its create command, which also lacks `--size` and `--tag`.
    - Product design suggests `breakdown` when it finishes.
    - Remove the `vision` verb. Typing it points to triage for one idea, or breakdown for product documents.

    The "can someone see it working?" test lives in `scope.md`, so epic assessment and triage apply it too.

## Deferred: amend

Skipped for now, at your request. Task 005 goes on hold and the approved design stays in the 2026-12-21 plan. The current `amend` command stays as it is, including its known problem: it can skip steps without asking.

## Verification

- **Every PR:** `make fmt && make lint && make test`. Regenerate prompt goldens and review the diff. Update pinned prompt hashes only for intended edits.
- **Go tests:** the tier is stored on leaving research, a mismatched outcome is rejected, forced moves leave it unchanged, other context fields survive, and COMPLEX renders the QA report line through both `shark next` and `shark run`.
- **Scratch project** (`scripts/shark-scratch-env.sh`, removed afterwards):
  - one SIMPLE, one STANDARD and one COMPLEX feature take the right path, and an escalation returns to research;
  - triage creates every type, including an epic, with size and tag required;
  - breakdown produces epics from sample D01–D14 files.
- **After about 10 features:** check that every COMPLEX feature reached QA, and how often SIMPLE work was sent back or escalated. If SIMPLE saves nothing or sizes still don't predict effort, simplify further.

## Tracking and approval

- Update E07-F45: rewrite tasks 001, 002 and 006, and add tasks for steps 2–5 and 7. Put task 005 on hold. Add this plan to the repo, mark the 2026-12-21 plan as superseded except for its amend section, and delete `rescoring-check.md`.
- File a bug: `shark create note` rejects the short task key `E07-F45-001`.
- Approving this plan covers the edits, commits, pushes and three pull requests. It does not cover merging or running `make install-shark`; I'll ask before each.

## As built (PR 1)

- An ordinary transition writes the tier just before the status, not in one transaction. If the status write fails, the feature stays in research with the report's tier stored. A caller that supplies a transaction gets both writes in it.
- The fallback for features that left research earlier is in the prompt partial, not in Go.
- `sprint_analytics_service.go` keeps its own size label map. Editing that file means refactoring two unrelated functions that are over the complexity limit.
- `write-feature-prd.md`, its `prd-template.md` and the old `assessment.skill` archive are also deleted, at the owner's request. No prompt used them, and the feature specification prompt covers the same rules.
