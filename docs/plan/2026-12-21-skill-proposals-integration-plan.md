# Integrate the external skill proposals into Shark

Source: nine files in `~/Downloads/skill-dls`, reviewed 2026-12-21 against `3c8d898b`.
Status: superseded on 2026-12-22 by `2026-12-22-size-complexity-single-definition-plan.md`,
except the amend section, which is deferred. Tracked as E07-F45.

## Recommendation

Merge selectively. No file should replace its Shark counterpart wholesale. The
valuable parts are the AI-native sizing policy, the safer amend procedure, and
the demoable-epic test in vision. The proposals also carry plumbing for their
own platform, and some would remove Shark behavior that other skills depend on.

## Verdict per file

`A/` is `internal/sharkdata/default_data/skills/assessment/`. `R/` is `skills/shark-rider/`.

| Proposal | Shark destination | Verdict |
|---|---|---|
| `work-item-sizing.md` | `A/references/work-item-sizing.md` (new) | **Adopt** |
| `complexity-dimensions.md` | `A/references/complexity-dimensions.md` | **Adopt the substance**, fix its errors |
| `tier-thresholds.md` | `A/references/tier-thresholds.md` | **Adopt the substance**, fix its errors |
| `scope-criteria.md` | `A/references/scope-criteria.md` | **Adopt the substance** |
| `readiness-gates.md` | `A/references/readiness-gates.md` | **Keep ours**, take the size-guardrail lines |
| `assessment-SKILL.md` | `A/SKILL.md` and `A/workflows/*` | **Keep ours**, update size fields |
| `triage.md` | `R/skills/triage/SKILL.md` | **Keep ours as the base**, add four things |
| `amendment.md` | `R/verbs/amend.md` | **Rewrite ours** around its ideas |
| `vision.md` | `R/verbs/vision.md` | **Rewrite ours**, route multi-epic work to `breakdown` |

## Problems in Shark today

The first six were reproduced in scratch projects or read directly from the files.

1. **Amend can skip phases.** It picks a target phase without comparing it to the
   current one, then uses `--force`. A `draft` feature jumped to `test_planning`.
2. **Amend can pull work from under a worker.** `status set --force` moved a task
   from `development` to `draft` while another session held its claim.
3. **Amend asks for no confirmation**, and nothing stops it reopening finished work.
4. **Re-entry can be a no-op.** Seven prompts tell the worker to advance at once if
   the artifact exists: epic `refinement`, `design` and `decomposition`; feature
   `specification`, `test_planning`, `task_generation` and `task_review`. Epic
   `feature_review` does the same on an old PASS report, and feature `assessment`
   skips scoring if a tier is set.
5. **Triage and vision create commands fail in this repo.** They omit `--size`,
   which `size_required_for` demands for every type they create. Epics also need `--tag`.
6. **Triage dedup misses finished work.** `shark list` hides finished features,
   tasks and bugs unless `--all` is passed.
7. **Our sizing guidance contradicts itself.** `docs/cli-reference/sizing.md` says M is
   20–60 minutes of agent time. The `_sizing.md` partial that workers see says about
   one day. The new reference matches the CLI doc.
8. **Our tier boundary examples do not add up.** The "score 6", "7" and "15"
   examples total 4, 5 and 10.

## Errors in the proposals to fix on the way in

- E15-F12 scores 12/27 in one file and 13/27 in two others. Our stored report says 12.
- The "score 15" example gives Data Model and API Surface a 1, which the rubric does not define.
- The autonomous-build limit is 7 tasks in one place and 10 in two others. Ours has the
  same split. Use 10, which `complexity-triage.md` already shows workers.
- `readiness-gates.md` drops the `G1_triage`-style IDs that our readiness workflow looks up.
- Both versions say research is for COMPLEX only. In Shark every tier needs research.

## What not to bring over

- `pm-tool`, `.pm-tool.json`, tracker roots, and the status-tracker file-edit steps.
- `amendment_impact_facts.py`, `kickoff.md`, `kickoff_certainty.py`, the
  `ubiquitous-language` skill and the `involvement` profile. None was supplied.
- Proposed entity keys. Shark assigns keys.
- The `I-04`, `I-05`, `ADR-11` and `CONTRACT-001` labels. `I-##` already means an
  interaction-map ID in Shark.
- `{{include}}` and `{{id}}` in Rider files, which are read raw and never rendered.
- `approval-invalidated` notes. Re-entry reruns the later gates.

### Command mapping

| Proposal | Shark |
|---|---|
| `pm get`, `pm list` | `shark get <key> --json`, `shark list … --all --json` |
| `pm docs list --entity=` | `shark related-docs list --<type>=<key> --json` |
| `pm create <type> <key>` | `shark create <type> "<title>" --size=…`, plus `--tag` for epics; capture the key |
| `pm note --type=amendment` | `shark create note <key> "AMD-… …" --type=requirement --metadata '{…}'` |
| `pm note --metadata amendment_pending` | The same note, read by the prompt guard in phase 2 |
| `pm link A follows B` | `shark link A B --type=follows` |
| `pm status set` | `shark status set <key> <status> --force --reason "AMD-… …"`, only after the amend checks pass |
| Impact facts script | `shark get`, `list --all`, `links`, `related-docs list`, `status history` and `claims`, all with `--json` |

Amend still needs `--force`. In a scratch project, `active`, `code_review` and `on_hold`
all refused to move to `specification` without it. The safety comes from the checks in 2c.
A forced change also writes a `rejection` note, so its reason must carry the amendment ID.

`shark notes search` does not search metadata, so the amendment ID must be in the note
text. `shark link` rejects ideas, so an idea's origin goes in a note.

## Phase 1: Sizing and assessment

**1a. References (M).** Add `work-item-sizing.md`. Update the three reference files and
make small edits to `readiness-gates.md`. Rescore both example reports in `A/assets/`.

**1b. Make it reach workers (M).** The references alone change little, because workers
mostly follow the prompts. Update:

- `prompts/_partials/_sizing.md`: replace the hours and days scale.
- `prompts/feature/assessment.md`: drop the "4+ files" and "1–3 files" tests.
- `prompts/epic/decomposition.md`: apply decision 1.
- `A/SKILL.md` and `A/workflows/{complexity-triage,scope-validation,effort-estimation}.md`:
  remove LoC and day fields and the day formula.
- `write-task.md`, `task-template.md` and `task-validation-criteria.md`: remove the
  "2–12 hours" guidance.
- `docs/cli-reference/sizing.md`: align its split wording.

**Check:** rescore five completed features with the old and new rubrics. Tier decides
whether separate QA runs, so review every tier change before shipping.

## Phase 2: Triage and amend

**2a. Prompt guard (S), installed first.** Add a shared partial to the prompts in
problem 4: an existing artifact does not justify advancing if an `AMD-` note is newer
than the entity's last pass through that step. Rider edits go live at once, so a new
amend must not run against prompts that still skip re-entered steps.

**2b. Triage (S).** Keep the fix-now gate, fingerprint dedup, routing contract and
unattended procedure; `deep-review` and a policy test rely on them. Add:

- the scope × parent table, including "feature-sized with no epic" and epic-sized work;
- a handoff to amend when the request changes tracked work;
- `--all` on every dedup listing;
- `--size` on every create, `--tag` when the project requires one (from `shark tags list`),
  and no finished parents.

**2c. Amend (M), shipped with 2b** because they hand work to each other. Keep support for every entity type and `--rewind-to`. New procedure:

1. Resolve the target. The key becomes optional; ask if several items match.
2. Read the facts using the mapping above, and every registered document.
3. Choose the re-entry step from the change type. Tasks are edited in place. The step must:
   - appear in the entity's status history. If it does not, as with `specification` on a
     SIMPLE feature, use the latest visited step before it;
   - not be ahead of the current step, compared by `progress_weight`, which rises along
     each shipped workflow. For a parked entity, compare with the step it was parked from.

   `--rewind-to` passes the same checks.
4. Show one preview: document edits, affected children, re-entry step, links and
   amendment ID. Cancel unstarted tasks whose scope is removed, ask about started ones,
   and propose successors for finished ones. Write nothing until the user confirms in a
   later turn.
5. If a task change contradicts its feature, preview at feature level instead.
6. Stop if the target or an affected child has a live claim held by someone else.
7. Apply in order: claim, documents, note, status, links, release. The note goes before
   the status change so the next worker always sees it.
8. On failure, stop and list what was and was not applied. A rerun reuses the ID and
   skips writes that already have evidence.

New capabilities go to triage instead of rewinding the origin:

- **On an active epic:** add the requirement to the epic without a status change, then
  create one feature linked `spawned_from` the epic.
- **From any other item in progress:** triage picks the type and parent, linked
  `spawned_from` the origin.

For finished work, apply decision 2. Creating a child under a finished parent reopens
that parent and its epic, so a successor needs an unfinished parent.

The proposal asks for separate confirmations to route and to create. Use one, on the
final preview, because routing writes nothing.

**Check:** in a scratch project, cover the draft jump, a claimed task, a finished target,
a partial failure with rerun, and a re-entered `specification` step that does real work.
Also confirm that carried-forward review coverage does not cover amended units.

## Phase 3: Vision (S)

- Read `docs/product/` D01–D14 when present. If D01 or D02 is missing, offer
  `/shark-rider project product-design` or a quick capture.
- Test each epic: what can a stakeholder see working end to end when it finishes?
  Fold foundation-only work into the first user-facing epic.
- Send multi-epic scope to `/shark-rider breakdown`, which already handles it.
- Create the epic, then write a short `## Vision` with the user's words, the demoable
  outcome and the D-document IDs. Leave the PRD to the `refinement` step. Today vision
  and refinement both run `write-epic.md`.

## Every phase

- Edit `internal/sharkdata/default_data/`, not a deployed `shark-data/` copy.
- Update `R/SKILL.md`, `R/verbs/help.md` and `R/context/*.md` where behavior changed.
- Keep the word "shark" out of the assessment, quality and specification-writing skills;
  `TestEmbedded_SkillsContainNoBareSharkCLIRefs` enforces this.
- In phase 2, add one test that rejects leftover `pm` commands and tracker paths in Rider files.
- Run `make fmt && make lint && make test`.
- Install the binary after phase 1 and again after 2a. Rider files are live through symlinks, but
  bundle content is embedded in the binary.

## Decisions (recommendations approved)

1. **Must oversized work be split?** The proposal only requires a review.
   `development-workflows.md` says L and above must be split, `_sizing.md` says XL and
   above for features, and the decomposition gate says XXL only.
   *Recommendation:* L and XL need a review with a recorded reason to stay whole; XXL
   must be split. Update all three places.
2. **What should amend do with finished work?**
   *Recommendation:* never reopen it. Create a successor linked with `follows`, or a bug
   linked with `spawned_from` if it missed an approved criterion. Purely additive work
   goes through triage, also linked `spawned_from`. Reopening stays
   available through an explicit `shark status set`.
3. **Where should this be tracked?**
   *Recommendation:* one feature under E07 with the six pieces above as tasks. E34 is the
   closest match but is completed, and adding a feature would reopen it. Attach this plan
   to the feature with `shark related-docs add`.
