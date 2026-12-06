# Route-Based Workflow (Shark 2.x)

> **Status:** Implemented behind the existing engine (Epic E35). The default
> shipped workflows still use the legacy `status_flow` + `status_metadata`
> shape; the route-based `steps:` schema is fully supported and exercised by
> tests, and any workflow file may opt into it. Both shapes coexist — the
> loader derives the legacy maps from `steps:` so every existing reader keeps
> working.

This guide describes the consolidated, route-based workflow model introduced in
Epic E35. The full design rationale is in
[`route-based-workflow-redesign.md`](../plan/route-based-workflow-redesign.md).

---

## 1. One block per step (`steps:`)

The legacy schema split each status across two maps: `status_flow` (the
transition graph) and `status_metadata` (color/phase/weight/agent/action). The
route-based schema merges them into a single per-step block.

```yaml
# workflow/feature.yaml
version: "1.0"
start: draft
steps:
  draft:
    phase: planning
    progress_weight: 0.0
    action: advance_status          # auto, no agent
    outcomes: { pass: refinement }

  qa:                               # was ready_for_qa + in_qa
    phase: qa
    color: cyan
    progress_weight: 0.85
    responsibility: agent
    action: spawn_agent
    agent: qa
    provider: anthropic
    model: sonnet
    skills: [quality]
    prompt: feature/qa.md           # was instruction_template
    aliases: [ready_for_qa, in_qa]  # migration + compat (see §5)
    outcomes:
      pass: approval
      fail: development             # route back
      blocked: on_hold

  on_hold:
    phase: paused
    parking: true                   # resume target computed from history

  completed:
    phase: done
    progress_weight: 1.0
    terminal: true                  # no outcomes
```

Step fields: `phase`, `color`, `description`, `progress_weight`,
`responsibility`, `agent_types`, `action`, `agent`, `provider`, `model`,
`skills`, `prompt`, `outcomes`, `aliases`, `parking`, `terminal`,
`blocks_feature`, `is_planning`, `aggregates_from`, `exclude_from_progress`.

The `ready_for_X` / `in_X` pair collapses: `in_X` becomes the *claim* (§4),
`ready_for_X` becomes the bare phase name.

### Resuming from a parking step

Shipped parking steps have no `outcomes:`. The default target of a plain
`shark status advance <key>` (and of the automatic path of `next-status`) is the
step the entity was parked from. Shark computes it from status history: the most
recent previous status that is not a parking step, walking back past chained
parks, with old names resolved through `aliases:`. No resume field is stored.

If the history cannot name that step, the command fails without changing the
entity. Inspect `shark status history <key>`, then run
`shark status set <key> <status> --reason "<why>"`, and add `--force` if that
command is rejected.

### Automatic dispatch at a parking step

A live `shark run` or keyed `shark next <key>` stops if an automatic
`advance_status`, completed cascade, or legacy no-outcome fallback would leave
a parking step. It does not choose the first listed exit. Inspect the status
history and resume explicitly as described above. A `shark run --dry-run`
stops at the same boundary without simulating the exit.

A keyed `shark plan <key>` can preview an automatic return to the
history-derived origin without writing a status or history record. For a
parking step reached within the preview, the origin is the step the preview
just left. If the virtual route revisits a status, the preview stops and
reports the repeated state. Other automatic steps in keyed `shark next` may
write transitions; a terminal feature transition can also record an event in
an active epic integration run.

### Research targets that need the report

Without `--force`, a transition out of a step whose phase is `research` needs a
valid research report when its target is:

- the target of the step's `pass` outcome; or
- the target of any other outcome of the step, unless that target is the `fail`
  target, a parking step, or a terminal step with `exclude_from_progress: true`.

The rule follows the target, not the outcome name. It applies to `status
advance` (with or without `--outcome`), `status set`, `next-status`, the runner,
and the HTTP and viewer transitions. In the shipped feature workflow, `simple`
(`task_generation`) and `standard` (`specification`) both need the report. The
`fail` and parking targets need none, and neither do tech debt `wont_fix` and
`cancelled`. A configured review-rework route needs the report only when it
reaches the `pass` target.

### Leaving a parking step

A workflow has an evidence gate when a `research` phase step has at least one
outcome target that needs the report or, for bugs, a `gate_result_v1` step has a
`success` outcome. In the shipped workflows, bug, change, epic, feature and tech debt are gated. Task and
sprint are not, and their parking exits are unchanged.

On a gated level, an exit from a parking step without `--force` reaches only
what the parked-from step could reach directly with the same evidence:

- the parked-from step itself (a resume), which needs no evidence;
- a transition of the parked-from step, which must pass that step's research and
  gate-admission checks. A parking step issues no admission.

Every other target is rejected, and so is every exit when the history cannot
name the parked-from step. The rule applies to `status set`, `next-status
--status` and the HTTP and viewer transitions. A configured review-rework route
is exempt. Transition listings still show every workable step.

To leave a parking step for any other status, run
`shark status set <key> <status> --force --reason "<why>"`.

---

## 2. Outcome routing (`outcomes:`)

Each non-terminal, non-parking step defines an `outcomes:` map. A skill does its
craft and **releases a semantic outcome**; the engine looks up
`step.outcomes[outcome]` and routes there. Skills never name a target status, so
reordering or renaming steps never touches a skill.

**Core vocabulary** — every workable step must define `pass`, `fail`, and
`blocked`. Steps may add extras (`dead-end`, `needs-info`, …).

Release an outcome from the CLI:

```bash
shark status advance E07-F01-001 --outcome pass     # route via outcomes[pass]
shark status advance E07-F01-001 --outcome fail     # route back (auto-authorized)
shark status advance E07-F01-001 --outcome blocked
```

A backward route (e.g. `fail`) is authorized automatically — the configured
route is the authority — and records the outcome as the transition reason. An
unknown outcome lists the valid set. `shark status set <key> <status> --force`
remains the human escape hatch for direct status changes.

If `.sharkconfig.json` enables `advance_guard`, parent-run advances must also
send the claim session id and expected current status:

```bash
shark status advance E07-F01-001 --outcome fail --session "$SID" --from-status qa
```

### Research reports and the selected checkout

For feature, epic, change, tech debt and other non-bug entities, `shark run
--workdir <dir>` or `--worktree` binds that checkout before a stage that
can use a research report runs. The gate reads the report from that checkout,
including uncommitted reports, and takes the catalog from the parent project.
The binding is stored in the run identity, so a resume reads the same checkout
and rejects a re-created checkout at the same path.
On Linux, Shark syncs the registration marker's directory before accepting the
binding. On Windows, the marker directory is not synced; a sudden power loss
may leave a pending run unable to verify its original checkout.
If an entity enters research during a stage whose selected checkout was
unbound, the transition stops. Run again from the current status so the
research stage binds its checkout before dispatch.

If an accepted result cannot apply its transition, `shark run` keeps an
automatically created worktree and prints the entity key, per-stage run ID,
checkout path and the resume command. A normal failure releases the lease.
If release also fails, the error accompanies the retained stage handoff.
Claim the reported entity, which may be a cascade child, and use its new
active session.

```bash
shark run <entity-key> --resume-run=<stage-run-id> --session=<active-session-id>
```

`--workdir` is rejected with `--resume-run` for non-bug entities. Shark records
ownership before dispatch and removes the checkout once its creator exits and
all accepted results that depend on it have applied. A later resume of an
applied stage can retry unfinished cleanup. After a process crash, find the
stage's identity and accepted result in the parent project's `.shark/runs/`.
Confirm the original process is gone before clearing a stale per-run lock and
claim, then resume with a new active session. When the result's recovery state
is uncertain, Shark keeps the checkout for inspection.

### How `shark run` reads a worker reply

For a worker step with the `legacy` result contract, `shark run` takes the
outcome from the reply text:

- A **bare outcome line** is a whole line that reads `RECOMMENDED OUTCOME:`
  followed by an outcome key. Case and surrounding spaces are ignored. A final
  line holding the JSON object `{"outcome": "<key>"}` also works; a bare line
  takes precedence over it.
- Decorated lines are not parsed. A line in bold or backticks, in a list or
  quote, or inside prose counts as no outcome.
- All bare lines must agree. Different values fail the stage and the entity
  does not move. The error reports both positions, shows configured outcomes
  by their canonical keys, and replaces empty or unknown values with
  `empty outcome` or `unrecognized outcome`.
- A reply with no outcome on a step that defines `outcomes:` takes the
  dispatched step's `blocked` outcome and logs a warning. If the step has no
  `blocked` outcome, the stage fails and the entity does not move.
- A step without `outcomes:` (a legacy `status_flow` workflow) still takes the
  first, pass-first transition.
- An unknown outcome key fails the stage.

Every prompt whose reply uses generic legacy outcome routing must ask the
worker for the bare line. The shipped prompts on that path do. Question
responder prompts use the separate `QUESTION_RESPONSE_JSON` handoff instead.
If you use extracted or overridden prompts for generic legacy routing, add the
same instruction (shipped partial: `_outcome_line_directive`), or `shark run`
holds the work as blocked.

---

## 3. Master index & bundle-rooted resolution

`workflow_config` in `.sharkconfig.json` may point at a **master index file**
that maps each entity to its workflow file:

```yaml
# shark-data/workflow.yaml  (the index)
entities:
  task:      workflow/task.yaml      # relative to the index's directory
  feature:   workflow/feature.yaml
  epic:      workflow/epic.yaml
  bug:       /shared/bundles/std/workflow/bug.yaml   # absolute = shared bundle
```

- Relative entity paths resolve against the index file's directory (the
  **bundle root**).
- Absolute paths point anywhere on the filesystem — the entire "remote bundle"
  story (shared mount / monorepo / submodule). No fetch, cache, or pinning.
- The bundle root is also the resolution base for prompts/skills/agents;
  `overrides/` layers on top.

`workflow_config` also accepts a directory of per-entity YAML files. It no
longer accepts Shark 1.x JSON workflow files as explicit targets. To use
embedded defaults, remove the field and remove or rename any root
`.sharkworkflow.json`. Or run `shark admin install-shark-data` to extract
editable YAML and set `workflow_config` to the installed bundle's `workflow/`
directory.

---

## 4. Claim / session lease

Status is a pure phase; the **claim is the lease**. Keyed `shark next <key>`
requires an entity key and never selects or leases work on its own — it
resolves the requested entity's dispatch step, cascading internally until it
reaches either one dispatchable descendant or a default fan-out fork. A fork
returns a read-only `hierarchy_selection` / `parallel_candidates` response; it
does not claim candidates. Choose the integration-safe candidate or candidates,
then invoke `shark next <child-key>` for each chosen key. Use the
[`sequential_dispatch` configuration](../cli-reference/configuration.md#sequential-dispatch)
to collapse a surviving fork to its first eligible candidate.

Work selection is a separate, read-only surface: `shark plan
[root|collection]` returns an epic, a one-level hierarchy tier, or a
standalone-collection tier without claiming or leasing anything. After
selecting or resolving an entity, an agent claims it before working it.
Heartbeats renew the lease, and a TTL backstop reclaims dead leases.

```bash
shark claim E07-F01-001 --by dev-agent          # prints a session id
shark heartbeat E07-F01-001 --session $SID --progress 0.5 --note "tests passing"
shark release E07-F01-001 --session $SID         # safe session-scoped release (alias: unclaim)
shark claims                                     # list active claims
```

- One claim per entity (atomic single-grab).
- `--force` steals a live claim; expired leases are reclaimed automatically.
- TTL defaults to 15 minutes. Override with `.sharkconfig.json` `claim_ttl_seconds`,
  or `SHARK_CLAIM_TTL_SECONDS` when the config field is absent. Set
  `claim_ttl_seconds` to `0` to disable lease expiry entirely.
- Updates do triple duty: lease renewal + progress + telemetry.

### Dispatch loop (claim → run → release)

The harness dispatch loop becomes:

```
loop:
  entity = shark plan <root>        # select the next entity, no claim/lease
  shark claim <entity> --by <agent> # acquire the lease (session id)
  ... run the agent for the step ...
  shark heartbeat <entity> --session <sid> --progress <p>   # periodically
  shark status advance <entity> --outcome <pass|fail|blocked> --session <sid> --from-status <status>
  shark release <entity> --session <sid>                    # release the lease
  goto loop
```

---

## 5. Status migration & compat (`aliases:`)

Each step's `aliases:` lists the old status names that collapse into it. The
alias map does triple duty:

1. **Input compat shim** — old status names (`ready_for_qa`) are accepted and
   resolved to the new step (`qa`) during the deprecation window, so hooks,
   scripts, and muscle memory keep working.
2. **History-read resolution** — entities parked under an old name resolve on
   read.
3. **One-shot migration** — rewrite the live `status` column:

   ```bash
   shark admin migrate statuses          # dry-run: report what would change
   shark admin migrate statuses --apply  # execute (single transaction)
   ```

   This is **destructive and opt-in** (dry-run by default). `task_history` is
   left untouched — audit trails record what actually happened and alias-resolve
   old names on read.

---

## 6. Validation

`shark admin validate` (and the workflow validator) add route-based checks on
top of the existing reachability/terminal-path rules:

- the `start:` step is defined;
- every workable step defines the core outcomes (`pass`/`fail`/`blocked`);
- every outcome target names a defined step;
- no old-status alias is claimed by two steps.

---

## 7. Compatibility

Nothing is forced to the new shape. The loader projects `steps:` onto the legacy
`status_flow`/`status_metadata`/`special_statuses` maps, so:

- existing status calculations, display, progress, and dispatch keep working;
- a workflow file may be migrated entity-by-entity;
- the live default workflows remain on the legacy shape until explicitly
  switched.

See the [redesign design doc](../plan/route-based-workflow-redesign.md) for the
locked decisions (D1–D7) and the full blast-radius analysis.
